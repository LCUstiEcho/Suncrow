package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
	"github.com/LCUstiEcho/suncrow/scan/ingest"
)

func TestAttachInputScreenshotsAfterRedirect(t *testing.T) {
	res := &ingest.Result{Assets: []ingest.Asset{{
		Type: "service", URL: "https://final.example/", ScreenshotArtifactID: 9,
	}}}
	targets := []string{"http://start.example/", "https://final.example/"}
	ids := map[string]int64{
		"http://start.example/":  7,
		"https://final.example/": 9,
	}
	attachInputScreenshots(res, targets, ids)
	if len(res.Assets) != 2 {
		t.Fatalf("assets = %+v, want the final and the input asset", res.Assets)
	}
	if res.Assets[1].URL != "http://start.example/" || res.Assets[1].ScreenshotArtifactID != 7 {
		t.Fatalf("redirected input asset = %+v, want screenshot 7", res.Assets[1])
	}

	// The helper must not duplicate an asset the parser already reported.
	res = &ingest.Result{Assets: []ingest.Asset{{Type: "service", URL: "http://start.example/"}}}
	attachInputScreenshots(res, []string{"http://start.example/"}, ids)
	if len(res.Assets) != 1 || res.Assets[0].ScreenshotArtifactID != 0 {
		t.Fatalf("duplicate input asset was added: %+v", res.Assets)
	}
}

