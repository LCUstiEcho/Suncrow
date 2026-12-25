package server

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// workerPackage maps a binary advertised by /api/tools/environment to the
// Debian package that installs it in Dockerfile.worker.
var workerPackage = map[string]string{
	"bash":    "bash",
	"curl":    "curl",
	"dig":     "dnsutils",
	"git":     "git",
	"ping":    "iputils-ping",
	"jq":      "jq",
	"nc":      "netcat-openbsd",
	"nmap":    "nmap",
	"ps":      "procps",
	"python3": "python3",
	"scp":     "openssh-client",
	"ssh":     "openssh-client",
	"perl":    "perl",
}

// packagesWithoutBinary are installed in the worker image but have no command
// worth listing (CA roots are a dependency, not a tool).
var packagesWithoutBinary = map[string]bool{
	"ca-certificates": true,
	// Python libraries installed from Debian for in-depth verification scripts.
	// They are imported from python3, not advertised as Bash binaries in
	// workerToolchain (see the comment above the apt block in Dockerfile.worker).
	"python3-aiohttp":      true,
	"python3-bs4":          true,
	"python3-cryptography": true,
	"python3-dnspython":    true,
	"python3-jwt":          true,
	"python3-lxml":         true,
	"python3-requests":     true,
	"python3-socks":        true,
	"python3-websockets":   true,
	"python3-yaml":         true,
}

// aptPackages extracts the package names from the worker image's
// "apt-get install -y --no-install-recommends ..." block.
func aptPackages(dockerfile string) ([]string, bool) {
	const marker = "apt-get install -y --no-install-recommends"
	i := strings.Index(dockerfile, marker)
	if i < 0 {
		return nil, false
	}
	rest := dockerfile[i+len(marker):]
	if end := strings.Index(rest, ";"); end >= 0 {
		rest = rest[:end]
	}
	rest = strings.ReplaceAll(rest, "\\", " ")
	return strings.Fields(rest), true
}

// TestWorkerToolchainMatchesDockerfile keeps the environment page honest: the
// worker list is what a task's Bash can call, so it must match the image build.
// Both directions are checked — a binary without a package, a binary whose
// package was removed, and a newly installed package with no advertised binary.
func TestWorkerToolchainMatchesDockerfile(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "Dockerfile.worker"))
	if err != nil {
		t.Fatalf("read Dockerfile.worker: %v", err)
	}
	pkgs, ok := aptPackages(string(raw))
	if !ok {
		t.Fatal("Dockerfile.worker has no apt-get install block")
	}
	installed := map[string]bool{}
	for _, p := range pkgs {
		installed[p] = true
	}

	claimed := map[string]bool{}
	for _, spec := range workerToolchain {
		pkg, ok := workerPackage[spec.Name]
		if !ok {
			t.Errorf("worker binary %q has no package mapping; add one to workerPackage", spec.Name)
			continue
		}
		claimed[pkg] = true
		if !installed[pkg] {
			t.Errorf("worker binary %q maps to package %q, which Dockerfile.worker no longer installs", spec.Name, pkg)
		}
	}
	for pkg := range installed {
		if packagesWithoutBinary[pkg] || claimed[pkg] {
			continue
		}
		t.Errorf("Dockerfile.worker installs %q but no worker binary advertises it", pkg)
	}
}

// TestBuildToolEnvironmentShape pins the response contract the page renders.
func TestBuildToolEnvironmentShape(t *testing.T) {
	env := buildToolEnvironment()
	if env["worker_image_source"] != "Dockerfile.worker" {
		t.Errorf("worker_image_source = %v, want Dockerfile.worker", env["worker_image_source"])
	}
	if mode, _ := env["sandbox_mode"].(string); mode != "required" && mode != "off" {
		t.Errorf("sandbox_mode = %q, want required or off", mode)
	}
	panel, ok := env["panel"].([]binaryStatus)
	if !ok || len(panel) == 0 {
		t.Fatalf("panel list missing or empty: %T", env["panel"])
	}
	worker, ok := env["worker"].([]binaryStatus)
	if !ok || len(worker) == 0 {
		t.Fatalf("worker list missing or empty: %T", env["worker"])
	}
	for _, b := range worker {
		if !b.Available {
			t.Errorf("worker binary %q reported unavailable; the pinned image always ships it", b.Name)
		}
		if b.Layer == "" {
			t.Errorf("worker binary %q has no layer", b.Name)
		}
	}
	for _, list := range [][]binaryStatus{panel, worker} {
		if !sort.SliceIsSorted(list, func(i, j int) bool {
			ri, rj := layerRank[list[i].Layer], layerRank[list[j].Layer]
			if ri != rj {
				return ri < rj
			}
			return list[i].Name < list[j].Name
		}) {
			t.Error("binary list is not ordered by layer then name")
		}
		seen := map[string]bool{}
		for _, b := range list {
			if seen[b.Name] {
				t.Errorf("duplicate binary %q", b.Name)
			}
			seen[b.Name] = true
		}
	}
}
