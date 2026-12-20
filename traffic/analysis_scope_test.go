package traffic

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

func callAnalysisTool(t *testing.T, tr *Traffic, name string, ctx context.Context, args string) (bool, string) {
	t.Helper()
	for _, tool := range tr.Tools() {
		if tool.Name() != name {
			continue
		}
		res, err := tool.Call(ctx, json.RawMessage(args), nil)
		if err != nil {
			t.Fatalf("%s transport error: %v", name, err)
		}
		return res.IsError, res.Flatten()
	}
	t.Fatalf("tool %s not found", name)
	return false, ""
}

func scopeFlowsToTask(t *testing.T, tr *Traffic, taskID int64, marker string) []string {
	t.Helper()
	rows, err := tr.DB().Query(`SELECT id FROM exchanges WHERE url LIKE ? ORDER BY ts, rowid`, "%/"+marker+"/%")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if _, err := tr.DB().Exec(`UPDATE exchanges SET task_id=? WHERE id=?`, strconv.FormatInt(taskID, 10), id); err != nil {
			t.Fatal(err)
		}
	}
	if len(ids) == 0 {
		t.Fatalf("no exchanges recorded for marker %q", marker)
	}
	return ids
}

func exchangesByURLFragment(t *testing.T, tr *Traffic, fragment string) []string {
	t.Helper()
	rows, err := tr.DB().Query(`SELECT id FROM exchanges WHERE url LIKE ? ORDER BY ts, rowid`, "%"+fragment+"%")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return ids
}

// seedScopedTraffic records the same host for two tasks (101 = task-a,
// 202 = task-b) and returns each task's exchange ids.
func seedScopedTraffic(t *testing.T, tr *Traffic) (a, b []string) {
	t.Helper()
	for _, task := range []struct {
		id     int64
		marker string
	}{
		{101, "task-a"},
		{202, "task-b"},
	} {
		m := task.marker
		oid := "ord_a1234567890"
		if m == "task-b" {
			oid = "ord_b1234567890"
		}
		recordTestFlow(t, tr, "POST", "http://scope.example.test/"+m+"/v1/chat/completions",
			map[string]string{"Authorization": "Bearer sk-" + m + "-secret-1234567890"},
			nil, `{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hi"}]}`,
			`{"model":"gpt-4o-mini","choices":[{"message":{"role":"assistant","content":"hi"}}]}`)
		recordTestFlow(t, tr, "GET", "http://scope.example.test/"+m+"/api/profile?id=1001",
			map[string]string{"Origin": "https://evil-" + m + ".example", "Cookie": "session=" + m + "-alice-session"},
			map[string]string{"Access-Control-Allow-Origin": "https://evil-" + m + ".example", "Access-Control-Allow-Credentials": "true",
				"Set-Cookie": "session=" + m + "-alice-session; Path=/"},
			"", `{"ok":true}`)
		recordTestFlow(t, tr, "POST", "http://scope.example.test/"+m+"/v1/orders",
			map[string]string{"Authorization": "Bearer alice-token"},
			map[string]string{"Status": "201", "Location": "/" + m + "/v1/orders/" + oid},
			`{"item":"book"}`, `{"id":"`+oid+`","owner":"alice","status":"new"}`)
		recordTestFlow(t, tr, "GET", "http://scope.example.test/"+m+"/v1/orders/"+oid,
			map[string]string{"Authorization": "Bearer bob-token"},
			nil, "", `{"id":"`+oid+`","owner":"bob","status":"new"}`)
		recordTestFlow(t, tr, "GET", "http://scope.example.test/"+m+"/blind",
			nil, nil, "", `{"value":"aaaaaaaa"}`)
		recordTestFlow(t, tr, "GET", "http://scope.example.test/"+m+"/blind",
			nil, nil, "", `{"value":"bbbbbbbbbbbbbbbbbbbbbbbb"}`)
		if task.id == 101 {
			a = scopeFlowsToTask(t, tr, task.id, m)
		} else {
			b = scopeFlowsToTask(t, tr, task.id, m)
		}
	}
	return a, b
}

