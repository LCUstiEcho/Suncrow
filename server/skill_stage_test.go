package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Autumn-27/norma/skill"
	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/sandbox"
)

func writeSkillFixture(t *testing.T, root string) string {
	t.Helper()
	src := filepath.Join(root, "panel-skills", "api-recon")
	for _, dir := range []string{"scripts", "references", "wordlists"} {
		if err := os.MkdirAll(filepath.Join(src, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{
		"SKILL.md":                      "skill instructions\n",
		"scripts/probe.sh":              "#!/bin/sh\nprintf probe-ok\n",
		"references/checklist.md":       "checklist\n",
		"wordlists/api.txt":             "admin\napi\n",
	} {
		if err := os.WriteFile(filepath.Join(src, filepath.FromSlash(name)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return src
}

func TestStageSkillAttachmentsInWorkerRunDir(t *testing.T) {
	root := t.TempDir()
	src := writeSkillFixture(t, root)
	taskDir := filepath.Join(root, "tasks", "42")
	runDir := filepath.Join(taskDir, "i7")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	reg := skill.NewRegistry()
	reg.Add(skill.Skill{Name: "api-recon", Dir: src, Instructions: "use ${SKILL_DIR}"})
	ctx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: 42, IntentID: 7, AgentKey: "worker"})
	ctx = agent.WithSandboxRunInfo(ctx, agent.SandboxRunInfo{TaskID: "42", TaskDir: taskDir})

	staged, err := stageSkillAttachments(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := staged.Get("api-recon")
	if !ok {
		t.Fatal("staged registry missing the skill")
	}
	if got.Dir != ".skills/api-recon" {
		t.Fatalf("Base directory = %q, want .skills/api-recon", got.Dir)
	}
	probe := filepath.Join(runDir, ".skills", "api-recon", "scripts", "probe.sh")
	if body, err := os.ReadFile(probe); err != nil || string(body) != "#!/bin/sh\nprintf probe-ok\n" {
		t.Fatalf("staged script = %q, err=%v", body, err)
	}
	if fi, err := os.Stat(probe); err != nil || fi.Mode().Perm()&0o222 != 0 {
		t.Fatalf("staged file should be read-only, mode=%v err=%v", fi.Mode().Perm(), err)
	}
	if _, err := os.Stat(filepath.Join(taskDir, ".skills", "api-recon")); !os.IsNotExist(err) {
		t.Fatalf("attachments leaked outside the worker run dir: %v", err)
	}
}

func TestStageSkillAttachmentsInRetestDir(t *testing.T) {
	root := t.TempDir()
	src := writeSkillFixture(t, root)
	taskDir := filepath.Join(root, "tasks", "retest-9")
	if err := os.MkdirAll(taskDir, 0o755); err != nil {
		t.Fatal(err)
	}
	reg := skill.NewRegistry()
	reg.Add(skill.Skill{Name: "api-recon", Dir: src})
	ctx := agent.WithSandboxRunInfo(context.Background(), agent.SandboxRunInfo{
		TaskID: "retest-9", TaskDir: taskDir,
	})

	staged, err := stageSkillAttachments(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := staged.Get("api-recon")
	if got.Dir != ".skills/api-recon" {
		t.Fatalf("Base directory = %q", got.Dir)
	}
	probe := filepath.Join(taskDir, ".skills", "api-recon", "wordlists", "api.txt")
	if body, err := os.ReadFile(probe); err != nil || string(body) != "admin\napi\n" {
		t.Fatalf("staged wordlist = %q, err=%v", body, err)
	}
}

func TestStageSkillAttachmentsUsesRemoteTaskFS(t *testing.T) {
	root := t.TempDir()
	src := writeSkillFixture(t, root)
	tasksDir := filepath.Join(root, "remote-tasks")
	store := sandbox.NewTaskFSStore(tasksDir)
	files, err := store.Task("42", true)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	reg := skill.NewRegistry()
	reg.Add(skill.Skill{Name: "api-recon", Dir: src})
	ctx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: 42, IntentID: 11, AgentKey: "worker"})
	ctx = agent.WithSandboxRunInfo(ctx, agent.SandboxRunInfo{
		TaskID: "42", TaskDir: filepath.Join(tasksDir, "42"), Remote: true, Files: files,
	})

	staged, err := stageSkillAttachments(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := staged.Get("api-recon"); got.Dir != ".skills/api-recon" {
		t.Fatalf("Base directory = %q", got.Dir)
	}
	body, err := files.ReadFile(context.Background(), "i11/.skills/api-recon/references/checklist.md")
	if err != nil || string(body) != "checklist\n" {
		t.Fatalf("remote staged attachment = %q, err=%v", body, err)
	}
}

func TestStageSkillAttachmentsRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	src := writeSkillFixture(t, root)
	outside := filepath.Join(root, "outside-secret")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(src, "references", "leak")); err != nil {
		t.Fatal(err)
	}
	taskDir := filepath.Join(root, "tasks", "42")
	if err := os.MkdirAll(filepath.Join(taskDir, "main"), 0o755); err != nil {
		t.Fatal(err)
	}
	reg := skill.NewRegistry()
	reg.Add(skill.Skill{Name: "api-recon", Dir: src})
	ctx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: 42})
	ctx = agent.WithSandboxRunInfo(ctx, agent.SandboxRunInfo{TaskID: "42", TaskDir: taskDir})

	if _, err := stageSkillAttachments(ctx, reg); err == nil {
		t.Fatal("stageSkillAttachments accepted a symlink attachment")
	}
	if _, err := os.Stat(filepath.Join(taskDir, "main", ".skills", "api-recon", "references", "leak")); !os.IsNotExist(err) {
		t.Fatalf("symlink target was staged: %v", err)
	}
}
