package server

import (
	"net/http"
	"os/exec"
	"sort"

	"github.com/LCUstiEcho/suncrow/sandbox"
)

// binaryStatus is one executable advertised by GET /api/tools/environment.
//
// Panel entries are probed at request time with exec.LookPath, so a trimmed
// image reports "unavailable" instead of claiming a tool it does not ship.
// Worker entries are pinned by Dockerfile.worker: Bash inside a task runs in
// that image, so a binary that only exists in the panel image is NOT callable
// from a task. That distinction is the whole point of this endpoint — "installed
// in the panel" and "available to an agent" are different questions.
type binaryStatus struct {
	Name      string `json:"name"`
	Layer     string `json:"layer"`
	Available bool   `json:"available"`
	Path      string `json:"path,omitempty"`
}

type binarySpec struct {
	Name  string
	Layer string
}

// workerImageSource names the file the worker list is pinned to; the page shows
// it so an operator who swaps SUNCROW_WORKER_IMAGE knows to re-check.
const workerImageSource = "Dockerfile.worker"

// layerRank orders the environment cards: attack surface first, plumbing last.
var layerRank = map[string]int{
	"recon":    0,
	"web":      1,
	"network":  2,
	"dns":      3,
	"cracking": 4,
	"browser":  5,
	"reverse":  6,
	"runtime":  7,
}

// panelToolchain mirrors the runtime stage of Dockerfile: the ProjectDiscovery
// binaries, sqlmap, bbot, Playwright and the Debian recon/cracking packages.
// Names, not paths, because the probe uses PATH.
var panelToolchain = []binarySpec{
	// ProjectDiscovery / web recon
	{"subfinder", "recon"},
	{"httpx", "recon"},
	{"katana", "recon"},
	{"nuclei", "recon"},
	{"ffuf", "recon"},
	{"dalfox", "recon"},
	{"bbot", "recon"},
	{"whois", "recon"},
	{"arp-scan", "recon"},
	{"arping", "recon"},
	{"fping", "recon"},
	{"netdiscover", "recon"},
	// Web exploitation / data
	{"sqlmap", "web"},
	{"sqlite3", "web"},
	{"curl", "web"},
	{"wget", "web"},
	// Network surface
	{"nmap", "network"},
	{"nc", "network"},
	{"telnet", "network"},
	{"ip", "network"},
	{"ss", "network"},
	{"ifconfig", "network"},
	{"netstat", "network"},
	{"mount.nfs", "network"},
	{"ssh", "network"},
	{"sshpass", "network"},
	// DNS
	{"dig", "dns"},
	{"nslookup", "dns"},
	{"host", "dns"},
	// Credential attacks
	{"hydra", "cracking"},
	{"ncrack", "cracking"},
	{"john", "cracking"},
	{"hashcat", "cracking"},
	{"ssh-audit", "cracking"},
	// Browser automation
	{"playwright", "browser"},
	{"npx", "browser"},
	// Runtime / scripting
	{"bash", "runtime"},
	{"python3", "runtime"},
	{"node", "runtime"},
	{"git", "runtime"},
	{"jq", "runtime"},
	{"rg", "runtime"},
	{"vim", "runtime"},
	{"xxd", "runtime"},
	{"openssl", "runtime"},
	// Reverse engineering support (Ghidra itself is an optional sidecar)
	{"java", "reverse"},
}

// workerToolchain mirrors Dockerfile.worker's apt list. Bash inside a task runs
// there, so this list — not panelToolchain — is what an agent can actually call.
// TestWorkerToolchainMatchesDockerfile keeps the two in sync.
var workerToolchain = []binarySpec{
	{"bash", "runtime"},
	{"curl", "runtime"},
	{"dig", "dns"},
	{"git", "runtime"},
	{"ping", "network"},
	{"jq", "runtime"},
	{"nc", "network"},
	{"nmap", "network"},
	{"ps", "runtime"},
	{"python3", "runtime"},
	{"scp", "network"},
	{"ssh", "network"},
	{"perl", "runtime"},
}

func sortBinaryStatuses(out []binaryStatus) {
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := layerRank[out[i].Layer], layerRank[out[j].Layer]
		if ri != rj {
			return ri < rj
		}
		return out[i].Name < out[j].Name
	})
}

// probeBinaries resolves each spec through PATH. A missing binary is reported,
// never silently dropped, so the page can show the gap.
func probeBinaries(specs []binarySpec) []binaryStatus {
	out := make([]binaryStatus, 0, len(specs))
	for _, spec := range specs {
		st := binaryStatus{Name: spec.Name, Layer: spec.Layer}
		if p, err := exec.LookPath(spec.Name); err == nil {
			st.Available = true
			st.Path = p
		}
		out = append(out, st)
	}
	sortBinaryStatuses(out)
	return out
}

// workerBinaries reports the pinned worker image contents. The image is built
// from Dockerfile.worker, so every listed binary is present by construction.
func workerBinaries() []binaryStatus {
	out := make([]binaryStatus, 0, len(workerToolchain))
	for _, spec := range workerToolchain {
		out = append(out, binaryStatus{Name: spec.Name, Layer: spec.Layer, Available: true})
	}
	sortBinaryStatuses(out)
	return out
}

// buildToolEnvironment is the pure builder behind the handler: no DB, no IO.
func buildToolEnvironment() map[string]any {
	mode, err := sandbox.ModeFromEnv()
	if err != nil {
		// An invalid value still leaves the effective default in place. Report
		// the mode the panel actually runs with rather than empty.
		mode = sandbox.ModeRequired
	}
	return map[string]any{
		"sandbox_mode":        mode,
		"panel":               probeBinaries(panelToolchain),
		"worker":              workerBinaries(),
		"worker_image_source": workerImageSource,
	}
}

// GET /api/tools/environment
//
// Read-only inventory of what the panel image and the task worker image ship.
// Kept separate from /api/tools: the tool catalog is the agent contract, this is
// the execution substrate behind it.
func (s *Server) pgToolEnvironment(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, buildToolEnvironment())
}
