//go:build !windows

package agent

// OSBuild is only reported by Windows; other platforms send an empty string,
// matching the modern runner.
func OSBuild() string { return "" }
