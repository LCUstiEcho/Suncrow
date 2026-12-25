package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan"
)

const scanArtifactMaxBytes = 64 << 20

func (s *Server) scanNodeFromRequest(w http.ResponseWriter, r *http.Request) (*scan.Node, bool) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return nil, false
	}
	token := ""
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		token = strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	}
	if token == "" {
		writeErr(w, http.StatusUnauthorized, "node token required")
		return nil, false
	}
	node, err := store.AuthenticateScanNode(token)
	switch {
	case errors.Is(err, db.ErrScanNodeRevoked):
		writeErr(w, http.StatusForbidden, "node_revoked")
		return nil, false
	case errors.Is(err, db.ErrScanNodeNotFound):
		writeErr(w, http.StatusUnauthorized, "invalid node token")
		return nil, false
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
		return nil, false
	}
	return node, true
}

// POST /api/scan-node/v1/register
func (s *Server) registerScanNode(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	token := strings.TrimSpace(r.Header.Get("X-Scan-Registration-Token"))
	if token == "" {
		writeErr(w, http.StatusUnauthorized, "registration token required")
		return
	}
	var req scan.NodeRegisterRequest
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if strings.TrimSpace(req.InstanceID) == "" {
		writeErr(w, http.StatusBadRequest, "instance_id is required")
		return
	}
	node, nodeToken, err := store.RegisterScanNode(token, req)
	if errors.Is(err, db.ErrScanRegistrationToken) {
		writeErr(w, http.StatusForbidden, "registration token is expired, used, or revoked")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"node": node, "node_token": nodeToken})
}

// POST /api/scan-node/v1/heartbeat
func (s *Server) scanNodeHeartbeat(w http.ResponseWriter, r *http.Request) {
	node, ok := s.scanNodeFromRequest(w, r)
	if !ok {
		return
	}
	var req scan.NodeHeartbeatRequest
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if strings.TrimSpace(req.InstanceID) == "" {
		writeErr(w, http.StatusBadRequest, "instance_id is required")
		return
	}
	updated, err := s.scanStore().HeartbeatScanNode(node.ID, req)
	if err != nil {
		writeScanNodeErr(w, err)
		return
	}
	commands, err := s.scanStore().ClaimScanNodeCommands(node.ID, req.InstanceID)
	if err != nil {
		writeScanNodeErr(w, err)
		return
	}
	s.enrichOneScanNode(updated)
	if commands == nil {
		commands = []scan.NodeCommand{}
	}
	response := map[string]any{"node": updated, "commands": commands}
	if node.Kind != scan.NodeKindLocal {
		if endpoint := s.scanControlPlaneAdvert(); endpoint != "" {
			response["control_plane_url"] = endpoint
		}
	}
	writeJSON(w, http.StatusOK, response)
}

// POST /api/scan-node/v1/claim
func (s *Server) scanNodeClaim(w http.ResponseWriter, r *http.Request) {
	node, ok := s.scanNodeFromRequest(w, r)
	if !ok {
		return
	}
	var req struct {
		InstanceID string `json:"instance_id"`
		Limit      int    `json:"limit"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if req.Limit <= 0 {
		req.Limit = 1
	}
	requireEgress := strings.TrimSpace(os.Getenv("SUNCROW_SCAN_REQUIRE_EGRESS")) == "1"
	claims, err := s.scanStore().ClaimScanWorkWithPolicy(node, req.InstanceID, req.Limit, requireEgress)
	if err != nil {
		writeScanNodeErr(w, err)
		return
	}
	applyLocalEngineImageAlias(node, claims, os.Getenv("SUNCROW_SCAN_LOCAL_ENGINE_IMAGE"))
	writeJSON(w, http.StatusOK, map[string]any{"claims": claims, "count": len(claims)})
}

// applyLocalEngineImageAlias lets the built-in node use the same pinned image
// through a loopback registry alias. The digest comes from the engine pack and
// is never changed here; only the registry host differs from the public address
// workers use.
func applyLocalEngineImageAlias(node *scan.Node, claims []scan.WorkClaim, alias string) {
	if node == nil || node.Kind != scan.NodeKindLocal {
		return
	}
	alias = strings.TrimSpace(alias)
	if alias == "" || strings.Contains(alias, "@") {
		return
	}
	for i := range claims {
		if claims[i].EnginePack != nil {
			claims[i].EnginePack.Image = alias
		}
	}
}

// POST /api/scan-node/v1/work/{id}/heartbeat
func (s *Server) scanNodeWorkHeartbeat(w http.ResponseWriter, r *http.Request) {
	node, ok := s.scanNodeFromRequest(w, r)
	if !ok {
		return
	}
	id, ok := scanPathID(w, r, "id", "work item")
	if !ok {
		return
	}
	var req struct {
		InstanceID string `json:"instance_id"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	item, err := s.scanStore().NodeWorkHeartbeat(node.ID, req.InstanceID, id)
	if err != nil {
		writeScanNodeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"work_item": item})
}

