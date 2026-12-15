package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/link"
)

// agentBinaryDirs is ordered: an explicit SUNCROW_AGENT_BINARY_DIR wins, then
// the container layout (<exe>/bin/agents), then the source-checkout defaults.
func (s *Server) agentBinaryDirs() []string {
	var dirs []string
	if dir := strings.TrimSpace(s.agentBinaryDir); dir != "" {
		dirs = append(dirs, dir)
	}
	if exe, err := os.Executable(); err == nil {
		base := filepath.Dir(exe)
		dirs = append(dirs, filepath.Join(base, "bin", "agents"), filepath.Join(base, "agents"))
	}
	dirs = append(dirs, filepath.Join("bin", "agents"), filepath.Join("dist", "agents"))

	seen := map[string]bool{}
	out := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		out = append(out, dir)
	}
	return out
}

func agentBinaryFilename(channel, goos, goarch string) (string, bool) {
	if channel != "modern" && channel != "legacy" {
		return "", false
	}
	if goos != "linux" && goos != "windows" {
		return "", false
	}
	if goarch != "amd64" && goarch != "arm64" {
		return "", false
	}
	base := "suncrow-runner"
	if channel == "legacy" {
		base = "suncrow-runner-legacy"
	}
	ext := ""
	if goos == "windows" {
		ext = ".exe"
	}
	return fmt.Sprintf("%s-%s-%s%s", base, goos, goarch, ext), true
}

// findAgentBinary resolves the on-disk path for a download request.
func (s *Server) findAgentBinary(channel, goos, goarch string) (string, bool) {
	name, ok := agentBinaryFilename(channel, goos, goarch)
	if !ok {
		return "", false
	}
	base := "suncrow-runner"
	packagePrefix := "suncrow"
	if channel == "legacy" {
		base = "suncrow-runner-legacy"
		packagePrefix = "suncrow-legacy"
	}
	ext := ""
	if goos == "windows" {
		ext = ".exe"
	}
	for _, dir := range s.agentBinaryDirs() {
		candidates := []string{
			filepath.Join(dir, name),
			// Release layout: dist/suncrow-<os>-<arch>/suncrow-runner[.exe]
			filepath.Join(dir, fmt.Sprintf("%s-%s-%s", packagePrefix, goos, goarch), base+ext),
		}
		for _, path := range candidates {
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				return path, true
			}
		}
	}
	return "", false
}

func agentBinarySHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// proxyAgentDownload serves the proxy-agent binary to an operator's host. The
// enrollment token is the bearer credential: it is short-lived, single-use for
// enrollment, and only its hash is stored. Serving the binary here means the
// install command no longer assumes the operator already copied a file.
func (s *Server) proxyAgentDownload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if !strings.HasPrefix(token, "sc_enroll_") || len(token) < 32 {
		writeErr(w, http.StatusForbidden, "invalid enrollment token")
		return
	}
	store := s.proxyNodeStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if _, err := store.PendingEnrollment(ctx, link.TokenHash(token)); err != nil {
		writeErr(w, http.StatusForbidden, "invalid or expired enrollment token")
		return
	}
	channel, goos, goarch := r.PathValue("channel"), r.PathValue("os"), r.PathValue("arch")
	path, ok := s.findAgentBinary(channel, goos, goarch)
	if !ok {
		writeErr(w, http.StatusNotFound, "agent binary is not available for this channel/platform")
		return
	}
	f, err := os.Open(path)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "open agent binary failed")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "stat agent binary failed")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(path)))
	if sum, err := agentBinarySHA256(path); err == nil {
		w.Header().Set("X-Checksum-Sha256", sum)
	}
	http.ServeContent(w, r, filepath.Base(path), info.ModTime(), f)
}

// proxyAgentInstallScript serves the complete one-click installer for a
// pending enrollment token. The operator only copies a short command; all
// runtime flags stay on the server and never clutter the install dialog.
func (s *Server) proxyAgentInstallScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	osName := strings.ToLower(strings.TrimSpace(r.PathValue("os")))
	if osName != "linux" && osName != "windows" {
		writeErr(w, http.StatusNotFound, "unsupported agent platform")
		return
	}
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if !strings.HasPrefix(token, "sc_enroll_") || len(token) < 32 {
		writeErr(w, http.StatusForbidden, "invalid enrollment token")
		return
	}
	store := s.proxyNodeStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	enrollment, err := store.PendingEnrollment(ctx, link.TokenHash(token))
	if err != nil {
		writeErr(w, http.StatusForbidden, "invalid or expired enrollment token")
		return
	}
	ca, err := s.ensureAgentCA()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "agent-link CA unavailable")
		return
	}
	commands := buildProxyEnrollmentCommands(s.proxyEnrollmentCommandInput(r, enrollment, token, ca))
	script := commands.OneClickLinux
	contentType := "text/x-shellscript; charset=utf-8"
	if osName == "windows" {
		script = commands.OneClickWindows
		contentType = "text/plain; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.WriteString(w, script+"\n")
}

// panelBaseURL derives the browser-facing panel origin from the enrollment
// request. It is used only for downloading the agent binary; enrollment itself
// still goes to the mTLS agent listener.
func panelBaseURL(r *http.Request) string {
	if r == nil {
		return ""
	}
	scheme := "https"
	if r.TLS == nil {
		scheme = "http"
	}
	if proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]); proto == "https" || proto == "http" {
		scheme = proto
	}
	host := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0])
	if host == "" {
		host = strings.TrimSpace(r.Host)
	}
	if host == "" {
		return ""
	}
	return scheme + "://" + host
}