func TestAnalysisToolsRequireTaskReadingDomain(t *testing.T) {
	tr, _ := openTraffic(t)
	a, _ := seedScopedTraffic(t, tr)
	blind := exchangesByURLFragment(t, tr, "/task-a/blind")
	ident := exchangesByURLFragment(t, tr, "/task-a/v1/orders")

	calls := []struct {
		name string
		args string
	}{
		{"traffic_surface", `{"host":"scope.example.test"}`},
		{"traffic_signals", `{"host":"scope.example.test"}`},
		{"traffic_access_gaps", `{"host":"scope.example.test"}`},
		{"traffic_object_flow", `{"host":"scope.example.test"}`},
		{"traffic_ai_surface", `{"host":"scope.example.test"}`},
		{"traffic_blind_diff", `{"baseline_ids":["` + blind[0] + `"],"probe_ids":["` + blind[1] + `"]}`},
		{"traffic_identity_diff", `{"baseline_id":"` + ident[0] + `","comparison_id":"` + ident[1] + `"}`},
	}
	if len(a) == 0 || len(blind) < 2 || len(ident) < 2 {
		t.Fatalf("fixture incomplete: exchanges=%d blind=%d ident=%d", len(a), len(blind), len(ident))
	}
	multi := WithReadTaskIDs(context.Background(), []int64{101, 202})
	for _, tc := range calls {
		for label, ctx := range map[string]context.Context{
			"no domain":  context.Background(),
			"multi-task": multi,
		} {
			isErr, text := callAnalysisTool(t, tr, tc.name, ctx, tc.args)
			if !isErr || !strings.Contains(text, "reading domain") {
				t.Fatalf("%s with %s must fail closed on the reading domain: isErr=%v %q", tc.name, label, isErr, text)
			}
		}
	}
}

func TestAnalysisToolsAreScopedToTask(t *testing.T) {
	tr, _ := openTraffic(t)
	a, b := seedScopedTraffic(t, tr)
	ctxA := WithReadTaskIDs(context.Background(), []int64{101})
	ctxB := WithReadTaskIDs(context.Background(), []int64{202})

	for _, name := range []string{
		"traffic_surface", "traffic_signals", "traffic_access_gaps",
		"traffic_object_flow", "traffic_ai_surface",
	} {
		for _, tc := range []struct {
			label    string
			ctx      context.Context
			taskID   int64
			ownIDs   []string
			otherIDs []string
			marker   string
		}{
			{"task 101", ctxA, 101, a, b, "task-a"},
			{"task 202", ctxB, 202, b, a, "task-b"},
		} {
			isErr, text := callAnalysisTool(t, tr, name, tc.ctx, `{"host":"scope.example.test"}`)
			if isErr {
				t.Fatalf("%s for %s: %s", name, tc.label, text)
			}
			var out map[string]any
			if err := json.Unmarshal([]byte(text), &out); err != nil {
				t.Fatalf("%s for %s: invalid JSON %v: %s", name, tc.label, err, text)
			}
			if got, _ := out["task_id"].(float64); int64(got) != tc.taskID {
				t.Fatalf("%s for %s: task_id=%v, want %d", name, tc.label, out["task_id"], tc.taskID)
			}
			if scanned, _ := out["scanned"].(float64); scanned <= 0 {
				t.Fatalf("%s for %s scanned no exchanges: %s", name, tc.label, text)
			}
			other := "task-b"
			otherOID := "ord_b1234567890"
			if tc.taskID == 202 {
				other = "task-a"
				otherOID = "ord_a1234567890"
			}
			if strings.Contains(text, "/"+other+"/") || strings.Contains(text, otherOID) || strings.Contains(text, other+"-alice-session") {
				t.Fatalf("%s for %s leaked another task's marker: %s", name, tc.label, text)
			}
			for _, id := range tc.otherIDs {
				if strings.Contains(text, id) {
					t.Fatalf("%s for %s leaked out-of-domain exchange %s: %s", name, tc.label, id, text)
				}
			}
			switch name {
			case "traffic_surface", "traffic_signals", "traffic_ai_surface":
				if !strings.Contains(text, tc.marker) {
					t.Fatalf("%s for %s returned nothing from its own task: %s", name, tc.label, text)
				}
			case "traffic_object_flow":
				if candidates, _ := out["candidate_count"].(float64); candidates < 1 {
					t.Fatalf("%s for %s found no in-task candidates: %s", name, tc.label, text)
				}
			}
		}
	}

	// The same task-scoped option drives the server's automatic passive signals.
	sig, err := tr.SignalsWithOptions(ctxA, SignalOptions{TaskID: 101, Host: "scope.example.test", IncludeSubdomains: true})
	if err != nil {
		t.Fatal(err)
	}
	if sig.TaskID != 101 || sig.Scanned == 0 {
		t.Fatalf("task-scoped signals: task_id=%d scanned=%d", sig.TaskID, sig.Scanned)
	}
	for _, s := range sig.Signals {
		for _, id := range b {
			if s.SampleID == id {
				t.Fatalf("task-scoped signals used task 202 exchange %s: %+v", id, s)
			}
		}
	}
}

