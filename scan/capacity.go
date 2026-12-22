package scan

import (
	"math"
	"strconv"
	"strings"
)

// Concurrency modes a scan node can report in its capabilities document.
// Auto nodes let the control plane derive their ceiling from hardware
// telemetry and the engine resource envelope; fixed nodes keep the operator's
// explicit SUNCROW_SCAN_CONCURRENCY value.
const (
	ConcurrencyModeAuto  = "auto"
	ConcurrencyModeFixed = "fixed"
)

// CapacityEnvelope is the resource budget one engine slot reserves on a node.
// It mirrors the node's docker limits (--cpus / --memory) plus the disk a
// running work item is expected to need, so the control plane can derive
// capacity with the same numbers the node uses to size its own semaphore.
type CapacityEnvelope struct {
	EngineCPUs        float64 `json:"engine_cpus,omitempty"`
	EngineMemoryBytes uint64  `json:"engine_memory_bytes,omitempty"`
	DiskPerSlotBytes  uint64  `json:"disk_per_slot_bytes,omitempty"`
}

const (
	DefaultEngineCPUs        = 2.0
	DefaultEngineMemoryBytes = uint64(1 << 30)
	DefaultDiskPerSlotBytes  = uint64(2 << 30)

	// cpuSlotsPerCore lets the sum of engine CPU caps oversubscribe the host
	// by 2x. Scanners are mostly I/O bound, so the docker --cpus value is a
	// burst cap rather than a steady-state reservation; live load pressure
	// still throttles the node when the oversubscription is actually used.
	cpuSlotsPerCore = 2.0

	// maxAutoConcurrency caps derived capacity so oversized or nonsensical
	// telemetry cannot open an unbounded number of engine slots.
	maxAutoConcurrency = 32
)

func (e CapacityEnvelope) normalized() CapacityEnvelope {
	if e.EngineCPUs <= 0 {
		e.EngineCPUs = DefaultEngineCPUs
	}
	if e.EngineMemoryBytes == 0 {
		e.EngineMemoryBytes = DefaultEngineMemoryBytes
	}
	if e.DiskPerSlotBytes == 0 {
		e.DiskPerSlotBytes = DefaultDiskPerSlotBytes
	}
	return e
}

// capacityReserve is the share of the host kept free for everything that is
// not an engine container.
type capacityReserve struct {
	cpuFraction float64
	minCPUCores int
	memFraction float64
	minMemBytes uint64
}

func capacityReserveFor(kind string) capacityReserve {
	if kind == NodeKindLocal {
		// The built-in local node shares its host with the panel, PostgreSQL,
		// sandbox workers, agents and the Docker daemon, so it only gets half.
		return capacityReserve{cpuFraction: 0.5, minCPUCores: 1, memFraction: 0.5, minMemBytes: 2 << 30}
	}
	// A remote node is a dedicated scan host: keep an eighth of the cores (at
	// least one) and a quarter of the memory (at least 1 GiB) for the OS,
	// Docker daemon and the node process itself.
	return capacityReserve{cpuFraction: 0.125, minCPUCores: 1, memFraction: 0.25, minMemBytes: 1 << 30}
}

