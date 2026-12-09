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
	"net/http"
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
	writeJSON(w, http.StatusOK, map[string]any{"node": updated, "commands": commands})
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
	writeJSON(w, http.StatusOK, map[string]any{"claims": claims, "count": len(claims)})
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

// GET /api/scan-node/v1/install.sh
func (s *Server) scanNodeInstallScript(w http.ResponseWriter, r *http.Request) {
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

command -v docker >/dev/null 2>&1 || { echo "docker is required" >&2; exit 1; }
docker_socket="${SUNCROW_SCAN_DOCKER_SOCKET:-/var/run/docker.sock}"
[ -S "$docker_socket" ] || { echo "container runtime socket is required at $docker_socket" >&2; exit 1; }
arch=$(uname -m)
case "$arch" in x86_64|amd64|aarch64|arm64) ;; *) echo "unsupported architecture: $arch" >&2; exit 1;; esac

state_dir="${SUNCROW_SCAN_STATE_DIR:-/var/lib/suncrow}"
work_root="$state_dir/work"
token_file="$state_dir/scan-node-token"
node_network="${SUNCROW_SCAN_NODE_NETWORK:-bridge}"
case "$node_network" in
  bridge|host|none) ;;
  *) echo "unsupported SUNCROW_SCAN_NODE_NETWORK: $node_network" >&2; exit 1 ;;
esac
mkdir -p "$work_root"
chown -R 65532:65532 "$state_dir" 2>/dev/null || true
chmod 700 "$state_dir"
chmod 755 "$work_root"
if [ -f "$token_file" ]; then chmod 600 "$token_file"; fi

docker pull "$SUNCROW_SCAN_ENGINE_IMAGE@$SUNCROW_SCAN_ENGINE_DIGEST"
docker rm -f suncrow-scan-node >/dev/null 2>&1 || true
docker run -d --restart=unless-stopped \
  --name suncrow-scan-node \
  --network "$node_network" \
  --read-only --cap-drop=ALL --security-opt=no-new-privileges \
  --tmpfs /tmp:rw,exec,nosuid,size=256m \
  --group-add "$(stat -c '%g' "$docker_socket")" \
  -v "$docker_socket:/var/run/docker.sock" \
  -v "$state_dir:$state_dir" \
  -e HOME=/tmp -e DOCKER_CONFIG=/tmp/.docker \
  -e SUNCROW_SCAN_CONTROL_PLANE="$SUNCROW_SCAN_CONTROL_PLANE" \
  -e SUNCROW_SCAN_NODE_NAME="${SUNCROW_SCAN_NODE_NAME:-}" \
  -e SUNCROW_SCAN_REGISTRATION_TOKEN="$SUNCROW_SCAN_REGISTRATION_TOKEN" \
  -e SUNCROW_SCAN_NODE_TOKEN_FILE="$token_file" \
  -e SUNCROW_SCAN_WORK_ROOT="$work_root" \
  -e SUNCROW_SCAN_ENGINE_IMAGE="$SUNCROW_SCAN_ENGINE_IMAGE" \
  -e SUNCROW_SCAN_EGRESS_PROXY="${SUNCROW_SCAN_EGRESS_PROXY:-}" \
  -e SUNCROW_SCAN_DOCKER_NETWORK="${SUNCROW_SCAN_DOCKER_NETWORK:-bridge}" \
  -e SUNCROW_SCAN_ALLOW_UNPINNED="${SUNCROW_SCAN_ALLOW_UNPINNED:-0}" \
  "$SUNCROW_SCAN_ENGINE_IMAGE@$SUNCROW_SCAN_ENGINE_DIGEST"
`
