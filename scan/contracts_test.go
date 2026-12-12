package scan

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestStatusWhitelists(t *testing.T) {
	tests := []struct {
		name  string
		valid func(string) bool
		ok    []string
		bad   []string
	}{
		{"job", ValidJobStatus,
			[]string{JobStatusDraft, JobStatusQueued, JobStatusRunning, JobStatusPaused, JobStatusCancelling, JobStatusCancelled, JobStatusCompleted, JobStatusPartial, JobStatusFailed},
			[]string{"", "started", "blocked"}},
		{"step", ValidStepStatus,
			[]string{StepStatusPending, StepStatusReady, StepStatusRunning, StepStatusDone, StepStatusFailed, StepStatusSkipped},
			[]string{"", "queued"}},
		{"work item", ValidWorkItemStatus,
			[]string{WorkItemStatusPending, WorkItemStatusLeased, WorkItemStatusRunning, WorkItemStatusSucceeded, WorkItemStatusFailed, WorkItemStatusExpired, WorkItemStatusCancelled},
			[]string{"", "retrying"}},
		{"run", ValidRunStatus,
			[]string{RunStatusRunning, RunStatusSucceeded, RunStatusFailed, RunStatusLost, RunStatusCancelled},
			[]string{"", "partial"}},
		{"candidate", ValidCandidateState,
			[]string{CandidateStateNew, CandidateStateTriaged, CandidateStateVerifying, CandidateStateConfirmed, CandidateStateRejected},
			[]string{"", "open"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, v := range tt.ok {
				if !tt.valid(v) {
					t.Errorf("%q should be valid", v)
				}
			}
			for _, v := range tt.bad {
				if tt.valid(v) {
					t.Errorf("%q should be invalid", v)
				}
			}
		})
	}
}

func TestNodeEgressLabel(t *testing.T) {
	tests := []struct {
		name   string
		labels string
		want   string
	}{
		{"missing labels", "", DirectEgressLabel},
		{"empty object", `{}`, DirectEgressLabel},
		{"direct", `{"egress":"direct"}`, DirectEgressLabel},
		{"proxy", `{"region":"hk","egress":"Proxy-A"}`, "proxy-a"},
		{"trimmed", `{"egress":"  office.1  "}`, "office.1"},
		{"invalid characters", `{"egress":"bad label"}`, DirectEgressLabel},
		{"too long", `{"egress":"` + strings.Repeat("a", 65) + `"}`, DirectEgressLabel},
		{"not a string", `{"egress":7}`, DirectEgressLabel},
		{"invalid json", `nope`, DirectEgressLabel},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NodeEgressLabel(json.RawMessage(tt.labels)); got != tt.want {
				t.Fatalf("NodeEgressLabel(%q) = %q, want %q", tt.labels, got, tt.want)
			}
		})
	}
}

func TestScanResultBatchValidate(t *testing.T) {
	valid := ScanResultBatch{
		WorkItemID:     7,
		LeaseEpoch:     3,
		NodeInstanceID: "instance-a",
		Engine:         "httpx",
		Status:         RunStatusSucceeded,
		Observations: []ScanObservation{{
			Kind:       "service",
			AssetKey:   "https://example.com",
			ObservedAt: time.Now(),
			Data:       []byte(`{"status":200}`),
			RecordHash: "sha256:abc",
		}},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid batch rejected: %v", err)
	}

	tests := []struct {
		name string
		edit func(*ScanResultBatch)
	}{
		{"work item", func(b *ScanResultBatch) { b.WorkItemID = 0 }},
		{"lease epoch", func(b *ScanResultBatch) { b.LeaseEpoch = 0 }},
		{"node instance", func(b *ScanResultBatch) { b.NodeInstanceID = " " }},
		{"engine", func(b *ScanResultBatch) { b.Engine = "" }},
		{"status", func(b *ScanResultBatch) { b.Status = "done" }},
		{"observation kind", func(b *ScanResultBatch) { b.Observations[0].Kind = "" }},
		{"asset key", func(b *ScanResultBatch) { b.Observations[0].AssetKey = "" }},
		{"observed at", func(b *ScanResultBatch) { b.Observations[0].ObservedAt = time.Time{} }},
		{"record hash", func(b *ScanResultBatch) { b.Observations[0].RecordHash = "" }},
		{"invalid json", func(b *ScanResultBatch) { b.Observations[0].Data = []byte(`{`) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			batch := valid
			batch.Observations = append([]ScanObservation(nil), valid.Observations...)
			tt.edit(&batch)
			if err := batch.Validate(); err == nil {
				t.Fatal("invalid batch accepted")
			}
		})
	}
}

func TestScopeNormalizeWildcardAndIDN(t *testing.T) {
	raw := json.RawMessage(`{
		"root_domains": ["*.Example.COM", "例子.com"],
		"subdomains": ["*.api.example.com", "www.Example.com"],
		"ips": ["192.0.2.10"],
		"cidrs": ["198.51.100.0/24"],
		"urls": ["https://Example.com/a"]
	}`)
	scope, err := ParseScope(raw)
	if err != nil {
		t.Fatalf("ParseScope: %v", err)
	}
	if got, want := strings.Join(scope.RootDomains, ","), "xn--fsqu00a.com,example.com,api.example.com"; got != want {
		t.Fatalf("root domains = %q, want %q", got, want)
	}
	if got, want := strings.Join(scope.Subdomains, ","), "www.example.com"; got != want {
		t.Fatalf("subdomains = %q, want %q", got, want)
	}
	if len(scope.URLs) != 1 || scope.URLs[0] != "https://Example.com/a" {
		t.Fatalf("urls = %#v", scope.URLs)
	}
}

