package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// TaskFS exposes a task's workspace to the panel without giving the panel a
// second inbound port on the worker. Paths are always relative to the task root
// (<workspace-root>/<task-id>); the worker confines every operation to that root
// with os.Root, so symlinks and ".." cannot escape it.
const (
	TaskFSMaxFileBytes  = 256 << 20
	TaskFSMaxWriteBytes = 32 << 20
	TaskFSMaxDirEntries = 10000
)

var (
	errTaskFSPath       = errors.New("invalid task path")
	errTaskFSNotRegular = errors.New("not a regular file")
	errTaskFSHardLink   = errors.New("the file has other hard links")
	errTaskFSTooLarge   = errors.New("file is too large for TaskFS")
)

// TaskFS is the panel-side view of a task workspace. Implementations may be
// local (tests) or carried over the authenticated runner link.
type TaskFS interface {
	Stat(ctx context.Context, path string) (fs.FileInfo, error)
	Lstat(ctx context.Context, path string) (fs.FileInfo, error)
	ReadDir(ctx context.Context, path string) ([]fs.DirEntry, error)
	ReadFile(ctx context.Context, path string) ([]byte, error)
	WriteFile(ctx context.Context, path string, data []byte, perm fs.FileMode) error
	MkdirAll(ctx context.Context, path string, perm fs.FileMode) error
}

// TaskFSInfo is the JSON representation of fs.FileInfo. Mode carries the full
// fs.FileMode bits (type + permissions).
type TaskFSInfo struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	Mode    uint32    `json:"mode"`
	ModTime time.Time `json:"mod_time"`
}

type TaskFSEntry struct {
	Name string     `json:"name"`
	Type uint32     `json:"type"`
	Info TaskFSInfo `json:"info"`
}

type TaskFSStatResponse struct {
	Info TaskFSInfo `json:"info"`
}

type TaskFSListResponse struct {
	Entries []TaskFSEntry `json:"entries"`
}

type TaskFSWriteRequest struct {
	Path string `json:"path"`
	Perm uint32 `json:"perm"`
	Data []byte `json:"data"`
}

type TaskFSMkdirRequest struct {
	Path string `json:"path"`
	Perm uint32 `json:"perm"`
}

func taskFSInfoFromFileInfo(name string, info fs.FileInfo) TaskFSInfo {
	if name == "" {
		name = info.Name()
	}
	return TaskFSInfo{
		Name:    name,
		Size:    info.Size(),
		Mode:    uint32(info.Mode()),
		ModTime: info.ModTime(),
	}
}

type taskFSFileInfo struct {
	name    string
	size    int64
	mode    fs.FileMode
	modTime time.Time
}

func (i taskFSFileInfo) Name() string       { return i.name }
func (i taskFSFileInfo) Size() int64        { return i.size }
func (i taskFSFileInfo) Mode() fs.FileMode  { return i.mode }
func (i taskFSFileInfo) ModTime() time.Time { return i.modTime }
func (i taskFSFileInfo) IsDir() bool        { return i.mode.IsDir() }
func (i taskFSFileInfo) Sys() any           { return nil }

func (i TaskFSInfo) fileInfo() fs.FileInfo {
	name := i.Name
	if name == "" {
		name = "."
	}
	return taskFSFileInfo{name: name, size: i.Size, mode: fs.FileMode(i.Mode), modTime: i.ModTime}
}

type taskFSDirEntry struct {
	info fs.FileInfo
	typ  fs.FileMode
}

func (e taskFSDirEntry) Name() string               { return e.info.Name() }
func (e taskFSDirEntry) IsDir() bool                { return e.info.IsDir() }
func (e taskFSDirEntry) Type() fs.FileMode          { return e.typ }
func (e taskFSDirEntry) Info() (fs.FileInfo, error) { return e.info, nil }

func (e TaskFSEntry) dirEntry() fs.DirEntry {
	return taskFSDirEntry{info: e.Info.fileInfo(), typ: fs.FileMode(e.Type) & fs.ModeType}
}

// cleanTaskFSPath makes a model-supplied path relative to the task root and
// rejects absolute paths, parent traversal, NUL and Windows ADS/volume syntax.
func cleanTaskFSPath(p string) (string, error) {
	if strings.ContainsRune(p, 0) || strings.Contains(p, ":") {
		return "", errTaskFSPath
	}
	if p == "" {
		return ".", nil
	}
	p = filepath.Clean(filepath.FromSlash(p))
	if p == "." {
		return ".", nil
	}
	if filepath.IsAbs(p) || !filepath.IsLocal(p) {
		return "", errTaskFSPath
	}
	return p, nil
}

// TaskFSStore opens per-task roots below the workspace directory. The store is
// long-lived; each request gets a short-lived TaskFSRoot so Close releases the
// os.Root handle.
type TaskFSStore struct {
	tasksDir string
}