func TestPairAnalysisToolsRejectCrossTaskIDs(t *testing.T) {
	tr, _ := openTraffic(t)
	_, _ = seedScopedTraffic(t, tr)
	ctxA := WithReadTaskIDs(context.Background(), []int64{101})
	ctxB := WithReadTaskIDs(context.Background(), []int64{202})

	blindA := exchangesByURLFragment(t, tr, "/task-a/blind")
	blindB := exchangesByURLFragment(t, tr, "/task-b/blind")
	identA := exchangesByURLFragment(t, tr, "/task-a/v1/orders")
	identB := exchangesByURLFragment(t, tr, "/task-b/v1/orders")
	if len(blindA) < 2 || len(blindB) < 2 || len(identA) < 2 || len(identB) < 2 {
		t.Fatalf("fixture incomplete: blindA=%d blindB=%d identA=%d identB=%d", len(blindA), len(blindB), len(identA), len(identB))
	}

	blindArgs := func(base, probe string) string {
		return `{"baseline_ids":["` + base + `"],"probe_ids":["` + probe + `"]}`
	}
	identArgs := func(base, cmp string) string {
		return `{"baseline_id":"` + base + `","comparison_id":"` + cmp + `"}`
	}

	// Same-task pairs still work.
	if isErr, text := callAnalysisTool(t, tr, "traffic_blind_diff", ctxA, blindArgs(blindA[0], blindA[1])); isErr {
		t.Fatalf("in-task blind diff refused: %s", text)
	}
	if isErr, text := callAnalysisTool(t, tr, "traffic_identity_diff", ctxA, identArgs(identA[0], identA[1])); isErr {
		t.Fatalf("in-task identity diff refused: %s", text)
	}

	for _, tc := range []struct {
		name string
		ctx  context.Context
		args string
	}{
		{"traffic_blind_diff", ctxA, blindArgs(blindB[0], blindB[1])},
		{"traffic_blind_diff", ctxA, blindArgs(blindA[0], blindB[1])},
		{"traffic_blind_diff", ctxB, blindArgs(blindA[0], blindA[1])},
		{"traffic_identity_diff", ctxA, identArgs(identB[0], identB[1])},
		{"traffic_identity_diff", ctxA, identArgs(identA[0], identB[1])},
		{"traffic_identity_diff", ctxB, identArgs(identA[0], identA[1])},
	} {
		isErr, text := callAnalysisTool(t, tr, tc.name, tc.ctx, tc.args)
		if !isErr || !strings.Contains(text, "not recorded for this task") {
			t.Fatalf("%s must reject out-of-domain ids: isErr=%v %q", tc.name, isErr, text)
		}
	}
}