// POST /api/scan-node/v1/work/{id}/result
func (s *Server) scanNodeWorkResult(w http.ResponseWriter, r *http.Request) {
	node, ok := s.scanNodeFromRequest(w, r)
	if !ok {
		return
	}
	id, ok := scanPathID(w, r, "id", "work item")
	if !ok {
		return
	}
	var batch scan.ScanResultBatch
	if err := decode(w, r, &batch); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if batch.WorkItemID == 0 {
		batch.WorkItemID = id
	}
	if batch.WorkItemID != id {
		writeErr(w, http.StatusBadRequest, "work_item_id does not match the path")
		return
	}
	result, err := s.scanStore().CompleteScanWorkForNode(node.ID, batch)
	if err != nil {
		writeScanNodeErr(w, err)
		return
	}
	if len(result.AssetIDs) > 0 {
		s.notifyAssetCompletion()
		s.markExternalAssetGapRefresh(r.Context(), result.AssetIDs)
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": result})
}

// POST /api/scan-node/v1/work/{id}/artifact (multipart)
func (s *Server) scanNodeWorkArtifact(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	node, ok := s.scanNodeFromRequest(w, r)
	if !ok {
		return
	}
	id, ok := scanPathID(w, r, "id", "work item")
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, scanArtifactMaxBytes)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid multipart body: "+err.Error())
		return
	}
	epoch, _ := strconv.ParseInt(r.FormValue("lease_epoch"), 10, 64)
	instance := strings.TrimSpace(r.FormValue("node_instance_id"))
	kind := strings.TrimSpace(r.FormValue("kind"))
	if kind == "" {
		kind = "output"
	}
	lease, err := store.ValidateScanWorkLease(id, node.ID, epoch, instance)
	if err != nil {
		writeScanNodeErr(w, err)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "file is required")
		return
	}
	defer file.Close()
	contentType := normalizeScanArtifactContentType(r.FormValue("content_type"), header.Filename)
	dir := filepath.Join(s.dataDir, "scan", strconv.FormatInt(lease.JobID, 10), strconv.FormatInt(lease.RunID, 10))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	h := sha256.New()
	size, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(file, scanArtifactMaxBytes+1))
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if size > scanArtifactMaxBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "artifact exceeds 64 MiB")
		return
	}
	if size == 0 {
		writeErr(w, http.StatusBadRequest, "artifact is empty")
		return
	}
	isScreenshot := kind == "screenshot" || strings.HasPrefix(strings.ToLower(contentType), "image/")
	if isScreenshot {
		if !fileHasImageMagic(tmpName) {
			writeErr(w, http.StatusBadRequest, "artifact is not a valid image")
			return
		}
	}
	var decoded image.Image
	if isScreenshot {
		img, _, decodeErr := decodeScanImage(tmpName)
		if decodeErr == nil {
			if blank, reason := screenshotLooksBlank(img); blank {
				writeErr(w, http.StatusUnprocessableEntity, "screenshot rejected: "+reason)
				return
			}
			decoded = img
		}
	}
	sum := hex.EncodeToString(h.Sum(nil))
	// Content-addressed name: identical bytes always land on the same path, so
	// the artifact row's dedupe key and the file on disk cannot diverge.
	name := sum
	final := filepath.Join(dir, name)
	if err := os.Rename(tmpName, final); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	storagePath := final
	if rel, relErr := filepath.Rel(s.dataDir, final); relErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		// Store a data-dir-relative path so moving the deployment to a new host
		// or data directory does not break every screenshot at once.
		storagePath = rel
	}
	if decoded != nil {
		if _, thumbErr := writeScreenshotThumbnail(decoded, final); thumbErr != nil {
			// A thumbnail is an optimization. Never reject an otherwise valid
			// screenshot because the encoder failed.
			log.Printf("[scan] screenshot thumbnail %s: %v", final, thumbErr)
		}
	}
	artifact, err := store.InsertScanArtifact(id, node.ID, epoch, instance, kind, header.Filename,
		contentType, size, sum, storagePath)
	if err != nil {
		writeScanNodeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"artifact": artifact})
}