func NewTaskFSStore(tasksDir string) *TaskFSStore {
	return &TaskFSStore{tasksDir: strings.TrimSpace(tasksDir)}
}

func (s *TaskFSStore) Enabled() bool { return s != nil && s.tasksDir != "" }

func (s *TaskFSStore) Task(taskID string, create bool) (*TaskFSRoot, error) {
	if !s.Enabled() {
		return nil, errors.New("taskfs is not configured")
	}
	if err := ValidateTaskID(taskID); err != nil {
		return nil, err
	}
	dir := filepath.Join(s.tasksDir, taskID)
	if create {
		if err := os.MkdirAll(dir, 0o775); err != nil {
			return nil, err
		}
		if f, err := os.Open(dir); err == nil {
			chownTaskFSFile(f)
			_ = f.Close()
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &TaskFSRoot{root: root, dir: dir}, nil
}

// TaskFSRoot is scoped to one task directory. It implements TaskFS for local
// tests and for the runner handlers.
type TaskFSRoot struct {
	root *os.Root
	dir  string
}

func (r *TaskFSRoot) Close() error {
	if r == nil || r.root == nil {
		return nil
	}
	return r.root.Close()
}

func (r *TaskFSRoot) Stat(_ context.Context, p string) (fs.FileInfo, error) {
	rel, err := cleanTaskFSPath(p)
	if err != nil {
		return nil, err
	}
	return r.root.Stat(rel)
}

func (r *TaskFSRoot) Lstat(_ context.Context, p string) (fs.FileInfo, error) {
	rel, err := cleanTaskFSPath(p)
	if err != nil {
		return nil, err
	}
	return r.root.Lstat(rel)
}

func (r *TaskFSRoot) ReadDir(_ context.Context, p string) ([]fs.DirEntry, error) {
	rel, err := cleanTaskFSPath(p)
	if err != nil {
		return nil, err
	}
	f, err := r.root.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	if len(entries) > TaskFSMaxDirEntries {
		return nil, fmt.Errorf("%w: directory has more than %d entries", errTaskFSTooLarge, TaskFSMaxDirEntries)
	}
	out := make([]fs.DirEntry, 0, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		out = append(out, taskFSDirEntry{info: info, typ: entry.Type()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out, nil
}

func (r *TaskFSRoot) ReadFile(_ context.Context, p string) ([]byte, error) {
	return r.readFileLimit(p, TaskFSMaxFileBytes)
}

// ReadFileLimit reads one file under the task root with a caller-supplied
// ceiling (capped at TaskFSMaxFileBytes). It refuses an oversized file from its
// Stat before allocating, and never reads more than maxBytes+1 either way. The
// vision image reader uses it for its 10 MiB limit.
func (r *TaskFSRoot) ReadFileLimit(_ context.Context, p string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 || maxBytes > TaskFSMaxFileBytes {
		maxBytes = TaskFSMaxFileBytes
	}
	return r.readFileLimit(p, maxBytes)
}

func (r *TaskFSRoot) readFileLimit(p string, maxBytes int64) ([]byte, error) {
	rel, err := cleanTaskFSPath(p)
	if err != nil {
		return nil, err
	}
	f, err := r.root.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if err := checkTaskFSFile(info); err != nil {
		return nil, err
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("%w: %d bytes exceeds %d", errTaskFSTooLarge, info.Size(), maxBytes)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: file exceeds %d bytes", errTaskFSTooLarge, maxBytes)
	}
	return data, nil
}

func (r *TaskFSRoot) WriteFile(_ context.Context, p string, data []byte, perm fs.FileMode) error {
	if len(data) > TaskFSMaxWriteBytes {
		return fmt.Errorf("%w: %d bytes exceeds %d", errTaskFSTooLarge, len(data), TaskFSMaxWriteBytes)
	}
	rel, err := cleanTaskFSPath(p)
	if err != nil {
		return err
	}
	if rel == "." {
		return errTaskFSPath
	}
	perm = perm.Perm()
	if perm == 0 {
		perm = 0o664
	}
	parent := filepath.Dir(rel)
	if parent != "." {
		if err := r.root.MkdirAll(parent, 0o775); err != nil {
			return err
		}
		r.chownComponents(parent)
	}
	f, err := r.root.OpenFile(rel, os.O_WRONLY|os.O_CREATE, perm)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if err := checkTaskFSFile(info); err != nil {
		return err
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	chownTaskFSFile(f)
	return nil
}

func (r *TaskFSRoot) MkdirAll(_ context.Context, p string, perm fs.FileMode) error {
	rel, err := cleanTaskFSPath(p)
	if err != nil {
		return err
	}
	perm = perm.Perm()
	if perm == 0 {
		perm = 0o775
	}
	if err := r.root.MkdirAll(rel, perm); err != nil {
		return err
	}
	r.chownComponents(rel)
	return nil
}

func (r *TaskFSRoot) chownComponents(rel string) {
	cur := "."
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == "" || part == "." {
			continue
		}
		cur = path.Join(cur, part)
		f, err := r.root.Open(cur)
		if err != nil {
			continue
		}
		chownTaskFSFile(f)
		_ = f.Close()
	}
}

func checkTaskFSFile(info fs.FileInfo) error {
	if !info.Mode().IsRegular() {
		return errTaskFSNotRegular
	}
	if taskFSHardLinkCount(info) > 1 {
		return errTaskFSHardLink
	}
	return nil
}

func taskFSErrorStatus(err error) int {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return http.StatusNotFound
	case errors.Is(err, fs.ErrPermission):
		return http.StatusForbidden
	case errors.Is(err, errTaskFSPath), errors.Is(err, errTaskFSNotRegular),
		errors.Is(err, errTaskFSHardLink), errors.Is(err, errTaskFSTooLarge),
		errors.Is(err, ErrBadRequest), errors.Is(err, ErrNotFound):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}

func writeTaskFSError(w http.ResponseWriter, err error) {
	writeRunnerErr(w, taskFSErrorStatus(err), err.Error())
}

func (rs *RunnerServer) taskFSTask(w http.ResponseWriter, r *http.Request, create bool) (*TaskFSRoot, bool) {
	if rs.taskFS == nil || !rs.taskFS.Enabled() {
		writeRunnerErr(w, http.StatusNotFound, "taskfs is not configured on this runner")
		return nil, false
	}
	taskID := r.PathValue("id")
	if err := ValidateTaskID(taskID); err != nil {
		writeRunnerErr(w, http.StatusBadRequest, err.Error())
		return nil, false
	}
	root, err := rs.taskFS.Task(taskID, create)
	if err != nil {
		writeTaskFSError(w, err)
		return nil, false
	}
	return root, true
}

func (rs *RunnerServer) handleTaskFSStat(w http.ResponseWriter, r *http.Request) {
	root, ok := rs.taskFSTask(w, r, false)
	if !ok {
		return
	}
	defer root.Close()
	var info fs.FileInfo
	var err error
	if r.URL.Query().Get("lstat") == "1" {
		info, err = root.Lstat(r.Context(), r.URL.Query().Get("path"))
	} else {
		info, err = root.Stat(r.Context(), r.URL.Query().Get("path"))
	}
	if err != nil {
		writeTaskFSError(w, err)
		return
	}
	writeRunnerJSON(w, http.StatusOK, TaskFSStatResponse{Info: taskFSInfoFromFileInfo("", info)})
}

func (rs *RunnerServer) handleTaskFSList(w http.ResponseWriter, r *http.Request) {
	root, ok := rs.taskFSTask(w, r, false)
	if !ok {
		return
	}
	defer root.Close()
	entries, err := root.ReadDir(r.Context(), r.URL.Query().Get("path"))
	if err != nil {
		writeTaskFSError(w, err)
		return
	}
	out := make([]TaskFSEntry, 0, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			writeTaskFSError(w, err)
			return
		}
		out = append(out, TaskFSEntry{
			Name: entry.Name(),
			Type: uint32(entry.Type()),
			Info: taskFSInfoFromFileInfo(entry.Name(), info),
		})
	}
	writeRunnerJSON(w, http.StatusOK, TaskFSListResponse{Entries: out})
}

func (rs *RunnerServer) handleTaskFSRead(w http.ResponseWriter, r *http.Request) {
	root, ok := rs.taskFSTask(w, r, false)
	if !ok {
		return
	}
	defer root.Close()
	data, err := root.ReadFile(r.Context(), r.URL.Query().Get("path"))
	if err != nil {
		writeTaskFSError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", fmt.Sprint(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (rs *RunnerServer) handleTaskFSWrite(w http.ResponseWriter, r *http.Request) {
	root, ok := rs.taskFSTask(w, r, true)
	if !ok {
		return
	}
	defer root.Close()
	var req TaskFSWriteRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, TaskFSMaxWriteBytes*2))
	if err := dec.Decode(&req); err != nil {
		writeRunnerErr(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if req.Perm > 0o7777 {
		writeRunnerErr(w, http.StatusBadRequest, "invalid file mode")
		return
	}
	perm := fs.FileMode(req.Perm).Perm()
	if err := root.WriteFile(r.Context(), req.Path, req.Data, perm); err != nil {
		writeTaskFSError(w, err)
		return
	}
	writeRunnerJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (rs *RunnerServer) handleTaskFSMkdir(w http.ResponseWriter, r *http.Request) {
	root, ok := rs.taskFSTask(w, r, true)
	if !ok {
		return
	}
	defer root.Close()
	var req TaskFSMkdirRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(&req); err != nil {
		writeRunnerErr(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if req.Perm > 0o7777 {
		writeRunnerErr(w, http.StatusBadRequest, "invalid directory mode")
		return
	}
	perm := fs.FileMode(req.Perm).Perm()
	if err := root.MkdirAll(r.Context(), req.Path, perm); err != nil {
		writeTaskFSError(w, err)
		return
	}
	writeRunnerJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// TaskFSClient is the panel-side TaskFS implementation carried over the
// authenticated runner link.
type TaskFSClient struct {
	client *Client
	taskID string
}

func (c *Client) TaskFS(taskID string) *TaskFSClient {
	return &TaskFSClient{client: c, taskID: strings.TrimSpace(taskID)}
}

func (c *TaskFSClient) endpoint(op string) string {
	return "/v1/tasks/" + url.PathEscape(c.taskID) + "/fs/" + op
}

func (c *TaskFSClient) withPath(op, p string) string {
	v := url.Values{}
	v.Set("path", p)
	return c.endpoint(op) + "?" + v.Encode()
}

func mapTaskFSClientError(err error) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return fmt.Errorf("%w: %v", fs.ErrNotExist, err)
	case errors.Is(err, ErrUnauthorized):
		return fmt.Errorf("%w: %v", fs.ErrPermission, err)
	case errors.Is(err, ErrBadRequest):
		return fmt.Errorf("%w: %v", fs.ErrInvalid, err)
	default:
		return err
	}
}

func (c *TaskFSClient) Stat(ctx context.Context, p string) (fs.FileInfo, error) {
	var out TaskFSStatResponse
	err := c.client.doJSON(ctx, http.MethodGet, c.withPath("stat", p), nil, &out)
	if err != nil {
		return nil, mapTaskFSClientError(err)
	}
	return out.Info.fileInfo(), nil
}

func (c *TaskFSClient) Lstat(ctx context.Context, p string) (fs.FileInfo, error) {
	var out TaskFSStatResponse
	v := url.Values{}
	v.Set("path", p)
	v.Set("lstat", "1")
	err := c.client.doJSON(ctx, http.MethodGet, c.endpoint("stat")+"?"+v.Encode(), nil, &out)
	if err != nil {
		return nil, mapTaskFSClientError(err)
	}
	return out.Info.fileInfo(), nil
}

func (c *TaskFSClient) ReadDir(ctx context.Context, p string) ([]fs.DirEntry, error) {
	var out TaskFSListResponse
	err := c.client.doJSON(ctx, http.MethodGet, c.withPath("list", p), nil, &out)
	if err != nil {
		return nil, mapTaskFSClientError(err)
	}
	entries := make([]fs.DirEntry, 0, len(out.Entries))
	for _, entry := range out.Entries {
		entries = append(entries, entry.dirEntry())
	}
	return entries, nil
}

func (c *TaskFSClient) ReadFile(ctx context.Context, p string) ([]byte, error) {
	data, err := c.client.doBytes(ctx, http.MethodGet, c.withPath("read", p), TaskFSMaxFileBytes)
	if err != nil {
		return nil, mapTaskFSClientError(err)
	}
	return data, nil
}

// ReadFileLimit is ReadFile bounded by the caller's ceiling. The client stops
// reading at maxBytes+1 whatever the runner sends, so an oversized file cannot
// allocate more than the caller asked for on the panel side.
func (c *TaskFSClient) ReadFileLimit(ctx context.Context, p string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 || maxBytes > TaskFSMaxFileBytes {
		maxBytes = TaskFSMaxFileBytes
	}
	data, err := c.client.doBytes(ctx, http.MethodGet, c.withPath("read", p), maxBytes)
	if err != nil {
		return nil, mapTaskFSClientError(err)
	}
	return data, nil
}

func (c *TaskFSClient) WriteFile(ctx context.Context, p string, data []byte, perm fs.FileMode) error {
	if len(data) > TaskFSMaxWriteBytes {
		return fmt.Errorf("%w: %d bytes exceeds %d", errTaskFSTooLarge, len(data), TaskFSMaxWriteBytes)
	}
	req := TaskFSWriteRequest{Path: p, Perm: uint32(perm.Perm()), Data: data}
	err := c.client.doJSON(ctx, http.MethodPut, c.endpoint("write"), req, nil)
	return mapTaskFSClientError(err)
}

func (c *TaskFSClient) MkdirAll(ctx context.Context, p string, perm fs.FileMode) error {
	req := TaskFSMkdirRequest{Path: p, Perm: uint32(perm.Perm())}
	err := c.client.doJSON(ctx, http.MethodPost, c.endpoint("mkdir"), req, nil)
	return mapTaskFSClientError(err)
}

var _ TaskFS = (*TaskFSRoot)(nil)
var _ TaskFS = (*TaskFSClient)(nil)
