package agent

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/transcript"
)

// fakeRT records the request it saw and returns a minimal 200 response.
type fakeRT struct{ seen *http.Request }

func (f *fakeRT) RoundTrip(req *http.Request) (*http.Response, error) {
	f.seen = req
	return &http.Response{
		StatusCode: 200,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader("")),
	}, nil
}

func newReq(ctx context.Context) *http.Request {
	req, _ := http.NewRequestWithContext(ctx, "POST", "https://api.example.com/v1/messages", strings.NewReader("{}"))
	return req
}

func TestSessionHeaderInjectedFromContext(t *testing.T) {
	base := &fakeRT{}
	rt := quotaAwareTransport{base: base, sessionHeaderKey: "x-session-id"}
	ctx := transcript.WithSessionID(context.Background(), "conv-42")
	if _, err := rt.RoundTrip(newReq(ctx)); err != nil {
		t.Fatalf("RoundTrip: %v", err)
	}
	if got := base.seen.Header.Get("x-session-id"); got != "conv-42" {
		t.Fatalf("x-session-id = %q, want conv-42", got)
	}
}

func TestSessionHeaderSkippedWhenKeyEmpty(t *testing.T) {
	base := &fakeRT{}
	rt := quotaAwareTransport{base: base} // no key configured
	ctx := transcript.WithSessionID(context.Background(), "conv-42")
	if _, err := rt.RoundTrip(newReq(ctx)); err != nil {
		t.Fatalf("RoundTrip: %v", err)
	}
	// The header name is whatever the user would have set; with no key, nothing
	// session-related is added. Assert the common key stays absent.
	if got := base.seen.Header.Get("x-session-id"); got != "" {
		t.Fatalf("unexpected session header %q with empty key", got)
	}
}

func TestSessionHeaderSkippedWhenNoSessionID(t *testing.T) {
	base := &fakeRT{}
	rt := quotaAwareTransport{base: base, sessionHeaderKey: "x-session-id"}
	// Context carries no session id (transcript persistence off).
	if _, err := rt.RoundTrip(newReq(context.Background())); err != nil {
		t.Fatalf("RoundTrip: %v", err)
	}
	if got := base.seen.Header.Get("x-session-id"); got != "" {
		t.Fatalf("x-session-id = %q, want empty when no session id on context", got)
	}
}

// OpenCode's gateway expects its own ses_… session shape, and OpenCode 2
// repeats that id in several affinity headers. A raw Suncrow conversation id is
// stable but not routable on that gateway, so the transport translates it.
func TestOpenCodeSessionHeadersAreStableAndShaped(t *testing.T) {
	base := &fakeRT{}
	rt := quotaAwareTransport{
		base:             base,
		sessionHeaderKey: "x-opencode-session",
		userAgent:        "Suncrow/0.1",
	}
	request := func(session string) *http.Request {
		ctx := transcript.WithSessionID(context.Background(), session)
		if _, err := rt.RoundTrip(newReq(ctx)); err != nil {
			t.Fatalf("RoundTrip(%q): %v", session, err)
		}
		return base.seen
	}

	first := request("conv-12")
	id := first.Header.Get("x-opencode-session")
	if !openCodeSessionPattern.MatchString(id) {
		t.Fatalf("x-opencode-session = %q, want OpenCode's ses_… shape", id)
	}
	if id == "conv-12" {
		t.Fatal("the raw conversation id was sent to OpenCode")
	}
	for _, key := range []string{
		"x-opencode-session-id",
		"x-session-affinity",
		"x-session-id",
	} {
		if got := first.Header.Get(key); got != id {
			t.Fatalf("%s = %q, want %q", key, got, id)
		}
	}
	if got := first.Header.Get("x-opencode-client"); got != "cli" {
		t.Fatalf("x-opencode-client = %q, want cli", got)
	}
	if got := first.Header.Get("Accept"); got != "*/*" {
		t.Fatalf("Accept = %q, want */*", got)
	}
	if got := first.Header.Get("User-Agent"); got != "Suncrow/0.1" {
		t.Fatalf("User-Agent = %q, want Suncrow/0.1", got)
	}

	if got := request("conv-12").Header.Get("x-opencode-session"); got != id {
		t.Fatalf("the same conversation got session %q, want %q", got, id)
	}
	if got := request("conv-13").Header.Get("x-opencode-session"); got == id {
		t.Fatalf("another conversation reused session %q", id)
	}
}