// AutoCapacity derives how many concurrent engine slots a node should be
// configured for from its reported hardware and engine envelope:
//
//	cpu   = floor((cores - reserve) * 2 / engine_cpus)
//	mem   = floor((mem_total - reserve) / engine_memory)
//	disk  = floor(disk_free / disk_per_slot)
//	slots = clamp(min(cpu, mem, disk), 1, maxAutoConcurrency)
//
// Every dimension is optional; missing telemetry is ignored. A node that
// reports no hardware at all falls back to one slot.
func AutoCapacity(hw HardwareInfo, env CapacityEnvelope, kind string) int {
	if hw.CPUCores <= 0 && hw.MemTotalBytes == 0 && hw.DiskFreeBytes == 0 {
		return 1
	}
	env = env.normalized()
	reserve := capacityReserveFor(kind)
	slots := maxAutoConcurrency

	if hw.CPUCores > 0 {
		reserved := int(math.Floor(float64(hw.CPUCores) * reserve.cpuFraction))
		if reserved < reserve.minCPUCores {
			reserved = reserve.minCPUCores
		}
		usable := hw.CPUCores - reserved
		if usable < 1 {
			usable = 1
		}
		cpuSlots := int(math.Floor(float64(usable) * cpuSlotsPerCore / env.EngineCPUs))
		if cpuSlots < 1 {
			cpuSlots = 1
		}
		slots = minInt(slots, cpuSlots)
	}

	if hw.MemTotalBytes > 0 {
		reserved := uint64(float64(hw.MemTotalBytes) * reserve.memFraction)
		if reserved < reserve.minMemBytes {
			reserved = reserve.minMemBytes
		}
		memSlots := 1
		if hw.MemTotalBytes > reserved {
			memSlots = int((hw.MemTotalBytes - reserved) / env.EngineMemoryBytes)
			if memSlots < 1 {
				memSlots = 1
			}
		}
		slots = minInt(slots, memSlots)
	}

	if hw.DiskFreeBytes > 0 {
		diskSlots := int(hw.DiskFreeBytes / env.DiskPerSlotBytes)
		if diskSlots < 1 {
			diskSlots = 1
		}
		slots = minInt(slots, diskSlots)
	}

	if slots < 1 {
		slots = 1
	}
	return slots
}

// resourceConcurrency bounds a configured ceiling by what the host can run
// right now: two engine slots per core, currently available memory in engine
// memory units, and free disk in per-slot disk units.
func resourceConcurrency(hw HardwareInfo, configured int, env CapacityEnvelope) int {
	env = env.normalized()
	limit := configured
	if hw.CPUCores > 0 {
		slots := int(math.Floor(float64(hw.CPUCores) * cpuSlotsPerCore / env.EngineCPUs))
		if slots < 1 {
			slots = 1
		}
		limit = minInt(limit, slots)
	}
	if hw.MemAvailBytes > 0 {
		slots := int(hw.MemAvailBytes / env.EngineMemoryBytes)
		if slots < 1 {
			slots = 1
		}
		limit = minInt(limit, slots)
	}
	if hw.DiskFreeBytes > 0 {
		slots := int(hw.DiskFreeBytes / env.DiskPerSlotBytes)
		if slots < 1 {
			slots = 1
		}
		limit = minInt(limit, slots)
	}
	return maxInt(1, limit)
}

// ParseEngineCPUs normalizes a docker --cpus value. Empty or invalid values
// return 0 so the envelope falls back to DefaultEngineCPUs.
func ParseEngineCPUs(raw string) float64 {
	value, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || value <= 0 || math.IsInf(value, 0) || math.IsNaN(value) {
		return 0
	}
	return value
}

// ParseByteSize normalizes a docker-style memory size such as "1g", "512m"
// or "1.5gb". Empty or invalid values return 0 so the envelope falls back to
// its default.
func ParseByteSize(raw string) uint64 {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return 0
	}
	multiplier := uint64(1)
	for _, unit := range []struct {
		suffix string
		scale  uint64
	}{
		{"kib", 1 << 10}, {"kb", 1 << 10}, {"k", 1 << 10},
		{"mib", 1 << 20}, {"mb", 1 << 20}, {"m", 1 << 20},
		{"gib", 1 << 30}, {"gb", 1 << 30}, {"g", 1 << 30},
		{"b", 1},
	} {
		if strings.HasSuffix(value, unit.suffix) {
			multiplier = unit.scale
			value = strings.TrimSpace(strings.TrimSuffix(value, unit.suffix))
			break
		}
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil || parsed <= 0 || math.IsInf(parsed, 0) || math.IsNaN(parsed) {
		return 0
	}
	bytes := parsed * float64(multiplier)
	if bytes < 1 || bytes >= float64(uint64(1)<<63) {
		return 0
	}
	return uint64(bytes)
}
