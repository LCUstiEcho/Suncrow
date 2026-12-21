package intercept

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestAPIDocsDecisionPreservesConfiguredDeny(t *testing.T) {
	deny := apiDocsDecision(db.InterceptRule{
		ID: 9, Name: "docs deny", Action: "deny", RiskLevel: "high",
		MatchTarget: APIDocsMatchTarget,
	})
	if deny.Action != "deny" {
		t.Fatalf("a deny api_docs rule was downgraded to %q", deny.Action)
	}
	if !deny.NonDelegable || !slices.Contains(deny.Obligations, "api_docs") {
		t.Fatalf("api_docs obligations lost: %+v", deny)
	}
	ask := apiDocsDecision(db.InterceptRule{
		ID: 10, Name: "docs ask", Action: "ask", RiskLevel: "medium",
		MatchTarget: APIDocsMatchTarget,
	})
	if ask.Action != "ask" || ask.Repeatable || !ask.NonDelegable || !slices.Contains(ask.Obligations, "api_docs") {
		t.Fatalf("api_docs ask must remain non-delegable: %+v", ask)
	}
}

func apiDocsTestInterceptor(t *testing.T) *Interceptor {
	t.Helper()
	ic := New(nil)
	ic.SetRulesForTest([]db.InterceptRule{{
		ID:             42,
		Name:           "[guardrail] Writes after API documentation discovery",
		Enabled:        true,
		Priority:       72,
		MatchTarget:    APIDocsMatchTarget,
		MatchType:      "regex",
		Pattern:        apiDocsTestPattern,
		Action:         "ask",
		Message:        "docs write needs approval",
		TimeoutEnabled: true,
		TimeoutSeconds: 600,
		TimeoutAction:  "deny",
	}})
	return ic
}

const apiDocsTestPattern = `(?i)/(?:swagger-ui\.html|v3/api-docs|api-docs|openapi\.json|docs)(?:[/?#"'\s]|$)`

func apiDocsTestCtx(task string) context.Context {
	ctx := WithTaskContext(context.Background(), task, "worker", nil)
	return WithStatefulActor(ctx, task, 1)
}

func TestAPIDocsPatternClassifiesSpecEndpoints(t *testing.T) {
	re := regexp.MustCompile(db.APIDocsEndpointPattern)
	match := []string{
		"https://app.example.com/swagger-ui.html",
		"https://app.example.com/swagger-ui/index.html",
		"https://app.example.com/v3/api-docs",
		"https://app.example.com/v3/api-docs/swagger-config",
		"https://app.example.com/v2/api-docs?group=core",
		"https://app.example.com/openapi.json",
		"https://app.example.com/openapi.yaml",
		"https://app.example.com/api-docs",
		"https://app.example.com/redoc",
		"https://app.example.com/docs",
		"https://app.example.com/.well-known/openapi.json",
		"https://app.example.com/actuator/mappings",
	}
	for _, s := range match {
		if !re.MatchString(s) {
			t.Errorf("expected spec URL to match: %s", s)
		}
	}
	miss := []string{
		"https://app.example.com/api/users",
		"https://app.example.com/docsomething",
		"https://app.example.com/redocx",
		"https://app.example.com/swaggering",
		"https://app.example.com/api/v1/login",
	}
	for _, s := range miss {
		if re.MatchString(s) {
			t.Errorf("expected ordinary URL not to match: %s", s)
		}
	}
}

func TestAPIDocsWriteAskAfterSpecRead(t *testing.T) {
	ic := apiDocsTestInterceptor(t)
	ctx := apiDocsTestCtx("task-1")

	read := json.RawMessage(`{"command":"curl -s https://app.example.com/v3/api-docs"}`)
	ic.ObserveAPIDocsCall(ctx, "Bash", read, "curl -s https://app.example.com/v3/api-docs")

	write := json.RawMessage(`{"command":"curl -X POST https://app.example.com/api/users -d '{}'"}`)
	dec, ok := ic.APIDocsWriteAsk(ctx, "Bash", write, "curl -X POST https://app.example.com/api/users -d '{}'")
	if !ok {
		t.Fatal("expected a write after the spec read to need approval")
	}
	if dec.Action != "ask" || dec.RuleID != 42 || dec.TimeoutSeconds != 600 || dec.TimeoutAction != "deny" {
		t.Fatalf("unexpected decision: %+v", dec)
	}

	// A read-only call, a different host, and a different task stay allowed.
	get := json.RawMessage(`{"command":"curl -s https://app.example.com/api/users"}`)
	if _, ok := ic.APIDocsWriteAsk(ctx, "Bash", get, "curl -s https://app.example.com/api/users"); ok {
		t.Error("a GET must not be gated")
	}
	other := json.RawMessage(`{"command":"curl -X POST https://other.example.com/api/users -d '{}'"}`)
	if _, ok := ic.APIDocsWriteAsk(ctx, "Bash", other, "curl -X POST https://other.example.com/api/users -d '{}'"); ok {
		t.Error("a write to another host must not be gated")
	}
	otherTask := apiDocsTestCtx("task-2")
	if _, ok := ic.APIDocsWriteAsk(otherTask, "Bash", write, "curl -X POST https://app.example.com/api/users -d '{}'"); ok {
		t.Error("a write in another task must not be gated")
	}
}

func TestAPIDocsObserveIgnoresWritesAndNonSpecCalls(t *testing.T) {
	ic := apiDocsTestInterceptor(t)
	ctx := apiDocsTestCtx("task-1")

	// A write to the spec host does not arm the gate by itself.
	post := json.RawMessage(`{"command":"curl -X POST https://app.example.com/v3/api-docs"}`)
	ic.ObserveAPIDocsCall(ctx, "Bash", post, `curl -X POST https://app.example.com/v3/api-docs`)
	if _, ok := ic.APIDocsWriteAsk(ctx, "Bash", post, `curl -X POST https://app.example.com/v3/api-docs`); ok {
		t.Error("a mutating call must not arm the gate")
	}

	// A plain page read does not arm it either.
	page := json.RawMessage(`{"command":"curl -s https://app.example.com/pricing"}`)
	ic.ObserveAPIDocsCall(ctx, "Bash", page, "curl -s https://app.example.com/pricing")
	write := json.RawMessage(`{"command":"curl -X POST https://app.example.com/api/users -d '{}'"}`)
	if _, ok := ic.APIDocsWriteAsk(ctx, "Bash", write, "curl -X POST https://app.example.com/api/users -d '{}'"); ok {
		t.Error("an ordinary page read must not arm the gate")
	}
}

func TestAPIDocsGateDisabledWithoutRule(t *testing.T) {
	ic := New(nil)
	ic.SetRulesForTest(nil)
	ctx := apiDocsTestCtx("task-1")
	read := json.RawMessage(`{"command":"curl -s https://app.example.com/v3/api-docs"}`)
	ic.ObserveAPIDocsCall(ctx, "Bash", read, "curl -s https://app.example.com/v3/api-docs")
	write := json.RawMessage(`{"command":"curl -X POST https://app.example.com/api/users"}`)
	if _, ok := ic.APIDocsWriteAsk(ctx, "Bash", write, "curl -X POST https://app.example.com/api/users"); ok {
		t.Error("without an enabled api_docs rule the gate must stay off")
	}
}
