package server

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/agent"
)

func TestVisionImageRel(t *testing.T) {
	taskDir := filepath.Join(t.TempDir(), "tasks", "1")
	rel, err := visionImageRel(taskDir, "i3", "captcha/attempt-1.png", true)
	if err != nil || rel != filepath.Join("i3", "captcha", "attempt-1.png") {
		t.Fatalf("relative path: rel=%q err=%v", rel, err)
	}
	inside := filepath.Join(taskDir, "i3", "shot.png")
	if rel, err = visionImageRel(taskDir, "i3", inside, true); err != nil || rel != filepath.Join("i3", "shot.png") {
		t.Fatalf("absolute path inside run dir: rel=%q err=%v", rel, err)
	}
	outside := filepath.Join(filepath.Dir(taskDir), "2", "i3", "shot.png")
	bad := []struct {
		name     string
		taskDir  string
		src      string
		allowAbs bool
	}{
		{"traversal", taskDir, "../other/x.png", true},
		{"outside-abs", taskDir, outside, true},
		{"abs-remote-refused", "", inside, false},
		{"gif-refused", taskDir, "captcha/x.gif", true},
		{"empty", taskDir, "  ", true},
	}
	for _, tc := range bad {
		if _, err := visionImageRel(tc.taskDir, "i3", tc.src, tc.allowAbs); err == nil {
			t.Errorf("%s: expected refusal for %q", tc.name, tc.src)
		}
	}
}

func TestVisionEndpointNormalisesBaseURL(t *testing.T) {
	for _, base := range []string{
		"https://gateway.example/v1",
		"https://gateway.example/v1/",
		"https://gateway.example/v1/chat/completions",
		"https://gateway.example/v1/chat/completions/",
	} {
		got, err := visionEndpoint(agent.Config{Format: "openai", BaseURL: base})
		if err != nil || got != "https://gateway.example/v1/chat/completions" {
			t.Errorf("base %q: endpoint=%q err=%v", base, got, err)
		}
	}
}

func TestVisionProbeAnswerRequiresTheImageColor(t *testing.T) {
	for _, raw := range []string{
		`{"color":"red"}`,
		"```json\n{\"color\":\"Red\"}\n```",
		`{"color":"红色"}`,
	} {
		if !visionProbeAnswerOK(raw) {
			t.Errorf("valid probe answer rejected: %q", raw)
		}
	}
	for _, raw := range []string{
		"",
		"I cannot see images",
		`{"color":"blue"}`,
		`{"color":"red"} extra`,
	} {
		if visionProbeAnswerOK(raw) {
			t.Errorf("probe answer accepted without identifying the image: %q", raw)
		}
	}
}

