package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/sandbox"
)

func runPurge(args []string) error {
	fs := flag.NewFlagSet("purge", flag.ContinueOnError)
	dataDir := fs.String("data-dir", envOr("SUNCROW_AGENT_DATA_DIR", defaultAgentDataDir()), "agent identity/data directory")
	yes := fs.Bool("yes", false, "confirm deletion of all local runner state")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requirePurgeConfirmation(*yes, "local runner state"); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return purgeLocalState(ctx, *dataDir)
}

func requirePurgeConfirmation(yes bool, what string) error {
	if yes {
		return nil
	}
	return fmt.Errorf("refusing to purge %s without --yes: stop the service first, then rerun with --purge --yes", what)
}

// purgeLocalState removes what this host holds for the runner: Docker
// containers/networks created by the runner, task workspaces, egress audit
// logs, and the agent identity/certificate directory. It keeps going after a
// single failure so the operator sees the full residual list.
func purgeLocalState(ctx context.Context, dataDir string) error {
	dir, err := safePurgePath("agent data directory", dataDir)
	if err != nil {
		return err
	}
	var errs []error

	if strings.EqualFold(envOr(sandbox.EnvRunnerBackend, sandbox.BackendDocker), sandbox.BackendDocker) {
		backend, err := buildBackend()
		if err != nil {
			log.Printf("[purge] Docker cleanup skipped: %v", err)
		} else if p, ok := backend.(interface {
			Purge(context.Context) (sandbox.PurgeResult, error)
		}); ok {
			res, err := p.Purge(ctx)
			if err != nil {
				if errors.Is(err, sandbox.ErrDockerUnavailable) {
					log.Printf("[purge] Docker daemon unavailable; assuming no managed containers remain: %v", err)
				} else {
					errs = append(errs, fmt.Errorf("docker purge: %w", err))
				}
			} else {
				log.Printf("[purge] removed %d container(s) and %d network(s)", res.Containers, res.Networks)
			}
		}
	}

	seen := map[string]bool{dir: true}
	for _, item := range []struct {
		label string
		path  string
	}{
		{"task workspace", envOr(sandbox.EnvWorkspaceRoot, sandbox.DefaultWorkspaceRoot)},
		{"egress audit directory", envOr(sandbox.EnvAuditRoot, sandbox.DefaultAuditRoot)},
	} {
		p, err := safePurgePath(item.label, item.path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		if err := os.RemoveAll(p); err != nil {
			errs = append(errs, fmt.Errorf("remove %s %s: %w", item.label, p, err))
			continue
		}
		log.Printf("[purge] removed %s %s", item.label, p)
	}

	if err := os.RemoveAll(dir); err != nil {
		errs = append(errs, fmt.Errorf("remove agent data directory %s: %w", dir, err))
	} else {
		log.Printf("[purge] removed agent data directory %s", dir)
	}
	if len(errs) > 0 {
		return fmt.Errorf("purge incomplete: %w", errors.Join(errs...))
	}
	return nil
}

// safePurgePath refuses volume roots and one-component paths (/, C:\, /var)
// so a misconfigured --data-dir cannot wipe a host.
func safePurgePath(label, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("%s is empty", label)
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", label, err)
	}
	clean := filepath.Clean(abs)
	root := filepath.VolumeName(clean) + string(filepath.Separator)
	rel, err := filepath.Rel(root, clean)
	if err != nil || rel == "." || rel == ".." || !strings.ContainsRune(rel, filepath.Separator) {
		return "", fmt.Errorf("%s %q is too broad to purge", label, clean)
	}
	return clean, nil
}
