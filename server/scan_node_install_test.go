package server

import (
	"strings"
	"testing"
)

// The install script is the only supported way to bring up a remote scan node.
// Keep it aligned with the node binary's flags and the Docker-in-Docker contract.
func TestScanNodeInstallScriptContract(t *testing.T) {
	script := scanNodeInstallScriptBody
	for _, want := range []string{
		"/var/run/docker.sock",
		"SUNCROW_SCAN_DOCKER_SOCKET",
		"SUNCROW_SCAN_NODE_NETWORK",
		"SUNCROW_SCAN_NODE_NAME",
		"--group-add",
		`--network "$node_network"`,
		"SUNCROW_SCAN_WORK_ROOT",
		"SUNCROW_SCAN_NODE_TOKEN_FILE",
		"SUNCROW_SCAN_EGRESS_PROXY",
		`"$state_dir:$state_dir"`,
		"$SUNCROW_SCAN_ENGINE_IMAGE@$SUNCROW_SCAN_ENGINE_DIGEST",
		"SUNCROW_SCAN_CA_FILE",
		"sha256:<64 lowercase hex>",
		"preflight:",
		"SSL_CERT_FILE",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("install script is missing %q", want)
		}
	}
	for _, unwanted := range []string{
		"--registration-token-env",
		"curl -k",
		"node --",
	} {
		if strings.Contains(script, unwanted) {
			t.Errorf("install script still contains %q", unwanted)
		}
	}
	if strings.HasSuffix(strings.TrimSpace(script), `\`) {
		t.Error("install script ends with a dangling shell continuation")
	}
}
