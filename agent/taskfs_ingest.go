package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
)

// openRemoteTaskFile reads a task file through TaskFS for a remote worker. The
// ingest tools use it so they never read a stale panel-side copy. It keeps the
// stricter ingest semantics: no symlink component, regular file only, and the
// worker's TaskFS still rejects hard links and paths outside the task root.
func openRemoteTaskFile(ctx context.Context, base, dir, p string) (io.ReadCloser, error) {
	info, ok := SandboxRunInfoFromContext(ctx)
	if !ok || !info.Remote {
		return nil, errors.New("not a remote task")
	}
	if info.Files == nil {
		return nil, errors.New("remote task has no TaskFS")
	}
	taskID, err := strconv.ParseInt(info.TaskID, 10, 64)
	if err != nil || taskID <= 0 {
		return nil, errors.New("remote task has no valid task id")
	}
	w, err := openWorkRootForTask(ctx, base, dir, taskID, info.Files, true)
	if err != nil {
		return nil, err
	}
	rel, err := w.rel(p)
	if err != nil {
		return nil, fmt.Errorf("%s is %w %s", p, err, w.dir)
	}
	if rel == "." {
		return nil, errNotRegular
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	cur := ""
	for i, part := range parts {
		if i == 0 {
			cur = part
		} else {
			cur = filepath.Join(cur, part)
		}
		fi, err := w.Lstat(cur)
		if err != nil {
			return nil, err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return nil, errors.New("symlinks are not allowed")
		}
		if i == len(parts)-1 && !fi.Mode().IsRegular() {
			return nil, errNotRegular
		}
	}
	data, err := w.readFile(rel)
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}
