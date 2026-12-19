package db

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestAssetPlaneFieldProvenance(t *testing.T) {
	d, err := Open(scratchDSN(t, "asset_field_provenance"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	store := d.AssetPlanes()
	stamp := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("Provenance %d", stamp), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Companies().DeleteCompanyWithAssets(companyID, true) })
	scope, err := store.ResolveOwnerScope("", companyID, false)
	if err != nil {
		t.Fatal(err)
	}
	refID := assetPlaneTestRef(t, d, scope.ID, AssetPlaneIntranet, "host", fmt.Sprintf("prov-%d", stamp), "PROV-01")
	if _, err := d.Exec(`
		INSERT INTO intranet_hosts(ref_id, owner_scope_id, host_key, hostname, missing_fields)
		VALUES ($1,$2,$3,'PROV-01',$4::text[])`,
		refID, scope.ID, fmt.Sprintf("prov-%d", stamp), marshalStringArray([]string{"owner"})); err != nil {
		t.Fatal(err)
	}
	older := time.Now().Add(-2 * time.Hour)
	newer := time.Now().Add(-time.Hour)
	insertClaim := func(field, source, policy string, priority int, confidence float64, observed time.Time, value string) {
		t.Helper()
		if _, err := d.Exec(`
			INSERT INTO asset_field_claims(owner_scope_id, asset_ref_id, field_key, source_kind, source_id,
				method, priority, field_policy, confidence, value, observed_at)
			VALUES ($1,$2,$3,$4,$4,'observed',$5,$6,$7,$8::jsonb,$9)`,
			scope.ID, refID, field, source, priority, policy, confidence, value, observed); err != nil {
			t.Fatalf("insert claim %s/%s: %v", field, source, err)
		}
	}
	insertClaim("operating_system", "nmap", "scalar", 40, 0.6, older, `"Windows Server 2016"`)
	insertClaim("operating_system", "smb", "scalar", 70, 0.9, newer, `"Windows Server 2022"`)
	insertClaim("critical_roles", "ldap", "set_union", 60, 0.9, older, `["Domain Admins"]`)
	insertClaim("critical_roles", "ad_directory", "set_union", 80, 0.95, newer, `["Enterprise Admins"]`)
	insertClaim("roles", "full_snapshot", "snapshot_set", 90, 0.95, newer, `["Administrator"]`)
	insertClaim("roles", "old_snapshot", "snapshot_set", 60, 0.7, older, `["Legacy Role"]`)
	insertClaim("roles", "agent", "set_union", 50, 0.8, older, `["Operator"]`)

	got, err := store.FieldProvenance(AssetPlaneIntranet, scope, refID)
	if err != nil {
		t.Fatalf("FieldProvenance: %v", err)
	}
	byField := make(map[string]AssetFieldProvenanceField, len(got.Fields))
	for _, field := range got.Fields {
		byField[field.Field] = field
	}
	osField, ok := byField["operating_system"]
	if !ok {
		t.Fatalf("missing operating_system provenance: %+v", got.Fields)
	}
	if osField.Current.Value != "Windows Server 2022" || osField.Current.SourceKind != "smb" ||
		len(osField.Rejected) != 1 || osField.Rejected[0].Reason != "lower_priority" {
		t.Fatalf("operating_system provenance = %+v", osField)
	}

	rolesField := byField["critical_roles"]
	values, _ := rolesField.Current.Value.([]any)
	if rolesField.Policy != "set_union" || len(values) != 2 || len(rolesField.Rejected) != 0 ||
		len(rolesField.Members) != 2 {
		t.Fatalf("critical_roles provenance = %+v", rolesField)
	}

	snapshot := byField["roles"]
	snapshotValues, _ := snapshot.Current.Value.([]any)
	if snapshot.Policy != "snapshot_set" || snapshot.Current.SourceKind != "full_snapshot" ||
		!reflect.DeepEqual(snapshotValues, []any{"Administrator", "Operator"}) ||
		len(snapshot.Rejected) != 1 || snapshot.Rejected[0].SourceKind != "old_snapshot" ||
		len(snapshot.Members) != 2 {
		t.Fatalf("roles snapshot provenance = %+v", snapshot)
	}
	if len(got.Missing) != 1 || got.Missing[0].Field != "owner" || got.Missing[0].Reason != "" {
		t.Fatalf("missing metadata = %+v", got.Missing)
	}

	otherScope, err := store.ResolveOwnerScope("unassigned", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.FieldProvenance(AssetPlaneIntranet, otherScope, refID); !errors.Is(err, ErrAssetPlaneNotFound) {
		t.Fatalf("out-of-scope provenance err = %v, want not found", err)
	}
}