func TestHttpxEngineCommandEnrichmentFlags(t *testing.T) {
	args, out, err := engineCommand("httpx", json.RawMessage(`{}`), "")
	if err != nil || out != "output.jsonl" {
		t.Fatalf("engineCommand: out=%q err=%v", out, err)
	}
	for _, flag := range []string{"-web-server", "-cdn", "-irh", "-jarm", "-tls-grab", "-favicon"} {
		if !slices.Contains(args, flag) {
			t.Errorf("default httpx args missing %s: %v", flag, args)
		}
	}
	for _, flag := range []string{"-ss", "-esb", "-ehb", "-system-chrome", "-ho=-no-sandbox"} {
		if slices.Contains(args, flag) {
			t.Errorf("default httpx args must not launch a browser (%s): %v", flag, args)
		}
	}
	if !slices.Contains(args, "-bp="+strconv.Itoa(ingest.MaxBodyPreviewBytes)) || !slices.Contains(args, "-strip=false") {
		t.Errorf("default httpx raw body capture missing: %v", args)
	}
	if slices.Contains(args, "-bp") {
		t.Errorf("-bp must use the -bp=N form; a separate value leaves httpx at 100 chars: %v", args)
	}

	args, _, err = engineCommand("httpx", json.RawMessage(`{"jarm":false,"favicon":false,"screenshot":false}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(args, "-jarm") || slices.Contains(args, "-favicon") {
		t.Fatalf("disabled enrichment flags still present: %v", args)
	}
	if !slices.Contains(args, "-tls-grab") {
		t.Fatalf("tls should stay enabled: %v", args)
	}
	if slices.Contains(args, "-ss") {
		t.Fatalf("screenshot should stay disabled: %v", args)
	}

	args, _, err = engineCommand("httpx", json.RawMessage(`{"body_preview":0}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(args, "-bp") || slices.ContainsFunc(args, func(arg string) bool { return strings.HasPrefix(arg, "-bp=") }) {
		t.Fatalf("body preview 0 should disable -bp: %v", args)
	}
	if slices.Contains(args, "-strip=false") {
		t.Fatalf("body preview 0 should not pass strip override: %v", args)
	}
}

func TestHttpxBodyPreviewClampsToRawLimit(t *testing.T) {
	args, _, err := engineCommand("httpx", json.RawMessage(`{"body_preview":999999999}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, "-bp="+strconv.Itoa(ingest.MaxBodyPreviewBytes)) {
		t.Fatalf("body preview not clamped: %v", args)
	}
	if !slices.Contains(args, "-strip=false") {
		t.Fatalf("clamped body preview lost raw mode: %v", args)
	}
}

func TestHttpxScreenshotSkipsBodyPreview(t *testing.T) {
	args, _, err := engineCommand("httpx", json.RawMessage(`{"screenshot":true}`), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"-ss", "-esb", "-ehb", "-system-chrome", "-ho=-no-sandbox"} {
		if !slices.Contains(args, flag) {
			t.Errorf("screenshot args missing %s: %v", flag, args)
		}
	}
	if slices.ContainsFunc(args, func(arg string) bool { return arg == "-bp" || strings.HasPrefix(arg, "-bp=") }) {
		t.Fatalf("body preview would suppress httpx screenshots: %v", args)
	}
	if slices.Contains(args, "-strip=false") {
		t.Fatalf("screenshot job must not receive body capture flags: %v", args)
	}

	// An explicit preview does not override the conflict: screenshots are the
	// reason the stage exists, so -bp stays off.
	args, _, err = engineCommand("httpx", json.RawMessage(`{"screenshot":true,"body_preview":4096}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(args, func(arg string) bool { return arg == "-bp" || strings.HasPrefix(arg, "-bp=") }) {
		t.Fatalf("screenshot job must not receive -bp: %v", args)
	}
}

func TestHttpxScreenshotThreadsAreCapped(t *testing.T) {
	t.Setenv("SUNCROW_SCAN_THREADS", "10")
	t.Setenv("SUNCROW_SCAN_SCREENSHOT_THREADS", "2")
	args, _, err := engineCommand("httpx", json.RawMessage(`{"screenshot":true}`), "")
	if err != nil {
		t.Fatal(err)
	}
	idx := slices.Index(args, "-threads")
	if idx < 0 || idx+1 >= len(args) || args[idx+1] != "2" {
		t.Fatalf("screenshot threads = %v, want 2 in %v", args, args)
	}

	args, _, err = engineCommand("httpx", json.RawMessage(`{"screenshot":false}`), "")
	if err != nil {
		t.Fatal(err)
	}
	idx = slices.Index(args, "-threads")
	if idx < 0 || idx+1 >= len(args) || args[idx+1] != "10" {
		t.Fatalf("non-screenshot threads = %v, want 10 in %v", args, args)
	}
}

func TestDockerArgsApplyEngineResourceLimits(t *testing.T) {
	cfg := config{instanceID: "test", dockerNetwork: "bridge", engineMemory: "1g", engineCPUs: "2"}
	args := dockerArgs(cfg, "scan-test", "/tmp/work", "engine:test", "httpx", false, "direct", false, nil)
	for _, want := range [][2]string{{"--memory", "1g"}, {"--memory-swap", "1g"}, {"--cpus", "2"}} {
		idx := slices.Index(args, want[0])
		if idx < 0 || idx+1 >= len(args) || args[idx+1] != want[1] {
			t.Fatalf("%s %s missing from %v", want[0], want[1], args)
		}
	}
}

func TestScreenshotContainerGetsSharedMemoryAndMemoryFloor(t *testing.T) {
	cfg := config{instanceID: "test", dockerNetwork: "bridge", engineMemory: "1g", engineCPUs: "2"}
	args := dockerArgs(cfg, "scan-test", "/tmp/work", "engine:test", "httpx", false, "direct", true, nil)
	for _, want := range [][2]string{{"--memory", "2g"}, {"--memory-swap", "2g"}, {"--shm-size", "512m"}} {
		idx := slices.Index(args, want[0])
		if idx < 0 || idx+1 >= len(args) || args[idx+1] != want[1] {
			t.Fatalf("%s = %v, want %s in %v", want[0], args, want[1], args)
		}
	}
	if slices.Contains(args, "--pids-limit") {
		t.Fatalf("screenshot container must not use a pids limit: %v", args)
	}

	cfg.engineMemory = "3g"
	args = dockerArgs(cfg, "scan-test", "/tmp/work", "engine:test", "httpx", false, "direct", true, nil)
	idx := slices.Index(args, "--memory")
	if idx < 0 || idx+1 >= len(args) || args[idx+1] != "3g" {
		t.Fatalf("configured memory was lowered: %v", args)
	}
}

func TestMaterializeScanContent(t *testing.T) {
	const wordlist = "# comment\nadmin\napi\nlogin\n"
	const normalizedWordlist = "admin\napi\nlogin\n"
	const template = "id: example\ninfo:\n  name: example\n  severity: info\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer node-token" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		switch r.URL.Path {
		case "/api/scan-node/v1/content/7":
			w.Header().Set("X-Content-Kind", "wordlist")
			w.Header().Set("X-Content-SHA256", sha256Hex([]byte(wordlist)))
			_, _ = w.Write([]byte(wordlist))
		case "/api/scan-node/v1/content/9":
			w.Header().Set("X-Content-Kind", "nuclei_template")
			w.Header().Set("X-Content-SHA256", sha256Hex([]byte(template)))
			_, _ = w.Write([]byte(template))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	root := t.TempDir()
	workDir := t.TempDir()
	c := &nodeClient{
		cfg:  config{controlPlane: srv.URL, nodeToken: "node-token", workRoot: root},
		http: srv.Client(),
	}
	raw, err := c.materializeScanContent(context.Background(), json.RawMessage(
		`{"wordlist_content_id":7}`), workDir)
	if err != nil {
		t.Fatalf("materialize wordlist: %v", err)
	}
	var p map[string]any
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	if p["wordlist"] != "/work/content-v2-7.txt" {
		t.Fatalf("wordlist = %v", p["wordlist"])
	}
	if _, ok := p[scan.ParamWordlistContentID]; ok {
		t.Fatal("wordlist_content_id should be removed from engine params")
	}
	if b, err := os.ReadFile(filepath.Join(workDir, "content-v2-7.txt")); err != nil || string(b) != normalizedWordlist {
		t.Fatalf("materialized wordlist = %q, %v", b, err)
	}

	raw, err = c.materializeScanContent(context.Background(), json.RawMessage(
		`{"template_content_ids":[9],"templates":["/opt/nuclei-templates/http/cves"]}`), workDir)
	if err != nil {
		t.Fatalf("materialize templates: %v", err)
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	list, _ := p["templates"].([]any)
	if len(list) != 2 || list[0] != "/opt/nuclei-templates/http/cves" || list[1] != "/work/content-v2-9.yaml" {
		t.Fatalf("templates = %v", p["templates"])
	}
	if b, err := os.ReadFile(filepath.Join(workDir, "content-v2-9.yaml")); err != nil || string(b) != template {
		t.Fatalf("materialized template = %q, %v", b, err)
	}
}

func TestMaterializeScanContentRejectsBadChecksum(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Content-Kind", "wordlist")
		w.Header().Set("X-Content-SHA256", strings.Repeat("0", 64))
		_, _ = w.Write([]byte("admin\n"))
	}))
	defer srv.Close()
	c := &nodeClient{
		cfg:  config{controlPlane: srv.URL, nodeToken: "node-token", workRoot: t.TempDir()},
		http: srv.Client(),
	}
	_, err := c.materializeScanContent(context.Background(),
		json.RawMessage(`{"wordlist_content_id":7}`), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("checksum error = %v", err)
	}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestAwaitControlPlaneRetriesUntilReady(t *testing.T) {
	oldTimeout, oldInterval := controlPlaneStartupTimeout, controlPlaneRetryInterval
	controlPlaneStartupTimeout = 2 * time.Second
	controlPlaneRetryInterval = 10 * time.Millisecond
	t.Cleanup(func() {
		controlPlaneStartupTimeout = oldTimeout
		controlPlaneRetryInterval = oldInterval
	})

	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := &nodeClient{cfg: config{controlPlane: srv.URL, instanceID: "test"}, http: srv.Client()}
	if err := c.awaitControlPlane(context.Background()); err != nil {
		t.Fatalf("awaitControlPlane: %v", err)
	}
	if got := atomic.LoadInt32(&calls); got < 2 {
		t.Fatalf("heartbeat calls = %d, want at least 2", got)
	}
}

func TestAwaitControlPlaneFallsBackFromDeadPersistedEndpoint(t *testing.T) {
	oldTimeout, oldInterval := controlPlaneStartupTimeout, controlPlaneRetryInterval
	controlPlaneStartupTimeout = 5 * time.Second
	controlPlaneRetryInterval = 5 * time.Millisecond
	t.Cleanup(func() {
		controlPlaneStartupTimeout = oldTimeout
		controlPlaneRetryInterval = oldInterval
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/health" {
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = w.Write([]byte(`{"commands":[],"control_plane_url":""}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	if err := writeControlPlaneState(dir, "http://127.0.0.1:1"); err != nil {
		t.Fatal(err)
	}
	c := &nodeClient{
		cfg:                  config{controlPlane: "http://127.0.0.1:1", stateDir: dir, instanceID: "test", nodeToken: "token"},
		fallbackControlPlane: srv.URL,
		http:                 &http.Client{Timeout: time.Second},
	}
	if err := c.awaitControlPlane(context.Background()); err != nil {
		t.Fatalf("awaitControlPlane: %v", err)
	}
	if got := c.controlPlaneURL(); got != srv.URL {
		t.Fatalf("control plane = %q, want fallback %q", got, srv.URL)
	}
	if got, err := readControlPlaneState(dir); err != nil {
		t.Fatal(err)
	} else if got != srv.URL {
		t.Fatalf("persisted endpoint = %q, want %q", got, srv.URL)
	}
}

func TestHeartbeatLoopToleratesTransientPanelStalls(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= 6 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	c := &nodeClient{
		cfg:  config{controlPlane: srv.URL, instanceID: "test", heartbeatInterval: 5 * time.Millisecond},
		http: srv.Client(),
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.heartbeatLoop(ctx) }()

	time.Sleep(120 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("heartbeat loop exited during a transient failure: %v", err)
	default:
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("heartbeat loop did not stop after cancel")
	}
}

func TestValidateControlPlaneAllowsPrivateHTTP(t *testing.T) {
	t.Setenv("SUNCROW_SCAN_ALLOW_INSECURE_HTTP", "0")
	cases := []struct {
		raw string
		ok  bool
	}{
		{"https://suncrow.example.com", true},
		{"http://localhost:8787", true},
		{"http://127.0.0.1:8787", true},
		{"http://[::1]:8787", true},
		{"http://10.1.2.3:8787", true},
		{"http://172.16.0.1:8787", true},
		{"http://172.31.255.254:8787", true},
		{"http://192.168.204.131:8787", true},
		{"http://suncrow.local:8787", true},
		{"http://suncrow.internal:8787", true},
		{"http://suncrow:8787", true},
		{"http://[fd00::1]:8787", true},
		{"http://172.32.0.1:8787", false},
		{"http://8.8.8.8:8787", false},
		{"http://[2001:db8::1]:8787", false},
		{"http://suncrow.example.com", false},
		{"ftp://192.168.1.10:8787", false},
		{"https://user:pass@panel.example.com", false},
		{"https://panel.example.com/?x=1", false},
		{"https://panel.example.com/#frag", false},
		{"", false},
	}
	for _, tc := range cases {
		err := validateControlPlane(tc.raw)
		if tc.ok && err != nil {
			t.Errorf("validateControlPlane(%q) = %v, want nil", tc.raw, err)
		}
		if !tc.ok && err == nil {
			t.Errorf("validateControlPlane(%q) = nil, want an error", tc.raw)
		}
	}
}

func TestValidateControlPlaneInsecureHTTPOverride(t *testing.T) {
	t.Setenv("SUNCROW_SCAN_ALLOW_INSECURE_HTTP", "1")
	if err := validateControlPlane("http://8.8.8.8:8787"); err != nil {
		t.Fatalf("explicit public HTTP override was rejected: %v", err)
	}
}

func TestScreenshotThreadsGuardSmallHosts(t *testing.T) {
	cases := []struct {
		memMiB, want int
	}{
		{2048, 2},
		{7790, 2},
		{8192, 3},
		{16384, 5},
		{0, 5},
	}
	for _, tc := range cases {
		if got := screenshotThreadsFor(tc.memMiB); got != tc.want {
			t.Errorf("screenshotThreadsFor(%d) = %d, want %d", tc.memMiB, got, tc.want)
		}
	}
}

func TestScanNoiseProfileControlsUserAgentAndRate(t *testing.T) {
	t.Setenv("SUNCROW_TARGET_USER_AGENT", "")
	t.Setenv("SUNCROW_SCAN_RATE", "")
	t.Setenv("SUNCROW_NOISE_PROFILE", "off")
	args, _, err := engineCommand("httpx", json.RawMessage(`{}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(args, "-H") || slices.Contains(args, "-rl") {
		t.Fatalf("off profile must not inject a UA or rate limit: %v", args)
	}

	t.Setenv("SUNCROW_NOISE_PROFILE", "balanced")
	args, _, err = engineCommand("httpx", json.RawMessage(`{}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, "-H") || !slices.Contains(args, "-rl") || !slices.Contains(args, "5") {
		t.Fatalf("balanced profile missing UA/rate: %v", args)
	}
}

func flagValue(args []string, flag string) string {
	for i, arg := range args {
		if arg == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func TestNucleiRunsTheBaselineTemplateSet(t *testing.T) {
	t.Setenv("NUCLEI_TEMPLATES", "")
	t.Setenv("SUNCROW_SCAN_NUCLEI_RATE", "")
	t.Setenv("SUNCROW_SCAN_RATE", "")
	t.Setenv("SUNCROW_NOISE_PROFILE", "balanced")

	args, _, err := engineCommand("nuclei", json.RawMessage(`{}`), "")
	if err != nil {
		t.Fatal(err)
	}
	templates := flagValue(args, "-t")
	if templates == "" {
		t.Fatalf("nuclei must always name its template set: %v", args)
	}
	for _, want := range []string{"http/cves", "http/exposures", "http/misconfiguration"} {
		if !strings.Contains(templates, want) {
			t.Fatalf("baseline template set is missing %s: %s", want, templates)
		}
	}
	for _, unwanted := range []string{"fuzzing", "headless", "osint", "token-spray", "technologies"} {
		if strings.Contains(templates, unwanted) {
			t.Fatalf("baseline template set must not include %s: %s", unwanted, templates)
		}
	}
	if got := flagValue(args, "-rl"); got != "25" {
		t.Fatalf("balanced noise profile must not cap nuclei at the generic 5 req/s: -rl %q", got)
	}
	if got := flagValue(args, "-c"); got != "25" {
		t.Fatalf("nuclei workers must not sit below the rate limit: -c %q", got)
	}

	t.Setenv("SUNCROW_SCAN_THREADS", "40")
	args, _, err = engineCommand("nuclei", json.RawMessage(`{}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := flagValue(args, "-c"); got != "40" {
		t.Fatalf("explicit worker setting must win: -c %q", got)
	}

	t.Setenv("SUNCROW_SCAN_THREADS", "")
	t.Setenv("SUNCROW_NOISE_PROFILE", "quiet")
	args, _, err = engineCommand("nuclei", json.RawMessage(`{}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := flagValue(args, "-rl"); got != "2" {
		t.Fatalf("quiet profile must stay quiet for nuclei: -rl %q", got)
	}
}

func TestNucleiTemplateAndRateOverrides(t *testing.T) {
	t.Setenv("SUNCROW_NOISE_PROFILE", "balanced")

	t.Setenv("NUCLEI_TEMPLATES", "/custom/one,/custom/two")
	t.Setenv("SUNCROW_SCAN_NUCLEI_RATE", "40")
	args, _, err := engineCommand("nuclei", json.RawMessage(`{}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := flagValue(args, "-t"); got != "/custom/one,/custom/two" {
		t.Fatalf("deployment template override = %q", got)
	}
	if got := flagValue(args, "-rl"); got != "40" {
		t.Fatalf("deployment rate override = %q", got)
	}

	args, _, err = engineCommand("nuclei", json.RawMessage(`{"templates":["/job/only"],"rate":3}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := flagValue(args, "-t"); got != "/job/only" {
		t.Fatalf("work item template override = %q", got)
	}
	if got := flagValue(args, "-rl"); got != "3" {
		t.Fatalf("work item rate override = %q", got)
	}
}

func TestNaabuEngineCommandPortSelection(t *testing.T) {
	args, _, err := engineCommand("naabu", json.RawMessage(`{"top_ports":"1000"}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, "-top-ports") || !slices.Contains(args, "1000") {
		t.Fatalf("naabu top ports args = %v", args)
	}

	args, _, err = engineCommand("naabu", json.RawMessage(`{"ports":"1-1024,3306"}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, "-p") || !slices.Contains(args, "1-1024,3306") {
		t.Fatalf("naabu explicit ports args = %v", args)
	}
}

func TestRustscanEngineCommandPortSelection(t *testing.T) {
	args, out, err := engineCommand("rustscan", json.RawMessage(`{"top_ports":"1000"}`), "")
	if err != nil || out != "output.txt" {
		t.Fatalf("rustscan command: out=%q err=%v", out, err)
	}
	for _, want := range []string{"-a", "/work/input.txt", "-g", "--no-banner", "--no-config", "--top", "-u", "5000"} {
		if !slices.Contains(args, want) {
			t.Fatalf("rustscan top args missing %q: %v", want, args)
		}
	}

	args, _, err = engineCommand("rustscan", json.RawMessage(`{"ports":"1-1024"}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, "-r") || !slices.Contains(args, "1-1024") {
		t.Fatalf("rustscan range args = %v", args)
	}

	args, _, err = engineCommand("rustscan", json.RawMessage(`{"ports":"80,443,8443"}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, "-p") || !slices.Contains(args, "80,443,8443") {
		t.Fatalf("rustscan list args = %v", args)
	}

	if _, _, err := engineCommand("rustscan", json.RawMessage(`{"ports":"1-1024,3306"}`), ""); err == nil {
		t.Fatal("rustscan mixed range and list must be rejected")
	}
	if _, _, err := engineCommand("rustscan", json.RawMessage(`{"top_ports":"full"}`), ""); err != nil {
		t.Fatalf("rustscan full top_ports: %v", err)
	}
}

func TestDNSXEngineCommandBruteforce(t *testing.T) {
	args, out, err := engineCommand("dnsx", json.RawMessage(`{}`), "")
	if err != nil || out != "output.txt" {
		t.Fatalf("dnsxCommand: out=%q err=%v", out, err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"-d /work/input.txt",
		"-w " + defaultDNSXWordlist,
		"-auto-wildcard",
		"-o /work/output.txt",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("dnsx args missing %q: %v", want, args)
		}
	}

	args, _, err = engineCommand("dnsx", json.RawMessage(`{
		"wordlist":"/tmp/words.txt",
		"auto_wildcard":false,
		"resolvers":"1.1.1.1",
		"threads":25,
		"rate":50,
		"retries":2
	}`), "")
	if err != nil {
		t.Fatal(err)
	}
	joined = strings.Join(args, " ")
	if strings.Contains(joined, "-auto-wildcard") {
		t.Fatalf("auto wildcard should be disabled: %v", args)
	}
	for _, want := range []string{
		"-w /tmp/words.txt",
		"-r 1.1.1.1",
		"-t 25",
		"-rl 50",
		"-retry 2",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("dnsx custom args missing %q: %v", want, args)
		}
	}
}

func TestFFUFCommandUsesTargetAndDefaultWordlist(t *testing.T) {
	args, out, err := ffufCommand([]string{"https://example.com/"}, json.RawMessage(`{}`))
	if err != nil || out != "output.json" {
		t.Fatalf("ffufCommand: out=%q err=%v", out, err)
	}
	if !slices.Contains(args, "-u") || !slices.Contains(args, "https://example.com/FUZZ") {
		t.Fatalf("ffuf target args = %v", args)
	}
	if !slices.Contains(args, "-w") || !slices.Contains(args, defaultFFUFWordlist) {
		t.Fatalf("ffuf wordlist args = %v", args)
	}
	if !slices.Contains(args, "-of") || !slices.Contains(args, "json") {
		t.Fatalf("ffuf output args = %v", args)
	}
	if !slices.Contains(args, "-ac") {
		t.Fatalf("ffuf should auto-calibrate by default: %v", args)
	}

	if _, _, err := ffufCommand([]string{"https://a.example", "https://b.example"}, json.RawMessage(`{}`)); err == nil {
		t.Fatal("ffuf accepted more than one target; want an explicit error")
	}
}

func TestWordlistProfilesSelectBundledPacks(t *testing.T) {
	for _, tc := range []struct {
		engine  string
		profile string
		want    string
	}{
		{"dnsx", "", defaultDNSXWordlist},
		{"dnsx", "small", defaultDNSXWordlist},
		{"dnsx", "balanced", balancedDNSXWordlist},
		{"ffuf", "", defaultFFUFWordlist},
		{"ffuf", "small", defaultFFUFWordlist},
		{"ffuf", "balanced", balancedFFUFWordlist},
	} {
		got, err := builtinWordlistPath(tc.engine, tc.profile)
		if err != nil || got != tc.want {
			t.Errorf("builtinWordlistPath(%q, %q) = %q, %v; want %q", tc.engine, tc.profile, got, err, tc.want)
		}
	}
	if _, err := builtinWordlistPath("dnsx", "huge"); err == nil {
		t.Fatal("unknown wordlist profile was accepted")
	}
}

func TestEngineCommandsHonorBalancedWordlistProfile(t *testing.T) {
	args, _, err := engineCommand("dnsx", json.RawMessage(`{"wordlist_profile":"balanced"}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, balancedDNSXWordlist) {
		t.Fatalf("dnsx balanced args = %v", args)
	}

	args, _, err = ffufCommand([]string{"https://example.com/"}, json.RawMessage(`{"wordlist_profile":"balanced"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, balancedFFUFWordlist) {
		t.Fatalf("ffuf balanced args = %v", args)
	}
}

func TestFFUFCommandRecursionAndCalibration(t *testing.T) {
	args, _, err := ffufCommand([]string{"https://example.com/FUZZ"}, json.RawMessage(`{
		"auto_calibrate": true,
		"calibration_string": "not-found",
		"recursion": true,
		"recursion_depth": 3,
		"recursion_strategy": "greedy"
	}`))
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"-ac", "-acc not-found", "-recursion", "-recursion-depth 3", "-recursion-strategy greedy"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("ffuf args missing %q: %v", want, args)
		}
	}
	plain, _, err := ffufCommand([]string{"https://example.com/FUZZ"}, json.RawMessage(`{"auto_calibrate": false}`))
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(plain, "-ac") {
		t.Fatalf("auto_calibrate=false must not add -ac: %v", plain)
	}
}

func TestNucleiCommandLoadsOnlineTemplates(t *testing.T) {
	args, _, err := engineCommand("nuclei", json.RawMessage(`{
		"template_urls": ["https://example.com/poc/cve-2024-1.yaml", "https://example.com/poc/cve-2024-2.yaml"]
	}`), "")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-turl https://example.com/poc/cve-2024-1.yaml,https://example.com/poc/cve-2024-2.yaml") {
		t.Fatalf("online template urls missing: %v", args)
	}
	if strings.Contains(joined, "-t /opt/nuclei-templates") {
		t.Fatalf("online templates should replace the default tree by default: %v", args)
	}

	args, _, err = engineCommand("nuclei", json.RawMessage(`{
		"template_urls": ["https://example.com/poc.yaml"],
		"include_default_templates": true
	}`), "")
	if err != nil {
		t.Fatal(err)
	}
	joined = strings.Join(args, " ")
	if !strings.Contains(joined, "-turl https://example.com/poc.yaml") || !strings.Contains(joined, "-t /opt/nuclei-templates") {
		t.Fatalf("include_default_templates should keep both template sources: %v", args)
	}
}

func TestNucleiRunsUploadedTemplatesAlongsideOnlineURLs(t *testing.T) {
	args, _, err := engineCommand("nuclei", json.RawMessage(`{
		"template_urls": ["https://example.com/poc.yaml"],
		"templates": ["/work/content-9.yaml"]
	}`), "")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-turl https://example.com/poc.yaml") {
		t.Fatalf("online template url missing: %v", args)
	}
	if !strings.Contains(joined, "-t /work/content-9.yaml") {
		t.Fatalf("uploaded template was skipped: %v", args)
	}
	if strings.Contains(joined, "-t /opt/nuclei-templates") {
		t.Fatalf("uploaded templates must not silently add the default tree: %v", args)
	}
}

func TestURLsCommandUsesLongOutputFlagAndTargets(t *testing.T) {
	args, out, err := urlsCommand([]string{"example.com", "example.org"}, json.RawMessage(`{"threads":4,"max_urls":50}`))
	if err != nil {
		t.Fatal(err)
	}
	if out != "output.txt" {
		t.Fatalf("output = %q", out)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--o /work/output.txt") {
		t.Fatalf("missing long output flag: %v", args)
	}
	if slices.Contains(args, "-o") {
		t.Fatalf("gau rejects -o: %v", args)
	}
	if !slices.Contains(args, "wayback,commoncrawl,otx,urlscan") {
		t.Fatalf("default providers missing: %v", args)
	}
	if args[len(args)-2] != "example.com" || args[len(args)-1] != "example.org" {
		t.Fatalf("targets not appended last: %v", args)
	}
}

func TestNmapUsesDiscoveredPorts(t *testing.T) {
	ports := unionPortList(map[string]string{
		"192.0.2.10": "443,80",
		"192.0.2.11": "22,443",
	})
	if ports != "22,80,443" {
		t.Fatalf("union ports = %q, want 22,80,443", ports)
	}
	args, _, err := engineCommand("nmap", json.RawMessage(`{}`), ports)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, "-p") || !slices.Contains(args, "22,80,443") {
		t.Fatalf("nmap args = %v", args)
	}
	if !slices.Contains(args, "-Pn") {
		t.Fatalf("nmap should skip host discovery for scan targets: %v", args)
	}
}

func TestNmapUDPScanAndSafeScripts(t *testing.T) {
	params := json.RawMessage(`{"protocol":"udp","top_ports":"50","nse_safe":true}`)
	args, _, err := engineCommand("nmap", params, "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, "-sU") || slices.Contains(args, "-sT") {
		t.Fatalf("UDP scan should use -sU only: %v", args)
	}
	if got := flagValue(args, "--top-ports"); got != "50" {
		t.Fatalf("--top-ports = %q, want 50: %v", got, args)
	}
	scripts := flagValue(args, "--script")
	for _, want := range []string{"dns-nsid", "ntp-info", "snmp-info"} {
		if !strings.Contains(scripts, want) {
			t.Fatalf("UDP safe scripts missing %s: %v", want, args)
		}
	}
	if strings.Contains(scripts, "http-title") {
		t.Fatalf("UDP scan should not run TCP-only HTTP scripts: %v", args)
	}
	if got := flagValue(args, "--script-timeout"); got != "60s" {
		t.Fatalf("--script-timeout = %q, want 60s", got)
	}
}

func TestNmapBothProtocolsAndCustomScripts(t *testing.T) {
	params := json.RawMessage(`{"protocol":"tcp,udp","nse_safe":true,"nse_scripts":["http-vhosts"]}`)
	args, _, err := engineCommand("nmap", params, "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, "-sSU") {
		t.Fatalf("both protocol scan should use -sSU: %v", args)
	}
	scripts := flagValue(args, "--script")
	if !strings.Contains(scripts, "http-title") || !strings.Contains(scripts, "dns-nsid") ||
		!strings.Contains(scripts, "smb-os-discovery") || !strings.Contains(scripts, "http-vhosts") {
		t.Fatalf("combined scripts = %q", scripts)
	}
}

func TestNmapSafeScriptsIncludeSMBDiscoveryOnlyForTCP(t *testing.T) {
	tcpParams := json.RawMessage(`{"protocol":"tcp","nse_safe":true}`)
	tcpArgs, _, err := engineCommand("nmap", tcpParams, "")
	if err != nil {
		t.Fatal(err)
	}
	if scripts := flagValue(tcpArgs, "--script"); !strings.Contains(scripts, "smb-os-discovery") {
		t.Fatalf("TCP safe scripts missing smb-os-discovery: %v", tcpArgs)
	}
	udpParams := json.RawMessage(`{"protocol":"udp","nse_safe":true}`)
	udpArgs, _, err := engineCommand("nmap", udpParams, "")
	if err != nil {
		t.Fatal(err)
	}
	if scripts := flagValue(udpArgs, "--script"); strings.Contains(scripts, "smb-os-discovery") {
		t.Fatalf("UDP safe scripts must not include smb-os-discovery: %v", udpArgs)
	}
}

func TestNmapRejectsUnsafeNSECategory(t *testing.T) {
	params := json.RawMessage(`{"nse_scripts":"brute,exploit"}`)
	if _, _, err := engineCommand("nmap", params, "22,80"); err == nil {
		t.Fatal("brute/exploit NSE scripts must be rejected")
	}
	params = json.RawMessage(`{"nse_scripts":"../../etc/passwd"}`)
	if _, _, err := engineCommand("nmap", params, "22,80"); err == nil {
		t.Fatal("path-like NSE script names must be rejected")
	}
	if _, _, err := engineCommand("nmap", json.RawMessage(`{"ports":"80 -oN /tmp/x"}`), ""); err == nil {
		t.Fatal("non-numeric port lists must be rejected")
	}
}

func TestScanNeedsRawSockets(t *testing.T) {
	if !scanNeedsRawSockets("nmap", json.RawMessage(`{"protocol":"udp"}`)) {
		t.Fatal("UDP nmap needs raw sockets")
	}
	if scanNeedsRawSockets("nmap", json.RawMessage(`{"protocol":"tcp"}`)) {
		t.Fatal("TCP nmap must stay unprivileged")
	}
	if scanNeedsRawSockets("naabu", json.RawMessage(`{"protocol":"udp"}`)) {
		t.Fatal("only nmap UDP needs raw sockets")
	}
	if !scanNeedsRawSockets("rustscan", nil) {
		t.Fatal("rustscan SYN scan needs raw sockets")
	}
}

func TestDockerArgsUDPAddsOnlyNetRaw(t *testing.T) {
	cfg := config{engineMemory: "512m", engineCPUs: "1", dockerNetwork: "bridge"}
	args := dockerArgs(cfg, "probe", "/tmp/work", "image", "nmap", true, scan.DirectEgressLabel, false, []string{"-sU"})
	if !slices.Contains(args, "--cap-add") || !slices.Contains(args, "NET_RAW") {
		t.Fatalf("UDP container missing NET_RAW: %v", args)
	}
	if !slices.Contains(args, "--cap-drop=ALL") {
		t.Fatalf("UDP container must still drop every other capability: %v", args)
	}
	if !slices.Contains(args, "--user") || !slices.Contains(args, "0:0") {
		t.Fatalf("UDP container must run as root to open the raw socket: %v", args)
	}
	plain := dockerArgs(cfg, "probe", "/tmp/work", "image", "naabu", false, scan.DirectEgressLabel, false, nil)
	if slices.Contains(plain, "--cap-add") {
		t.Fatalf("TCP container must not add capabilities: %v", plain)
	}
}

func TestScanTargetIPVersion(t *testing.T) {
	cases := []struct {
		name    string
		targets []string
		want    string
	}{
		{"ipv4", []string{"192.0.2.10", "192.0.2.0/24"}, "4"},
		{"ipv6", []string{"2001:db8::1", "2001:db8::/64", "[2001:db8::2]"}, "6"},
		{"hostname defaults to v4", []string{"example.com", "2001:db8::1/128"}, "mixed"},
		{"mixed literals", []string{"192.0.2.10", "2001:db8::1"}, "mixed"},
		{"empty", nil, ""},
	}
	for _, tc := range cases {
		if got := scanTargetIPVersion(tc.targets); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestIPv6EngineFlags(t *testing.T) {
	params := withIPVersion(json.RawMessage(`{"ports":"80,443"}`), "6")
	args, _, err := engineCommand("naabu", params, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := flagValue(args, "-iv"); got != "6" {
		t.Fatalf("naabu -iv = %q, want 6: %v", got, args)
	}

	params = withIPVersion(json.RawMessage(`{}`), "6")
	args, _, err = engineCommand("nmap", params, "80,443")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, "-6") {
		t.Fatalf("nmap IPv6 args missing -6: %v", args)
	}

	params = withIPVersion(json.RawMessage(`{}`), "mixed")
	if _, _, err := engineCommand("nmap", params, "80"); err == nil {
		t.Fatal("nmap should reject a mixed-family work item")
	}
	args, _, err = engineCommand("naabu", params, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := flagValue(args, "-iv"); got != "4,6" {
		t.Fatalf("naabu mixed -iv = %q, want 4,6: %v", got, args)
	}
}

func TestWithIPVersionKeepsExplicitValue(t *testing.T) {
	params := withIPVersion(json.RawMessage(`{"ip_version":"4"}`), "6")
	var decoded map[string]any
	if err := json.Unmarshal(params, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["ip_version"] != "4" {
		t.Fatalf("explicit ip_version overwritten: %v", decoded)
	}
}

func TestKatanaHeadlessJSCrawlArgs(t *testing.T) {
	args, out, err := engineCommand("katana", json.RawMessage(`{
		"headless": true,
		"js_crawl": true,
		"jsluice": true,
		"xhr_extraction": true,
		"form_extraction": true,
		"tech_detect": false,
		"depth": 4,
		"known_files": "all",
		"field_scope": "fqdn",
		"extension_filter": ["png", "css"],
		"timeout": 20,
		"retry": 2,
		"crawl_duration": "10m",
		"disable_redirects": true,
		"ignore_query_params": true
	}`), "")
	if err != nil || out != "output.jsonl" {
		t.Fatalf("katana: out=%q err=%v", out, err)
	}
	for _, want := range []string{"-hl", "-nos", "-sc", "-jc", "-jsl", "-xhr", "-fx",
		"-fs", "fqdn", "-ef", "png,css", "-timeout", "20", "-retry", "2", "-ct", "10m", "-dr", "-iqp"} {
		if !slices.Contains(args, want) {
			t.Fatalf("katana args missing %q: %v", want, args)
		}
	}
	if slices.Contains(args, "-td") {
		t.Fatalf("tech detection should be disabled: %v", args)
	}
	if got := args[slices.Index(args, "-d")+1]; got != "4" {
		t.Fatalf("depth = %q, want 4", got)
	}
	if got := args[slices.Index(args, "-kf")+1]; got != "all" {
		t.Fatalf("known files = %q, want all", got)
	}
}

func TestKatanaDefaultsEnableJSCrawlWithoutHeadless(t *testing.T) {
	args, _, err := engineCommand("katana", json.RawMessage(`{}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, "-jc") || !slices.Contains(args, "-xhr") {
		t.Fatalf("default katana should extract JS/XHR endpoints: %v", args)
	}
	if slices.Contains(args, "-hl") || slices.Contains(args, "-fx") || slices.Contains(args, "-jsl") {
		t.Fatalf("expensive katana modes must stay opt-in: %v", args)
	}
}

func TestKatanaKnownFilesForcesDepth(t *testing.T) {
	args, _, err := engineCommand("katana", json.RawMessage(`{"known_files":["robotstxt","sitemapxml"],"depth":1}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := args[slices.Index(args, "-d")+1]; got != "3" {
		t.Fatalf("known-files depth = %q, want 3", got)
	}
	if got := args[slices.Index(args, "-kf")+1]; got != "robotstxt,sitemapxml" {
		t.Fatalf("known files = %q", got)
	}
}

func TestNucleiDastAndHeadlessArgs(t *testing.T) {
	args, out, err := engineCommand("nuclei", json.RawMessage(`{
		"dast": true,
		"headless": true,
		"system_chrome": true,
		"page_timeout": 30,
		"timeout": 15,
		"retry": 2
	}`), "")
	if err != nil || out != "output.jsonl" {
		t.Fatalf("nuclei: out=%q err=%v", out, err)
	}
	for _, want := range []string{"-dast", "-headless", "-sc", "-page-timeout", "30", "-timeout", "15", "-retries", "2"} {
		if !slices.Contains(args, want) {
			t.Fatalf("nuclei args missing %q: %v", want, args)
		}
	}
	if got := args[slices.Index(args, "-t")+1]; !strings.Contains(got, dastTemplatesDir) {
		t.Fatalf("dast templates not selected: %q", got)
	}
}

func TestHttpxScreenshotsAreOptInAndRequestBrowserResources(t *testing.T) {
	args, _, err := engineCommand("httpx", json.RawMessage(`{}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(args, "-ss") {
		t.Fatalf("default httpx stage must not launch a browser: %v", args)
	}
	if browserRequested("httpx", json.RawMessage(`{}`)) {
		t.Fatal("default httpx stage must not request browser resources")
	}
	args, _, err = engineCommand("httpx", json.RawMessage(`{"screenshot":true}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, "-ss") || !browserRequested("httpx", json.RawMessage(`{"screenshot":true}`)) {
		t.Fatalf("explicit screenshots need Chromium flags/resources: %v", args)
	}
	if !browserRequested("katana", json.RawMessage(`{"headless":true}`)) {
		t.Fatal("headless katana needs browser resources")
	}
}

func TestDockerArgsApplyProxyOnlyForProxyEgress(t *testing.T) {
	cfg := config{instanceID: "node-1", dockerNetwork: "bridge", egressProxy: "http://proxy:3128"}
	direct := dockerArgs(cfg, "c1", "/tmp/work", "image", "httpx", false, "direct", false, []string{"-l", "x"})
	if !slices.Contains(direct, "/tmp:rw,exec,nosuid,nodev,size=256m") {
		t.Fatalf("engine tmpfs must allow Chromium helper execution: %v", direct)
	}
	if slices.Contains(direct, "HTTP_PROXY=http://proxy:3128") {
		t.Fatalf("direct egress got proxy env: %v", direct)
	}
	proxy := dockerArgs(cfg, "c2", "/tmp/work", "image", "httpx", false, "proxy-a", false, []string{"-l", "x"})
	if !slices.Contains(proxy, "HTTP_PROXY=http://proxy:3128") ||
		!slices.Contains(proxy, "HTTPS_PROXY=http://proxy:3128") ||
		!slices.Contains(proxy, "ALL_PROXY=http://proxy:3128") {
		t.Fatalf("proxy egress missing proxy env: %v", proxy)
	}
}

func TestArtifactContentTypeForScreenshot(t *testing.T) {
	if got := artifactContentType("screenshot", "/work/output/screenshot/example.com/a.png"); got != "image/png" {
		t.Fatalf("screenshot content type = %q, want image/png", got)
	}
	if got := artifactContentType("raw", "/work/output/output.jsonl"); got != "application/octet-stream" {
		t.Fatalf("raw content type = %q", got)
	}
}

func TestResultUploadChunksStayUnderBudget(t *testing.T) {
	base := resultBatchWire{
		WorkItemID: 7, LeaseEpoch: 3, NodeInstanceID: "node-1", Engine: "httpx", EngineVersion: "1.0",
	}
	bodies := []string{
		strings.Repeat("<", 100),
		strings.Repeat("a", 600),
		strings.Repeat("b", 600),
		strings.Repeat("c", 600),
		strings.Repeat("d", 600),
	}
	observations := make([]scan.ScanObservation, 0, len(bodies))
	for i, body := range bodies {
		key := "https://example.test/" + strconv.Itoa(i)
		observations = append(observations, scan.ScanObservation{
			Kind: "service", AssetKey: key, ObservedAt: time.Unix(int64(i+1), 0).UTC(),
			Data: json.RawMessage(`{}`), RecordHash: "hash-" + strconv.Itoa(i),
			MatchContext: &scan.ObservationMatchContext{URL: key, ResponseBodyPreview: body},
		})
	}
	const budget = 1800
	var batches []scan.ScanResultBatch
	var rawSizes []int
	err := eachResultChunk(base, scan.RunStatusSucceeded, 0, "", budget, observations,
		func(partial bool, chunk []json.RawMessage) (bool, error) {
			wire := base
			wire.Observations = chunk
			wire.Partial = partial
			if !partial {
				wire.Status = scan.RunStatusSucceeded
				exit := 0
				wire.ExitCode = &exit
			}
			raw, err := json.Marshal(wire)
			if err != nil {
				return true, err
			}
			rawSizes = append(rawSizes, len(raw))
			var decoded scan.ScanResultBatch
			if err := json.Unmarshal(raw, &decoded); err != nil {
				return true, err
			}
			batches = append(batches, decoded)
			return false, nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if len(batches) < 2 {
		t.Fatalf("batches = %d, want at least 2", len(batches))
	}
	var keys []string
	for i, batch := range batches {
		if rawSizes[i] > budget {
			t.Fatalf("batch %d size = %d, want <= %d", i, rawSizes[i], budget)
		}
		if i < len(batches)-1 && !batch.Partial {
			t.Fatalf("batch %d should be partial", i)
		}
		if i == len(batches)-1 && batch.Partial {
			t.Fatalf("last batch must finalize the work item")
		}
		if batch.WorkItemID != base.WorkItemID || batch.LeaseEpoch != base.LeaseEpoch {
			t.Fatalf("batch %d lost lease metadata: %+v", i, batch)
		}
		if i == len(batches)-1 && batch.Status != scan.RunStatusSucceeded {
			t.Fatalf("last batch status = %q", batch.Status)
		}
		for _, obs := range batch.Observations {
			keys = append(keys, obs.AssetKey)
		}
	}
	if len(keys) != len(observations) {
		t.Fatalf("observations = %d, want %d", len(keys), len(observations))
	}
	for i, key := range keys {
		if key != observations[i].AssetKey {
			t.Fatalf("observation %d key = %q, want %q", i, key, observations[i].AssetKey)
		}
	}
}

func TestResultUploadEmptyObservationsSendsFinalBatch(t *testing.T) {
	base := resultBatchWire{
		WorkItemID: 9, LeaseEpoch: 2, NodeInstanceID: "node-2", Engine: "httpx", EngineVersion: "1.0",
	}
	var batches []scan.ScanResultBatch
	err := eachResultChunk(base, scan.RunStatusFailed, 1, "boom", 0, nil,
		func(partial bool, chunk []json.RawMessage) (bool, error) {
			wire := base
			wire.Observations = chunk
			wire.Partial = partial
			if !partial {
				wire.Status = scan.RunStatusFailed
				wire.Error = "boom"
			}
			raw, err := json.Marshal(wire)
			if err != nil {
				return true, err
			}
			var decoded scan.ScanResultBatch
			if err := json.Unmarshal(raw, &decoded); err != nil {
				return true, err
			}
			batches = append(batches, decoded)
			return false, nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if len(batches) != 1 || batches[0].Partial || batches[0].Status != scan.RunStatusFailed || batches[0].Error != "boom" {
		t.Fatalf("empty result batches = %+v", batches)
	}
}
