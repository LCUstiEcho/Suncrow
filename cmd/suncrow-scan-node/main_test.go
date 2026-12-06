package main

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestHttpxEngineCommandEnrichmentFlags(t *testing.T) {
	args, out, err := engineCommand("httpx", json.RawMessage(`{}`))
	if err != nil || out != "output.jsonl" {
		t.Fatalf("engineCommand: out=%q err=%v", out, err)
	}
	for _, flag := range []string{"-web-server", "-cdn", "-jarm", "-tls-grab", "-favicon", "-ss", "-esb", "-system-chrome", "-ho=-no-sandbox"} {
		if !slices.Contains(args, flag) {
			t.Errorf("default httpx args missing %s: %v", flag, args)
		}
	}

	args, _, err = engineCommand("httpx", json.RawMessage(`{"jarm":false,"favicon":false,"screenshot":false}`))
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
