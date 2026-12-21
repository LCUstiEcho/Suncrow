package scan

import "fmt"

// EngineSpec pins one scanner binary and its normalized output format. The
// image digest is stored in scan_engine_packs, not here.
type EngineSpec struct {
	Engine       string   `json:"engine"`
	Version      string   `json:"version"`
	Binary       string   `json:"binary"`
	OutputFormat string   `json:"output_format"`
	Inputs       []string `json:"inputs"`
	OutputSuffix string   `json:"output_suffix"`
	// Placement floors. They are deliberately conservative: a node can always
	// be told not to advertise an engine, and these floors only prevent work
	// from being leased to a node that plainly cannot run it.
	NeedsNetwork     bool   `json:"needs_network,omitempty"`
	MinCPUCores      int    `json:"min_cpu_cores,omitempty"`
	MinMemBytes      uint64 `json:"min_mem_bytes,omitempty"`
	MinDiskFreeBytes uint64 `json:"min_disk_free_bytes,omitempty"`
}

// Engines is the built-in engine contract shipped by Dockerfile.scan-engine.
// Versions are pinned deliberately; upgrade them together with the image.
var Engines = []EngineSpec{
	{Engine: "subfinder", Version: "2.6.6", Binary: "subfinder", OutputFormat: "subfinder-plain", Inputs: []string{"root_domain"}, OutputSuffix: ".txt", NeedsNetwork: true, MinDiskFreeBytes: 64 << 20},
	// dnsx performs dictionary-based DNS brute force. Auto-wildcard filtering is
	// applied by the node adapter by default so a wildcard root cannot flood the
	// asset graph with synthetic subdomains.
	{Engine: "dnsx", Version: "1.3.1", Binary: "dnsx", OutputFormat: "subfinder-plain", Inputs: []string{"root_domain"}, OutputSuffix: ".txt", NeedsNetwork: true, MinDiskFreeBytes: 64 << 20},
	{Engine: "httpx", Version: "1.6.9", Binary: "httpx", OutputFormat: "httpx-jsonl", Inputs: []string{"host", "subdomain", "url"}, OutputSuffix: ".jsonl", NeedsNetwork: true, MinDiskFreeBytes: 128 << 20},
	{Engine: "naabu", Version: "2.3.5", Binary: "naabu", OutputFormat: "naabu-jsonl", Inputs: []string{"ip", "cidr", "host"}, OutputSuffix: ".jsonl", NeedsNetwork: true, MinDiskFreeBytes: 128 << 20},
	{Engine: "katana", Version: "1.1.2", Binary: "katana", OutputFormat: "katana-jsonl", Inputs: []string{"url", "http_url"}, OutputSuffix: ".jsonl", NeedsNetwork: true, MinCPUCores: 2, MinMemBytes: 256 << 20, MinDiskFreeBytes: 256 << 20},
	// rad is a Chromium-backed crawler. It complements katana by executing
	// JavaScript and interacting with pages instead of only parsing static
	// responses. The node adapter consumes its text output (method + URL), so
	// request/response bodies never leave the engine container.
	// rad writes its generated CA cert/key next to the running executable. The
	// engine container rootfs is read-only, so the node copies the binary into
	// the writable /work directory and runs it from there.
	{Engine: "rad", Version: "1.0", Binary: "/work/rad", OutputFormat: "rad-text", Inputs: []string{"url", "http_url"}, OutputSuffix: ".txt", NeedsNetwork: true, MinCPUCores: 2, MinMemBytes: 1 << 30, MinDiskFreeBytes: 512 << 20},
	{Engine: "nuclei", Version: "3.11.1", Binary: "nuclei", OutputFormat: "nuclei-jsonl", Inputs: []string{"url", "http_url"}, OutputSuffix: ".jsonl", NeedsNetwork: true, MinCPUCores: 2, MinMemBytes: 512 << 20, MinDiskFreeBytes: 512 << 20},
	{Engine: "ffuf", Version: "2.3.0", Binary: "ffuf", OutputFormat: "ffuf-json", Inputs: []string{"url"}, OutputSuffix: ".json", NeedsNetwork: true, MinCPUCores: 2, MinMemBytes: 256 << 20, MinDiskFreeBytes: 256 << 20},
	// rustscan is an optional high-speed TCP port scanner. It uses raw sockets
	// for its SYN scan, so the node grants only CAP_NET_RAW for this engine. It
	// is deliberately not the default port stage: naabu remains the shipped
	// baseline, and operators choose rustscan per workflow after benchmarking.
	{Engine: "rustscan", Version: "2.4.1", Binary: "rustscan", OutputFormat: "rustscan-greppable", Inputs: []string{"ip", "cidr", "host"}, OutputSuffix: ".txt", NeedsNetwork: true, MinCPUCores: 1, MinMemBytes: 64 << 20, MinDiskFreeBytes: 64 << 20},
	// nmap comes from the Debian package and lives in /usr/bin, unlike the
	// ProjectDiscovery tools installed under /usr/local/bin.
	{Engine: "nmap", Version: "7.95", Binary: "/usr/bin/nmap", OutputFormat: "nmap-xml", Inputs: []string{"ip", "cidr", "host"}, OutputSuffix: ".xml", NeedsNetwork: true, MinCPUCores: 2, MinMemBytes: 256 << 20, MinDiskFreeBytes: 256 << 20},
	// fingerprintx is a connect-only service fingerprinter. The node expands
	// the preceding naabu work item into HOST:PORT pairs; no raw sockets are
	// needed, which keeps it usable on remote nodes without extra privileges.
	{Engine: "fingerprintx", Version: "1.1.19", Binary: "fingerprintx", OutputFormat: "fingerprintx-jsonl", Inputs: []string{"ip", "host"}, OutputSuffix: ".jsonl", NeedsNetwork: true, MinCPUCores: 1, MinMemBytes: 128 << 20, MinDiskFreeBytes: 128 << 20},
	// gau answers passive URL discovery. It only sees the domain name, so a
	// work item gets the root domain plus known subdomains and nothing else.
	{Engine: "urls", Version: "2.2.4", Binary: "gau", OutputFormat: "urls-plain", Inputs: []string{"domain", "root_domain", "subdomain"}, OutputSuffix: ".txt", NeedsNetwork: true, MinDiskFreeBytes: 64 << 20},
	// trufflehog scans the response bodies the node helper downloaded. The
	// helper (suncrow-secret-fetch) masks values before writing its JSONL, so
	// the engine never surfaces plaintext credentials to the control plane.
	{Engine: "trufflehog", Version: "3.100.1", Binary: "suncrow-secret-fetch", OutputFormat: "trufflehog-jsonl", Inputs: []string{"url", "http_url"}, OutputSuffix: ".jsonl", NeedsNetwork: true, MinCPUCores: 1, MinMemBytes: 256 << 20, MinDiskFreeBytes: 256 << 20},
}

// EngineSpecFor returns the built-in spec for engine.
func EngineSpecFor(engine string) (EngineSpec, bool) {
	for _, spec := range Engines {
		if spec.Engine == engine {
			return spec, true
		}
	}
	return EngineSpec{}, false
}

// ValidEngine reports whether engine is part of the contract.
func ValidEngine(engine string) bool {
	_, ok := EngineSpecFor(engine)
	return ok
}

// EngineVersion returns the pinned version for engine.
func EngineVersion(engine string) string {
	spec, ok := EngineSpecFor(engine)
	if !ok {
		return ""
	}
	return spec.Version
}

// NextStageInputs extracts the input keys a stage accepts.
func NextStageInputs(input string) ([]string, error) {
	if !ValidStageInput(input) {
		return nil, fmt.Errorf("invalid stage input %q", input)
	}
	return []string{input}, nil
}
