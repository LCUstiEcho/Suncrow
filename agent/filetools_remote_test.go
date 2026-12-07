package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/sandbox"
)

type remoteFileFixture struct {
	base, taskDir, work string
	tools               map[string]actool.CoreTool
	tc                  *actool.ToolContext
}

func newRemoteFileFixture(t *testing.T) *remoteFileFixture {
	t.Helper()
	base := t.TempDir()
	tasksDir := filepath.Join(base, "tasks")
	taskDir := filepath.Join(tasksDir, "7")
	work := filepath.Join(taskDir, "main")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	store := sandbox.NewTaskFSStore(tasksDir)
	root, err := store.Task("7", true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	ctx := WithSandboxRunInfo(context.Background(), SandboxRunInfo{
		TaskID: "7", TaskDir: taskDir, Remote: true, Files: root,
	})
	tools := map[string]actool.CoreTool{}
	for _, tool := range defaultToolsForTask(ctx, base, 7) {
		tools[tool.Name()] = tool
	}
	return &remoteFileFixture{
		base: base, taskDir: taskDir, work: work, tools: tools,
		tc: &actool.ToolContext{WorkingDir: work},
	}
}

func (f *remoteFileFixture) call(t *testing.T, tool string, in map[string]any) actool.Result {
	t.Helper()
	raw, _ := json.Marshal(in)
	res, err := f.tools[tool].Call(context.Background(), raw, f.tc)
	if err != nil {
		t.Fatalf("%s(%s): %v", tool, raw, err)
	}
	return res
}

func TestRemoteFileToolsUseTaskFS(t *testing.T) {
	f := newRemoteFileFixture(t)
	ok := func(tool string, in map[string]any, want string) {
		t.Helper()
		res := f.call(t, tool, in)
		if res.IsError || !strings.Contains(res.Flatten(), want) {
			t.Fatalf("%s %v = %q (error %v), want %q", tool, in, res.Flatten(), res.IsError, want)
		}
	}
	ok("Write", map[string]any{"file_path": "sub/dir/new.txt", "content": "alpha beta\n"}, "Created")
	ok("Read", map[string]any{"file_path": "sub/dir/new.txt"}, "alpha beta")
	ok("Read", map[string]any{"file_path": filepath.Join(f.work, "sub", "dir", "new.txt")}, "alpha beta")
	ok("Edit", map[string]any{"file_path": "sub/dir/new.txt", "old_string": "alpha", "new_string": "gamma"}, "1 replacement")
	ok("LS", map[string]any{"path": "sub"}, "dir/")
	ok("Glob", map[string]any{"pattern": "**/*.txt"}, filepath.Join(f.work, "sub", "dir", "new.txt"))
	ok("Grep", map[string]any{"pattern": "gamma", "output_mode": "content"}, "new.txt:1:gamma beta")

	if data, err := os.ReadFile(filepath.Join(f.work, "sub", "dir", "new.txt")); err != nil || string(data) != "gamma beta\n" {
		t.Fatalf("remote file not on the task workspace: %q %v", data, err)
	}
}

func TestRemoteFileToolsRefuseOutsidePaths(t *testing.T) {
	f := newRemoteFileFixture(t)
	outside := filepath.Join(f.base, "secret.txt")
	if err := os.WriteFile(outside, []byte(confinedSecret), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, in := range []map[string]any{
		{"file_path": outside},
		{"file_path": "../secret.txt"},
		{"file_path": "../../secret.txt"},
		{"file_path": "/etc/passwd"},
	} {
		res := f.call(t, "Read", in)
		if !res.IsError || strings.Contains(res.Flatten(), confinedSecret) {
			t.Errorf("Read %v = %q (error %v), want refusal", in, res.Flatten(), res.IsError)
		}
	}
}

func TestRemoteFileToolsFailClosedWithoutTaskFS(t *testing.T) {
	base := t.TempDir()
	taskDir := filepath.Join(base, "tasks", "8")
	work := filepath.Join(taskDir, "main")
	ctx := WithSandboxRunInfo(context.Background(), SandboxRunInfo{
		TaskID: "8", TaskDir: taskDir, Remote: true,
	})
	var write actool.CoreTool
	for _, tool := range defaultToolsForTask(ctx, base, 8) {
		if tool.Name() == "Write" {
			write = tool
			break
		}
	}
	if write == nil {
		t.Fatal("Write tool missing")
	}
	raw, _ := json.Marshal(map[string]any{"file_path": "pwn.txt", "content": "x"})
	res, err := write.Call(context.Background(), raw, &actool.ToolContext{WorkingDir: work})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(res.Flatten(), "no TaskFS") {
		t.Fatalf("Write without TaskFS = %q (error %v), want fail closed", res.Flatten(), res.IsError)
	}
	if _, err := os.Stat(filepath.Join(work, "pwn.txt")); !os.IsNotExist(err) {
		t.Fatalf("file tool fell back to the panel workspace: %v", err)
	}
}

func TestRemoteIngestBbotUsesTaskFS(t *testing.T) {
	base := t.TempDir()
	tasksDir := filepath.Join(base, "tasks")
	taskDir := filepath.Join(tasksDir, "1")
	runDir := filepath.Join(taskDir, "i7")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	store := sandbox.NewTaskFSStore(tasksDir)
	root, err := store.Task("1", true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	ctx := WithSandboxRunInfo(context.Background(), SandboxRunInfo{
		TaskID: "1", TaskDir: taskDir, Remote: true, Files: root,
	})
	line := `{"type":"FINDING","host":"in.example.com","scope_distance":0}` + "\nnot json\n"
	if err := root.WriteFile(ctx, "i7/output.json", []byte(line), 0o664); err != nil {
		t.Fatal(err)
	}
	tsx := NewToolSet(&db.ExplorationStore{}, "worker-1")
	tsx.SetAssetStore(&db.AssetStore{}, nil)
	tsx.SetWorkBase(base)
	in, _ := json.Marshal(map[string]string{"path": "output.json"})
	res, err := tsx.ingestBbot().Call(ctx, in, &actool.ToolContext{WorkingDir: runDir})
	if err != nil || res.IsError {
		t.Fatalf("remote ingest_bbot = %q, %v", res.Flatten(), err)
	}
	var out struct {
		InScopeNotAsset int `json:"in_scope_not_asset"`
		SkippedLines    int `json:"skipped_lines"`
	}
	if err := json.Unmarshal([]byte(res.Flatten()), &out); err != nil {
		t.Fatal(err)
	}
	if out.InScopeNotAsset != 1 || out.SkippedLines != 1 {
		t.Fatalf("remote ingest_bbot result = %s", res.Flatten())
	}

	noFS := WithSandboxRunInfo(context.Background(), SandboxRunInfo{
		TaskID: "1", TaskDir: taskDir, Remote: true,
	})
	res, err = tsx.ingestBbot().Call(noFS, in, &actool.ToolContext{WorkingDir: runDir})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(res.Flatten(), "no TaskFS") {
		t.Fatalf("remote ingest_bbot without TaskFS = %q, want fail closed", res.Flatten())
	}
}