// fileHasImageMagic accepts the raster formats httpx can produce. SVG is
// deliberately excluded: browsers render it as active content.
func fileHasImageMagic(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 12)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	switch {
	case len(head) >= 8 && bytes.Equal(head[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		return true
	case len(head) >= 3 && head[0] == 0xff && head[1] == 0xd8 && head[2] == 0xff:
		return true
	case len(head) >= 6 && (bytes.Equal(head[:6], []byte("GIF87a")) || bytes.Equal(head[:6], []byte("GIF89a"))):
		return true
	case len(head) >= 12 && bytes.Equal(head[:4], []byte("RIFF")) && bytes.Equal(head[8:12], []byte("WEBP")):
		return true
	}
	return false
}

func normalizeScanArtifactContentType(raw, filename string) string {
	mediaType, _, err := mime.ParseMediaType(strings.TrimSpace(raw))
	if err == nil && mediaType != "" && mediaType != "application/octet-stream" {
		return mediaType
	}
	if ext := strings.ToLower(filepath.Ext(filename)); ext != "" {
		if inferred := mime.TypeByExtension(ext); inferred != "" {
			if mediaType, _, err := mime.ParseMediaType(inferred); err == nil {
				return mediaType
			}
		}
	}
	return "application/octet-stream"
}

func sanitizeUploadName(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	if name == "" || name == "." || name == string(filepath.Separator) {
		return "artifact.bin"
	}
	name = strings.ReplaceAll(name, "..", "_")
	if len(name) > 120 {
		name = name[len(name)-120:]
	}
	return name
}

func writeScanNodeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrScanLeaseStale):
		writeErr(w, http.StatusConflict, "stale_lease")
	case errors.Is(err, db.ErrScanWorkCancelled):
		writeErr(w, http.StatusGone, "work_cancelled")
	case errors.Is(err, db.ErrScanNodeSuperseded):
		writeErr(w, http.StatusConflict, "instance_superseded")
	case errors.Is(err, db.ErrScanNodeRevoked):
		writeErr(w, http.StatusForbidden, "node_revoked")
	case errors.Is(err, db.ErrScanNodeNotClaimable):
		writeErr(w, http.StatusConflict, "node_not_claimable")
	case errors.Is(err, db.ErrScanNodeEgressRequired):
		writeErr(w, http.StatusConflict, "egress_required")
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

// WithScanPublicURL configures the base URL written into remote scan-node
// install commands. An empty value keeps the request host as a fallback, but
// public HTTP installs are still refused.
func WithScanPublicURL(publicURL string) Option {
	return func(s *Server) {
		s.scanPublicURL = strings.TrimRight(strings.TrimSpace(publicURL), "/")
	}
}

type scanInstallContext struct {
	BaseURL          string   `json:"base_url"`
	Source           string   `json:"source"`
	Secure           bool     `json:"secure"`
	Private          bool     `json:"private"`
	InsecureOverride bool     `json:"insecure_override"`
	EngineImage      string   `json:"engine_image"`
	EngineDigest     string   `json:"engine_digest"`
	EnginePinned     bool     `json:"engine_pinned"`
	RemoteAllowed    bool     `json:"remote_allowed"`
	Warnings         []string `json:"warnings"`
}

// GET /api/scan/nodes/install-context
func (s *Server) scanNodeInstallContext(w http.ResponseWriter, r *http.Request) {
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	base, source := s.scanPublicBaseURL(r)
	scheme, host, validBase := scanBaseURLParts(base)
	secure := validBase && scheme == "https"
	private := validBase && scanHostIsPrivate(host)
	override := scanInsecureHTTPAllowed()

	image, digest := "", ""
	packs, err := store.ListScanEnginePacks()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "load engine packs: "+err.Error())
		return
	}
	image, digest = scanDefaultPack(packs)
	pinned := db.ValidImageDigest(digest)
	remoteAllowed := pinned && (secure || private || override)
	if !validBase {
		remoteAllowed = false
	}

	warnings := make([]string, 0, 4)
	if !validBase {
		warnings = append(warnings, "the configured control-plane URL is not a valid http(s) base URL")
	}
	if source == "request" {
		warnings = append(warnings, "SUNCROW_SCAN_PUBLIC_URL is not set; the command uses this request's host, which may not be reachable from the node")
	}
	if validBase && !secure && !private && !override {
		warnings = append(warnings, "a public control plane must use HTTPS; set SUNCROW_SCAN_PUBLIC_URL to the https URL")
	}
	if !pinned {
		warnings = append(warnings, "the engine image digest is not pinned by sha256; remote nodes need a published image pinned by digest")
	}
	if scanLocalOnlyImage(image) {
		warnings = append(warnings, "the engine image is a local-development image and cannot be pulled by a remote host")
	}

	writeJSON(w, http.StatusOK, scanInstallContext{
		BaseURL:          base,
		Source:           source,
		Secure:           secure,
		Private:          private,
		InsecureOverride: override,
		EngineImage:      image,
		EngineDigest:     digest,
		EnginePinned:     pinned,
		RemoteAllowed:    remoteAllowed,
		Warnings:         warnings,
	})
}

func scanDefaultPack(packs []scan.EnginePack) (string, string) {
	for _, pack := range packs {
		if pack.Enabled && db.ValidImageDigest(pack.ImageDigest) {
			return pack.Image, pack.ImageDigest
		}
	}
	for _, pack := range packs {
		if pack.Enabled {
			return pack.Image, pack.ImageDigest
		}
	}
	return "", ""
}

