package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

var containerIDPattern = regexp.MustCompile(`^[0-9a-f]{12,64}$`)
var commandDigestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// handleNodeCommand executes an upgrade command once. The node process stays
// alive until the helper stops its container; that ordering keeps the restart
// policy from bringing the old image back.
func (c *nodeClient) handleNodeCommand(ctx context.Context, command scan.NodeCommand) {
	if command.Kind != scan.NodeCommandUpgrade {
		return
	}
	if !c.upgrading.CompareAndSwap(false, true) {
		return
	}
	if err := c.startUpgrade(ctx, command); err != nil {
		c.upgrading.Store(false)
		log.Printf("[scan-node] upgrade %d failed: %v", command.ID, err)
		c.reportNodeCommand(ctx, command.ID, scan.NodeCommandFailed, err.Error())
		return
	}
	log.Printf("[scan-node] upgrade %d handed to self-upgrade helper", command.ID)
}

func (c *nodeClient) reportNodeCommand(ctx context.Context, id int64, status, message string) {
	reportCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	code, body, err := c.postJSON(reportCtx, fmt.Sprintf("/commands/%d/result", id), map[string]string{
		"status": status,
		"error":  message,
	}, true)
	if err != nil {
		log.Printf("[scan-node] report command %d: %v", id, err)
		return
	}
	if code != http.StatusOK {
		log.Printf("[scan-node] report command %d: status %d: %s", id, code, strings.TrimSpace(string(body)))
	}
}

func (c *nodeClient) startUpgrade(ctx context.Context, command scan.NodeCommand) error {
	image := strings.TrimSpace(command.Image)
	digest := strings.TrimSpace(command.ImageDigest)
	if image == "" || !commandDigestPattern.MatchString(digest) || strings.Contains(image, "@") {
		return errors.New("upgrade command does not contain a pinned image@sha256 digest")
	}
	target := image + "@" + digest
	containerID := envOr("SUNCROW_SCAN_CONTAINER_ID", "")
	if containerID == "" {
		hostname, err := os.Hostname()
		if err != nil {
			return fmt.Errorf("resolve container id: %w", err)
		}
		containerID = strings.TrimSpace(hostname)
	}
	if !containerIDPattern.MatchString(containerID) {
		return fmt.Errorf("cannot prove this process is a Docker container (id %q); set SUNCROW_SCAN_CONTAINER_ID", containerID)
	}
	socket := envOr("SUNCROW_SCAN_DOCKER_SOCKET", "/var/run/docker.sock")
	info, err := os.Stat(socket)
	if err != nil {
		return fmt.Errorf("docker socket: %w", err)
	}
	gid := socketGID(info)
	docker := c.cfg.docker
	if docker == "" {
		docker = "docker"
	}
	pullCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if out, err := exec.CommandContext(pullCtx, docker, "pull", target).CombinedOutput(); err != nil {
		return fmt.Errorf("pull %s: %w: %s", target, err, tail(string(out), 400))
	}
	name := fmt.Sprintf("suncrow-scan-upgrade-%d-%d", command.ID, time.Now().Unix())
	args := []string{
		"run", "-d", "--rm", "--name", name,
	}
	if gid != "" {
		args = append(args, "--group-add", gid)
	}
	args = append(args,
		"-v", socket+":"+socket,
		"--entrypoint", "/usr/local/bin/suncrow-scan-node",
		target,
		"upgrade-helper", "--container", containerID, "--target", target, "--socket", socket,
	)
	out, err := exec.CommandContext(ctx, docker, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("start upgrade helper: %w: %s", err, tail(string(out), 400))
	}
	return nil
}

func tail(s string, limit int) string {
	s = strings.TrimSpace(s)
	if len(s) <= limit {
		return s
	}
	return s[len(s)-limit:]
}

