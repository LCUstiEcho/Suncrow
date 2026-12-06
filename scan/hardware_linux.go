//go:build linux

package scan

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func collectPlatformHardware(info *HardwareInfo, workDir string) {
	if kernel := strings.TrimSpace(readTextFile("/proc/sys/kernel/osrelease")); kernel != "" {
		info.Kernel = kernel
	}
	if osName := readOSName(); osName != "" {
		info.OS = osName
	}
	readCPUInfo(info)
	readLoadAverage(info)
	readMemInfo(info)
	readDiskInfo(info, workDir)
	readNetworkInterfaces(info)
}

func readTextFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

func readOSName() string {
	f, err := os.Open("/etc/os-release")
	if err != nil {
		return ""
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if value, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			return strings.Trim(value, `"`)
		}
	}
	return ""
}

func readCPUInfo(info *HardwareInfo) {
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return
	}
	defer f.Close()
	processors := 0
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		switch key {
		case "processor":
			processors++
		case "model name":
			if info.CPUModel == "" {
				info.CPUModel = value
			}
		case "cpu MHz":
			if info.CPUMHz == 0 {
				if mhz, err := strconv.ParseFloat(value, 64); err == nil {
					info.CPUMHz = mhz
				}
			}
		}
	}
	if processors > 0 {
		info.CPUCores = processors
	}
}

func readLoadAverage(info *HardwareInfo) {
	fields := strings.Fields(readTextFile("/proc/loadavg"))
	if len(fields) < 3 {
		return
	}
	if v, err := strconv.ParseFloat(fields[0], 64); err == nil {
		info.Load1 = v
	}
	if v, err := strconv.ParseFloat(fields[1], 64); err == nil {
		info.Load5 = v
	}
	if v, err := strconv.ParseFloat(fields[2], 64); err == nil {
		info.Load15 = v
	}
}

func readMemInfo(info *HardwareInfo) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch strings.TrimSuffix(fields[0], ":") {
		case "MemTotal":
			info.MemTotalBytes = value * 1024
		case "MemAvailable":
			info.MemAvailBytes = value * 1024
		}
	}
}

func readDiskInfo(info *HardwareInfo, workDir string) {
	candidates := []string{strings.TrimSpace(workDir), "/var/lib/suncrow/scan-work", "/"}
	for _, path := range candidates {
		if path == "" {
			continue
		}
		var stat unix.Statfs_t
		if err := unix.Statfs(path, &stat); err != nil {
			continue
		}
		info.DiskPath = path
		info.DiskTotalBytes = stat.Blocks * uint64(stat.Bsize)
		info.DiskFreeBytes = stat.Bavail * uint64(stat.Bsize)
		return
	}
}

func readNetworkInterfaces(info *HardwareInfo) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		entry := NetworkInterface{
			Name:      iface.Name,
			MTU:       iface.MTU,
			State:     strings.TrimSpace(readTextFile(filepath.Join("/sys/class/net", iface.Name, "operstate"))),
			SpeedMbps: readIntFile(filepath.Join("/sys/class/net", iface.Name, "speed")),
			RXBytes:   readUintFile(filepath.Join("/sys/class/net", iface.Name, "statistics/rx_bytes")),
			TXBytes:   readUintFile(filepath.Join("/sys/class/net", iface.Name, "statistics/tx_bytes")),
			Virtual:   !fileExists(filepath.Join("/sys/class/net", iface.Name, "device")),
		}
		if addrs, err := iface.Addrs(); err == nil {
			for _, addr := range addrs {
				entry.Addresses = append(entry.Addresses, addr.String())
			}
		}
		info.Interfaces = append(info.Interfaces, entry)
	}
}

func readIntFile(path string) int {
	v, err := strconv.Atoi(strings.TrimSpace(readTextFile(path)))
	if err != nil || v < 0 {
		return 0
	}
	return v
}

func readUintFile(path string) uint64 {
	v, err := strconv.ParseUint(strings.TrimSpace(readTextFile(path)), 10, 64)
	if err != nil {
		return 0
	}
	return v
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
