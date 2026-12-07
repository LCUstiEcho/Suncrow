//go:build windows

package linkclient

import (
	"fmt"
	"syscall"
	"unsafe"
)

type osVersionInfoExW struct {
	OSVersionInfoSize uint32
	MajorVersion      uint32
	MinorVersion      uint32
	BuildNumber       uint32
	PlatformID        uint32
	CSDVersion        [128]uint16
	SuiteMask         uint16
	ProductType       byte
	Reserved          byte
}

// OSBuild returns the Windows major.minor.build string shown in the panel.
func OSBuild() string {
	info := osVersionInfoExW{OSVersionInfoSize: uint32(unsafe.Sizeof(osVersionInfoExW{}))}
	proc := syscall.NewLazyDLL("ntdll.dll").NewProc("RtlGetVersion")
	if status, _, _ := proc.Call(uintptr(unsafe.Pointer(&info))); status != 0 {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d", info.MajorVersion, info.MinorVersion, info.BuildNumber)
}
