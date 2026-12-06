package scan

import (
	"os"
	"runtime"
	"time"
)

// HardwareInfo is the non-secret host inventory a scan node reports on
// registration and on every heartbeat. Every field is best-effort: a
// sandboxed node may omit values that the host does not expose.
type HardwareInfo struct {
	OS             string             `json:"os,omitempty"`
	Arch           string             `json:"arch,omitempty"`
	Kernel         string             `json:"kernel,omitempty"`
	Hostname       string             `json:"hostname,omitempty"`
	CPUModel       string             `json:"cpu_model,omitempty"`
	CPUCores       int                `json:"cpu_cores,omitempty"`
	CPUMHz         float64            `json:"cpu_mhz,omitempty"`
	Load1          float64            `json:"load_1,omitempty"`
	Load5          float64            `json:"load_5,omitempty"`
	Load15         float64            `json:"load_15,omitempty"`
	MemTotalBytes  uint64             `json:"mem_total_bytes,omitempty"`
	MemAvailBytes  uint64             `json:"mem_available_bytes,omitempty"`
	DiskPath       string             `json:"disk_path,omitempty"`
	DiskTotalBytes uint64             `json:"disk_total_bytes,omitempty"`
	DiskFreeBytes  uint64             `json:"disk_free_bytes,omitempty"`
	Interfaces     []NetworkInterface `json:"interfaces,omitempty"`
	CollectedAt    time.Time          `json:"collected_at"`
}

// NetworkInterface is one non-loopback interface visible to the scan node.
type NetworkInterface struct {
	Name      string   `json:"name"`
	Addresses []string `json:"addresses,omitempty"`
	MTU       int      `json:"mtu,omitempty"`
	State     string   `json:"state,omitempty"`
	SpeedMbps int      `json:"speed_mbps,omitempty"`
	RXBytes   uint64   `json:"rx_bytes,omitempty"`
	TXBytes   uint64   `json:"tx_bytes,omitempty"`
	Virtual   bool     `json:"virtual,omitempty"`
}

// CollectHardware returns a point-in-time host inventory rooted at workDir.
// Callers must treat it as telemetry only: placement decisions still depend on
// explicit labels and capabilities.
func CollectHardware(workDir string) HardwareInfo {
	info := HardwareInfo{
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
		CPUCores:    runtime.NumCPU(),
		CollectedAt: time.Now().UTC(),
	}
	if host, err := os.Hostname(); err == nil {
		info.Hostname = host
	}
	collectPlatformHardware(&info, workDir)
	return info
}