func scanBaseURLParts(base string) (string, string, bool) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Host == "" {
		return "", "", false
	}
	if u.User != nil {
		return "", "", false
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", "", false
	}
	return scheme, u.Hostname(), true
}

func scanHostIsPrivate(host string) bool {
	host = strings.Trim(strings.ToLower(strings.TrimSpace(host)), "[]")
	if host == "" {
		return false
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") ||
		strings.HasSuffix(host, ".lan") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
	}
	// A single-label host (for example http://suncrow:8787) is only resolvable
	// on an internal network, so treat it as private.
	return !strings.Contains(host, ".")
}

func scanLocalOnlyImage(image string) bool {
	image = strings.ToLower(strings.TrimSpace(image))
	if image == "" {
		return false
	}
	host := image
	if i := strings.Index(host, "/"); i >= 0 {
		host = host[:i]
	} else {
		host = ""
	}
	return strings.HasSuffix(image, ":local") || host == "localhost" ||
		strings.HasPrefix(host, "127.") || host == "[::1]"
}

func scanInsecureHTTPAllowed() bool {
	return strings.TrimSpace(os.Getenv("SUNCROW_SCAN_ALLOW_INSECURE_HTTP")) == "1"
}

func (s *Server) scanPublicBaseURL(r *http.Request) (string, string) {
	if s.scanPublicURL != "" {
		return s.scanPublicURL, "env"
	}
	scheme := "http"
	if r != nil {
		if r.TLS != nil {
			scheme = "https"
		} else if len(s.trustedProxies) > 0 &&
			strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
			scheme = "https"
		}
	}
	host := ""
	if r != nil {
		host = strings.TrimSpace(r.Host)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "localhost"
	}
	return scheme + "://" + host, "request"
}

// scanControlPlaneAdvert is the migration hint sent with every heartbeat. It
// is only the explicitly configured public URL: deriving it from the request
// would just echo the address the node already uses and could follow a
// reverse-proxy Host header. A public HTTP URL is advertised only when the
// operator explicitly enabled the development override.
func (s *Server) scanControlPlaneAdvert() string {
	raw := strings.TrimRight(strings.TrimSpace(s.scanPublicURL), "/")
	if raw == "" {
		return ""
	}
	scheme, host, ok := scanBaseURLParts(raw)
	if !ok {
		return ""
	}
	if scheme == "http" && !scanHostIsPrivate(host) && !scanInsecureHTTPAllowed() {
		return ""
	}
	return raw
}

// GET /api/scan-node/v1/install.sh
func (s *Server) scanNodeInstallScript(w http.ResponseWriter, r *http.Request) {
	base, _ := s.scanPublicBaseURL(r)
	scheme, host, ok := scanBaseURLParts(base)
	if !ok || (scheme != "https" && !scanHostIsPrivate(host) && !scanInsecureHTTPAllowed()) {
		writeErr(w, http.StatusForbidden, "remote scan-node install requires HTTPS; set SUNCROW_SCAN_PUBLIC_URL to the public https URL")
		return
	}
	token := strings.TrimSpace(r.Header.Get("X-Scan-Registration-Token"))
	if token == "" {
		writeErr(w, http.StatusUnauthorized, "registration token required")
		return
	}
	store := s.scanStore()
	if store == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	if err := store.ValidateRegistrationToken(token); err != nil {
		writeErr(w, http.StatusForbidden, "no registration tokens are available")
		return
	}
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	_, _ = io.WriteString(w, scanNodeInstallScriptBody)
}