func TestScopeNormalizeRejectsBadWildcards(t *testing.T) {
	for _, raw := range []string{
		`{"root_domains":["*"]}`,
		`{"root_domains":["*."]}`,
		`{"root_domains":["foo.*.example.com"]}`,
		`{"subdomains":["a*b.example.com"]}`,
	} {
		if _, err := ParseScope(json.RawMessage(raw)); err == nil {
			t.Fatalf("ParseScope(%s) accepted an invalid wildcard", raw)
		}
	}
}

func TestContentRefs(t *testing.T) {
	wordlist, templates, err := ContentRefs(map[string]any{
		ParamWordlistContentID:  float64(7),
		ParamTemplateContentIDs: []any{float64(11), "12", float64(11)},
	})
	if err != nil {
		t.Fatalf("ContentRefs: %v", err)
	}
	if wordlist != 7 {
		t.Fatalf("wordlist = %d, want 7", wordlist)
	}
	if len(templates) != 2 || templates[0] != 11 || templates[1] != 12 {
		t.Fatalf("templates = %v, want [11 12]", templates)
	}

	for _, tc := range []struct {
		name string
		raw  map[string]any
	}{
		{"zero wordlist", map[string]any{ParamWordlistContentID: float64(0)}},
		{"fractional id", map[string]any{ParamWordlistContentID: 1.5}},
		{"bad template", map[string]any{ParamTemplateContentIDs: []any{"nope"}}},
		{"too many templates", map[string]any{ParamTemplateContentIDs: make([]any, MaxScanContentTemplatesPerStage+1)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := ContentRefs(tc.raw); err == nil {
				t.Fatal("invalid refs accepted")
			}
		})
	}
}

func TestValidateContentParamsEngine(t *testing.T) {
	wordlist := map[string]any{ParamWordlistContentID: 3}
	templates := map[string]any{ParamTemplateContentIDs: []any{4}}
	balanced := map[string]any{ParamWordlistProfile: WordlistProfileBalanced}
	for _, tc := range []struct {
		name   string
		engine string
		params map[string]any
		ok     bool
	}{
		{"ffuf wordlist", "ffuf", wordlist, true},
		{"dnsx wordlist", "dnsx", wordlist, true},
		{"nuclei templates", "nuclei", templates, true},
		{"httpx templates", "httpx", templates, false},
		{"nuclei wordlist", "nuclei", wordlist, false},
		{"ffuf templates", "ffuf", templates, false},
		{"dnsx balanced profile", "dnsx", balanced, true},
		{"ffuf balanced profile", "ffuf", balanced, true},
		{"httpx wordlist profile", "httpx", balanced, false},
		{"invalid wordlist profile", "dnsx", map[string]any{ParamWordlistProfile: "huge"}, false},
		{"non-string wordlist profile", "ffuf", map[string]any{ParamWordlistProfile: 1}, false},
		{"both", "ffuf", map[string]any{
			ParamWordlistContentID: 3, ParamTemplateContentIDs: []any{4},
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateContentParams(tc.engine, tc.params)
			if tc.ok && err != nil {
				t.Fatalf("valid params rejected: %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatal("invalid params accepted")
			}
		})
	}
}

func TestWorkItemAcceptsFencesStaleLease(t *testing.T) {
	item := WorkItem{ID: 1, LeaseEpoch: 4, LeaseInstanceID: "node-1"}
	current := ScanResultBatch{WorkItemID: 1, LeaseEpoch: 4, NodeInstanceID: "node-1"}
	if err := item.Accepts(current); err != nil {
		t.Fatalf("current lease rejected: %v", err)
	}
	for name, batch := range map[string]ScanResultBatch{
		"old epoch":    {WorkItemID: 1, LeaseEpoch: 3, NodeInstanceID: "node-1"},
		"old instance": {WorkItemID: 1, LeaseEpoch: 4, NodeInstanceID: "node-0"},
	} {
		t.Run(name, func(t *testing.T) {
			if err := item.Accepts(batch); !errors.Is(err, ErrStaleLease) {
				t.Fatalf("want ErrStaleLease, got %v", err)
			}
		})
	}
	if err := item.Accepts(ScanResultBatch{WorkItemID: 2, LeaseEpoch: 4, NodeInstanceID: "node-1"}); !errors.Is(err, ErrWorkItemMismatch) {
		t.Fatalf("want ErrWorkItemMismatch, got %v", err)
	}
}

func TestEngineBinaryPaths(t *testing.T) {
	spec, ok := EngineSpecFor("nmap")
	if !ok {
		t.Fatal("nmap spec missing")
	}
	if spec.Binary != "/usr/bin/nmap" {
		t.Fatalf("nmap binary = %q, want /usr/bin/nmap", spec.Binary)
	}
	for _, engine := range Engines {
		if engine.Binary == "" {
			t.Fatalf("engine %q has an empty binary", engine.Engine)
		}
	}
}
