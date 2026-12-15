package postex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

type FileRequest struct {
	SessionID      int64
	TaskID         int64
	Action         string
	Path           string
	NewPath        string
	ArtifactID     int64
	Reason         string
	ActorID        string
	ActorUserID    *int64
	IdempotencyKey string
	Source         string
	AgentKey       string
}

type canonicalFileRequest struct {
	Action     string `json:"action"`
	TaskID     int64  `json:"task_id"`
	Path       string `json:"path"`
	NewPath    string `json:"new_path,omitempty"`
	ArtifactID int64  `json:"artifact_id,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
	SizeBytes  int64  `json:"size_bytes,omitempty"`
}

var ErrArtifactRequired = errors.New("artifact_id is required for this file action")

// FileOp validates, classifies and inserts a WebShell file action. Actual I/O
// happens in ExecuteAction, after approval and a second authorization check.
func (s *Service) FileOp(ctx context.Context, req FileRequest) (*db.PostexAction, error) {
	cfg, err := s.config(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.IdempotencyKey) == "" {
		return nil, ErrIdempotencyRequired
	}
	switch req.Action {
	case "file_list", "file_read", "file_write", "file_delete", "file_mkdir", "file_rename", "upload", "download":
	default:
		return nil, fmt.Errorf("%w: unsupported file action", ErrInvalidRequest)
	}
	if strings.TrimSpace(req.Path) == "" {
		if req.Action == "file_list" {
			req.Path = "."
		} else {
			return nil, fmt.Errorf("%w: path is required", ErrInvalidRequest)
		}
	}
	if req.Action == "file_rename" && strings.TrimSpace(req.NewPath) == "" {
		return nil, fmt.Errorf("%w: new_path is required", ErrInvalidRequest)
	}
	session, err := s.DB.GetPostexSession(ctx, req.SessionID)
	if err != nil {
		return nil, err
	}
	conn, host, port, err := s.loadWebShellConnection(ctx, session)
	if err != nil {
		if session != nil && session.Kind == "c2" {
			return nil, ErrC2NotConfigured
		}
		return nil, err
	}
	if conn.Transport != "direct" {
		return nil, ErrTaskEgressUnavailable
	}
	if conn.Status != "online" {
		return nil, fmt.Errorf("%w: connection is %s; probe it first", ErrSessionNotExecutable, conn.Status)
	}
	if session.CompanyID != conn.CompanyID || session.AssetID == nil || *session.AssetID != derefID(conn.AssetID) {
		return nil, ErrTargetMismatch
	}
	if err := s.checkTaskAndIdentity(ctx, req.TaskID, conn.CompanyID, *conn.AssetID, host, port, conn.AllowUnlistedPort); err != nil {
		return nil, err
	}
	if err := s.preflight(ctx, req.TaskID, conn.URL); err != nil {
		return nil, err
	}
	var artifact *db.PostexArtifact
	if req.Action == "file_write" || req.Action == "upload" {
		if req.ArtifactID <= 0 {
			return nil, ErrArtifactRequired
		}
		artifact, err = s.DB.GetPostexArtifact(ctx, req.ArtifactID)
		if err != nil {
			return nil, err
		}
		if artifact.DeletedAt != nil || artifact.CompanyID != conn.CompanyID || artifact.SessionID != session.ID {
			return nil, fmt.Errorf("%w: artifact does not belong to this session", ErrInvalidRequest)
		}
	}
	risk := FileRisk(req.Action)
	status := "queued"
	if risk.RequiresApproval() {
		status = "awaiting_approval"
	}
	auth, err := s.DB.ResolveActiveAuthorization(ctx, conn.CompanyID, host)
	if err != nil {
		return nil, err
	}
	taskName, err := s.taskName(ctx, req.TaskID)
	if err != nil {
		return nil, err
	}
	canonical := canonicalFileRequest{Action: req.Action, TaskID: req.TaskID, Path: req.Path, NewPath: req.NewPath}
	if artifact != nil {
		canonical.ArtifactID = artifact.ID
		canonical.SHA256 = artifact.SHA256
		canonical.SizeBytes = artifact.SizeBytes
	}
	raw, err := json.Marshal(canonical)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	source := strings.TrimSpace(req.Source)
	if source == "" {
		source = "human"
	}
	request := map[string]any{
		"reason":   strings.TrimSpace(req.Reason),
		"path":     req.Path,
		"new_path": req.NewPath,
	}
	if artifact != nil {
		request["artifact_id"] = artifact.ID
		request["artifact_sha256"] = artifact.SHA256
		request["artifact_bytes"] = artifact.SizeBytes
	}
	action, err := s.DB.InsertPostexAction(ctx, db.PostexActionInput{
		SessionID:           session.ID,
		CompanyID:           conn.CompanyID,
		AssetID:             *conn.AssetID,
		AuthorizationID:     auth.ID,
		AuthorizationRef:    auth.AuthorizationRef,
		AuthorizationEndsAt: &auth.EndsAt,
		CompanyName:         session.CompanyName,
		AssetLabel:          session.AssetLabel,
		AttributionMethod:   session.AttributionMethod,
		AttributionNote:     session.AttributionNote,
		AttributedBy:        session.AttributedBy,
		AttributedByUserID:  session.AttributedByUserID,
		AttributionRevision: session.AttributionRevision,
		TargetHostSource:    "url",
		TaskID:              req.TaskID,
		TaskName:            taskName,
		TargetHost:          host,
		TargetPort:          port,
		NetworkPath:         "direct",
		Action:              req.Action,
		RiskTier:            risk.Tier,
		RiskReason:          risk.Reason,
		ClassifierVersion:   ClassifierVersion,
		Source:              source,
		ActorID:             req.ActorID,
		ActorUserID:         req.ActorUserID,
		AgentKey:            req.AgentKey,
		Status:              status,
		CWDSnapshot:         conn.CWD,
		Request:             request,
		IdempotencyKey:      req.IdempotencyKey,
		RequestSHA256:       hex.EncodeToString(sum[:]),
		PolicyEpoch:         cfg.PolicyEpoch,
	})
	if err != nil {
		return nil, err
	}
	if artifact != nil {
		_ = s.DB.AttachPostexArtifactToAction(ctx, artifact.ID, action.ID)
	}
	if status == "awaiting_approval" {
		if err := s.applyApproval(ctx, action, risk, "access_"+req.Action, fileSummary(req.Action, host, req.Path)); err != nil {
			return nil, err
		}
		return s.DB.GetPostexAction(ctx, action.ID)
	}
	return action, nil
}

func fileSummary(action, host, path string) string {
	return fmt.Sprintf("%s on %s (%s)", action, host, path)
}

func (s *Service) executeFileAction(ctx context.Context, action *db.PostexAction, session *db.PostexSession, conn *db.WebShellConnection, rt *Runtime) error {
	targetOS := conn.TargetOS
	if targetOS == "" || targetOS == "auto" {
		targetOS = session.OS
	}
	if targetOS != "windows" && targetOS != "linux" {
		return s.finishFileFailure(ctx, action, errors.New("target_os is not resolved; probe the connection first"))
	}
	run := func(command string) (ExecResult, error) {
		return s.WebShell.Exec(s.targetContext(ctx, derefID(action.TaskID)), conn, rt, command, s.dial())
	}
	started := time.Now()
	switch action.Action {
	case "file_list", "file_read", "file_mkdir", "file_delete", "file_rename":
		var command string
		reqPath := requestString(action.Request, "path")
		switch action.Action {
		case "file_list":
			command = fileListCommand(targetOS, reqPath)
		case "file_read":
			command = fileReadCommand(targetOS, reqPath)
		case "file_mkdir":
			command = fileMkdirCommand(targetOS, reqPath)
		case "file_delete":
			command = fileDeleteCommand(targetOS, reqPath)
		case "file_rename":
			command = fileRenameCommand(targetOS, reqPath, requestString(action.Request, "new_path"))
		}
		res, err := run(command)
		if err != nil {
			return s.finishFileFailure(ctx, action, err)
		}
		if action.Action == "file_read" && s.Artifacts != nil {
			artifact, err := s.Artifacts.PutEvidence(ctx, action.CompanyID, action.SessionID, "output",
				targetBaseName(reqPath), "text/plain; charset=utf-8", strings.NewReader(res.Output))
			if err != nil {
				return s.finishFileFailure(ctx, action, err)
			}
			_ = s.DB.AttachPostexArtifactToAction(ctx, artifact.ID, action.ID)
		}
		return s.finishFileSuccess(ctx, action, res.Preview(), res.OutputSHA256, res.Bytes, res.Truncated, "", time.Since(started).Milliseconds())
	case "file_write", "upload":
		artifactID, _ := numericJSON(action.Request["artifact_id"])
		if artifactID <= 0 || s.Artifacts == nil {
			return s.finishFileFailure(ctx, action, ErrArtifactRequired)
		}
		artifact, err := s.DB.GetPostexArtifact(ctx, artifactID)
		if err != nil {
			return s.finishFileFailure(ctx, action, err)
		}
		content, err := s.Artifacts.ReadAll(ctx, artifact)
		if err != nil {
			return s.finishFileFailure(ctx, action, err)
		}
		reqPath := requestString(action.Request, "path")
		temp := writeTempPath(reqPath, action.ID)
		size := uploadChunkSize(targetOS)
		for offset, first := 0, true; offset < len(content); offset, first = offset+size, false {
			end := offset + size
			if end > len(content) {
				end = len(content)
			}
			if _, err := run(writeChunkCommand(targetOS, temp, content[offset:end], first)); err != nil {
				return s.finishFileFailure(ctx, action, err)
			}
		}
		if len(content) == 0 {
			if _, err := run(writeChunkCommand(targetOS, temp, nil, true)); err != nil {
				return s.finishFileFailure(ctx, action, err)
			}
		}
		if _, err := run(finalizeWriteCommand(targetOS, temp, reqPath)); err != nil {
			return s.finishFileFailure(ctx, action, err)
		}
		return s.finishFileSuccess(ctx, action, fmt.Sprintf("wrote %d bytes to %s", len(content), reqPath), artifact.SHA256, int64(len(content)), false, "", time.Since(started).Milliseconds())
	case "download":
		maxSize := int64(MaxArtifactBytes)
		reqPath := requestString(action.Request, "path")
		res, err := run(fileSizeCommand(targetOS, reqPath))
		if err != nil {
			return s.finishFileFailure(ctx, action, err)
		}
		n, err := parseFileSize(res.Output)
		if err != nil {
			return s.finishFileFailure(ctx, action, err)
		}
		if n > maxSize {
			return s.finishFileFailure(ctx, action, fmt.Errorf("file is %d bytes; limit is %d", n, maxSize))
		}
		var data []byte
		for offset := int64(0); offset < n; offset += int64(downloadChunkBytes) {
			chunk, err := run(downloadChunkCommand(targetOS, reqPath, offset, downloadChunkBytes))
			if err != nil {
				return s.finishFileFailure(ctx, action, err)
			}
			decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(chunk.Output))
			if err != nil {
				return s.finishFileFailure(ctx, action, fmt.Errorf("download chunk decode: %w", err))
			}
			data = append(data, decoded...)
		}
		if int64(len(data)) != n {
			return s.finishFileFailure(ctx, action, fmt.Errorf("download size mismatch: got %d, want %d", len(data), n))
		}
		sum := sha256.Sum256(data)
		sha := hex.EncodeToString(sum[:])
		if s.Artifacts == nil {
			return s.finishFileFailure(ctx, action, errors.New("artifact store is not configured"))
		}
		artifact, err := s.Artifacts.PutEvidence(ctx, action.CompanyID, action.SessionID, "download",
			targetBaseName(reqPath), "application/octet-stream", bytes.NewReader(data))
		if err != nil {
			return s.finishFileFailure(ctx, action, err)
		}
		_ = s.DB.AttachPostexArtifactToAction(ctx, artifact.ID, action.ID)
		return s.finishFileSuccess(ctx, action, fmt.Sprintf("downloaded %d bytes from %s", n, reqPath), sha, n, false, "", time.Since(started).Milliseconds())
	default:
		return s.finishFileFailure(ctx, action, fmt.Errorf("unsupported file action %s", action.Action))
	}
}

func (s *Service) finishFileFailure(ctx context.Context, action *db.PostexAction, err error) error {
	status := "failed"
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		status = "unknown"
	}
	doneCtx := context.WithoutCancel(ctx)
	_ = s.DB.FinishPostexAction(doneCtx, action.ID, status, nil, "", "", 0, false, redact(err.Error()), 0)
	_ = s.DB.FinishClosingSession(doneCtx, action.SessionID)
	return err
}

func (s *Service) finishFileSuccess(ctx context.Context, action *db.PostexAction, preview, sha string, size int64, truncated bool, errText string, durationMS int64) error {
	if len(preview) > maxPreviewBytes {
		preview = preview[:maxPreviewBytes]
		truncated = true
	}
	err := s.DB.FinishPostexAction(ctx, action.ID, "success", nil, preview, sha, size, truncated, errText, durationMS)
	_ = s.DB.FinishClosingSession(ctx, action.SessionID)
	return err
}

func numericJSON(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case int64:
		return n, true
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	case string:
		i, err := strconv.ParseInt(n, 10, 64)
		return i, err == nil
	default:
		return 0, false
	}
}

func parseFileSize(out string) (int64, error) {
	for _, field := range strings.Fields(out) {
		if n, err := strconv.ParseInt(field, 10, 64); err == nil && n >= 0 {
			return n, nil
		}
	}
	return 0, errors.New("could not parse file size")
}

func requestString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, _ := m[key].(string)
	return v
}

func targetBaseName(p string) string {
	p = strings.ReplaceAll(p, `\`, "/")
	return path.Base(p)
}
