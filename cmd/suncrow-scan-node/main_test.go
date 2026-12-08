package main

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestHttpxEngineCommandEnrichmentFlags(t *testing.T) {
	args, out, err := engineCommand("httpx", json.RawMessage(`{}`), "")
	if err != nil || out != "output.jsonl" {
		t.Fatalf("engineCommand: out=%q err=%v", out, err)
	}
	for _, flag := range []string{"-web-server", "-cdn", "-jarm", "-tls-grab", "-favicon", "-ss", "-esb", "-system-chrome", "-ho=-no-sandbox"} {
		if !slices.Contains(args, flag) {
			t.Errorf("default httpx args missing %s: %v", flag, args)
		}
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
	args := dockerArgs(cfg, "scan-test", "/tmp/work", "engine:test", "httpx", "direct", nil)
	for _, want := range [][2]string{{"--memory", "1g"}, {"--memory-swap", "1g"}, {"--cpus", "2"}} {
		idx := slices.Index(args, want[0])
		if idx < 0 || idx+1 >= len(args) || args[idx+1] != want[1] {
			t.Fatalf("%s %s missing from %v", want[0], want[1], args)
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

	if _, _, err := ffufCommand([]string{"https://a.example", "https://b.example"}, json.RawMessage(`{}`)); err == nil {
		t.Fatal("ffuf accepted more than one target; want an explicit error")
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

func TestDockerArgsApplyProxyOnlyForProxyEgress(t *testing.T) {
	cfg := config{instanceID: "node-1", dockerNetwork: "bridge", egressProxy: "http://proxy:3128"}
	direct := dockerArgs(cfg, "c1", "/tmp/work", "image", "httpx", "direct", []string{"-l", "x"})
	if !slices.Contains(direct, "/tmp:rw,exec,nosuid,nodev,size=256m") {
		t.Fatalf("engine tmpfs must allow Chromium helper execution: %v", direct)
	}
	if slices.Contains(direct, "HTTP_PROXY=http://proxy:3128") {
		t.Fatalf("direct egress got proxy env: %v", direct)
	}
	proxy := dockerArgs(cfg, "c2", "/tmp/work", "image", "httpx", "proxy-a", []string{"-l", "x"})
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
