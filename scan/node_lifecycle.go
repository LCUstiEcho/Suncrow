package scan

import (
	"encoding/json"
	"math"
	"strings"
	"time"
)

// Node command kinds and states. A command is delivered on the node heartbeat
// and acknowledged through the scan-node API; the node token is the only
// credential involved.
const (
	NodeCommandUpgrade = "upgrade"

	NodeCommandPending   = "pending"
	NodeCommandClaimed   = "claimed"
	NodeCommandSucceeded = "succeeded"
	NodeCommandFailed    = "failed"
	NodeCommandCancelled = "cancelled"
)

// NodeAutoUpgradeRequester marks commands queued by the idle auto-upgrade
// scheduler rather than an operator. It is persisted as requested_by so the UI
// and audit trail can distinguish automatic maintenance from a manual fallback.
const NodeAutoUpgradeRequester = "system:auto-upgrade"

const (
	ResourceStateUnknown  = "unknown"
	ResourceStateOK       = "ok"
	ResourceStateWarning  = "warning"
	ResourceStateCritical = "critical"
)

// NodeCommand is one operator intent queued for a specific node. The command
// payload is deliberately declarative: it names the reviewed image digest the
// node may upgrade to, never an arbitrary shell command.
type NodeCommand struct {
	ID            int64      `json:"id"`
	NodeID        int64      `json:"node_id"`
	Kind          string     `json:"kind"`
	TargetVersion string     `json:"target_version"`
	Image         string     `json:"image,omitempty"`
	ImageDigest   string     `json:"image_digest,omitempty"`
	Status        string     `json:"status"`
	RequestedBy   string     `json:"requested_by"`
	Error         string     `json:"error"`
	CreatedAt     time.Time  `json:"created_at"`
	ClaimedAt     *time.Time `json:"claimed_at,omitempty"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
}

// NodeHealth is computed from the node's last heartbeat; it is never stored as
// a second source of truth. ExpectedVersion is the control-plane build.
type NodeHealth struct {
	ExpectedVersion         string   `json:"expected_version"`
	VersionDrift            bool     `json:"version_drift"`
	ExpectedControlPlaneURL string   `json:"expected_control_plane_url,omitempty"`
	ControlPlaneDrift       bool     `json:"control_plane_drift"`
	EffectiveConcurrency    int      `json:"effective_concurrency"`
	ConfiguredConcurrency   int      `json:"configured_concurrency"`
	ResourceState           string   `json:"resource_state"`
	ResourceWarnings        []string `json:"resource_warnings,omitempty"`
	CPUCores                int      `json:"cpu_cores,omitempty"`
	Load1                   float64  `json:"load_1,omitempty"`
	MemoryAvailablePct      int      `json:"memory_available_pct,omitempty"`
	DiskFreePct             int      `json:"disk_free_pct,omitempty"`
	NetworkUp               int      `json:"network_up"`
}

// NodeCapabilities is the subset of the heartbeat capability document used for
// placement. Unknown fields are ignored so older nodes keep working.
type NodeCapabilities struct {
	Engines        []string     `json:"engines"`
	MaxConcurrency int          `json:"max_concurrency"`
	Hardware       HardwareInfo `json:"hardware"`
}

// ParseNodeCapabilities decodes the capability document without failing on
// malformed telemetry. Placement then falls back to the configured concurrency.
func ParseNodeCapabilities(raw json.RawMessage) NodeCapabilities {
	var caps NodeCapabilities
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &caps)
	}
	return caps
}

// NormalizeNodeVersion makes "v1.2.3", "1.2.3" and " 1.2.3 " compare equal.
func NormalizeNodeVersion(v string) string {
	v = strings.TrimSpace(v)
	return strings.TrimPrefix(v, "v")
}

// VersionDrift reports whether a node is running a build other than expected.
// A node that has not reported a version is drifting: it cannot be proven to
// match the reviewed control-plane build.
func VersionDrift(nodeVersion, expected string) bool {
	if NormalizeNodeVersion(expected) == "" {
		return false
	}
	return NormalizeNodeVersion(nodeVersion) != NormalizeNodeVersion(expected)
}

// EvaluateNodeHealth computes drift and resource pressure from a heartbeat.
// Resource state never mutates the stored node status: an online node can be
// resource-critical and short-lived pressure must not look like a crash.
func EvaluateNodeHealth(node *Node, expectedVersion string) NodeHealth {
	if node == nil {
		return NodeHealth{ExpectedVersion: expectedVersion, ResourceState: ResourceStateUnknown}
	}
	caps := ParseNodeCapabilities(node.Capabilities)
	configured := node.MaxConcurrency
	if configured <= 0 {
		configured = caps.MaxConcurrency
	}
	if configured <= 0 {
		configured = 1
	}
	health := NodeHealth{
		ExpectedVersion:       expectedVersion,
		VersionDrift:          VersionDrift(node.Version, expectedVersion),
		ConfiguredConcurrency: configured,
		EffectiveConcurrency:  configured,
		ResourceState:         ResourceStateUnknown,
		ResourceWarnings:      []string{},
	}
	hw := caps.Hardware
	if hw.CPUCores <= 0 && hw.MemTotalBytes == 0 && hw.DiskTotalBytes == 0 && len(hw.Interfaces) == 0 {
		return health
	}
	health.CPUCores = hw.CPUCores
	health.Load1 = hw.Load1
	warnings := make([]string, 0, 4)
	critical := false
	warning := false

	if hw.CPUCores > 0 {
		switch {
		case hw.Load1 >= float64(hw.CPUCores)*1.5:
			warnings = append(warnings, "cpu_saturated")
			critical = true
		case hw.Load1 >= float64(hw.CPUCores):
			warnings = append(warnings, "cpu_pressure")
			warning = true
		}
	}
	if hw.MemTotalBytes > 0 {
		avail := int(math.Round(float64(hw.MemAvailBytes) / float64(hw.MemTotalBytes) * 100))
		if avail < 0 {
			avail = 0
		}
		if avail > 100 {
			avail = 100
		}
		health.MemoryAvailablePct = avail
		floor := uint64(256 << 20)
		if hw.MemTotalBytes/20 > floor {
			floor = hw.MemTotalBytes / 20
		}
		switch {
		case hw.MemAvailBytes < floor:
			warnings = append(warnings, "memory_saturated")
			critical = true
		case avail < 15:
			warnings = append(warnings, "memory_pressure")
			warning = true
		}
	}
	if hw.DiskTotalBytes > 0 {
		free := int(math.Round(float64(hw.DiskFreeBytes) / float64(hw.DiskTotalBytes) * 100))
		if free < 0 {
			free = 0
		}
		if free > 100 {
			free = 100
		}
		health.DiskFreePct = free
		floor := uint64(1 << 30)
		if hw.DiskTotalBytes/20 > floor {
			floor = hw.DiskTotalBytes / 20
		}
		switch {
		case hw.DiskFreeBytes < floor:
			warnings = append(warnings, "disk_saturated")
			critical = true
		case free < 15:
			warnings = append(warnings, "disk_pressure")
			warning = true
		}
	}
	usable := 0
	for _, nic := range hw.Interfaces {
		if strings.EqualFold(nic.State, "up") && len(nic.Addresses) > 0 {
			usable++
		}
	}
	health.NetworkUp = usable
	if len(hw.Interfaces) > 0 && usable == 0 {
		warnings = append(warnings, "network_unavailable")
		critical = true
	}

	switch {
	case critical:
		health.ResourceState = ResourceStateCritical
		health.EffectiveConcurrency = 0
	case warning:
		health.ResourceState = ResourceStateWarning
		health.EffectiveConcurrency = maxInt(1, configured/2)
	default:
		health.ResourceState = ResourceStateOK
	}
	health.ResourceWarnings = warnings
	if health.ResourceState == ResourceStateOK || health.ResourceState == ResourceStateWarning {
		health.EffectiveConcurrency = minInt(health.EffectiveConcurrency, resourceConcurrency(hw, configured))
	}
	return health
}

// resourceConcurrency bounds the operator-set concurrency by observed capacity.
// Scanners are mostly I/O-bound, so two slots per core is a deliberate upper
// bound rather than a CPU-packing target.
func resourceConcurrency(hw HardwareInfo, configured int) int {
	limit := configured
	if hw.CPUCores > 0 {
		limit = minInt(limit, maxInt(1, hw.CPUCores*2))
	}
	if hw.MemAvailBytes > 0 {
		slots := int(hw.MemAvailBytes / (1 << 30))
		if slots < 1 {
			slots = 1
		}
		limit = minInt(limit, slots)
	}
	if hw.DiskFreeBytes > 0 {
		slots := int(hw.DiskFreeBytes / (2 << 30))
		if slots < 1 {
			slots = 1
		}
		limit = minInt(limit, slots)
	}
	return maxInt(1, limit)
}

// EligibleEngines filters the node's reported engines by the static resource
// floors of each engine. A node that did not report an engine list is left
// unfiltered for backwards compatibility.
func EligibleEngines(node *Node) []string {
	if node == nil {
		return nil
	}
	caps := ParseNodeCapabilities(node.Capabilities)
	reported := make([]string, 0, len(caps.Engines))
	for _, engine := range caps.Engines {
		if engine = strings.TrimSpace(engine); engine != "" {
			reported = append(reported, engine)
		}
	}
	if len(reported) == 0 {
		return nil
	}
	hw := caps.Hardware
	out := make([]string, 0, len(reported))
	for _, engine := range reported {
		spec, ok := EngineSpecFor(engine)
		if !ok {
			out = append(out, engine)
			continue
		}
		if spec.NeedsNetwork && hw.NetworkReported() && !hw.HasUsableNetwork() {
			continue
		}
		if spec.MinCPUCores > 0 && hw.CPUCores > 0 && hw.CPUCores < spec.MinCPUCores {
			continue
		}
		if spec.MinMemBytes > 0 && hw.MemTotalBytes > 0 && hw.MemAvailBytes < spec.MinMemBytes {
			continue
		}
		if spec.MinDiskFreeBytes > 0 && hw.DiskTotalBytes > 0 && hw.DiskFreeBytes < spec.MinDiskFreeBytes {
			continue
		}
		out = append(out, engine)
	}
	return out
}

// NetworkReported reports whether the heartbeat included interface telemetry.
func (h HardwareInfo) NetworkReported() bool { return len(h.Interfaces) > 0 }

// HasUsableNetwork reports at least one non-loopback interface that is up and
// has an address. Container eth0/veth interfaces are normally reported as
// virtual, so virtual interfaces count here.
func (h HardwareInfo) HasUsableNetwork() bool {
	for _, nic := range h.Interfaces {
		if strings.EqualFold(nic.State, "up") && len(nic.Addresses) > 0 {
			return true
		}
	}
	return false
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
