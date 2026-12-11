package sandbox

import (
	"strings"
	"sync"
)

// BridgeAuthPrefix starts the one-line prelude a per-task relay writes to a
// worker bridge before any proxy bytes. The worker bridge is a byte pump, so a
// prelude keeps authentication protocol-agnostic (HTTP CONNECT, plain HTTP and
// SOCKS5 all get the same check) and stops another container on the same host
// from reusing a scanned bridge port.
const BridgeAuthPrefix = "SCB1 "

// BridgeAuthMaxBytes bounds the prelude line a bridge accepts.
const BridgeAuthMaxBytes = 256

// EncodeBridgeAuth returns the wire form of a bridge credential.
func EncodeBridgeAuth(token string) []byte {
	return []byte(BridgeAuthPrefix + token + "\n")
}

// ParseBridgeAuth validates a prelude line (without its trailing newline).
func ParseBridgeAuth(line string) (string, bool) {
	line = strings.TrimSuffix(line, "\r")
	if !strings.HasPrefix(line, BridgeAuthPrefix) {
		return "", false
	}
	token := strings.TrimSpace(strings.TrimPrefix(line, BridgeAuthPrefix))
	if token == "" {
		return "", false
	}
	return token, true
}

var (
	bridgeTokenMu       sync.RWMutex
	bridgeTokenProvider func(taskID string) string
)

// SetBridgeTokenProvider installs the worker-side lookup the container backend
// uses to hand a task's relay the bridge credential. It is process-wide because
// the bridge manager and the runner backend live in the same worker process.
func SetBridgeTokenProvider(fn func(taskID string) string) {
	bridgeTokenMu.Lock()
	bridgeTokenProvider = fn
	bridgeTokenMu.Unlock()
}

// BridgeTokenForTask returns the credential the owning worker bridge expects.
func BridgeTokenForTask(taskID string) string {
	bridgeTokenMu.RLock()
	fn := bridgeTokenProvider
	bridgeTokenMu.RUnlock()
	if fn == nil {
		return ""
	}
	return fn(taskID)
}