// runUpgradeHelper replaces one container with the same runtime configuration
// but a new pinned image. It runs in a separate container so stopping the old
// node does not interrupt the operation.
func runUpgradeHelper(args []string) error {
	fs := flag.NewFlagSet("upgrade-helper", flag.ContinueOnError)
	containerID := fs.String("container", "", "container id to replace")
	target := fs.String("target", "", "pinned image reference (repo@sha256:...)")
	socket := fs.String("socket", "/var/run/docker.sock", "docker socket path")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*containerID) == "" || !strings.Contains(*target, "@sha256:") {
		return errors.New("upgrade-helper requires --container and a pinned --target image")
	}
	d := &dockerAPI{client: unixHTTPClient(*socket)}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	old, err := d.inspect(ctx, *containerID)
	if err != nil {
		return err
	}
	originalName := strings.TrimPrefix(old.Name, "/")
	if originalName == "" {
		return errors.New("container has no name")
	}
	backupName := fmt.Sprintf("%s-pre-upgrade-%d", originalName, time.Now().Unix())
	if err := d.rename(ctx, *containerID, backupName); err != nil {
		return err
	}
	rollback := func() {
		_ = d.rename(context.Background(), *containerID, originalName)
	}
	newID, err := d.create(ctx, originalName, *target, old)
	if err != nil {
		rollback()
		return err
	}
	if err := d.start(ctx, newID); err != nil {
		_ = d.remove(context.Background(), newID)
		rollback()
		_ = d.start(context.Background(), *containerID)
		return err
	}
	// The replacement is healthy enough to start; stop the old instance before
	// its heartbeat can supersede the new one.
	if err := d.stop(ctx, *containerID); err != nil {
		log.Printf("[upgrade-helper] stop old container: %v", err)
	}
	_ = d.remove(context.Background(), *containerID)
	log.Printf("[upgrade-helper] replaced %s with %s", originalName, *target)
	return nil
}

type dockerAPI struct {
	client *http.Client
}

type dockerContainer struct {
	ID     string `json:"Id"`
	Name   string `json:"Name"`
	Config struct {
		Image      string            `json:"Image"`
		Env        []string          `json:"Env"`
		Cmd        []string          `json:"Cmd"`
		Entrypoint []string          `json:"Entrypoint"`
		WorkingDir string            `json:"WorkingDir"`
		User       string            `json:"User"`
		Labels     map[string]string `json:"Labels"`
	} `json:"Config"`
	HostConfig json.RawMessage `json:"HostConfig"`
}

func unixHTTPClient(socket string) *http.Client {
	return &http.Client{
		Timeout: 2 * time.Minute,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", socket)
			},
		},
	}
}

func (d *dockerAPI) do(ctx context.Context, method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("docker %s %s: %s: %s", method, path, resp.Status, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return err
		}
	}
	return nil
}

func (d *dockerAPI) inspect(ctx context.Context, id string) (*dockerContainer, error) {
	var out dockerContainer
	if err := d.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/json", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (d *dockerAPI) rename(ctx context.Context, id, name string) error {
	return d.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/rename?name="+url.QueryEscape(name), nil, nil)
}

func (d *dockerAPI) create(ctx context.Context, name, image string, old *dockerContainer) (string, error) {
	body := map[string]any{
		"Image":      image,
		"Env":        old.Config.Env,
		"Cmd":        old.Config.Cmd,
		"Entrypoint": old.Config.Entrypoint,
		"WorkingDir": old.Config.WorkingDir,
		"User":       old.Config.User,
		"Labels":     old.Config.Labels,
		"HostConfig": old.HostConfig,
	}
	var out struct {
		ID string `json:"Id"`
	}
	if err := d.do(ctx, http.MethodPost, "/containers/create?name="+url.QueryEscape(name), body, &out); err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", errors.New("docker create returned no container id")
	}
	return out.ID, nil
}

func (d *dockerAPI) start(ctx context.Context, id string) error {
	return d.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/start", nil, nil)
}

func (d *dockerAPI) stop(ctx context.Context, id string) error {
	err := d.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/stop?t=10", nil, nil)
	if err != nil && strings.Contains(err.Error(), "304") {
		return nil
	}
	return err
}

func (d *dockerAPI) remove(ctx context.Context, id string) error {
	err := d.do(ctx, http.MethodDelete, "/containers/"+url.PathEscape(id)+"?force=1", nil, nil)
	if err != nil && strings.Contains(err.Error(), "404") {
		return nil
	}
	return err
}
