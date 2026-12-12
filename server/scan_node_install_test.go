package server

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/scan"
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
		"SUNCROW_SCAN_STATE_DIR",
		"SUNCROW_SCAN_ALLOW_INSECURE_HTTP",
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
		"SUNCROW_SCAN_AUTO_INSTALL",
		"SUNCROW_SCAN_CHECK_ONLY",
		"${SUNCROW_SCAN_AUTO_INSTALL:-1}",
		"SUNCROW_SCAN_MIN_DISK_MB",
		"SUNCROW_SCAN_MIN_MEM_MB",
		"SUNCROW_SCAN_MIN_DOCKER_MAJOR",
		"--check|--check-only",
		"--install-deps",
		"--no-install-deps",
		"Suncrow scan nodes require Linux",
		"installation must run as root",
		"required command is missing",
		"coreutils",
		"system CA bundle is available",
		"ca-certificates",
		"[PASS]",
		"[WARN]",
		"[FAIL]",
		"apt-get",
		"dnf",
		"yum",
		"apk",
		"docker info",
		"docker version --format",
		"docker network inspect bridge",
		"engine network",
		"MemTotal",
		"df -Pk",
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

func TestScanNodeInstallScriptIsValidPOSIXShell(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh is not available on this host")
	}
	cmd := exec.Command(sh, "-n")
	cmd.Stdin = strings.NewReader(scanNodeInstallScriptBody)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("install script has a shell syntax error: %v\n%s", err, out)
	}
}

func TestApplyLocalEngineImageAlias(t *testing.T) {
	const originalImage = "192.168.1.10:5010/suncrow-scan-engine:local"
	digest := "sha256:" + strings.Repeat("a", 64)
	claim := scan.WorkClaim{EnginePack: &scan.EnginePack{
		Image:       originalImage,
		ImageDigest: digest,
	}}
	claims := []scan.WorkClaim{claim}
	local := &scan.Node{Kind: scan.NodeKindLocal}

	applyLocalEngineImageAlias(local, claims, "127.0.0.1:5010/suncrow-scan-engine:local")
	if got := claims[0].EnginePack.Image; got != "127.0.0.1:5010/suncrow-scan-engine:local" {
		t.Fatalf("local image = %q", got)
	}
	if got := claims[0].EnginePack.ImageDigest; got != digest {
		t.Fatalf("digest changed: %q", got)
	}

	claims = []scan.WorkClaim{{EnginePack: &scan.EnginePack{
		Image:       originalImage,
		ImageDigest: digest,
	}}}
	remote := &scan.Node{Kind: scan.NodeKindRemote}
	applyLocalEngineImageAlias(remote, claims, "127.0.0.1:5010/suncrow-scan-engine:local")
	if got := claims[0].EnginePack.Image; got != originalImage {
		t.Fatalf("remote claim changed after local alias application: %q", got)
	}

	claims = []scan.WorkClaim{{EnginePack: &scan.EnginePack{
		Image:       originalImage,
		ImageDigest: digest,
	}}}
	applyLocalEngineImageAlias(local, claims, "127.0.0.1:5010/image@sha256:"+strings.Repeat("b", 64))
	if got := claims[0].EnginePack.Image; got != originalImage {
		t.Fatalf("unsafe alias was applied: %q", got)
	}
}
