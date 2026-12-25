package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Autumn-27/norma/skill"
	"github.com/LCUstiEcho/suncrow/agent"
)

const (
	skillAttachmentMaxFiles     = 4096
	skillAttachmentMaxFileBytes = 8 << 20
	skillAttachmentMaxBytes     = 64 << 20
)

type stagedSkillFile struct {
	rel  string
	size int64
}

// stageSkillAttachments turns every selected skill into a per-run snapshot.
// Only SKILL.md and the three documented attachment directories are copied.
// The skill's Dir becomes a path relative to the run working directory, which
// is the same directory for Bash and the confined file tools.
func stageSkillAttachments(ctx context.Context, reg *skill.Registry) (*skill.Registry, error) {
	if reg == nil {
		return nil, nil
	}
	info, ok := agent.SandboxRunInfoFromContext(ctx)
	if !ok {
		return reg, nil
	}
	runHost, runRel, err := skillStageRunRoot(info, agent.RunInfoFrom(ctx))
	if err != nil {
		return nil, err
	}
	out := skill.NewRegistry()
	for _, s := range reg.List() {
		if strings.TrimSpace(s.Dir) == "" {
			out.Add(s)
			continue
		}
		files, hasFiles, err := collectStagedSkillFiles(s.Dir)
		if err != nil {
			return nil, fmt.Errorf("skill %s: %w", s.Name, err)
		}
		if !hasFiles {
			// In a sandbox the panel path is not a readable base directory.
			// Omit it rather than advertising a path the model cannot use.
			s.Dir = ""
			out.Add(s)
			continue
		}
		dirName := filepath.Base(filepath.Clean(s.Dir))
		if !filepath.IsLocal(dirName) || dirName == "." || dirName == ".." {
			return nil, fmt.Errorf("skill %s: invalid directory name", s.Name)
		}
		relBase := path.Join(".skills", filepath.ToSlash(dirName))
		if info.Remote {
			if info.Files == nil {
				return nil, fmt.Errorf("skill %s: remote task has no TaskFS", s.Name)
			}
			if err := writeRemoteSkillFiles(ctx, info.Files, runRel, relBase, s.Dir, files); err != nil {
				return nil, fmt.Errorf("skill %s: stage remote attachments: %w", s.Name, err)
			}
		} else {
			if err := writeLocalSkillFiles(runHost, relBase, s.Dir, files); err != nil {
				return nil, fmt.Errorf("skill %s: stage attachments: %w", s.Name, err)
			}
		}
		s.Dir = relBase
		out.Add(s)
	}
	return out, nil
}

func skillStageRunRoot(info agent.SandboxRunInfo, ri agent.RunInfo) (hostDir, taskRel string, err error) {
	base := filepath.Clean(strings.TrimSpace(info.TaskDir))
	if base == "" || base == "." {
		return "", "", errors.New("sandbox skill staging has no task directory")
	}
	leaf := ""
	if ri.TaskID > 0 && filepath.Base(base) == strconv.FormatInt(ri.TaskID, 10) {
		leaf = "main"
		if ri.IntentID > 0 {
			leaf = "i" + strconv.FormatInt(ri.IntentID, 10)
		}
	}
	hostDir = base
	if leaf != "" {
		hostDir = filepath.Join(base, leaf)
	}
	return hostDir, filepath.ToSlash(filepath.Join(filepath.FromSlash(leaf))), nil
}

func collectStagedSkillFiles(src string) ([]stagedSkillFile, bool, error) {
	var out []stagedSkillFile
	var total int64
	for _, top := range []string{"SKILL.md", "scripts", "references", "wordlists"} {
		start := filepath.Join(src, top)
		fi, err := os.Lstat(start)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, false, err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return nil, false, fmt.Errorf("%s is a symlink", top)
		}
		if top == "SKILL.md" {
			if !fi.Mode().IsRegular() {
				return nil, false, fmt.Errorf("%s is not a regular file", top)
			}
			if len(out) >= skillAttachmentMaxFiles || fi.Size() > skillAttachmentMaxFileBytes || total+fi.Size() > skillAttachmentMaxBytes {
				return nil, false, errors.New("skill attachments exceed the staging limit")
			}
			out = append(out, stagedSkillFile{rel: top, size: fi.Size()})
			total += fi.Size()
			continue
		}
		if !fi.IsDir() {
			return nil, false, fmt.Errorf("%s is not a directory", top)
		}
		err = filepath.WalkDir(start, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if p == start {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("symlink %s is not allowed in skill attachments", p)
			}
			rel, err := filepath.Rel(src, p)
			if err != nil || !filepath.IsLocal(rel) {
				return fmt.Errorf("invalid attachment path %q", p)
			}
			if d.IsDir() {
				return nil
			}
			if !d.Type().IsRegular() {
				return fmt.Errorf("non-regular file %s is not allowed in skill attachments", p)
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if len(out) >= skillAttachmentMaxFiles || info.Size() > skillAttachmentMaxFileBytes || total+info.Size() > skillAttachmentMaxBytes {
				return errors.New("skill attachments exceed the staging limit")
			}
			total += info.Size()
			out = append(out, stagedSkillFile{rel: filepath.ToSlash(rel), size: info.Size()})
			return nil
		})
		if err != nil {
			return nil, false, err
		}
	}
	return out, len(out) > 0, nil
}

func writeLocalSkillFiles(runHost, relBase, src string, files []stagedSkillFile) error {
	if err := requireRealDir(runHost); err != nil {
		return err
	}
	rootStage := filepath.Join(runHost, ".skills")
	if fi, err := os.Lstat(rootStage); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			return errors.New("run staging path is not a real directory")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	} else if err := os.MkdirAll(rootStage, 0o755); err != nil {
		return err
	}
	dest := filepath.Join(runHost, filepath.FromSlash(relBase))
	if _, err := os.Lstat(dest); err == nil {
		_ = makeStagedTreeRemovable(dest)
		if err := os.RemoveAll(dest); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	for _, f := range files {
		outPath := filepath.Join(dest, filepath.FromSlash(f.rel))
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			return err
		}
		data, err := os.ReadFile(filepath.Join(src, filepath.FromSlash(f.rel)))
		if err != nil {
			return err
		}
		if int64(len(data)) != f.size {
			return fmt.Errorf("attachment %s changed while staging", f.rel)
		}
		if err := os.WriteFile(outPath, data, 0o444); err != nil {
			return err
		}
	}
	return nil
}

func requireRealDir(p string) error {
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("%s is not a real directory", p)
	}
	return nil
}

func makeStagedTreeRemovable(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			_ = os.Chmod(p, 0o755)
		}
		return nil
	})
}

func writeRemoteSkillFiles(ctx context.Context, files interface {
	MkdirAll(context.Context, string, fs.FileMode) error
	WriteFile(context.Context, string, []byte, fs.FileMode) error
}, runRel, relBase, src string, staged []stagedSkillFile) error {
	for _, f := range staged {
		rel := path.Join(runRel, relBase, f.rel)
		if err := files.MkdirAll(ctx, path.Dir(rel), 0o755); err != nil {
			return err
		}
		data, err := os.ReadFile(filepath.Join(src, filepath.FromSlash(f.rel)))
		if err != nil {
			return err
		}
		if int64(len(data)) != f.size {
			return fmt.Errorf("attachment %s changed while staging", f.rel)
		}
		if err := files.WriteFile(ctx, rel, data, 0o444); err != nil {
			return err
		}
	}
	return nil
}