func TestParseVisionObservationDropsUngroundedClues(t *testing.T) {
	raw := "```json\n" + `{
		"summary": "login page",
		"visible_text": ["Sign in", "/api/v1/session", "Error 500"],
		"ui_state": "login_form",
		"clues": [
			{"kind":"path","value":"/api/v1/session","quote":"/api/v1/session","certainty":"visible"},
			{"kind":"version","value":"Apache 2.4.49","quote":"Apache 2.4.49","certainty":"visible"},
			{"kind":"weird","value":"x","quote":"Error 500","certainty":"maybe"}
		],
		"uncertainties": ["CAPTCHA unreadable"]
	}` + "\n```"
	obs, err := parseVisionObservation(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if obs.Summary != "login page" || obs.UIState != "login_form" || len(obs.VisibleText) != 3 {
		t.Fatalf("unexpected observation: %+v", obs)
	}
	if len(obs.Clues) != 2 {
		t.Fatalf("clue without a visible_text quote must be dropped; got %+v", obs.Clues)
	}
	if obs.Clues[0].Kind != "path" || obs.Clues[0].Certainty != "visible" {
		t.Fatalf("first clue kept wrong: %+v", obs.Clues[0])
	}
	if obs.Clues[1].Kind != "other" || obs.Clues[1].Certainty != "uncertain" {
		t.Fatalf("unknown kind/certainty must normalise: %+v", obs.Clues[1])
	}
	if len(obs.Uncertainties) != 1 || obs.Uncertainties[0] != "CAPTCHA unreadable" {
		t.Fatalf("uncertainties lost: %+v", obs.Uncertainties)
	}
}

func TestParseVisionObservationRejectsNonJSON(t *testing.T) {
	if _, err := parseVisionObservation("the page shows a login form"); err == nil {
		t.Fatal("prose must not parse as an observation")
	}
	if _, err := parseVisionObservation(`{"summary":"","visible_text":[],"ui_state":""}`); err == nil {
		t.Fatal("an empty observation must be rejected")
	}
}

func TestFitVisionObservationKeepsBudgetAndUncertainties(t *testing.T) {
	obs := visionObservation{Summary: "s", Uncertainties: []string{"cannot read bottom"}}
	long := strings.Repeat("x", visionMaxItemChars)
	for i := 0; i < visionMaxVisibleText; i++ {
		obs.VisibleText = append(obs.VisibleText, long)
	}
	obs.Clues = []visionClue{
		{Kind: "other", Value: "a", Quote: long, Certainty: "visible"},
		{Kind: "other", Value: "b", Quote: long, Certainty: "visible"},
	}
	fitVisionObservation(&obs)
	b, err := json.Marshal(obs)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > visionMaxInspectChars {
		t.Fatalf("fitted observation is %d bytes, over the %d budget", len(b), visionMaxInspectChars)
	}
	if len(obs.Uncertainties) != 1 || obs.Uncertainties[0] != "cannot read bottom" {
		t.Fatalf("uncertainties must never be truncated: %+v", obs.Uncertainties)
	}
	for _, c := range obs.Clues {
		if !visibleTextContains(obs.VisibleText, c.Quote) {
			t.Fatal("a clue survived after the visible_text it quoted was dropped")
		}
	}
}

func TestParseVisionCaptcha(t *testing.T) {
	if text, ok := parseVisionCaptcha("```json\n{\"text\":\"7K3P\",\"readable\":true}\n```"); !ok || text != "7K3P" {
		t.Fatalf("fenced captcha answer: text=%q ok=%v", text, ok)
	}
	if text, ok := parseVisionCaptcha(`{"text":"7K3P"}`); !ok || text != "7K3P" {
		t.Fatalf("answer without readable flag: text=%q ok=%v", text, ok)
	}
	for _, raw := range []string{`{"text":"7K3P","readable":false}`, `{"text":""}`, `not json`, `{"text":"` + strings.Repeat("a", 65) + `"}`} {
		if _, ok := parseVisionCaptcha(raw); ok {
			t.Errorf("must be unreadable: %q", raw)
		}
	}
}

func TestVisionPaceInterval(t *testing.T) {
	if got := visionPaceInterval(0, 0); got != 0 {
		t.Fatalf("unlimited got %v", got)
	}
	if got := visionPaceInterval(2, 0); got != 500*time.Millisecond {
		t.Fatalf("2 rps got %v", got)
	}
	if got := visionPaceInterval(0, 30); got != 2*time.Second {
		t.Fatalf("30 rpm got %v", got)
	}
	if got := visionPaceInterval(10, 30); got != 2*time.Second {
		t.Fatalf("both windows must take the stricter spacing, got %v", got)
	}
}

func TestVisionGateSerialisesPerProfile(t *testing.T) {
	var gates visionGateSet
	release1, err := gates.acquire(context.Background(), 7, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	acquired := make(chan struct{})
	go func() {
		release2, err := gates.acquire(context.Background(), 7, 0, 0)
		if err == nil {
			close(acquired)
			release2()
		}
	}()
	select {
	case <-acquired:
		t.Fatal("a second vision call for the same profile ran while one was in flight")
	case <-time.After(40 * time.Millisecond):
	}
	release1()
	select {
	case <-acquired:
	case <-time.After(2 * time.Second):
		t.Fatal("waiting vision call did not proceed after release")
	}
}

func TestVisionGateCancelWhileWaiting(t *testing.T) {
	var gates visionGateSet
	release, err := gates.acquire(context.Background(), 9, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := gates.acquire(ctx, 9, 0, 0); err == nil {
		t.Fatal("waiting acquire must fail when its context expires")
	}
}
