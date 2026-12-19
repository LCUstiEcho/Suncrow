package assetplane

import (
	"strings"
	"testing"
	"time"
)

func TestNormalizeAndValidateItemSchemas(t *testing.T) {
	cases := []struct {
		name    string
		plane   string
		item    IngestItem
		wantErr string
		cand    bool
	}{
		{
			name:  "intranet host stable identity",
			plane: PlaneIntranet,
			item: IngestItem{Kind: "host", Identifiers: map[string]any{
				"ad_object_guid": "{5F2D3C4B-1111-2222-3333-444455556666}",
			}},
		},
		{
			name:  "intranet host fqdn only is candidate",
			plane: PlaneIntranet,
			item:  IngestItem{Kind: "host", Identifiers: map[string]any{"fqdn": "web01.corp.local"}},
			cand:  true,
		},
		{
			name:  "intranet service requires host and port",
			plane: PlaneIntranet,
			item:  IngestItem{Kind: "service", Identifiers: map[string]any{"port": 443}},
			cand:  true,
		},
		{
			name:    "intranet rejects unknown field",
			plane:   PlaneIntranet,
			item:    IngestItem{Kind: "host", Fields: map[string]any{"not_a_field": "x"}},
			wantErr: "unknown_field",
		},
		{
			name:    "cloud rejects structured configuration kinds",
			plane:   PlaneCloud,
			item:    IngestItem{Kind: "conditional_access_policy"},
			wantErr: "unsupported_kind",
		},
		{
			name:  "cloud device with tenant and device id",
			plane: PlaneCloud,
			item: IngestItem{Kind: "device", Identifiers: map[string]any{
				"tenant_id": "11111111-1111-1111-1111-111111111111",
				"device_id": "device-01",
			}},
		},
		{
			name:  "cloud identity missing object id is candidate",
			plane: PlaneCloud,
			item: IngestItem{Kind: "identity_principal", Identifiers: map[string]any{
				"tenant_id": "11111111-1111-1111-1111-111111111111",
			}, Fields: map[string]any{"upn": "alice@example.com"}},
			cand: true,
		},
		{
			name:    "evidence rejects sensitive key",
			plane:   PlaneIntranet,
			item:    IngestItem{Kind: "host", Identifiers: map[string]any{"ip": "10.0.0.1"}, Evidence: map[string]any{"password": "x"}},
			wantErr: "sensitive_field",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item := tc.item
			assessment, err := NormalizeAndValidateItem(tc.plane, &item)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if assessment.Candidate != tc.cand {
				t.Fatalf("candidate=%v reason=%q, want %v", assessment.Candidate, assessment.CandidateReason, tc.cand)
			}
		})
	}
}

func TestURLRedactionAndEvidenceTruncation(t *testing.T) {
	clean, origin, err := NormalizeURL("HTTPS://user:pass@Portal.Example.COM:443/a/b?token=abc&keep=1&api_key=zzz&sig=dead#frag")
	if err != nil {
		t.Fatal(err)
	}
	if clean != "https://portal.example.com/a/b?keep=1" || origin != "https://portal.example.com" {
		t.Fatalf("unexpected URL normalization: %q origin=%q", clean, origin)
	}
	if strings.Contains(clean, "user") || strings.Contains(clean, "pass") || strings.Contains(clean, "token") {
		t.Fatalf("URL leaked credential material: %q", clean)
	}

	item := IngestItem{
		Kind:        "host",
		Identifiers: map[string]any{"ip": "10.1.2.3"},
		Evidence: map[string]any{
			"summary": "Authorization: Bearer abcdefghijklmnop password=hunter2 " + strings.Repeat("x", MaxEvidenceValueLen+50),
		},
	}
	assessment, err := NormalizeAndValidateItem(PlaneIntranet, &item)
	if err != nil {
		t.Fatal(err)
	}
	summary, _ := item.Evidence["summary"].(string)
	if strings.Contains(summary, "hunter2") || strings.Contains(summary, "abcdefghijklmnop") {
		t.Fatalf("evidence leaked secrets: %q", summary)
	}
	if len(summary) > MaxEvidenceValueLen {
		t.Fatalf("evidence value exceeds cap: %d", len(summary))
	}
	if len(assessment.Warnings) == 0 {
		t.Fatal("expected truncation/redaction warning")
	}
}