const scanNodeInstallScriptBody = `#!/usr/bin/env sh
set -eu
: "${SUNCROW_SCAN_CONTROL_PLANE:?set SUNCROW_SCAN_CONTROL_PLANE, e.g. https://suncrow.example.com}"
: "${SUNCROW_SCAN_REGISTRATION_TOKEN:?set the one-time registration token}"
: "${SUNCROW_SCAN_ENGINE_IMAGE:?set the pinned scan engine image}"
: "${SUNCROW_SCAN_ENGINE_DIGEST:?set the pinned sha256 image digest}"

auto_install="${SUNCROW_SCAN_AUTO_INSTALL:-1}"
check_only="${SUNCROW_SCAN_CHECK_ONLY:-0}"
min_disk_mb="${SUNCROW_SCAN_MIN_DISK_MB:-10240}"
min_mem_mb="${SUNCROW_SCAN_MIN_MEM_MB:-1024}"
min_docker_major="${SUNCROW_SCAN_MIN_DOCKER_MAJOR:-24}"
for arg in "$@"; do
  case "$arg" in
    --check|--check-only) check_only=1 ;;
    --install-deps) auto_install=1 ;;
    --no-install-deps) auto_install=0 ;;
    *) echo "unknown argument: $arg" >&2; exit 1 ;;
  esac
done
case "$auto_install" in 0|1) ;; *) echo "SUNCROW_SCAN_AUTO_INSTALL must be 0 or 1" >&2; exit 1 ;; esac
case "$check_only" in 0|1) ;; *) echo "SUNCROW_SCAN_CHECK_ONLY must be 0 or 1" >&2; exit 1 ;; esac
case "$min_disk_mb" in ''|*[!0-9]*) echo "SUNCROW_SCAN_MIN_DISK_MB must be a number" >&2; exit 1 ;; esac
case "$min_mem_mb" in ''|*[!0-9]*) echo "SUNCROW_SCAN_MIN_MEM_MB must be a number" >&2; exit 1 ;; esac
case "$min_docker_major" in ''|*[!0-9]*) echo "SUNCROW_SCAN_MIN_DOCKER_MAJOR must be a number" >&2; exit 1 ;; esac

uid="$(id -u 2>/dev/null || echo 1)"

control_plane="${SUNCROW_SCAN_CONTROL_PLANE%/}"
allow_insecure_http="${SUNCROW_SCAN_ALLOW_INSECURE_HTTP:-0}"
control_plane_host() {
  host=${1#*://}
  host=${host%%/*}
  case "$host" in
    \[*\]:*) host=${host#\[}; host=${host%%\]:*} ;;
    \[*\]) host=${host#\[}; host=${host%\]} ;;
    *:*) host=${host%:*} ;;
  esac
  printf '%s\n' "$host" | tr 'A-Z' 'a-z'
}
case "$control_plane" in
  https://?*) ;;
  http://?*)
    if [ "$allow_insecure_http" != "1" ]; then
      cp_host="$(control_plane_host "$control_plane")"
      case "$cp_host" in
        localhost|*".localhost"|*".local"|*".internal"|*".lan") ;;
        ::1|fc*|fd*|fe80:*) ;;
        *:*) echo "SUNCROW_SCAN_CONTROL_PLANE must use https for public hosts (got $control_plane)" >&2; exit 1 ;;
        *[!0-9.]*)
          # A single-label host is only resolvable on an internal network;
          # dotted public names still require HTTPS.
          case "$cp_host" in
            *.*) echo "SUNCROW_SCAN_CONTROL_PLANE must use https for public hosts (got $control_plane)" >&2; exit 1 ;;
          esac
          ;;
        10.*|127.*|169.254.*|192.168.*|172.1[6-9].*|172.2[0-9].*|172.3[01].*) ;;
        *) echo "SUNCROW_SCAN_CONTROL_PLANE must use https for public hosts (got $control_plane)" >&2; exit 1 ;;
      esac
    fi
    ;;
  *) echo "SUNCROW_SCAN_CONTROL_PLANE must be an http(s) URL (got $control_plane)" >&2; exit 1 ;;
esac
SUNCROW_SCAN_CONTROL_PLANE="$control_plane"

digest_hex="${SUNCROW_SCAN_ENGINE_DIGEST#sha256:}"
if [ "$digest_hex" = "$SUNCROW_SCAN_ENGINE_DIGEST" ] || [ ${#digest_hex} -ne 64 ]; then
  echo "SUNCROW_SCAN_ENGINE_DIGEST must be sha256:<64 lowercase hex>" >&2
  exit 1
fi
case "$digest_hex" in
  *[!0-9a-f]*) echo "SUNCROW_SCAN_ENGINE_DIGEST must be sha256:<64 lowercase hex>" >&2; exit 1 ;;
esac

docker_socket="${SUNCROW_SCAN_DOCKER_SOCKET:-/var/run/docker.sock}"
state_dir="${SUNCROW_SCAN_STATE_DIR:-/var/lib/suncrow}"
work_root="$state_dir/work"
token_file="$state_dir/scan-node-token"
node_network="${SUNCROW_SCAN_NODE_NETWORK:-bridge}"
case "$node_network" in
  bridge|host|none) ;;
  *) echo "unsupported SUNCROW_SCAN_NODE_NETWORK: $node_network" >&2; exit 1 ;;
esac

failures=0
warnings=0
pass() { printf '[PASS] %s\n' "$*"; }
warn() { printf '[WARN] %s\n' "$*"; warnings=$((warnings + 1)); }
fail() { printf '[FAIL] %s\n' "$*" >&2; failures=$((failures + 1)); }
info() { printf '[INFO] %s\n' "$*"; }

pkg_mgr=""
detect_pkg_mgr() {
  if [ -n "$pkg_mgr" ]; then return 0; fi
  for candidate in apt-get dnf yum apk; do
    if command -v "$candidate" >/dev/null 2>&1; then
      pkg_mgr="$candidate"
      return 0
    fi
  done
  return 1
}

install_packages() {
  if ! detect_pkg_mgr; then
    fail "no supported package manager found (apt-get, dnf, yum or apk)"
    return 1
  fi
  info "installing $* with $pkg_mgr"
  case "$pkg_mgr" in
    apt-get)
      DEBIAN_FRONTEND=noninteractive apt-get update >/dev/null
      DEBIAN_FRONTEND=noninteractive apt-get install -y "$@"
      ;;
    dnf) dnf install -y "$@" ;;
    yum) yum install -y "$@" ;;
    apk) apk add --no-cache "$@" ;;
  esac
}

install_docker() {
  case "$pkg_mgr" in
    apt-get) install_packages docker.io ;;
    dnf|yum) install_packages docker || install_packages moby-engine ;;
    apk) install_packages docker ;;
    *) return 1 ;;
  esac
}

start_docker() {
  if command -v systemctl >/dev/null 2>&1; then
    systemctl enable --now docker >/dev/null 2>&1 || systemctl start docker >/dev/null 2>&1 || true
  elif command -v service >/dev/null 2>&1; then
    service docker start >/dev/null 2>&1 || true
  elif command -v rc-service >/dev/null 2>&1; then
    rc-service docker start >/dev/null 2>&1 || true
  fi
}

can_auto_install() {
  [ "$auto_install" = "1" ] && [ "$check_only" = "0" ] && [ "$uid" -eq 0 ]
}

system_ca_available() {
  [ -r /etc/ssl/certs/ca-certificates.crt ] || [ -r /etc/pki/tls/certs/ca-bundle.crt ] || [ -r /etc/ssl/cert.pem ]
}

if [ "$check_only" = "1" ]; then
  pass "check-only mode does not require root"
elif [ "$uid" -eq 0 ]; then
  pass "running as root"
else
  fail "installation must run as root; rerun with sudo"
fi

os_name="$(uname -s 2>/dev/null || echo unknown)"
case "$os_name" in
  Linux) pass "operating system is Linux" ;;
  *) fail "Suncrow scan nodes require Linux (got $os_name)" ;;
esac

base_ok=1
for cmd in uname id stat chown chmod mkdir cp sleep; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    base_ok=0
  fi
done
if [ "$base_ok" -eq 0 ]; then
  if can_auto_install; then
    info "base commands are missing; installing coreutils"
    install_packages coreutils || true
    if [ "$pkg_mgr" = "apk" ]; then
      install_packages busybox || true
    fi
  fi
  base_ok=1
  for cmd in uname id stat chown chmod mkdir cp sleep; do
    if ! command -v "$cmd" >/dev/null 2>&1; then
      fail "required command is missing: $cmd"
      base_ok=0
    fi
  done
fi
if [ "$base_ok" -eq 1 ]; then
  pass "base Linux commands are available"
fi
for cmd in df awk; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    warn "optional command is missing: $cmd (resource checks may be skipped)"
  fi
done

if command -v systemctl >/dev/null 2>&1 || command -v service >/dev/null 2>&1 || command -v rc-service >/dev/null 2>&1; then
  pass "service manager is available"
else
  warn "no supported service manager found; Docker must already be running"
fi

case "$control_plane" in
  https://*)
    if [ -n "${SUNCROW_SCAN_CA_FILE:-}" ]; then
      :
    elif system_ca_available; then
      pass "system CA bundle is available"
    elif can_auto_install; then
      info "system CA bundle is missing; installing ca-certificates"
      install_packages ca-certificates || true
      if system_ca_available; then
        pass "system CA bundle is available"
      else
        warn "system CA bundle not found; install ca-certificates or set SUNCROW_SCAN_CA_FILE"
      fi
    else
      warn "system CA bundle not found; install ca-certificates or set SUNCROW_SCAN_CA_FILE"
    fi
    ;;
esac

if command -v curl >/dev/null 2>&1; then
  pass "curl is installed"
else
  if [ "$check_only" = "1" ]; then
    fail "curl is not installed (check-only mode does not modify the host)"
  elif can_auto_install; then
    if install_packages curl && command -v curl >/dev/null 2>&1; then
      pass "curl installed"
    else
      fail "curl is not installed and automatic installation failed"
    fi
  else
    fail "curl is not installed; rerun as root with auto-install enabled or install it manually"
  fi
fi

if [ -n "${SUNCROW_SCAN_CA_FILE:-}" ]; then
  if [ -r "$SUNCROW_SCAN_CA_FILE" ]; then
    pass "CA file is readable"
  else
    fail "SUNCROW_SCAN_CA_FILE is not readable: $SUNCROW_SCAN_CA_FILE"
  fi
fi

if command -v curl >/dev/null 2>&1; then
  preflight_timeout="${SUNCROW_SCAN_PREFLIGHT_TIMEOUT:-10}"
  preflight() {
    if [ -n "${SUNCROW_SCAN_CA_FILE:-}" ]; then
      curl -fsS --max-time "$preflight_timeout" --cacert "$SUNCROW_SCAN_CA_FILE" -o /dev/null "$SUNCROW_SCAN_CONTROL_PLANE/api/health"
    else
      curl -fsS --max-time "$preflight_timeout" -o /dev/null "$SUNCROW_SCAN_CONTROL_PLANE/api/health"
    fi
  }
  set +e
  preflight
  preflight_code=$?
  set -e
  if [ "$preflight_code" -eq 0 ]; then
    pass "control plane is reachable"
  else
    case "$preflight_code" in
      6) fail "preflight: DNS lookup failed for the control-plane host" ;;
      7) fail "preflight: cannot connect to the control plane (check port 443 and firewall/NAT)" ;;
      35|60) fail "preflight: TLS handshake failed; set SUNCROW_SCAN_CA_FILE for a private CA" ;;
      22) fail "preflight: the control plane returned an HTTP error for /api/health" ;;
      *) fail "preflight: /api/health failed (curl exit $preflight_code)" ;;
    esac
  fi
fi

arch=$(uname -m)
case "$arch" in
  x86_64|amd64|aarch64|arm64) pass "architecture is $arch" ;;
  *) fail "unsupported architecture: $arch" ;;
esac

if ! command -v docker >/dev/null 2>&1; then
  if [ "$check_only" = "1" ]; then
    fail "docker is not installed (check-only mode does not modify the host)"
  elif can_auto_install; then
    if detect_pkg_mgr; then
      info "docker is missing; installing Docker Engine with $pkg_mgr"
      if ! install_docker; then
        fail "automatic Docker installation failed"
      fi
    else
      fail "no supported package manager found; install Docker Engine manually"
    fi
  else
    fail "docker is not installed; rerun as root with auto-install enabled or install Docker Engine manually"
  fi
fi

if command -v docker >/dev/null 2>&1; then
  pass "docker CLI is installed"
  if [ -S "$docker_socket" ]; then
    pass "docker socket is present at $docker_socket"
  else
    if can_auto_install; then
      info "docker socket is missing; starting Docker"
      start_docker
      attempts=0
      while [ ! -S "$docker_socket" ] && [ "$attempts" -lt 30 ]; do
        sleep 1
        attempts=$((attempts + 1))
      done
    fi
    if [ -S "$docker_socket" ]; then
      pass "docker socket is present at $docker_socket"
    else
      fail "container runtime socket is required at $docker_socket"
    fi
  fi
  if [ -S "$docker_socket" ]; then
    daemon_ready=0
    attempts=0
    while [ "$attempts" -lt 15 ]; do
      if docker info >/dev/null 2>&1; then
        daemon_ready=1
        break
      fi
      sleep 1
      attempts=$((attempts + 1))
    done
    if [ "$daemon_ready" -eq 1 ]; then
      pass "docker daemon is reachable"
      docker_version="$(docker version --format '{{.Server.Version}}' 2>/dev/null || true)"
      if [ -n "$docker_version" ]; then
        docker_major="${docker_version%%.*}"
        case "$docker_major" in
          ''|*[!0-9]*) warn "could not parse Docker version: $docker_version" ;;
          *)
            if [ "$docker_major" -lt "$min_docker_major" ]; then
              warn "Docker $docker_version is older than the recommended $min_docker_major"
            else
              pass "Docker $docker_version"
            fi
            ;;
        esac
      else
        warn "could not determine the Docker server version"
      fi
      engine_network="${SUNCROW_SCAN_DOCKER_NETWORK:-bridge}"
      if [ "$node_network" = "bridge" ] || [ "$engine_network" = "bridge" ]; then
        if docker network inspect bridge >/dev/null 2>&1; then
          pass "docker bridge network is available"
        else
          fail "docker bridge network is unavailable; check iptables/nftables and Docker networking"
        fi
      fi
      case "$engine_network" in
        bridge|host|none) pass "engine network mode is $engine_network" ;;
        *)
          if docker network inspect "$engine_network" >/dev/null 2>&1; then
            pass "engine network $engine_network is available"
          else
            fail "engine network does not exist: $engine_network"
          fi
          ;;
      esac
    else
      fail "docker daemon is not reachable; check that Docker is running and the current user can access $docker_socket"
    fi
  fi
else
  fail "docker CLI is still unavailable"
fi

state_parent="$state_dir"
while [ ! -d "$state_parent" ] && [ "$state_parent" != "/" ]; do
  state_parent=$(dirname "$state_parent")
done
free_mb="$(df -Pk "$state_parent" 2>/dev/null | awk 'NR==2 {print int($4 / 1024)}' || true)"
case "$free_mb" in
  ''|*[!0-9]*) warn "could not determine free disk space for $state_parent" ;;
  *)
    if [ "$free_mb" -lt "$min_disk_mb" ]; then
      warn "free disk space ${free_mb}MB is below the recommended ${min_disk_mb}MB"
    else
      pass "free disk space ${free_mb}MB"
    fi
    ;;
esac

mem_mb="$(awk '/MemTotal/ {print int($2 / 1024)}' /proc/meminfo 2>/dev/null || true)"
case "$mem_mb" in
  ''|*[!0-9]*) warn "could not determine available memory" ;;
  *)
    if [ "$mem_mb" -lt "$min_mem_mb" ]; then
      warn "memory ${mem_mb}MB is below the recommended ${min_mem_mb}MB"
    else
      pass "memory ${mem_mb}MB"
    fi
    ;;
esac

if [ -d "$state_dir" ]; then
  if [ -w "$state_dir" ]; then
    pass "state directory is writable"
  else
    fail "state directory is not writable: $state_dir"
  fi
else
  if [ -w "$state_parent" ]; then
    pass "state directory can be created"
  else
    fail "cannot create state directory: $state_dir"
  fi
fi

if [ "$check_only" = "1" ]; then
  if [ "$failures" -gt 0 ]; then
    echo "preflight: $failures failed, $warnings warning(s); no changes were made" >&2
    exit 1
  fi
  echo "preflight: passed with $warnings warning(s); no changes were made"
  exit 0
fi
if [ "$failures" -gt 0 ]; then
  echo "preflight: $failures failed, $warnings warning(s); installation stopped" >&2
  exit 1
fi

mkdir -p "$work_root"
chown -R 65532:65532 "$state_dir" 2>/dev/null || true
chmod 700 "$state_dir"
chmod 755 "$work_root"
if [ -f "$token_file" ]; then chmod 600 "$token_file"; fi

ca_file=""
if [ -n "${SUNCROW_SCAN_CA_FILE:-}" ]; then
  ca_file="$state_dir/ca.pem"
  cp "$SUNCROW_SCAN_CA_FILE" "$ca_file"
  chmod 644 "$ca_file"
fi

if ! docker pull "$SUNCROW_SCAN_ENGINE_IMAGE@$SUNCROW_SCAN_ENGINE_DIGEST"; then
  echo "failed to pull $SUNCROW_SCAN_ENGINE_IMAGE@$SUNCROW_SCAN_ENGINE_DIGEST; check registry credentials and CA trust" >&2
  exit 1
fi
docker rm -f suncrow-scan-node >/dev/null 2>&1 || true
set -- docker run -d --restart=unless-stopped \
  --name suncrow-scan-node \
  --network "$node_network" \
  --read-only --cap-drop=ALL --security-opt=no-new-privileges \
  --tmpfs /tmp:rw,exec,nosuid,size=256m \
  --group-add "$(stat -c '%g' "$docker_socket")" \
  -v "$docker_socket:/var/run/docker.sock" \
  -v "$state_dir:$state_dir" \
  -e HOME=/tmp -e DOCKER_CONFIG=/tmp/.docker \
  -e SUNCROW_SCAN_CONTROL_PLANE="$SUNCROW_SCAN_CONTROL_PLANE" \
  -e SUNCROW_SCAN_STATE_DIR="$state_dir" \
  -e SUNCROW_SCAN_ALLOW_INSECURE_HTTP="$allow_insecure_http" \
  -e SUNCROW_SCAN_NODE_NAME="${SUNCROW_SCAN_NODE_NAME:-}" \
  -e SUNCROW_SCAN_REGISTRATION_TOKEN="$SUNCROW_SCAN_REGISTRATION_TOKEN" \
  -e SUNCROW_SCAN_NODE_TOKEN_FILE="$token_file" \
  -e SUNCROW_SCAN_WORK_ROOT="$work_root" \
  -e SUNCROW_SCAN_ENGINE_IMAGE="$SUNCROW_SCAN_ENGINE_IMAGE" \
  -e SUNCROW_SCAN_EGRESS_PROXY="${SUNCROW_SCAN_EGRESS_PROXY:-}" \
  -e SUNCROW_SCAN_DOCKER_NETWORK="${SUNCROW_SCAN_DOCKER_NETWORK:-bridge}" \
  -e SUNCROW_SCAN_ALLOW_UNPINNED="${SUNCROW_SCAN_ALLOW_UNPINNED:-0}"
if [ -n "$ca_file" ]; then
  set -- "$@" -v "$ca_file:/etc/ssl/certs/suncrow-ca.pem:ro" -e SSL_CERT_FILE=/etc/ssl/certs/suncrow-ca.pem
fi
set -- "$@" "$SUNCROW_SCAN_ENGINE_IMAGE@$SUNCROW_SCAN_ENGINE_DIGEST"
"$@"
`
