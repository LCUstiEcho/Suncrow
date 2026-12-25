package sandbox

import (
	"context"
	"errors"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func newTaskFSTestRoot(t *testing.T) (*TaskFSStore, *TaskFSRoot, string) {
	t.Helper()
	tasksDir := filepath.Join(t.TempDir(), "tasks")
	store := NewTaskFSStore(tasksDir)
	root, err := store.Task("7", true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return store, root, tasksDir
}

func TestTaskFSRootRoundTrip(t *testing.T) {
	_, root, tasksDir := newTaskFSTestRoot(t)
	ctx := context.Background()
	if err := root.MkdirAll(ctx, "main/sub", 0o775); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile(ctx, "main/sub/a.txt", []byte("hello taskfs\n"), 0o664); err != nil {
		t.Fatal(err)
	}
	info, err := root.Stat(ctx, "main/sub/a.txt")
	if err != nil || info.Size() != int64(len("hello taskfs\n")) {
		t.Fatalf("stat = %+v, %v", info, err)
	}
	data, err := root.ReadFile(ctx, "main/sub/a.txt")
	if err != nil || string(data) != "hello taskfs\n" {
		t.Fatalf("read = %q, %v", data, err)
	}
	entries, err := root.ReadDir(ctx, "main")
	if err != nil || len(entries) != 1 || entries[0].Name() != "sub" || !entries[0].IsDir() {
		t.Fatalf("readdir = %+v, %v", entries, err)
	}
	if _, err := os.Stat(filepath.Join(tasksDir, "7", "main", "sub", "a.txt")); err != nil {
		t.Fatalf("file not visible on disk: %v", err)
	}
}

func TestTaskFSReadFileLimit(t *testing.T) {
	_, root, _ := newTaskFSTestRoot(t)
	ctx := context.Background()
	if err := root.WriteFile(ctx, "main/a.txt", []byte("12345678"), 0o664); err != nil {
		t.Fatal(err)
	}
	if data, err := root.ReadFileLimit(ctx, "main/a.txt", 8); err != nil || string(data) != "12345678" {
		t.Fatalf("at limit: data=%q err=%v", data, err)
	}
	if _, err := root.ReadFileLimit(ctx, "main/a.txt", 7); err == nil {
		t.Fatal("root read above the caller's limit must fail")
	}
}

func TestTaskFSRootRejectsTraversalAndSymlinkEscape(t *testing.T) {
	_, root, tasksDir := newTaskFSTestRoot(t)
	ctx := context.Background()
	outside := filepath.Join(filepath.Dir(tasksDir), "secret.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"../secret.txt", outside, "/etc/passwd", "main/../../secret.txt", "C:/Windows/win.ini"} {
		if _, err := root.ReadFile(ctx, p); err == nil {
			t.Errorf("ReadFile(%q) succeeded, want refusal", p)
		}
	}
	if err := root.WriteFile(ctx, "../pwn.txt", []byte("x"), 0o664); err == nil {
		t.Fatal("WriteFile traversal succeeded")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(tasksDir), "pwn.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("traversal wrote outside: %v", err)
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(tasksDir, "7", "main", "esc")
		if err := os.Symlink(outside, link); err == nil {
			if _, err := root.ReadFile(ctx, "main/esc"); err == nil {
				t.Fatal("ReadFile followed a symlink outside the task root")
			}
		}
	}
}

func TestTaskFSRootRejectsHardLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("link counts are unix-only")
	}
	_, root, tasksDir := newTaskFSTestRoot(t)
	outside := filepath.Join(filepath.Dir(tasksDir), "hard.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tasksDir, "7", "main"), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(tasksDir, "7", "main", "hard")); err != nil {
		t.Skipf("cannot create a hard link here: %v", err)
	}
	if _, err := root.ReadFile(context.Background(), "main/hard"); err == nil {
		t.Fatal("ReadFile accepted a hard link to an outside file")
	}
	if err := root.WriteFile(context.Background(), "main/hard", []byte("pwn"), 0o664); err == nil {
		t.Fatal("WriteFile accepted a hard link to an outside file")
	}
	if data, _ := os.ReadFile(outside); string(data) != "outside" {
		t.Fatalf("outside file changed: %q", data)
	}
}

func TestTaskFSClientRoundTrip(t *testing.T) {
	tasksDir := filepath.Join(t.TempDir(), "tasks")
	rs, err := NewRunnerServer("taskfs-token", "test", newFakeBackend())
	if err != nil {
		t.Fatal(err)
	}
	rs.EnableTaskFS(tasksDir)
	srv := httptest.NewServer(rs.Handler())
	defer srv.Close()

	client := NewClient(srv.URL, "taskfs-token")
	root := client.TaskFS("9")
	ctx := context.Background()
	if err := root.MkdirAll(ctx, "main/sub", 0o775); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile(ctx, "main/sub/a.txt", []byte("over the link\n"), 0o664); err != nil {
		t.Fatal(err)
	}
	data, err := root.ReadFile(ctx, "main/sub/a.txt")
	if err != nil || string(data) != "over the link\n" {
		t.Fatalf("read = %q, %v", data, err)
	}
	info, err := root.Stat(ctx, "main/sub/a.txt")
	if err != nil || info.Size() != int64(len("over the link\n")) {
		t.Fatalf("stat = %+v, %v", info, err)
	}
	entries, err := root.ReadDir(ctx, "main")
	if err != nil || len(entries) != 1 || entries[0].Name() != "sub" {
		t.Fatalf("readdir = %+v, %v", entries, err)
	}
	if _, err := root.Stat(ctx, "main/missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing stat = %v, want fs.ErrNotExist", err)
	}
	if _, err := root.ReadFile(ctx, "../secret"); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("traversal read = %v, want fs.ErrInvalid", err)
	}
	if _, err := root.ReadFileLimit(ctx, "main/sub/a.txt", 4); err == nil {
		t.Fatal("client read above the caller's limit must fail")
	}

	bad := NewClient(srv.URL, "wrong")
	if _, err := bad.TaskFS("9").ReadFile(ctx, "main/sub/a.txt"); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("wrong token = %v, want fs.ErrPermission", err)
	}
}

func TestTaskFSClientRejectsOversizeWrite(t *testing.T) {
	tasksDir := filepath.Join(t.TempDir(), "tasks")
	rs, err := NewRunnerServer("taskfs-token", "test", newFakeBackend())
	if err != nil {
		t.Fatal(err)
	}
	rs.EnableTaskFS(tasksDir)
	srv := httptest.NewServer(rs.Handler())
	defer srv.Close()
	data := make([]byte, TaskFSMaxWriteBytes+1)
	err = NewClient(srv.URL, "taskfs-token").TaskFS("1").WriteFile(context.Background(), "main/big", data, 0o664)
	if !errors.Is(err, errTaskFSTooLarge) {
		t.Fatalf("oversize write = %v, want errTaskFSTooLarge", err)
	}
}

func TestTaskFSDisabled(t *testing.T) {
	rs, err := NewRunnerServer("taskfs-token", "test", newFakeBackend())
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(rs.Handler())
	defer srv.Close()
	_, err = NewClient(srv.URL, "taskfs-token").TaskFS("1").ReadFile(context.Background(), "main/a")
	if err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("disabled taskfs = %v", err)
	}
}
