//go:build !windows && !linux

package main

import "errors"

func runningAsWindowsService() bool {
	return false
}

func runAgentService() error {
	return errors.New("Windows service mode is only available on Windows")
}

func installAgentService([]string) error {
	return errors.New("install-service is only available on Windows")
}

func uninstallAgentService([]string) error {
	return errors.New("uninstall-service is only available on Windows")
}