func TestHashesStableAcrossMapOrder(t *testing.T) {
	a := IngestItem{ClientID: "a", Kind: "host", Identifiers: map[string]any{"ip": "10.0.0.1", "fqdn": "a.local"}, Fields: map[string]any{"hostname": "a", "operating_system": "Linux"}}
	b := IngestItem{ClientID: "b", Kind: "host", Identifiers: map[string]any{"fqdn": "a.local", "ip": "10.0.0.1"}, Fields: map[string]any{"operating_system": "Linux", "hostname": "a"}}
	ha, err := ItemHash(PlaneIntranet, a)
	if err != nil {
		t.Fatal(err)
	}
	hb, err := ItemHash(PlaneIntranet, b)
	if err != nil {
		t.Fatal(err)
	}
	if ha != hb {
		t.Fatalf("item hash depends on map order or client id: %s != %s", ha, hb)
	}
}

func TestNormalizeBatchSnapshotAndRelations(t *testing.T) {
	now := time.Now().UTC()
	valid := IngestBatch{
		Plane: PlaneCloud,
		Mode:  ModeFullSnapshot,
		Snapshot: &SnapshotRef{
			Key: "entra-1", ChunkIndex: 0, ChunkCount: 1, Final: true,
			StaleKinds: []string{"device", "device"}, StartedAt: &now,
		},
		Items: []IngestItem{{ClientID: "d1", Kind: "device", Identifiers: map[string]any{
			"tenant_id": "11111111-1111-1111-1111-111111111111", "device_id": "dev-1",
		}}},
	}
	if err := NormalizeBatch(&valid); err != nil {
		t.Fatalf("valid snapshot rejected: %v", err)
	}
	if len(valid.Snapshot.StaleKinds) != 1 || valid.Snapshot.StaleKinds[0] != "device" {
		t.Fatalf("stale kinds were not deduplicated: %+v", valid.Snapshot.StaleKinds)
	}

	badFinal := valid
	snap := *valid.Snapshot
	snap.ChunkCount = 2
	snap.Final = true
	snap.ChunkIndex = 0
	badFinal.Snapshot = &snap
	if err := NormalizeBatch(&badFinal); err == nil || !strings.Contains(err.Error(), "invalid_final_chunk") {
		t.Fatalf("early final chunk accepted: %v", err)
	}

	dup := valid
	dup.Items = append(dup.Items, valid.Items[0])
	if err := NormalizeBatch(&dup); err == nil || !strings.Contains(err.Error(), "duplicate_client_id") {
		t.Fatalf("duplicate client id accepted: %v", err)
	}

	rel := valid
	rel.Mode = ModeObservation
	rel.OnError = OnErrorContinue
	rel.Snapshot = nil
	rel.Relations = []IngestRelation{{FromClientID: "d1", ToClientID: "missing", Kind: "member_of"}}
	if err := NormalizeBatch(&rel); err == nil || !strings.Contains(err.Error(), "unknown to_client_id") {
		t.Fatalf("unresolved relation accepted: %v", err)
	}
	second := valid
	second.Mode = ModeObservation
	second.OnError = OnErrorContinue
	second.Snapshot = nil
	second.NetworkScopeID = 4
	if err := NormalizeBatch(&second); err == nil || !strings.Contains(err.Error(), "network_scope") {
		t.Fatalf("network_scope accepted on cloud plane: %v", err)
	}
}

func TestSourcePriorityAndPolicies(t *testing.T) {
	if SourcePriority("manual") != 100 || SourcePriority("ad_directory") != 90 ||
		SourcePriority("scan_worker") != 85 || SourcePriority("agent") != 60 {
		t.Fatalf("unexpected priority mapping")
	}
	if FieldPolicy(PlaneCloud, "identity_principal", "object_id") != PolicyImmutable {
		t.Fatal("object_id must be immutable")
	}
	if FieldPolicy(PlaneIntranet, "identity", "roles") != PolicySetUnion {
		t.Fatal("roles must be set_union")
	}
	if SourceConfidenceCap("agent") >= SourceConfidenceCap("scan_worker") {
		t.Fatal("agent confidence cap must not exceed scan worker")
	}
}

func TestClaimFieldAllowedIncludesNormalizedIdentifierAliases(t *testing.T) {
	for _, tc := range []struct {
		plane string
		kind  string
		field string
		want  bool
	}{
		{PlaneIntranet, "host", "operating_system", true},
		{PlaneIntranet, "host", "object_guid", true},
		{PlaneIntranet, "host", "sid", true},
		{PlaneIntranet, "identity", "object_guid", true},
		{PlaneCloud, "aad_tenant", "tenant_id", true},
		{PlaneCloud, "app_sp", "app_id", true},
		{PlaneIntranet, "host", "extra", false},
		{PlaneIntranet, "host", "password", false},
		{PlaneExternal, "subdomain", "domain", true},
	} {
		if got := ClaimFieldAllowed(tc.plane, tc.kind, tc.field); got != tc.want {
			t.Errorf("ClaimFieldAllowed(%q, %q, %q) = %v, want %v",
				tc.plane, tc.kind, tc.field, got, tc.want)
		}
	}
}
