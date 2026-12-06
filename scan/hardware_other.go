//go:build !linux

package scan

func collectPlatformHardware(_ *HardwareInfo, _ string) {}
