//go:build !windows

package main

import "fmt"

func runningAsWindowsService() bool { return false }

func runAgentService() error {
	return fmt.Errorf("Windows services are only supported on Windows")
}

func installAgentService([]string) error {
	return fmt.Errorf("install-service is only supported on Windows")
}

func uninstallAgentService([]string) error {
	return fmt.Errorf("uninstall-service is only supported on Windows")
}
