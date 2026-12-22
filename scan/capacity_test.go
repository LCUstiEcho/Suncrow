package scan

import "testing"

const gib = uint64(1 << 30)

func TestAutoCapacityScalesWithHardware(t *testing.T) {
	cases := []struct {
		name string
		kind string
		hw   HardwareInfo
		env  CapacityEnvelope
		want int
	}{
		{
			name: "kali-132 remote 4c/3.8GiB is memory-bound",
			kind: NodeKindRemote,
			hw:   HardwareInfo{CPUCores: 4, MemTotalBytes: 4067987456, DiskFreeBytes: 47909752832},
			want: 2,
		},
		{
			name: "tiny remote gets one slot",
			kind: NodeKindRemote,
			hw:   HardwareInfo{CPUCores: 2, MemTotalBytes: 2 * gib, DiskFreeBytes: 40 * gib},
			want: 1,
		},
		{
			name: "8c/16GiB remote scales up",
			kind: NodeKindRemote,
			hw:   HardwareInfo{CPUCores: 8, MemTotalBytes: 16 * gib, DiskFreeBytes: 100 * gib},
			want: 7,
		},
		{
			name: "16c/32GiB remote scales up",
			kind: NodeKindRemote,
			hw:   HardwareInfo{CPUCores: 16, MemTotalBytes: 32 * gib, DiskFreeBytes: 200 * gib},
			want: 14,
		},
		{
			name: "32c/128GiB remote scales up",
			kind: NodeKindRemote,
			hw:   HardwareInfo{CPUCores: 32, MemTotalBytes: 128 * gib, DiskFreeBytes: 500 * gib},
			want: 28,
		},
		{
			name: "oversized telemetry is capped",
			kind: NodeKindRemote,
			hw:   HardwareInfo{CPUCores: 128, MemTotalBytes: 512 * gib, DiskFreeBytes: 2000 * gib},
			want: maxAutoConcurrency,
		},
		{
			name: "local node shares the control-plane host",
			kind: NodeKindLocal,
			hw:   HardwareInfo{CPUCores: 4, MemTotalBytes: 7907 * 1024 * 1024, DiskFreeBytes: 28 * gib},
			want: 2,
		},
		{
			name: "local node on a larger host",
			kind: NodeKindLocal,
			hw:   HardwareInfo{CPUCores: 8, MemTotalBytes: 16 * gib, DiskFreeBytes: 100 * gib},
			want: 4,
		},
		{
			name: "engine cpu envelope changes the cpu bound",
			kind: NodeKindRemote,
			hw:   HardwareInfo{CPUCores: 16, MemTotalBytes: 32 * gib, DiskFreeBytes: 200 * gib},
			env:  CapacityEnvelope{EngineCPUs: 4},
			want: 7,
		},
		{
			name: "engine memory envelope changes the memory bound",
			kind: NodeKindRemote,
			hw:   HardwareInfo{CPUCores: 16, MemTotalBytes: 32 * gib, DiskFreeBytes: 200 * gib},
			env:  CapacityEnvelope{EngineMemoryBytes: 2 * gib},
			want: 12,
		},
		{
			name: "smaller engine cpu limit unlocks more slots",
			kind: NodeKindRemote,
			hw:   HardwareInfo{CPUCores: 4, MemTotalBytes: 4067987456, DiskFreeBytes: 47909752832},
			env:  CapacityEnvelope{EngineCPUs: 0.5},
			want: 2,
		},
		{
			name: "free disk bounds the result",
			kind: NodeKindRemote,
			hw:   HardwareInfo{CPUCores: 8, MemTotalBytes: 16 * gib, DiskFreeBytes: 6 * gib},
			want: 3,
		},
		{
			name: "one core host still gets one slot",
			kind: NodeKindRemote,
			hw:   HardwareInfo{CPUCores: 1, MemTotalBytes: 1 * gib, DiskFreeBytes: 10 * gib},
			want: 1,
		},
		{
			name: "missing telemetry falls back to one slot",
			kind: NodeKindRemote,
			hw:   HardwareInfo{},
			want: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := AutoCapacity(tc.hw, tc.env, tc.kind); got != tc.want {
				t.Fatalf("AutoCapacity = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestParseByteSizeAndEngineCPUs(t *testing.T) {
	sizes := map[string]uint64{
		"1g":          gib,
		"1.5g":        gib + gib/2,
		"1gb":         gib,
		"512m":        512 << 20,
		"1048576":     1048576,
		"1048576b":    1048576,
		"":            0,
		"0":           0,
		"not-a-limit": 0,
	}
	for raw, want := range sizes {
		if got := ParseByteSize(raw); got != want {
			t.Errorf("ParseByteSize(%q) = %d, want %d", raw, got, want)
		}
	}
	cpus := map[string]float64{"2": 2, "0.5": 0.5, "": 0, "abc": 0, "-1": 0}
	for raw, want := range cpus {
		if got := ParseEngineCPUs(raw); got != want {
			t.Errorf("ParseEngineCPUs(%q) = %v, want %v", raw, got, want)
		}
	}
}
