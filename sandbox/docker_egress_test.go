package sandbox

import (
	"strings"
	"testing"
)

func TestBuildTaskEgressLocalPolicy(t *testing.T) {
	egress, err := buildTaskEgress("42", ExecRequest{
		ScopeDomains: []string{"example.test"}, ScopeCIDRs: []string{"10.10.0.0/16"},
	}, "egress-net")
	if err != nil {
		t.Fatal(err)
	}
	if !egress.localPolicy || !strings.HasPrefix(egress.key, "local|") {
		t.Fatalf("egress = %+v", egress)
	}
}

func TestBuildTaskEgressRemoteBridge(t *testing.T) {
	egress, err := buildTaskEgress("42", ExecRequest{
		EgressProxyURL:  "http://host.docker.internal:39001",
		EgressSocks5URL: "socks5://host.docker.internal:39001",
	}, "egress-net")
	if err != nil {
		t.Fatal(err)
	}
	if egress.localPolicy {
		t.Fatal("remote bridge was treated as a local policy proxy")
	}
	if egress.upstream != "host.docker.internal:39001" {
		t.Fatalf("upstream = %q", egress.upstream)
	}
	if egress.proxyEnv != "http://suncrow-egress-bridge-42:3128" {
		t.Fatalf("proxy env = %q", egress.proxyEnv)
	}
	if egress.socksEnv != "socks5h://suncrow-egress-bridge-42:1080" {
		t.Fatalf("socks env = %q", egress.socksEnv)
	}
	if len(egress.extraHosts) != 1 || egress.extraHosts[0] != "host.docker.internal:host-gateway" {
		t.Fatalf("extra hosts = %v", egress.extraHosts)
	}
}

func TestBuildTaskEgressPanelLocalAuthAndNetwork(t *testing.T) {
	egress, err := buildTaskEgress("42", ExecRequest{
		EgressProxyURL:    "http://sc_egress_token@suncrow:8790",
		EgressSocks5URL:   "socks5://sc_egress_token@suncrow:8790",
		EgressUpstreamNet: "suncrow-runner-net",
	}, "egress-net")
	if err != nil {
		t.Fatal(err)
	}
	if egress.upstreamNet != "suncrow-runner-net" {
		t.Fatalf("upstream network = %q", egress.upstreamNet)
	}
	if egress.proxyEnv != "http://sc_egress_token@suncrow-egress-bridge-42:3128" ||
		egress.socksEnv != "socks5h://sc_egress_token@suncrow-egress-bridge-42:1080" {
		t.Fatalf("worker env = %q / %q", egress.proxyEnv, egress.socksEnv)
	}
}

func TestBuildTaskEgressRejectsLoopbackBridge(t *testing.T) {
	_, err := buildTaskEgress("42", ExecRequest{
		EgressProxyURL: "http://127.0.0.1:39001",
	}, "egress-net")
	if err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("loopback bridge = %v", err)
	}
}

func TestEgressContainerNameMatchesWorkerEnvironment(t *testing.T) {
	local, err := buildTaskEgress("42", ExecRequest{ScopeDomains: []string{"example.test"}}, "egress-net")
	if err != nil {
		t.Fatal(err)
	}
	if got := egressContainerName("42", local); got != "suncrow-egress-42" {
		t.Fatalf("local container name = %q", got)
	}

	remote, err := buildTaskEgress("42", ExecRequest{
		EgressProxyURL:  "http://host.docker.internal:39001",
		EgressSocks5URL: "socks5://host.docker.internal:39001",
	}, "egress-net")
	if err != nil {
		t.Fatal(err)
	}
	if got := egressContainerName("42", remote); got != "suncrow-egress-bridge-42" {
		t.Fatalf("relay container name = %q, worker env uses %q", got, remote.proxyEnv)
	}
	if !strings.Contains(remote.proxyEnv, remote.sidecarHost) {
		t.Fatalf("worker env %q does not use the sidecar host %q", remote.proxyEnv, remote.sidecarHost)
	}
}
