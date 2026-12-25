// Command suncrow-scan-node is the pull-based scan executor. It never receives
// database credentials; it authenticates with a node token, claims work items,
// runs one hardened engine container, and uploads normalized observations.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/LCUstiEcho/suncrow/scan"
	"github.com/LCUstiEcho/suncrow/scan/ingest"
)

type config struct {
	controlPlane         string
	fallbackControlPlane string
	stateDir             string
	forceControlPlane    bool
	nodeToken            string
	registrationToken    string
	tokenFile            string
	name                 string
	instanceID           string
	version              string
	pollInterval         time.Duration
	heartbeatInterval    time.Duration
	leaseHeartbeat       time.Duration
	maxConcurrency       int
	concurrencyMode      string
	capacityEnvelope     scan.CapacityEnvelope
	docker               string
	engineImage          string
	allowUnpinned        bool
	dockerNetwork        string
	egressProxy          string
	requireEgress        bool
	engineMemory         string
	engineCPUs           string
	workRoot             string
	workTimeout          time.Duration
}

// version is stamped by Dockerfile.scan-engine (-X main.version=...). It is
// reported in the node heartbeat so a deployment can prove the node is running
// the image that was just built instead of a stale container.
var version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "upgrade-helper" {
		if err := runUpgradeHelper(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	cfg := config{}
	flag.StringVar(&cfg.controlPlane, "control-plane", envOr("SUNCROW_SCAN_CONTROL_PLANE", "http://localhost:8080"), "Suncrow control plane URL")
	flag.StringVar(&cfg.stateDir, "state-dir", envOr("SUNCROW_SCAN_STATE_DIR", ""), "persistent state directory for the control-plane endpoint (default: work root)")
	flag.BoolVar(&cfg.forceControlPlane, "force-control-plane", os.Getenv("SUNCROW_SCAN_CONTROL_PLANE_FORCE") == "1", "ignore the persisted control-plane endpoint and use --control-plane")
	flag.StringVar(&cfg.nodeToken, "token", "", "node token (or use --token-file)")
	flag.StringVar(&cfg.registrationToken, "registration-token", os.Getenv("SUNCROW_SCAN_REGISTRATION_TOKEN"), "one-time registration token")
	flag.StringVar(&cfg.tokenFile, "token-file", envOr("SUNCROW_SCAN_NODE_TOKEN_FILE", "/run/suncrow/scan-node-token"), "node token file")
	flag.StringVar(&cfg.name, "name", os.Getenv("SUNCROW_SCAN_NODE_NAME"), "node name (default: registration token name hint)")
	flag.StringVar(&cfg.instanceID, "instance-id", "", "instance id (default random per process)")
	flag.StringVar(&cfg.version, "version", version, "node version")
	flag.DurationVar(&cfg.pollInterval, "poll", 3*time.Second, "claim poll interval")
	flag.DurationVar(&cfg.heartbeatInterval, "heartbeat", 10*time.Second, "node heartbeat interval")
	flag.DurationVar(&cfg.leaseHeartbeat, "lease-heartbeat", 15*time.Second, "work item heartbeat interval")
	flag.IntVar(&cfg.maxConcurrency, "concurrency", envInt("SUNCROW_SCAN_CONCURRENCY", 0), "maximum concurrent engines (0 = auto from reported hardware and engine envelope)")
	flag.StringVar(&cfg.docker, "docker", "docker", "docker CLI path")
	flag.StringVar(&cfg.engineImage, "engine-image", os.Getenv("SUNCROW_SCAN_ENGINE_IMAGE"), "fallback engine image when the pack has none")
	flag.BoolVar(&cfg.allowUnpinned, "allow-unpinned", os.Getenv("SUNCROW_SCAN_ALLOW_UNPINNED") == "1", "allow a local image without a sha256 digest")
	flag.StringVar(&cfg.dockerNetwork, "docker-network", envOr("SUNCROW_SCAN_DOCKER_NETWORK", "bridge"), "docker network for engine containers")
	flag.StringVar(&cfg.egressProxy, "egress-proxy", os.Getenv("SUNCROW_SCAN_EGRESS_PROXY"), "per-work-item egress proxy URL")
	flag.BoolVar(&cfg.requireEgress, "require-egress", os.Getenv("SUNCROW_SCAN_REQUIRE_EGRESS") == "1", "refuse work that would run with direct egress")
	flag.StringVar(&cfg.engineMemory, "engine-memory", envOr("SUNCROW_SCAN_ENGINE_MEMORY", "1g"), "memory limit for an engine container")
	flag.StringVar(&cfg.engineCPUs, "engine-cpus", envOr("SUNCROW_SCAN_ENGINE_CPUS", "2"), "CPU limit for an engine container")
	flag.StringVar(&cfg.workRoot, "work-root", envOr("SUNCROW_SCAN_WORK_ROOT", os.TempDir()), "parent directory for engine work dirs")
	flag.DurationVar(&cfg.workTimeout, "work-timeout", envDuration("SUNCROW_SCAN_WORK_TIMEOUT", 2*time.Hour), "maximum runtime for one work item; screenshot jobs are capped lower")
	flag.Parse()

	if strings.TrimSpace(cfg.stateDir) == "" {
		cfg.stateDir = cfg.workRoot
	}
	// Keep the install-time endpoint as a last-resort fallback. A persisted
	// HTTPS migration may later become unreachable; the node can then probe the
	// address that was reachable when it was enrolled.
	cfg.fallbackControlPlane = cfg.controlPlane
	havePersisted := false
	if !cfg.forceControlPlane {
		saved, err := readControlPlaneState(cfg.stateDir)
		if err != nil {
			log.Printf("[scan-node] read persisted control-plane endpoint: %v", err)
		} else if saved != "" {
			if err := validateControlPlane(saved); err != nil {
				log.Printf("[scan-node] ignoring persisted control-plane endpoint %q: %v", saved, err)
			} else {
				log.Printf("[scan-node] using persisted control-plane endpoint %s instead of %s", saved, cfg.controlPlane)
				cfg.controlPlane = saved
				havePersisted = true
			}
		}
	} else {
		if err := validateControlPlane(cfg.controlPlane); err != nil {
			log.Fatal(err)
		}
		if err := writeControlPlaneState(cfg.stateDir, cfg.controlPlane); err != nil {
			log.Printf("[scan-node] persist forced control-plane endpoint: %v", err)
		}
		havePersisted = true
	}
	if !havePersisted {
		if err := validateControlPlane(cfg.controlPlane); err != nil {
			log.Fatal(err)
		}
	}
	if cfg.requireEgress && strings.TrimSpace(cfg.egressProxy) == "" {
		log.Fatal("require-egress is set but no egress proxy is configured")
	}
	if cfg.instanceID == "" {
		cfg.instanceID = randomID()
	}
	cfg.capacityEnvelope = scan.CapacityEnvelope{
		EngineCPUs:        scan.ParseEngineCPUs(cfg.engineCPUs),
		EngineMemoryBytes: scan.ParseByteSize(cfg.engineMemory),
		DiskPerSlotBytes:  scan.DefaultDiskPerSlotBytes,
	}
	if cfg.maxConcurrency > 0 {
		cfg.concurrencyMode = scan.ConcurrencyModeFixed
	} else {
		cfg.concurrencyMode = scan.ConcurrencyModeAuto
		// The node only knows its own hardware, not whether it runs on the
		// control-plane host, so it sizes its local semaphore with the
		// dedicated-host reserve. The control plane applies the stricter
		// shared-host reserve for local nodes when it computes claims.
		cfg.maxConcurrency = scan.AutoCapacity(scan.CollectHardware(cfg.workRoot), cfg.capacityEnvelope, "")
	}
	if cfg.nodeToken == "" && cfg.tokenFile != "" {
		if b, err := os.ReadFile(cfg.tokenFile); err == nil {
			cfg.nodeToken = strings.TrimSpace(string(b))
		}
	}
	log.Printf("[scan-node] starting version=%s name=%q control-plane=%s work-root=%s engine-image=%s concurrency=%d",
		cfg.version, cfg.name, cfg.controlPlane, cfg.workRoot, cfg.engineImage, cfg.maxConcurrency)
	client := &nodeClient{
		cfg:                  cfg,
		fallbackControlPlane: cfg.fallbackControlPlane,
		http:                 &http.Client{Timeout: 30 * time.Second},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if cfg.nodeToken == "" {
		if cfg.registrationToken == "" {
			log.Fatal("no node token and no registration token")
		}
		if err := client.register(ctx); err != nil {
			log.Fatalf("register: %v", err)
		}
	}
	client.reconcileContainers(ctx)
	if err := client.run(ctx, cancel); err != nil {
		log.Fatal(err)
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return fallback
	}
	return n
}

func envDuration(key string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return fallback
	}
	return d
}

func validateControlPlane(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid control plane URL %q", raw)
	}
	if u.User != nil {
		return errors.New("control plane URL must not contain user info")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errors.New("control plane URL must not contain a query or fragment")
	}
	if u.Scheme == "https" {
		return nil
	}
	host := u.Hostname()
	if u.Scheme == "http" && (isPrivateControlPlaneHost(host) || allowInsecureControlPlaneHTTP()) {
		return nil
	}
	return errors.New("control plane must use HTTPS unless it is a loopback or private network address")
}

func allowInsecureControlPlaneHTTP() bool {
	return strings.TrimSpace(os.Getenv("SUNCROW_SCAN_ALLOW_INSECURE_HTTP")) == "1"
}

// isPrivateControlPlaneHost keeps plain HTTP usable on an isolated LAN while
// still refusing it for a public host. The remote installer already accepts
// private HTTP URLs; the node must apply the same rule or a private deployment
// installs successfully and then fails every heartbeat.
func isPrivateControlPlaneHost(host string) bool {
	host = strings.Trim(strings.ToLower(strings.TrimSpace(host)), "[]")
	if host == "" {
		return false
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") ||
		strings.HasSuffix(host, ".lan") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
	}
	// Match the control plane's installer rule: a single-label hostname is only
	// resolvable on an internal network. Dotted public names still require
	// HTTPS.
	return !strings.Contains(host, ".")
}

const controlPlaneStateFile = ".suncrow-control-plane-url"

func controlPlaneStatePath(dir string) string {
	return filepath.Join(dir, controlPlaneStateFile)
}

func readControlPlaneState(dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", nil
	}
	raw, err := os.ReadFile(controlPlaneStatePath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

func writeControlPlaneState(dir, endpoint string) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New("state directory is empty")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := controlPlaneStatePath(dir)
	tmp, err := os.CreateTemp(dir, ".control-plane-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := io.WriteString(tmp, strings.TrimRight(endpoint, "/")+"\n"); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func randomID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

type nodeClient struct {
	cfg                  config
	http                 *http.Client
	fallbackControlPlane string
	endpointMu           sync.RWMutex
	controlPlane         string
	probeMu              sync.Mutex
	probeCandidate       string
	probeAfter           time.Time
	tokenMu              sync.Mutex
	contentMu            sync.Mutex
	providerMu           sync.Mutex
	token                string
	providerYAML         string
	providerFetched      time.Time
	fails                atomic.Int32
	upgrading            atomic.Bool
}

func (c *nodeClient) apiBase() string {
	return strings.TrimRight(c.controlPlaneURL(), "/") + "/api/scan-node/v1"
}

func (c *nodeClient) controlPlaneURL() string {
	c.endpointMu.RLock()
	endpoint := c.controlPlane
	c.endpointMu.RUnlock()
	if endpoint == "" {
		return c.cfg.controlPlane
	}
	return endpoint
}

func (c *nodeClient) nodeToken() string {
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()
	if c.token != "" {
		return c.token
	}
	return c.cfg.nodeToken
}

func (c *nodeClient) setNodeToken(token string) {
	c.tokenMu.Lock()
	c.token = token
	c.tokenMu.Unlock()
	if c.cfg.tokenFile == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(c.cfg.tokenFile), 0o700); err != nil {
		return
	}
	_ = os.WriteFile(c.cfg.tokenFile, []byte(token+"\n"), 0o600)
}

func (c *nodeClient) register(ctx context.Context) error {
	caps := capabilities(c.cfg)
	req := scan.NodeRegisterRequest{
		Name: strings.TrimSpace(c.cfg.name), InstanceID: c.cfg.instanceID,
		Version: c.cfg.version, Capabilities: caps,
	}
	body, _ := json.Marshal(req)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiBase()+"/register", bytes.NewReader(body))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("X-Scan-Registration-Token", c.cfg.registrationToken)
	resp, err := c.http.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return responseError(resp)
	}
	var out struct {
		NodeToken string `json:"node_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return err
	}
	if out.NodeToken == "" {
		return errors.New("registration response did not include node_token")
	}
	c.setNodeToken(out.NodeToken)
	return nil
}

func capabilities(cfg config) json.RawMessage {
	engines := make([]string, 0, len(scan.Engines))
	for _, e := range scan.Engines {
		engines = append(engines, e.Engine)
	}
	raw, _ := json.Marshal(map[string]any{
		"arch": runtime.GOARCH, "runtime": "docker", "engines": engines,
		"max_concurrency":   cfg.maxConcurrency,
		"concurrency_mode":  cfg.concurrencyMode,
		"capacity_envelope": cfg.capacityEnvelope,
		"egress_mode":       egressMode(cfg),
		"hardware":          scan.CollectHardware(cfg.workRoot),
	})
	return raw
}

func egressMode(cfg config) string {
	if strings.TrimSpace(cfg.egressProxy) != "" {
		return "proxy"
	}
	return "direct"
}

func (c *nodeClient) run(ctx context.Context, cancel context.CancelFunc) error {
	sem := make(chan struct{}, c.cfg.maxConcurrency)
	var wg sync.WaitGroup
	if err := c.awaitControlPlane(ctx); err != nil {
		return fmt.Errorf("initial heartbeat: %w", err)
	}
	log.Printf("[scan-node] control plane reachable; heartbeat every %s", c.cfg.heartbeatInterval)
	hbErr := make(chan error, 1)
	go func() { hbErr <- c.heartbeatLoop(ctx) }()
	ticker := time.NewTicker(c.cfg.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			wg.Wait()
			return nil
		case err := <-hbErr:
			cancel()
			wg.Wait()
			return err
		case <-ticker.C:
			free := cap(sem) - len(sem)
			if free <= 0 {
				continue
			}
			claims, err := c.claim(ctx, free)
			if err != nil {
				log.Printf("[scan-node] claim: %v", err)
				continue
			}
			for _, claim := range claims {
				sem <- struct{}{}
				wg.Add(1)
				go func(cl scan.WorkClaim) {
					defer wg.Done()
					defer func() { <-sem }()
					if err := c.execute(ctx, cl); err != nil {
						log.Printf("[scan-node] work %d: %v", cl.WorkItem.ID, err)
					}
				}(claim)
			}
		}
	}
}

var controlPlaneStartupTimeout = 2 * time.Minute
var controlPlaneRetryInterval = 5 * time.Second

// awaitControlPlane tolerates a control plane that is still starting. The scan
// node container is often recreated together with the panel; exiting on the
// first EOF would burn a restart and discard a freshly leased work item.
func (c *nodeClient) awaitControlPlane(ctx context.Context) error {
	deadline := time.Now().Add(controlPlaneStartupTimeout)
	for attempt := 1; ; attempt++ {
		err := c.heartbeat(ctx)
		if err == nil {
			return nil
		}
		if errors.Is(err, errFatalNode) || time.Now().After(deadline) {
			return err
		}
		log.Printf("[scan-node] waiting for control plane: %v", err)
		// A persisted endpoint from an earlier migration must not wedge
		// startup after the operator re-points the container at a reachable
		// control plane: the heartbeat loop's fallback never runs when the
		// process exits on the startup timeout, so Docker would keep
		// restarting the node against the same dead persisted URL.
		if attempt%controlPlaneFallbackAfter == 0 {
			c.tryFallbackControlPlane(ctx)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(controlPlaneRetryInterval):
		}
	}
}

func (c *nodeClient) heartbeatLoop(ctx context.Context) error {
	ticker := time.NewTicker(c.cfg.heartbeatInterval)
	defer ticker.Stop()
	for {
		if err := c.heartbeat(ctx); err != nil {
			if errors.Is(err, errFatalNode) {
				return err
			}
			n := c.fails.Add(1)
			log.Printf("[scan-node] heartbeat failed (%d): %v", n, err)
			// A transient panel stall must not restart the node: every restart
			// changes the instance id, expires the leases held by running
			// engines, and turns one slow result write into a retry storm.
			// Keep retrying; the control plane fences stale results by epoch.
			if n%controlPlaneFallbackAfter == 0 {
				c.tryFallbackControlPlane(ctx)
			}
		} else if n := c.fails.Swap(0); n > 0 {
			log.Printf("[scan-node] heartbeat recovered after %d failures", n)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

var errFatalNode = errors.New("fatal node error")

// controlPlaneFallbackAfter is roughly one minute at the default 10s
// heartbeat. It avoids flapping on a single transient panel restart while
// still recovering automatically from a broken HTTPS cutover.
const controlPlaneFallbackAfter = 6

func (c *nodeClient) heartbeat(ctx context.Context) error {
	req := scan.NodeHeartbeatRequest{
		InstanceID:      c.cfg.instanceID,
		Status:          scan.NodeStatusOnline,
		Version:         c.cfg.version,
		ControlPlaneURL: c.controlPlaneURL(),
		Capabilities:    capabilities(c.cfg),
	}
	status, body, err := c.postJSON(ctx, "/heartbeat", req, true)
	if err != nil {
		return err
	}
	switch status {
	case http.StatusOK:
		var out struct {
			Commands        []scan.NodeCommand `json:"commands"`
			ControlPlaneURL string             `json:"control_plane_url"`
		}
		_ = json.Unmarshal(body, &out)
		c.applyAdvertisedControlPlane(ctx, out.ControlPlaneURL)
		for _, command := range out.Commands {
			go c.handleNodeCommand(ctx, command)
		}
		return nil
	case http.StatusForbidden:
		return fmt.Errorf("%w: node_revoked", errFatalNode)
	case http.StatusConflict:
		if strings.Contains(string(body), "instance_superseded") {
			return fmt.Errorf("%w: instance_superseded", errFatalNode)
		}
	}
	return fmt.Errorf("heartbeat status %d: %s", status, strings.TrimSpace(string(body)))
}

// applyAdvertisedControlPlane moves the node to the panel's explicitly
// configured URL only after a reachability probe succeeds. The old endpoint
// stays in use when the new one is unreachable or its certificate is not yet
// trusted, so an HTTP -> HTTPS cutover cannot strand a healthy node. A failed
// candidate is retried at most once a minute to avoid probing on every
// heartbeat.
func (c *nodeClient) applyAdvertisedControlPlane(ctx context.Context, raw string) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return
	}
	if err := validateControlPlane(raw); err != nil {
		log.Printf("[scan-node] ignoring advertised control-plane endpoint %q: %v", raw, err)
		return
	}
	if raw == c.controlPlaneURL() {
		return
	}
	now := time.Now()
	c.probeMu.Lock()
	if c.probeCandidate == raw && now.Before(c.probeAfter) {
		c.probeMu.Unlock()
		return
	}
	c.probeCandidate = raw
	c.probeAfter = now.Add(time.Minute)
	c.probeMu.Unlock()

	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	err := c.probeControlPlane(probeCtx, raw)
	cancel()
	if err != nil {
		log.Printf("[scan-node] advertised control-plane endpoint %s is not ready: %v", raw, err)
		return
	}
	if err := writeControlPlaneState(c.cfg.stateDir, raw); err != nil {
		log.Printf("[scan-node] persist control-plane endpoint %s: %v", raw, err)
	}
	c.endpointMu.Lock()
	old := c.controlPlane
	if old == "" {
		old = c.cfg.controlPlane
	}
	c.controlPlane = raw
	c.endpointMu.Unlock()
	c.http.CloseIdleConnections()
	c.probeMu.Lock()
	c.probeCandidate = ""
	c.probeAfter = time.Time{}
	c.probeMu.Unlock()
	log.Printf("[scan-node] control-plane endpoint moved from %s to %s", old, raw)
}

// tryFallbackControlPlane is the post-cutover safety net. The migration probe
// protects the initial switch, but a later certificate/DNS/firewall failure
// must not leave the node retrying a dead endpoint forever. After repeated
// heartbeat failures it probes the install-time endpoint and switches back
// only if that endpoint is healthy. The panel can still re-advertise the new
// URL later; the migration probe will then decide whether to move again.
func (c *nodeClient) tryFallbackControlPlane(ctx context.Context) {
	fallback := strings.TrimRight(strings.TrimSpace(c.fallbackControlPlane), "/")
	current := c.controlPlaneURL()
	if fallback == "" || fallback == current {
		return
	}
	if err := validateControlPlane(fallback); err != nil {
		log.Printf("[scan-node] fallback control-plane endpoint %q is invalid: %v", fallback, err)
		return
	}
	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	err := c.probeControlPlane(probeCtx, fallback)
	cancel()
	if err != nil {
		log.Printf("[scan-node] fallback control-plane endpoint %s is not ready: %v", fallback, err)
		return
	}
	if err := writeControlPlaneState(c.cfg.stateDir, fallback); err != nil {
		log.Printf("[scan-node] persist fallback control-plane endpoint %s: %v", fallback, err)
	}
	c.endpointMu.Lock()
	c.controlPlane = fallback
	c.endpointMu.Unlock()
	c.http.CloseIdleConnections()
	log.Printf("[scan-node] control-plane endpoint failed repeatedly; fell back from %s to %s", current, fallback)
}

func (c *nodeClient) probeControlPlane(ctx context.Context, base string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		strings.TrimRight(base, "/")+"/api/health", nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health status %d", resp.StatusCode)
	}
	return nil
}

func (c *nodeClient) claim(ctx context.Context, limit int) ([]scan.WorkClaim, error) {
	status, body, err := c.postJSON(ctx, "/claim", map[string]any{
		"instance_id": c.cfg.instanceID, "limit": limit,
	}, true)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		if status == http.StatusForbidden || status == http.StatusConflict {
			return nil, fmt.Errorf("claim status %d: %s", status, strings.TrimSpace(string(body)))
		}
		return nil, fmt.Errorf("claim status %d", status)
	}
	var out struct {
		Claims []scan.WorkClaim `json:"claims"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	return out.Claims, nil
}

func (c *nodeClient) execute(parent context.Context, claim scan.WorkClaim) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	item := claim.WorkItem
	if claim.EgressLabel == scan.DirectEgressLabel {
		if c.cfg.requireEgress {
			return c.finish(ctx, claim, scan.RunStatusFailed, -1,
				"control plane leased work with direct egress but this node requires a proxy", nil)
		}
	} else if strings.TrimSpace(c.cfg.egressProxy) == "" {
		return c.finish(ctx, claim, scan.RunStatusFailed, -1,
			"work item requires egress "+claim.EgressLabel+" but no egress proxy is configured", nil)
	}
	var targets []string
	var inputs struct {
		Targets []string `json:"targets"`
		Format  string   `json:"format"`
		// Ports maps a target to the comma-separated ports discovered by the
		// preceding stage. It is optional and currently used by nmap.
		Ports map[string]string `json:"ports"`
	}
	if err := json.Unmarshal(item.Inputs, &inputs); err != nil {
		return fmt.Errorf("inputs: %w", err)
	}
	targets = inputs.Targets
	if len(targets) == 0 {
		return c.finish(ctx, claim, scan.RunStatusFailed, -1, "work item has no targets", nil)
	}
	if item.Engine == "rustscan" {
		switch scanTargetIPVersion(targets) {
		case "6", "mixed":
			return c.finish(ctx, claim, scan.RunStatusFailed, -1,
				"rustscan supports IPv4 targets only; use naabu or nmap for IPv6", nil)
		}
	}
	runTimeout := c.cfg.workTimeout
	if item.Engine == "httpx" && screenshotRequested(item.Params) && (runTimeout <= 0 || runTimeout > 15*time.Minute) {
		runTimeout = 15 * time.Minute
	}
	if runTimeout > 0 {
		var timeoutCancel context.CancelFunc
		ctx, timeoutCancel = context.WithTimeout(ctx, runTimeout)
		defer timeoutCancel()
	}
	workDir, err := os.MkdirTemp(c.cfg.workRoot, "suncrow-scan-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workDir)
	_ = os.Chmod(workDir, 0o755)
	if item.Engine == "rad" {
		// rad generates its MITM CA certificate and key beside the executable.
		// The engine rootfs is read-only, so run a copy from the writable work
		// directory instead of /usr/local/bin.
		if err := copyExecutable(radBinaryPath(), filepath.Join(workDir, "rad")); err != nil {
			return c.finish(ctx, claim, scan.RunStatusFailed, -1, err.Error(), nil)
		}
	}
	// Content downloads happen before the engine starts and can take longer
	// than a lease on a slow link, so heartbeat from the moment we own the dir.
	hbCtx, hbCancel := context.WithCancel(ctx)
	defer hbCancel()
	go c.leaseHeartbeat(hbCtx, cancel, item.ID)
	inputFile := filepath.Join(workDir, "input.txt")
	if err := os.WriteFile(inputFile, []byte(strings.Join(targets, "\n")+"\n"), 0o644); err != nil {
		return err
	}
	params, err := c.materializeScanContent(ctx, item.Params, workDir)
	if err != nil {
		return c.finish(ctx, claim, scan.RunStatusFailed, -1, err.Error(), nil)
	}
	item.Params = params
	if item.Engine == "fingerprintx" {
		// fingerprintx consumes open HOST:PORT pairs, not bare hosts. The
		// control plane attaches the ports discovered by the preceding naabu
		// stage, keyed by target, just like it does for nmap.
		pairs, err := fingerprintxTargets(targets, inputs.Ports)
		if err != nil {
			return c.finish(ctx, claim, scan.RunStatusFailed, -1, err.Error(), nil)
		}
		if err := os.WriteFile(inputFile, []byte(strings.Join(pairs, "\n")+"\n"), 0o644); err != nil {
			return err
		}
	}
	// Port scanners cannot always infer address family from a bare host list:
	// nmap needs -6 for IPv6 literals and naabu defaults to IPv4. Derive it
	// from the claimed work item so mixed/deep port pipelines reach IPv6
	// targets too. An explicit params.ip_version always wins.
	if item.Engine == "naabu" || item.Engine == "nmap" {
		params = withIPVersion(params, scanTargetIPVersion(targets))
	}
	var engineArgs []string
	var outputName string
	if item.Engine == "ffuf" {
		engineArgs, outputName, err = ffufCommand(targets, params)
	} else if item.Engine == "urls" {
		engineArgs, outputName, err = urlsCommand(targets, params)
	} else {
		engineArgs, outputName, err = engineCommand(item.Engine, params, unionPortList(inputs.Ports))
	}
	if err != nil {
		return c.finish(ctx, claim, scan.RunStatusFailed, -1, err.Error(), nil)
	}
	if item.Engine == "subfinder" {
		providerYAML, err := c.discoveryProviderConfig(ctx)
		if err != nil {
			// A missing control-plane config is not a scan failure: subfinder's
			// keyless sources still work. Log once per run without the values.
			log.Printf("[scan-node] subfinder provider config unavailable: %v", err)
		} else if providerYAML != "" {
			providerPath := filepath.Join(workDir, "subfinder-providers.yaml")
			if err := os.WriteFile(providerPath, []byte(providerYAML), 0o600); err != nil {
				log.Printf("[scan-node] write subfinder provider config: %v", err)
			} else {
				defer os.Remove(providerPath)
				engineArgs = append(engineArgs, "-pc", "/work/subfinder-providers.yaml")
			}
		}
	}
	outputPath := filepath.Join(workDir, outputName)
	containerName := fmt.Sprintf("suncrow-scan-%d-%d-%d", item.JobID, item.ID, item.LeaseEpoch)

	image, imageErr := c.engineImage(claim)
	if imageErr != nil {
		return c.finish(ctx, claim, scan.RunStatusFailed, -1, imageErr.Error(), nil)
	}
	needsRaw := scanNeedsRawSockets(claim.WorkItem.Engine, claim.WorkItem.Params)
	cmd := exec.CommandContext(ctx, c.cfg.docker, dockerArgs(c.cfg, containerName, workDir, image, claim.WorkItem.Engine, needsRaw, claim.EgressLabel, browserRequested(claim.WorkItem.Engine, claim.WorkItem.Params), engineArgs)...)
	var stdoutFile *os.File
	if item.Engine == "rustscan" {
		// rustscan has no output-file flag. Capture its greppable stdout into
		// the work directory so the normal parser path still applies.
		stdoutFile, err = os.Create(outputPath)
		if err != nil {
			return c.finish(ctx, claim, scan.RunStatusFailed, -1, err.Error(), nil)
		}
		cmd.Stdout = stdoutFile
	} else {
		cmd.Stdout = os.Stderr
	}
	cmd.Stderr = os.Stderr
	runErr := cmd.Run()
	if stdoutFile != nil {
		_ = stdoutFile.Close()
	}
	if ctx.Err() != nil {
		_ = exec.Command(c.cfg.docker, "rm", "-f", containerName).Run()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return c.finish(parent, claim, scan.RunStatusFailed, -1,
				fmt.Sprintf("engine exceeded the %s work-item timeout", runTimeout), nil)
		}
		return ctx.Err()
	}
	exitCode := 0
	errText := ""
	if runErr != nil {
		var ee *exec.ExitError
		if errors.As(runErr, &ee) {
			exitCode = ee.ExitCode()
		} else {
			exitCode = -1
		}
		errText = runErr.Error()
		if exitCode == 137 {
			errText = strings.TrimSpace(errText + " (engine container killed, likely OOM)")
		}
	}
	var observations []scan.ScanObservation
	status := scan.RunStatusSucceeded
	if _, statErr := os.Stat(outputPath); statErr == nil {
		f, err := os.Open(outputPath)
		if err != nil {
			return c.finish(ctx, claim, scan.RunStatusFailed, exitCode, err.Error(), nil)
		}
		res, parseErr := ingest.Parse(inputs.Format, f)
		f.Close()
		if parseErr != nil {
			status = scan.RunStatusFailed
			errText = strings.TrimSpace(errText + " parse: " + parseErr.Error())
		} else {
			if item.Engine == "naabu" {
				for i := range res.Assets {
					for j := range res.Assets[i].OpenPorts {
						if res.Assets[i].OpenPorts[j].Protocol == "" {
							res.Assets[i].OpenPorts[j].Protocol = "tcp"
						}
					}
				}
			}
			if item.Engine == "httpx" {
				if ids := c.uploadScreenshots(ctx, claim, workDir, outputPath); len(ids) > 0 {
					for i := range res.Assets {
						if key, _ := ingest.URL(res.Assets[i].URL); key != "" {
							res.Assets[i].ScreenshotArtifactID = ids[key]
						}
					}
					attachInputScreenshots(res, targets, ids)
				}
			}
			if item.Engine == "urls" || item.Engine == "rad" {
				filterURLResult(res, targets, item.Params)
			}
			observations = observationsFromResult(res, item.Params)
		}
		// A redacting stage (secrets) must not persist the raw engine output:
		// it contains the plaintext values the parser just masked.
		if !paramsRedact(item.Params) {
			if _, err := c.uploadArtifact(ctx, claim, outputPath, "raw"); err != nil {
				log.Printf("[scan-node] artifact work %d: %v", item.ID, err)
			}
		}
	} else if runErr == nil {
		status = scan.RunStatusFailed
		errText = "engine produced no output file"
	}
	if runErr != nil {
		status = scan.RunStatusFailed
	}
	return c.finish(ctx, claim, status, exitCode, errText, observations)
}

// materializeScanContent turns operator-managed content ids into files the
// engine container can read under /work. It must run before the engine args
// are built: ffuf/dnsx take a wordlist path and nuclei takes template paths.
func (c *nodeClient) materializeScanContent(ctx context.Context, params json.RawMessage, workDir string) (json.RawMessage, error) {
	if len(bytes.TrimSpace(params)) == 0 {
		return params, nil
	}
	var p map[string]any
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, fmt.Errorf("scan params: %w", err)
	}
	wordlistID, templateIDs, err := scan.ContentRefs(p)
	if err != nil {
		return nil, err
	}
	if wordlistID == 0 && len(templateIDs) == 0 {
		return params, nil
	}
	if wordlistID > 0 {
		path, err := c.fetchScanContent(ctx, wordlistID, workDir)
		if err != nil {
			return nil, err
		}
		delete(p, scan.ParamWordlistContentID)
		p["wordlist"] = path
	}
	if len(templateIDs) > 0 {
		templates := splitTemplateList(p["templates"])
		seen := map[string]bool{}
		out := make([]string, 0, len(templates)+len(templateIDs))
		for _, existing := range templates {
			if !seen[existing] {
				seen[existing] = true
				out = append(out, existing)
			}
		}
		for _, id := range templateIDs {
			path, err := c.fetchScanContent(ctx, id, workDir)
			if err != nil {
				return nil, err
			}
			if !seen[path] {
				seen[path] = true
				out = append(out, path)
			}
		}
		delete(p, scan.ParamTemplateContentIDs)
		p["templates"] = out
	}
	return json.Marshal(p)
}

// fetchScanContent downloads one immutable content row and links it into the
// work dir. Content is cached per node because the id never changes bytes;
// concurrent work items share a single download.
func (c *nodeClient) fetchScanContent(ctx context.Context, id int64, workDir string) (string, error) {
	c.contentMu.Lock()
	defer c.contentMu.Unlock()
	cacheDir := filepath.Join(c.cfg.workRoot, "suncrow-content")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return "", fmt.Errorf("content cache: %w", err)
	}
	var cached string
	cacheBase := fmt.Sprintf("content-v2-%d", id)
	for _, ext := range []string{".yaml", ".txt"} {
		candidate := filepath.Join(cacheDir, cacheBase+ext)
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			cached = candidate
			break
		}
	}
	if cached == "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet,
			fmt.Sprintf("%s/content/%d", c.apiBase(), id), nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("Authorization", "Bearer "+c.nodeToken())
		resp, err := c.http.Do(req)
		if err != nil {
			return "", fmt.Errorf("content %d: %w", id, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("content %d: %w", id, responseError(resp))
		}
		if resp.ContentLength > int64(scan.MaxScanContentBytes) {
			return "", fmt.Errorf("content %d exceeds the %d byte limit", id, scan.MaxScanContentBytes)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, int64(scan.MaxScanContentBytes)+1))
		if err != nil {
			return "", fmt.Errorf("content %d: %w", id, err)
		}
		if len(body) == 0 || len(body) > scan.MaxScanContentBytes {
			return "", fmt.Errorf("content %d is empty or exceeds the %d byte limit", id, scan.MaxScanContentBytes)
		}
		want := strings.TrimSpace(resp.Header.Get("X-Content-SHA256"))
		if want == "" {
			return "", fmt.Errorf("content %d: control plane did not send a sha256", id)
		}
		sum := sha256.Sum256(body)
		if !strings.EqualFold(want, hex.EncodeToString(sum[:])) {
			return "", fmt.Errorf("content %d: sha256 mismatch", id)
		}
		ext := ".bin"
		switch resp.Header.Get("X-Content-Kind") {
		case "wordlist":
			ext = ".txt"
			body = scan.NormalizeWordlist(body)
			if len(body) == 0 {
				return "", fmt.Errorf("content %d: wordlist has no scanner-visible entries", id)
			}
		case "nuclei_template":
			ext = ".yaml"
		default:
			return "", fmt.Errorf("content %d: unknown kind %q", id, resp.Header.Get("X-Content-Kind"))
		}
		cached = filepath.Join(cacheDir, cacheBase+ext)
		tmp := cached + ".tmp"
		if err := os.WriteFile(tmp, body, 0o600); err != nil {
			return "", fmt.Errorf("content %d: %w", id, err)
		}
		if err := os.Rename(tmp, cached); err != nil {
			_ = os.Remove(tmp)
			return "", fmt.Errorf("content %d: %w", id, err)
		}
	}
	name := filepath.Base(cached)
	dest := filepath.Join(workDir, name)
	if err := os.Link(cached, dest); err != nil {
		src, openErr := os.Open(cached)
		if openErr != nil {
			return "", fmt.Errorf("content %d: %w", id, openErr)
		}
		defer src.Close()
		dst, createErr := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if createErr != nil {
			return "", fmt.Errorf("content %d: %w", id, createErr)
		}
		if _, copyErr := io.Copy(dst, src); copyErr != nil {
			_ = dst.Close()
			return "", fmt.Errorf("content %d: %w", id, copyErr)
		}
		if closeErr := dst.Close(); closeErr != nil {
			return "", fmt.Errorf("content %d: %w", id, closeErr)
		}
	}
	return "/work/" + name, nil
}

func (c *nodeClient) leaseHeartbeat(ctx context.Context, cancel context.CancelFunc, workItemID int64) {
	ticker := time.NewTicker(c.cfg.leaseHeartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			status, body, err := c.postJSON(ctx, fmt.Sprintf("/work/%d/heartbeat", workItemID),
				map[string]any{"instance_id": c.cfg.instanceID}, true)
			if err != nil {
				log.Printf("[scan-node] work %d heartbeat: %v", workItemID, err)
				continue
			}
			if status == http.StatusGone || status == http.StatusConflict {
				log.Printf("[scan-node] work %d cancelled/stale: %s", workItemID, strings.TrimSpace(string(body)))
				cancel()
				return
			}
		}
	}
}

func (c *nodeClient) finish(ctx context.Context, claim scan.WorkClaim, status string, exitCode int, errText string, observations []scan.ScanObservation) error {
	if !claim.PartialResults {
		// Older control planes ignore ScanResultBatch.Partial and finalize the
		// work item on the first POST. Keep the original single-batch upload so
		// a rolling upgrade cannot drop everything after the first chunk.
		raw, err := json.Marshal(scan.ScanResultBatch{
			WorkItemID: claim.WorkItem.ID, LeaseEpoch: claim.WorkItem.LeaseEpoch,
			NodeInstanceID: c.cfg.instanceID, Engine: claim.WorkItem.Engine,
			EngineVersion: claim.EnginePack.Version, Status: status, ExitCode: &exitCode,
			Error: errText, Observations: observations,
		})
		if err != nil {
			return err
		}
		_, err = c.postResultRaw(ctx, claim.WorkItem.ID, raw)
		return err
	}
	base := resultBatchWire{
		WorkItemID: claim.WorkItem.ID, LeaseEpoch: claim.WorkItem.LeaseEpoch,
		NodeInstanceID: c.cfg.instanceID, Engine: claim.WorkItem.Engine,
		EngineVersion: claim.EnginePack.Version,
	}
	return eachResultChunk(base, status, exitCode, errText, resultUploadChunkBytes, observations,
		func(partial bool, chunk []json.RawMessage) (bool, error) {
			wire := base
			wire.Observations = chunk
			wire.Partial = partial
			if !partial {
				wire.Status = status
				wire.ExitCode = &exitCode
				wire.Error = errText
			}
			raw, err := json.Marshal(wire)
			if err != nil {
				return true, err
			}
			return c.postResultRaw(ctx, claim.WorkItem.ID, raw)
		})
}

func eachResultChunk(
	base resultBatchWire, status string, exitCode int, errText string, budget int,
	observations []scan.ScanObservation,
	send func(partial bool, observations []json.RawMessage) (bool, error),
) error {
	if budget <= 0 {
		budget = resultUploadChunkBytes
	}
	overhead, err := resultBatchOverhead(base, status, exitCode, errText)
	if err != nil {
		return err
	}
	chunk := make([]json.RawMessage, 0, 16)
	used := overhead
	for i := range observations {
		raw, err := json.Marshal(&observations[i])
		if err != nil {
			return fmt.Errorf("marshal observation %d: %w", i, err)
		}
		if len(chunk) > 0 && used+len(raw)+1 > budget {
			if stop, err := send(true, chunk); err != nil || stop {
				return err
			}
			chunk = make([]json.RawMessage, 0, 16)
			used = overhead
		}
		chunk = append(chunk, raw)
		used += len(raw) + 1
	}
	_, err = send(false, chunk)
	return err
}

// resultUploadChunkBytes keeps one result POST comfortably below the control
// plane's 32 MiB JSON limit. Raw HTML bodies can expand several times under
// JSON escaping, so chunk boundaries are measured on the marshaled
// observations rather than on the raw response length.
const resultUploadChunkBytes = 8 << 20

// resultBatchWire is the scan-node view of scan.ScanResultBatch. Observations
// are pre-marshaled so a large body is escaped exactly once per upload attempt.
type resultBatchWire struct {
	WorkItemID     int64             `json:"work_item_id"`
	LeaseEpoch     int64             `json:"lease_epoch"`
	NodeInstanceID string            `json:"node_instance_id"`
	Engine         string            `json:"engine"`
	EngineVersion  string            `json:"engine_version,omitempty"`
	Status         string            `json:"status,omitempty"`
	ExitCode       *int              `json:"exit_code,omitempty"`
	Error          string            `json:"error,omitempty"`
	Partial        bool              `json:"partial,omitempty"`
	Observations   []json.RawMessage `json:"observations"`
}

func resultBatchOverhead(base resultBatchWire, status string, exitCode int, errText string) (int, error) {
	partial := base
	partial.Partial = true
	partial.Observations = nil
	partialRaw, err := json.Marshal(partial)
	if err != nil {
		return 0, err
	}
	final := base
	final.Status = status
	final.ExitCode = &exitCode
	final.Error = errText
	final.Observations = nil
	finalRaw, err := json.Marshal(final)
	if err != nil {
		return 0, err
	}
	return max(len(partialRaw), len(finalRaw)) + 2, nil
}

func (c *nodeClient) postResultRaw(ctx context.Context, workItemID int64, raw []byte) (bool, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return true, ctx.Err()
			case <-time.After(time.Duration(attempt) * 2 * time.Second):
			}
		}
		code, body, err := c.postRawJSON(ctx, fmt.Sprintf("/work/%d/result", workItemID), raw, true)
		if err != nil {
			lastErr = err
			continue
		}
		switch {
		case code == http.StatusOK:
			return false, nil
		case code == http.StatusConflict || code == http.StatusGone:
			// The control plane already finalized this lease (for example the
			// POST committed but its response was lost, or an earlier chunk
			// already finalized the work item) or cancelled the job. Retrying
			// cannot help.
			log.Printf("[scan-node] work %d result not applied: %s", workItemID, strings.TrimSpace(string(body)))
			return true, nil
		case code >= 500:
			lastErr = fmt.Errorf("result status %d: %s", code, strings.TrimSpace(string(body)))
			continue
		default:
			return true, fmt.Errorf("result status %d: %s", code, strings.TrimSpace(string(body)))
		}
	}
	return true, lastErr
}

func (c *nodeClient) engineImage(claim scan.WorkClaim) (string, error) {
	image := c.cfg.engineImage
	digest := ""
	if claim.EnginePack != nil {
		if claim.EnginePack.Image != "" {
			image = claim.EnginePack.Image
		}
		digest = claim.EnginePack.ImageDigest
	}
	if strings.HasPrefix(digest, "sha256:") {
		return image + "@" + digest, nil
	}
	if !c.cfg.allowUnpinned {
		return "", fmt.Errorf(
			"engine pack %s is not pinned by sha256; set SUNCROW_SCAN_ALLOW_UNPINNED=1 only for a local development image",
			claim.WorkItem.Engine,
		)
	}
	log.Printf("[scan-node] engine pack %s is unpinned; using the local image as allowed by SUNCROW_SCAN_ALLOW_UNPINNED", claim.WorkItem.Engine)
	return image, nil
}

func dockerArgs(cfg config, name, workDir, image, engine string, needsRaw bool, egressLabel string, screenshot bool, args []string) []string {
	memory := cfg.engineMemory
	pidsLimit := "256"
	if screenshot {
		memory = screenshotEngineMemory(memory)
		// Chromium's renderer/zygote tree silently produces a zero-byte PNG
		// under a pids cgroup on image-heavy pages. Memory and CPU limits still
		// bound the engine, and the engine image is trusted.
		pidsLimit = ""
	}
	out := []string{
		"run", "--rm", "--name", name,
		"--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges",
		"--memory", memory, "--memory-swap", memory,
		"--cpus", cfg.engineCPUs,
		// Chromium extracts and execs its leakless helper under TMPDIR. The
		// container still has a read-only rootfs, no-new-privileges and all
		// capabilities dropped, so the tmpfs must allow execution.
		"--tmpfs", "/tmp:rw,exec,nosuid,nodev,size=256m",
		"--network", cfg.dockerNetwork,
		"-v", workDir + ":/work:rw", "-w", "/work",
		"--label", "suncrow.scan=true",
		"--label", "suncrow.node_instance_id=" + cfg.instanceID,
	}
	if pidsLimit != "" {
		out = append(out, "--pids-limit", pidsLimit)
	}
	if needsRaw {
		// UDP scans must read ICMP errors (and send packets below connect()).
		// The container stays read-only with every other capability dropped and
		// keeps its memory/CPU limits; only NET_RAW is re-added.
		out = append(out, "--user", "0:0", "--cap-add", "NET_RAW")
	}
	if screenshot {
		// Chromium crashes to a zero-byte PNG when its shared-memory segment is
		// exhausted. Docker's 64 MiB default is not enough for image-heavy pages.
		out = append(out, "--shm-size", "512m")
	}
	if spec, ok := scan.EngineSpecFor(engine); ok {
		binary := spec.Binary
		if !strings.HasPrefix(binary, "/") {
			binary = "/usr/local/bin/" + binary
		}
		out = append(out, "--entrypoint", binary)
	}
	if cfg.egressProxy != "" && egressLabel != scan.DirectEgressLabel {
		out = append(out, "-e", "HTTP_PROXY="+cfg.egressProxy, "-e", "HTTPS_PROXY="+cfg.egressProxy,
			"-e", "ALL_PROXY="+cfg.egressProxy)
	}
	out = append(out, image)
	return append(out, args...)
}

// scanNeedsRawSockets reports whether an engine invocation needs raw-socket
// privileges. nmap needs them for UDP scanning and rustscan always needs them
// for its SYN scan; every other engine keeps the hardened unprivileged default.
func scanNeedsRawSockets(engine string, params json.RawMessage) bool {
	if engine == "rustscan" {
		return true
	}
	if engine != "nmap" {
		return false
	}
	var p map[string]any
	if json.Unmarshal(params, &p) != nil {
		return false
	}
	switch strings.ToLower(paramString(p, "protocol")) {
	case "udp", "both", "tcp,udp", "udp,tcp":
		return true
	}
	return false
}

// screenshotEngineMemory raises the engine limit for Chromium-backed jobs. The
// caller's explicit setting is kept when it is already at least 2 GiB.
func screenshotEngineMemory(configured string) string {
	if mib, ok := memoryMiB(configured); ok && mib >= 2048 {
		return configured
	}
	return "2g"
}

func memoryMiB(raw string) (int, bool) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return 0, false
	}
	mult := 1
	switch raw[len(raw)-1] {
	case 'g':
		mult = 1024
		raw = raw[:len(raw)-1]
	case 'm':
		raw = raw[:len(raw)-1]
	case 'k':
		mult = 1
		raw = raw[:len(raw)-1]
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, false
	}
	if mult == 1 && raw != strings.TrimSpace(raw) {
		return 0, false
	}
	return n * mult, true
}

// scanTargetIPVersion classifies a work item's target list for nmap/naabu.
// "6" means every non-empty target is an IPv6 literal or IPv6 CIDR, "4" means
// no IPv6 literal is present (hostnames keep the IPv4 default), and "mixed"
// means both literal families are present.
func scanTargetIPVersion(targets []string) string {
	hasIPv4, hasIPv6 := false, false
	for _, raw := range targets {
		target := strings.TrimSpace(raw)
		if target == "" {
			continue
		}
		if ip := net.ParseIP(strings.Trim(target, "[]")); ip != nil {
			if ip.To4() == nil {
				hasIPv6 = true
			} else {
				hasIPv4 = true
			}
			continue
		}
		if _, network, err := net.ParseCIDR(target); err == nil {
			if network.IP.To4() == nil {
				hasIPv6 = true
			} else {
				hasIPv4 = true
			}
			continue
		}
		// Hostnames and URLs use the engine default (IPv4) unless the operator
		// pins ip_version explicitly.
		hasIPv4 = true
	}
	switch {
	case hasIPv6 && hasIPv4:
		return "mixed"
	case hasIPv6:
		return "6"
	case hasIPv4:
		return "4"
	}
	return ""
}

// withIPVersion adds ip_version to engine params unless the workflow already
// set it. Keeping this in params (instead of a new engineCommand argument)
// preserves the node's existing engine contract and lets operators override it.
func withIPVersion(params json.RawMessage, version string) json.RawMessage {
	if version == "" {
		return params
	}
	var p map[string]any
	if err := json.Unmarshal(params, &p); err != nil || p == nil {
		p = map[string]any{}
	}
	if _, exists := p["ip_version"]; exists {
		return params
	}
	p["ip_version"] = version
	out, err := json.Marshal(p)
	if err != nil {
		return params
	}
	return out
}

// fingerprintxTargets expands the ports discovered for each target into the
// HOST:PORT lines fingerprintx expects. It never guesses a port list: without
// a preceding port scan the work item fails with a clear operator message.
func fingerprintxTargets(targets []string, ports map[string]string) ([]string, error) {
	const maxPairs = 50000
	out := make([]string, 0, len(targets))
	seen := map[string]struct{}{}
	for _, raw := range targets {
		target := strings.TrimSpace(raw)
		if target == "" {
			continue
		}
		spec := strings.TrimSpace(ports[target])
		if spec == "" {
			continue
		}
		for _, part := range strings.Split(spec, ",") {
			port, err := strconv.Atoi(strings.TrimSpace(part))
			if err != nil || port < 1 || port > 65535 {
				continue
			}
			pair := net.JoinHostPort(target, strconv.Itoa(port))
			if _, ok := seen[pair]; ok {
				continue
			}
			seen[pair] = struct{}{}
			out = append(out, pair)
			if len(out) > maxPairs {
				return nil, fmt.Errorf("fingerprintx work item has more than %d target:port pairs; reduce the batch size or port range", maxPairs)
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("fingerprintx needs open ports from a preceding port scan; add a naabu stage before it")
	}
	return out, nil
}

func engineCommand(engine string, params json.RawMessage, discoveredPorts string) ([]string, string, error) {
	var p map[string]any
	_ = json.Unmarshal(params, &p)
	switch engine {
	case "subfinder":
		return []string{"-dL", "/work/input.txt", "-silent", "-o", "/work/output.txt"}, "output.txt", nil
	case "dnsx":
		wordlist := paramString(p, "wordlist")
		if wordlist == "" {
			var err error
			wordlist, err = builtinWordlistPath("dnsx", paramString(p, scan.ParamWordlistProfile))
			if err != nil {
				return nil, "", err
			}
		}
		args := []string{"-d", "/work/input.txt", "-w", wordlist, "-silent", "-o", "/work/output.txt"}
		// A wildcard root resolves every invented label. Auto-wildcard keeps the
		// dictionary run useful without reporting thousands of fake hosts.
		if paramBool(p, "auto_wildcard", true) {
			args = append(args, "-auto-wildcard")
			if threshold := paramInt(p, "wildcard_threshold", 0); threshold > 0 {
				args = append(args, "-wt", strconv.Itoa(threshold))
			}
		}
		if resolvers := paramString(p, "resolvers"); resolvers != "" {
			args = append(args, "-r", resolvers)
		}
		if threads := paramInt(p, "threads", 0); threads > 0 {
			args = append(args, "-t", strconv.Itoa(threads))
		}
		if rate := paramInt(p, "rate", 0); rate > 0 {
			args = append(args, "-rl", strconv.Itoa(rate))
		}
		if retries := paramInt(p, "retries", 0); retries > 0 {
			args = append(args, "-retry", strconv.Itoa(retries))
		}
		return args, "output.txt", nil
	case "httpx":
		threads := paramInt(p, "threads", defaultScanThreads())
		screenshot := screenshotRequested(params)
		if screenshot {
			threads = min(threads, defaultScreenshotThreads())
		}
		args := []string{"-l", "/work/input.txt", "-json", "-silent", "-o", "/work/output.jsonl",
			"-threads", strconv.Itoa(threads)}
		// httpx v1.6.9 drops screenshot_path when -bp and -ss are passed
		// together: the job succeeds but no screenshot file is produced.
		// Screenshot runs therefore skip the body capture by default; the
		// screenshot collector only needs the page image, while regular scan
		// stages keep the raw response body for fingerprint matching.
		//
		// -bp strips HTML tags by default, which hides exactly the markup and
		// inline script fragments most fingerprint rules look for, so raw mode
		// is required. The value must use -bp=N: "-bp N" leaves the default 100
		// character preview and treats N as a positional input.
		if preview := paramInt(p, "body_preview", ingest.MaxBodyPreviewBytes); preview > 0 && !screenshot {
			if preview > ingest.MaxBodyPreviewBytes {
				preview = ingest.MaxBodyPreviewBytes
			}
			args = append(args, "-bp="+strconv.Itoa(preview), "-strip=false")
		}
		if ua := scanUserAgent(); ua != "" {
			args = append(args, "-H", "User-Agent: "+ua)
		}
		if rate := paramInt(p, "rate", defaultScanRate()); rate > 0 {
			args = append(args, "-rl", strconv.Itoa(rate))
		}
		if v := paramInt(p, "timeout", 0); v > 0 {
			args = append(args, "-timeout", strconv.Itoa(v))
		}
		if hasParam(p, "retries") {
			args = append(args, "-retries", strconv.Itoa(paramInt(p, "retries", 0)))
		}
		for _, flag := range []struct {
			key  string
			args []string
		}{
			{"web_server", []string{"-web-server"}},
			{"cdn", []string{"-cdn"}},
			{"waf", []string{"-irh"}},
			{"jarm", []string{"-jarm"}},
			{"hash", []string{"-hash", "mmh3"}},
			{"tls", []string{"-tls-grab"}},
			{"favicon", []string{"-favicon"}},
			{"screenshot", []string{"-ss", "-esb", "-ehb", "-system-chrome", "-ho=-no-sandbox"}},
		} {
			// Screenshots are opt-in: a browser per target is expensive and the
			// automatic screenshot workflow owns capture. Other enrichment
			// flags keep their historical default-on behaviour.
			defaultOn := flag.key != "screenshot"
			if paramBool(p, flag.key, defaultOn) {
				args = append(args, flag.args...)
				if flag.key == "screenshot" {
					if v := paramInt(p, "screenshot_timeout", 0); v > 0 {
						args = append(args, "-st", strconv.Itoa(v))
					}
					if v := paramInt(p, "screenshot_idle", 0); v > 0 {
						args = append(args, "-sid", strconv.Itoa(v))
					}
				}
			}
		}
		return args, "output.jsonl", nil
	case "naabu":
		args := []string{"-list", "/work/input.txt", "-json", "-silent", "-o", "/work/output.jsonl"}
		switch strings.ToLower(paramString(p, "ip_version")) {
		case "6":
			args = append(args, "-iv", "6")
		case "4,6", "mixed", "both":
			args = append(args, "-iv", "4,6")
		}
		if rate := paramInt(p, "rate", defaultScanRate()); rate > 0 {
			args = append(args, "-rate", strconv.Itoa(rate))
		}
		if ports := paramString(p, "ports"); ports != "" {
			if !validPortSpec(ports) {
				return nil, "", fmt.Errorf("invalid port list %q", ports)
			}
			args = append(args, "-p", ports)
		} else if top := paramString(p, "top_ports"); top != "" {
			if top != "full" && !allDigits(top) {
				return nil, "", fmt.Errorf("invalid top_ports %q", top)
			}
			args = append(args, "-top-ports", top)
		}
		return args, "output.jsonl", nil
	case "rustscan":
		args := []string{"-a", "/work/input.txt", "-g", "--no-banner", "--no-config"}
		if ports := paramString(p, "ports"); ports != "" {
			var err error
			args, err = appendRustscanPorts(args, ports)
			if err != nil {
				return nil, "", err
			}
		} else if top := strings.TrimSpace(paramString(p, "top_ports")); top != "" {
			switch top {
			case "1000", "top":
				args = append(args, "--top")
			case "full":
				args = append(args, "-r", "1-65535")
			default:
				return nil, "", fmt.Errorf("rustscan only supports top_ports=1000 or full, got %q", top)
			}
		} else {
			args = append(args, "--top")
		}
		if ulimit := paramInt(p, "ulimit", 5000); ulimit > 0 {
			if ulimit < 1024 {
				ulimit = 1024
			}
			if ulimit > 65535 {
				ulimit = 65535
			}
			args = append(args, "-u", strconv.Itoa(ulimit))
		}
		if batch := paramInt(p, "batch_size", 0); batch > 0 {
			if batch > 65535 {
				batch = 65535
			}
			args = append(args, "-b", strconv.Itoa(batch))
		}
		if tries := paramInt(p, "tries", 0); tries > 0 {
			args = append(args, "--tries", strconv.Itoa(tries))
		}
		if timeoutMS := paramInt(p, "timeout_ms", 0); timeoutMS > 0 {
			if timeoutMS < 100 {
				timeoutMS = 100
			}
			if timeoutMS > 60000 {
				timeoutMS = 60000
			}
			args = append(args, "-t", strconv.Itoa(timeoutMS))
		}
		if order := strings.ToLower(paramString(p, "scan_order")); order != "" {
			if order != "serial" && order != "random" {
				return nil, "", fmt.Errorf("rustscan scan_order must be serial or random")
			}
			args = append(args, "--scan-order", order)
		}
		if resolvers := paramString(p, "resolvers"); resolvers != "" {
			args = append(args, "--resolver", resolvers)
		}
		if paramBool(p, "udp", false) {
			args = append(args, "--udp")
		}
		return args, "output.txt", nil
	case "katana":
		threads := paramInt(p, "threads", defaultScanThreads())
		args := []string{"-list", "/work/input.txt", "-jsonl", "-silent", "-o", "/work/output.jsonl",
			"-c", strconv.Itoa(threads)}
		if ua := scanUserAgent(); ua != "" {
			args = append(args, "-H", "User-Agent: "+ua)
		}
		if rate := paramInt(p, "rate", defaultScanRate()); rate > 0 {
			args = append(args, "-rl", strconv.Itoa(rate))
		}
		// JS endpoint parsing is what exposes SPA routes and API calls that the
		// rendered HTML never links. It is cheap enough to keep on by default;
		// jsluice stays opt-in because it is memory intensive.
		jsCrawl := paramBool(p, "js_crawl", true)
		if jsCrawl {
			args = append(args, "-jc")
		}
		if paramBool(p, "jsluice", false) {
			args = append(args, "-jsl")
		}
		if paramBool(p, "xhr_extraction", jsCrawl) {
			args = append(args, "-xhr")
		}
		if paramBool(p, "form_extraction", false) {
			args = append(args, "-fx")
		}
		if paramBool(p, "tech_detect", true) {
			args = append(args, "-td")
		}
		if paramBool(p, "headless", false) {
			args = append(args, "-hl", "-nos")
			if paramBool(p, "system_chrome", true) {
				args = append(args, "-sc")
			}
		}
		depth := paramInt(p, "depth", 0)
		if depth > 10 {
			depth = 10
		}
		if known := allowedList(p["known_files"], map[string]bool{"all": true, "robotstxt": true, "sitemapxml": true}); len(known) > 0 {
			// Katana only crawls known files reliably at depth >= 3.
			if depth < 3 {
				depth = 3
			}
			args = append(args, "-kf", strings.Join(known, ","))
		}
		if depth > 0 {
			args = append(args, "-d", strconv.Itoa(depth))
		}
		switch strings.ToLower(paramString(p, "field_scope")) {
		case "rdn", "fqdn", "dn":
			args = append(args, "-fs", strings.ToLower(paramString(p, "field_scope")))
		}
		if exts := splitTemplateList(p["extension_filter"]); len(exts) > 0 {
			args = append(args, "-ef", strings.Join(exts, ","))
		}
		if v := paramInt(p, "timeout", 0); v > 0 {
			args = append(args, "-timeout", strconv.Itoa(v))
		}
		if hasParam(p, "retry") {
			args = append(args, "-retry", strconv.Itoa(paramInt(p, "retry", 1)))
		}
		if dur := paramString(p, "crawl_duration"); validCrawlDuration(dur) {
			args = append(args, "-ct", dur)
		}
		if paramBool(p, "disable_redirects", false) {
			args = append(args, "-dr")
		}
		if paramBool(p, "ignore_query_params", false) {
			args = append(args, "-iqp")
		}
		return args, "output.jsonl", nil
	case "rad":
		// rad writes one "METHOD URL" line per request. Using its text output
		// instead of --json-output keeps request/response bodies inside the
		// engine container.
		args := []string{
			"--url-file", "/work/input.txt",
			"--text-output", "/work/output.txt",
			"--no-banner",
			"--log-level", "error",
		}
		// rad does not read HTTP_PROXY itself. The engine container receives it
		// for proxy-labelled work items, so forward it explicitly or the browser
		// would bypass the node's egress policy.
		if proxy := strings.TrimSpace(os.Getenv("HTTP_PROXY")); proxy != "" {
			args = append(args, "--http-proxy", proxy)
		}
		return args, "output.txt", nil
	case "nuclei":
		// nuclei multiplexes thousands of templates over one target. With fewer
		// workers than the rate limit allows, per-request latency (not the rate
		// limit) becomes the ceiling: at -rl 25 and -c 6 a single host took almost
		// eight minutes. Keep the worker count at or above the rate so -rl is the
		// brake that actually paces the scan.
		rate := paramInt(p, "rate", defaultNucleiRate())
		threads := paramInt(p, "threads", defaultScanThreads())
		if rate > threads {
			threads = rate
		}
		args := []string{"-l", "/work/input.txt", "-jsonl", "-silent", "-o", "/work/output.jsonl",
			"-c", strconv.Itoa(threads)}
		if ua := scanUserAgent(); ua != "" {
			args = append(args, "-H", "User-Agent: "+ua)
		}
		if rate > 0 {
			args = append(args, "-rl", strconv.Itoa(rate))
		}
		templateURLs := splitTemplateList(p["template_urls"])
		workflowURLs := splitTemplateList(p["workflow_urls"])
		if len(templateURLs) > 0 {
			args = append(args, "-turl", strings.Join(templateURLs, ","))
		}
		if len(workflowURLs) > 0 {
			args = append(args, "-wurl", strings.Join(workflowURLs, ","))
		}
		// Online templates deliberately replace the baked-in baseline: an
		// operator who names a specific POC usually wants only that POC, not the
		// whole default tree running alongside it. include_default_templates
		// brings the baseline back when both are wanted.
		explicitTemplates := splitTemplateList(p["templates"])
		runTemplateSet := len(explicitTemplates) > 0 ||
			paramBool(p, "include_default_templates", len(templateURLs) == 0 && len(workflowURLs) == 0)
		if runTemplateSet {
			templates := explicitTemplates
			if len(templates) == 0 {
				templates = nucleiTemplateSet(p)
			}
			// The baseline set intentionally skips the heavy DAST tree, so an
			// explicit dast:true must opt that directory back in.
			if paramBool(p, "dast", false) && len(explicitTemplates) == 0 {
				templates = append(templates, dastTemplatesDir)
			}
			if len(templates) > 0 {
				args = append(args, "-t", strings.Join(templates, ","))
			}
		}
		if templateIDs := splitTemplateList(p["template_ids"]); len(templateIDs) > 0 {
			args = append(args, "-id", strings.Join(dedupeTemplateIDs(templateIDs), ","))
		}
		if sev, ok := p["severity"].([]any); ok && len(sev) > 0 {
			vals := make([]string, 0, len(sev))
			for _, v := range sev {
				if s, ok := v.(string); ok {
					vals = append(vals, s)
				}
			}
			if len(vals) > 0 {
				args = append(args, "-severity", strings.Join(vals, ","))
			}
		}
		// DAST fuzzing is deliberately opt-in: it sends mutation payloads and
		// is much noisier than the baseline template tree.
		if paramBool(p, "dast", false) {
			args = append(args, "-dast")
		}
		if paramBool(p, "headless", false) {
			args = append(args, "-headless")
			if paramBool(p, "system_chrome", true) {
				args = append(args, "-sc")
			}
			if v := paramInt(p, "page_timeout", 0); v > 0 {
				args = append(args, "-page-timeout", strconv.Itoa(v))
			}
		}
		if v := paramInt(p, "timeout", 0); v > 0 {
			args = append(args, "-timeout", strconv.Itoa(v))
		}
		if hasParam(p, "retry") {
			args = append(args, "-retries", strconv.Itoa(paramInt(p, "retry", 1)))
		}
		return args, "output.jsonl", nil
	case "nmap":
		protocol := strings.ToLower(paramString(p, "protocol"))
		if protocol == "" {
			protocol = "tcp"
		}
		args := []string{"-iL", "/work/input.txt", "-Pn"}
		switch protocol {
		case "tcp":
			args = append(args, "-sT")
		case "udp":
			args = append(args, "-sU")
		case "both", "tcp,udp", "udp,tcp":
			args = append(args, "-sSU")
			protocol = "both"
		default:
			return nil, "", fmt.Errorf("unsupported nmap protocol %q (want tcp, udp or both)", protocol)
		}
		if paramBool(p, "service_detection", true) {
			args = append(args, "-sV")
		}
		args = append(args, "-oX", "/work/output.xml")
		switch strings.ToLower(paramString(p, "ip_version")) {
		case "6":
			args = append(args, "-6")
		case "4,6", "mixed", "both":
			return nil, "", errors.New("nmap requires IPv4 and IPv6 targets in separate work items")
		}
		if strings.TrimSpace(discoveredPorts) != "" {
			if !validPortSpec(discoveredPorts) {
				return nil, "", fmt.Errorf("invalid discovered port list %q", discoveredPorts)
			}
			args = append(args, "-p", discoveredPorts)
		} else if ports := paramString(p, "ports"); ports != "" {
			if !validPortSpec(ports) {
				return nil, "", fmt.Errorf("invalid port list %q", ports)
			}
			args = append(args, "-p", ports)
		} else if top := paramString(p, "top_ports"); top != "" {
			if !allDigits(top) {
				return nil, "", fmt.Errorf("invalid top_ports %q", top)
			}
			args = append(args, "--top-ports", top)
		} else if protocol == "udp" {
			args = append(args, "--top-ports", "100")
		}
		if intensity := paramInt(p, "version_intensity", 0); intensity > 0 && intensity <= 9 {
			args = append(args, "--version-intensity", strconv.Itoa(intensity))
		}
		scripts, err := nmapScripts(p, protocol)
		if err != nil {
			return nil, "", err
		}
		if len(scripts) > 0 {
			args = append(args, "--script", strings.Join(scripts, ","))
			timeout := paramInt(p, "nse_timeout", 60)
			if timeout > 0 {
				args = append(args, "--script-timeout", strconv.Itoa(timeout)+"s")
			}
		}
		return args, "output.xml", nil
	case "fingerprintx":
		// -w is the per-connection timeout in milliseconds, not a worker count.
		timeout := paramInt(p, "timeout", 2)
		if timeout < 1 {
			timeout = 1
		}
		if timeout > 30 {
			timeout = 30
		}
		args := []string{"-l", "/work/input.txt", "--json", "-o", "/work/output.jsonl",
			"-w", strconv.Itoa(timeout * 1000)}
		// Fast mode only runs the plugin expected for a port, so a service on
		// a non-standard port is silently missed. Completeness is the default;
		// operators can opt into fast mode per stage.
		if paramBool(p, "fast", false) {
			args = append(args, "-f")
		}
		if paramBool(p, "udp", false) {
			args = append(args, "-U")
		}
		return args, "output.jsonl", nil
	case "trufflehog":
		// The helper fetches the assigned in-scope URLs, runs trufflehog over
		// the bodies, and strips Raw/RawV2 before writing output.jsonl. It
		// inherits the container's egress proxy, so downloads follow the same
		// network policy as every other engine.
		maxURLs := paramInt(p, "max_urls", 200)
		if maxURLs < 1 {
			maxURLs = 1
		}
		if maxURLs > 1000 {
			maxURLs = 1000
		}
		maxBytes := paramInt(p, "max_bytes", 5<<20)
		if maxBytes < 64<<10 {
			maxBytes = 64 << 10
		}
		if maxBytes > 32<<20 {
			maxBytes = 32 << 20
		}
		timeout := paramInt(p, "timeout", 10)
		if timeout < 1 {
			timeout = 1
		}
		if timeout > 60 {
			timeout = 60
		}
		concurrency := paramInt(p, "concurrency", 8)
		if concurrency < 1 {
			concurrency = 1
		}
		if concurrency > 32 {
			concurrency = 32
		}
		args := []string{
			"--input", "/work/input.txt",
			"--out", "/work/output.jsonl",
			"--dir", "/work/secret-input",
			"--max-urls", strconv.Itoa(maxURLs),
			"--max-bytes", strconv.Itoa(maxBytes),
			"--timeout", strconv.Itoa(timeout) + "s",
			"--concurrency", strconv.Itoa(concurrency),
		}
		if !paramBool(p, "verify", false) {
			args = append(args, "--no-verification")
		}
		return args, "output.jsonl", nil
	}
	return nil, "", fmt.Errorf("unsupported engine %q", engine)
}

// NSE scripts run inside the target's protocol stack, so the allowlist keeps
// the engine to non-intrusive discovery. Categories that can brute-force,
// exploit or flood a service are rejected outright; operators can still name
// individual scripts from the built-in safe/discovery set.
var (
	nseScriptName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,80}$`)
	portSpec      = regexp.MustCompile(`^[0-9][0-9,\-]*$`)
	nseDenied     = map[string]bool{
		"auth": true, "brute": true, "dos": true, "exploit": true,
		"external": true, "fuzzer": true, "intrusive": true, "malware": true,
		"vuln": true,
	}
	nseDefaultTCP = []string{
		"http-title", "http-headers", "http-methods",
		"http-security-headers", "ssl-cert", "smb-os-discovery",
	}
	nseDefaultUDP = []string{"dns-nsid", "ntp-info", "snmp-info"}
)

func validPortSpec(spec string) bool {
	return len(spec) <= 4096 && portSpec.MatchString(spec)
}

// appendRustscanPorts maps the shared port-spec syntax to rustscan's two
// mutually exclusive forms: -r for one range and -p for a comma-separated
// port list. Mixed ranges and lists are rejected instead of silently scanning
// a different set than the operator requested.
func appendRustscanPorts(args []string, spec string) ([]string, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return args, nil
	}
	if !validPortSpec(spec) {
		return nil, fmt.Errorf("invalid port list %q", spec)
	}
	if strings.Contains(spec, ",") {
		if strings.Contains(spec, "-") {
			return nil, fmt.Errorf("rustscan accepts either a single range or a comma-separated port list")
		}
		for _, part := range strings.Split(spec, ",") {
			port, err := strconv.Atoi(strings.TrimSpace(part))
			if err != nil || port < 1 || port > 65535 {
				return nil, fmt.Errorf("invalid port list %q", spec)
			}
		}
		return append(args, "-p", spec), nil
	}
	if strings.Contains(spec, "-") {
		parts := strings.Split(spec, "-")
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid port range %q", spec)
		}
		start, err1 := strconv.Atoi(parts[0])
		end, err2 := strconv.Atoi(parts[1])
		if err1 != nil || err2 != nil || start < 1 || end > 65535 || start > end {
			return nil, fmt.Errorf("invalid port range %q", spec)
		}
		return append(args, "-r", spec), nil
	}
	port, err := strconv.Atoi(spec)
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("invalid port %q", spec)
	}
	return append(args, "-p", spec), nil
}

func allDigits(s string) bool {
	if s == "" || len(s) > 10 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// nmapScripts merges the safe preset with operator-named scripts. The result is
// a de-duplicated, validated list ready for one --script argument.
func nmapScripts(p map[string]any, protocol string) ([]string, error) {
	var scripts []string
	if paramBool(p, "nse_safe", false) {
		if protocol == "tcp" || protocol == "both" {
			scripts = append(scripts, nseDefaultTCP...)
		}
		if protocol == "udp" || protocol == "both" {
			scripts = append(scripts, nseDefaultUDP...)
		}
	}
	for _, raw := range paramStringList(p, "nse_scripts") {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" {
			continue
		}
		if nseDenied[name] {
			return nil, fmt.Errorf("NSE category %q is not allowed; only safe discovery scripts may run", name)
		}
		if !nseScriptName.MatchString(name) {
			return nil, fmt.Errorf("invalid NSE script name %q", raw)
		}
		scripts = append(scripts, name)
	}
	seen := make(map[string]bool, len(scripts))
	out := scripts[:0]
	for _, name := range scripts {
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	if len(out) > 32 {
		return nil, errors.New("too many NSE scripts (max 32)")
	}
	return out, nil
}

// paramStringList accepts a JSON array or a comma/space separated string.
func paramStringList(p map[string]any, key string) []string {
	value, ok := p[key]
	if !ok {
		return nil
	}
	switch v := value.(type) {
	case string:
		return strings.FieldsFunc(v, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\t' || r == '\n'
		})
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// defaultFFUFWordlist is baked into Dockerfile.scan-engine. A work item names
// its own wordlist when the operator wants a larger or task-specific list.
const defaultFFUFWordlist = "/opt/suncrow/wordlists/common.txt"

// defaultDNSXWordlist is baked into Dockerfile.scan-engine. Operators can
// override it per stage with params.wordlist.
const defaultDNSXWordlist = "/opt/suncrow/wordlists/subdomains.txt"

// Balanced profiles use the pinned SecLists packs baked into the scan image.
// They are opt-in because brute forcing 20k labels or paths is materially
// slower than the curated starter lists.
const (
	balancedDNSXWordlist = "/opt/suncrow/wordlists/subdomains-top20k.txt"
	balancedFFUFWordlist = "/opt/suncrow/wordlists/directories-raft-small.txt"
)

func builtinWordlistPath(engine, profile string) (string, error) {
	profile = strings.ToLower(strings.TrimSpace(profile))
	if profile == "" || profile == scan.WordlistProfileSmall {
		switch engine {
		case "dnsx":
			return defaultDNSXWordlist, nil
		case "ffuf":
			return defaultFFUFWordlist, nil
		}
	}
	if profile == scan.WordlistProfileBalanced {
		switch engine {
		case "dnsx":
			return balancedDNSXWordlist, nil
		case "ffuf":
			return balancedFFUFWordlist, nil
		}
	}
	return "", fmt.Errorf("unsupported wordlist_profile %q for %s: use small or balanced", profile, engine)
}

// ffufCommand builds one ffuf invocation. Unlike the other engines ffuf does
// not accept a target list: the node runs one ffuf work item per URL and
// appends FUZZ to that URL.
func ffufCommand(targets []string, params json.RawMessage) ([]string, string, error) {
	if len(targets) != 1 {
		return nil, "", fmt.Errorf("ffuf requires exactly one target per work item, got %d", len(targets))
	}
	var p map[string]any
	_ = json.Unmarshal(params, &p)
	wordlist := paramString(p, "wordlist")
	if wordlist == "" {
		var err error
		wordlist, err = builtinWordlistPath("ffuf", paramString(p, scan.ParamWordlistProfile))
		if err != nil {
			return nil, "", err
		}
	}
	target := strings.TrimSpace(targets[0])
	if target == "" {
		return nil, "", errors.New("ffuf target is empty")
	}
	if !strings.Contains(target, "FUZZ") {
		target = strings.TrimRight(target, "/") + "/FUZZ"
	}
	args := []string{"-u", target, "-w", wordlist, "-of", "json", "-o", "/work/output.json", "-noninteractive", "-ic"}
	if ua := scanUserAgent(); ua != "" {
		args = append(args, "-H", "User-Agent: "+ua)
	}
	if mc := paramString(p, "match_codes"); mc != "" {
		args = append(args, "-mc", mc)
	} else {
		// Keep redirects and auth walls: they are useful evidence for an
		// authorized directory discovery run, while 404 noise stays out.
		args = append(args, "-mc", "200,204,301,302,307,308,401,403")
	}
	if rate := paramInt(p, "rate", 0); rate > 0 {
		args = append(args, "-rate", strconv.Itoa(rate))
	}
	if threads := paramInt(p, "threads", 0); threads > 0 {
		args = append(args, "-t", strconv.Itoa(threads))
	}
	// Auto-calibration is what makes ffuf usable against wildcard DNS / soft-404
	// pages: ffuf fingerprints the "everything returns 200" baseline and filters
	// those responses instead of reporting thousands of fake hits. It is on by
	// default because a directory scan without it is mostly noise.
	if paramBool(p, "auto_calibrate", true) {
		args = append(args, "-ac")
		if calibration := paramString(p, "calibration_string"); calibration != "" {
			args = append(args, "-acc", calibration)
		}
	}
	if paramBool(p, "recursion", false) {
		args = append(args, "-recursion")
		depth := paramInt(p, "recursion_depth", 1)
		if depth < 1 {
			depth = 1
		}
		args = append(args, "-recursion-depth", strconv.Itoa(depth))
		if strategy := paramString(p, "recursion_strategy"); strategy != "" {
			args = append(args, "-recursion-strategy", strategy)
		}
	}
	return args, "output.json", nil
}

// urlsCommand runs gau. Unlike the other engines it takes one domain per
// argument instead of reading /work/input.txt, because the engine container is
// started without stdin.
func urlsCommand(targets []string, params json.RawMessage) ([]string, string, error) {
	if len(targets) == 0 {
		return nil, "", errors.New("urls requires at least one domain")
	}
	var p map[string]any
	_ = json.Unmarshal(params, &p)
	providers := paramString(p, "providers")
	if providers == "" {
		providers = "wayback,commoncrawl,otx,urlscan"
	}
	args := []string{
		"--subs",
		"--threads", strconv.Itoa(paramInt(p, "threads", 10)),
		"--timeout", strconv.Itoa(paramInt(p, "timeout", 30)),
		"--retries", strconv.Itoa(paramInt(p, "retries", 1)),
		"--providers", providers,
		// gau only exposes the long form here: "-o" is parsed as an unknown
		// shorthand and exits with status 2.
		"--o", "/work/output.txt",
	}
	if paramBool(p, "exclude_static", true) {
		args = append(args, "--blacklist",
			"png,jpg,jpeg,gif,bmp,svg,ico,webp,avif,css,woff,woff2,ttf,otf,eot,mp3,mp4,webm,wav,map")
	}
	return append(args, targets...), "output.txt", nil
}

const defaultScanUserAgent = "Suncrow-Assessment/1.0 (+https://github.com/LCUstiEcho/suncrow)"

func scanUserAgent() string {
	if noiseProfile() == "off" {
		return ""
	}
	if ua := strings.TrimSpace(os.Getenv("SUNCROW_TARGET_USER_AGENT")); ua != "" && !strings.ContainsFunc(ua, unicode.IsControl) {
		return ua
	}
	return defaultScanUserAgent
}

func noiseProfile() string {
	name := strings.ToLower(strings.TrimSpace(os.Getenv("SUNCROW_NOISE_PROFILE")))
	if name == "" {
		return "off"
	}
	return name
}

// defaultScanRate mirrors the control plane's balanced noise profile unless
// the deployment overrides SUNCROW_SCAN_RATE. Explicit work-item params win.
func defaultScanRate() int {
	if raw := strings.TrimSpace(os.Getenv("SUNCROW_SCAN_RATE")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return n
		}
	}
	switch noiseProfile() {
	case "off":
		return 0
	case "quiet":
		return 2
	case "aggressive":
		return 20
	default:
		return 5
	}
}

// defaultNucleiTemplates is the baseline Web vulnerability surface shipped in
// the engine image. The full nuclei-templates tree also carries technology
// fingerprinting, panel enumeration, fuzzing, headless, DAST, OSINT and token
// spraying templates; those multiply requests per target (the tree is eight
// thousand templates) and made a three-host baseline job look hung. Operators
// can still run them by naming templates on the work item or in
// NUCLEI_TEMPLATES.
var defaultNucleiTemplates = []string{
	"/opt/nuclei-templates/http/cves",
	"/opt/nuclei-templates/http/cnvd",
	"/opt/nuclei-templates/http/exposures",
	"/opt/nuclei-templates/http/misconfiguration",
	"/opt/nuclei-templates/http/takeovers",
	"/opt/nuclei-templates/http/vulnerabilities",
}

const dastTemplatesDir = "/opt/nuclei-templates/dast"

// nucleiTemplateSet resolves the template paths for one work item: explicit
// params win over the deployment override, which wins over the built-in
// baseline set.
func nucleiTemplateSet(p map[string]any) []string {
	if v, ok := p["templates"]; ok {
		if list := splitTemplateList(v); len(list) > 0 {
			return list
		}
	}
	if raw := strings.TrimSpace(os.Getenv("NUCLEI_TEMPLATES")); raw != "" {
		if list := splitTemplateList(raw); len(list) > 0 {
			return list
		}
	}
	return defaultNucleiTemplates
}

func splitTemplateList(v any) []string {
	var parts []string
	switch t := v.(type) {
	case string:
		parts = strings.Split(t, ",")
	case []any:
		for _, item := range t {
			if s, ok := item.(string); ok {
				parts = append(parts, s)
			}
		}
	case []string:
		parts = t
	}
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if s := strings.TrimSpace(part); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func dedupeTemplateIDs(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, id := range in {
		key := strings.ToLower(id)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, id)
	}
	return out
}

// defaultNucleiRate is separate from defaultScanRate because nuclei multiplies
// every target by thousands of templates. The generic balanced brake (5 req/s)
// turns a normal baseline job into an hour-long run, so nuclei defaults to a
// rate that still stays gentle for in-scope assets. A work-item "rate" param or
// SUNCROW_SCAN_NUCLEI_RATE wins.
func defaultNucleiRate() int {
	if raw := strings.TrimSpace(os.Getenv("SUNCROW_SCAN_NUCLEI_RATE")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return n
		}
	}
	// An explicit node-wide rate wins over the profile-derived default.
	if raw := strings.TrimSpace(os.Getenv("SUNCROW_SCAN_RATE")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return n
		}
	}
	switch noiseProfile() {
	case "quiet":
		return 2
	case "aggressive":
		return 20
	}
	return 25
}

func defaultScanThreads() int {
	if raw := strings.TrimSpace(os.Getenv("SUNCROW_SCAN_THREADS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return n
		}
	}
	// Engine concurrency is the main memory multiplier. Chromium-backed
	// screenshot runs on a small host must not be allowed to exhaust RAM and
	// stall the control plane, which would also break lease heartbeats.
	total := hostMemoryMiB()
	switch {
	case total > 0 && total < 3072:
		return 3
	case total > 0 && total < 6144:
		return 6
	}
	return 10
}

func defaultScreenshotThreads() int {
	if raw := strings.TrimSpace(os.Getenv("SUNCROW_SCAN_SCREENSHOT_THREADS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return n
		}
	}
	return screenshotThreadsFor(hostMemoryMiB())
}

func screenshotThreadsFor(total int) int {
	switch {
	case total > 0 && total < 8192:
		return 2
	case total > 0 && total < 16384:
		return 3
	}
	return 5
}

func hostMemoryMiB() int {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "MemTotal:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0
		}
		kb, err := strconv.Atoi(fields[1])
		if err != nil {
			return 0
		}
		return kb / 1024
	}
	return 0
}

func paramBool(params map[string]any, key string, fallback bool) bool {
	value, ok := params[key]
	if !ok {
		return fallback
	}
	switch v := value.(type) {
	case bool:
		return v
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
	case float64:
		return v != 0
	}
	return fallback
}

func paramString(params map[string]any, key string) string {
	value, ok := params[key]
	if !ok {
		return ""
	}
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatInt(int64(v), 10)
	case int:
		return strconv.Itoa(v)
	}
	return ""
}

func paramInt(params map[string]any, key string, fallback int) int {
	value, ok := params[key]
	if !ok {
		return fallback
	}
	switch v := value.(type) {
	case float64:
		return int(v)
	case int:
		return v
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return int(n)
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return fallback
}

func hasParam(params map[string]any, key string) bool {
	_, ok := params[key]
	return ok
}

func screenshotRequested(params json.RawMessage) bool {
	var p map[string]any
	if json.Unmarshal(params, &p) != nil {
		return false
	}
	// Screenshots are opt-in. Only the http-screenshot workflow (and any
	// operator-authored stage that asks for them) launches Chromium.
	return paramBool(p, "screenshot", false)
}

// browserRequested reports whether the engine launches Chromium. Those jobs
// need a larger /dev/shm, a higher memory ceiling and no pids cgroup, which is
// the same resource profile as an explicit httpx screenshot.
func browserRequested(engine string, params json.RawMessage) bool {
	if engine == "httpx" {
		return screenshotRequested(params)
	}
	if engine == "rad" {
		return true
	}
	var p map[string]any
	if json.Unmarshal(params, &p) != nil {
		return false
	}
	switch engine {
	case "katana", "nuclei":
		return paramBool(p, "headless", false)
	}
	return false
}

// allowedList normalizes a comma-separated or array parameter and drops values
// that the pinned engine does not understand.
func allowedList(v any, allowed map[string]bool) []string {
	items := splitTemplateList(v)
	out := make([]string, 0, len(items))
	for _, item := range items {
		key := strings.ToLower(item)
		if allowed[key] {
			out = append(out, key)
		}
	}
	return out
}

// validCrawlDuration accepts katana's `<n><s|m|h|d>` duration syntax.
func validCrawlDuration(raw string) bool {
	raw = strings.TrimSpace(raw)
	if len(raw) < 2 {
		return false
	}
	switch raw[len(raw)-1] {
	case 's', 'm', 'h', 'd':
	default:
		return false
	}
	n, err := strconv.Atoi(raw[:len(raw)-1])
	return err == nil && n > 0 && n <= 1440
}

// unionPortList merges per-target port lists into one nmap -p argument. The
// scan node must not send a separate nmap invocation per host: batching is a
// throughput decision, while the port union keeps the service stage bounded to
// ports the discovery stage actually observed.
func unionPortList(ports map[string]string) string {
	seen := map[int]struct{}{}
	for _, list := range ports {
		for _, part := range strings.Split(list, ",") {
			port, err := strconv.Atoi(strings.TrimSpace(part))
			if err != nil || port < 1 || port > 65535 {
				continue
			}
			seen[port] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return ""
	}
	list := make([]int, 0, len(seen))
	for port := range seen {
		list = append(list, port)
	}
	sort.Ints(list)
	out := make([]string, 0, len(list))
	for _, port := range list {
		out = append(out, strconv.Itoa(port))
	}
	return strings.Join(out, ",")
}

// filterURLResult enforces the target scope and volume cap before passive URLs
// become observations. Third-party hosts appear in every passive source, so
// scope must be checked here and not trusted to the upstream provider.
func filterURLResult(res *ingest.Result, targets []string, params json.RawMessage) {
	if res == nil {
		return
	}
	var p map[string]any
	_ = json.Unmarshal(params, &p)
	res.FilterURLAssets(targets, paramBool(p, "exclude_static", true),
		paramInt(p, "max_urls", ingest.DefaultMaxURLAssets))
}

func paramsRedact(params json.RawMessage) bool {
	var p map[string]any
	if json.Unmarshal(params, &p) != nil {
		return false
	}
	return paramBool(p, "redact", false)
}

// radBinaryPath returns the rad binary shipped beside the node binary, with a
// /usr/local/bin fallback for installations that split the two paths.
func radBinaryPath() string {
	if exe, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(exe), "rad")
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			return candidate
		}
	}
	return filepath.Join("/usr/local/bin", "rad")
}

// copyExecutable copies src to dst and makes dst executable. It is used for
// engines that must write beside their own binary at runtime.
func copyExecutable(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open engine binary: %w", err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o755)
	if err != nil {
		return fmt.Errorf("create workdir engine binary: %w", err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return fmt.Errorf("copy engine binary: %w", err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("close workdir engine binary: %w", err)
	}
	return os.Chmod(dst, 0o755)
}

func observationsFromResult(res *ingest.Result, params json.RawMessage) []scan.ScanObservation {
	if res == nil {
		return nil
	}
	category := scan.CandidateCategoryVulnerability
	var p map[string]any
	if json.Unmarshal(params, &p) == nil {
		if v, ok := p["candidate_category"].(string); ok {
			category = scan.NormalizeCandidateCategory(v)
		}
		if paramsRedact(params) {
			res.RedactCandidateSecrets()
		}
	}
	now := time.Now().UTC()
	out := make([]scan.ScanObservation, 0, len(res.Assets)+len(res.Candidates))
	for _, a := range res.Assets {
		key := observationAssetKey(a)
		if key == "" {
			continue
		}
		asset := a
		payload := scan.ObservationPayload{
			Asset: &asset, WebServer: a.WebServer, CDNName: a.CDNName,
			EdgeEvidence: a.EdgeEvidence, JARM: a.JARM, Tags: a.Tags, TLS: a.TLS, ResponseBodyHash: a.ResponseBodyHash,
			ScreenshotArtifactID: a.ScreenshotArtifactID,
		}
		raw, _ := json.Marshal(payload)
		kind := a.Type
		var matchContext *scan.ObservationMatchContext
		if a.Type == "service" && a.URL != "" &&
			(len(a.ResponseHeaders) > 0 || a.ResponseBodyPreview != "") {
			matchContext = &scan.ObservationMatchContext{
				URL:                 a.URL,
				ResponseHeaders:     a.ResponseHeaders,
				ResponseBodyPreview: a.ResponseBodyPreview,
			}
		}
		out = append(out, scan.ScanObservation{
			Kind: kind, AssetKey: key, ObservedAt: now, Data: raw, RecordHash: recordHash(kind, key, raw),
			MatchContext: matchContext,
		})
	}
	for _, cand := range res.Candidates {
		payload := scan.ObservationPayload{Candidate: &scan.CandidatePayload{
			TemplateID: cand.TemplateID, Severity: cand.Severity, Title: cand.Title, Data: cand.Data,
			Category: category,
		}}
		raw, _ := json.Marshal(payload)
		key := cand.AssetKey
		out = append(out, scan.ScanObservation{
			Kind: "candidate", AssetKey: key, ObservedAt: now, Data: raw, RecordHash: recordHash("candidate", key, raw),
		})
	}
	return out
}

func observationAssetKey(a ingest.Asset) string {
	switch {
	case a.URL != "":
		if u, _ := ingest.URL(a.URL); u != "" {
			return u
		}
	case a.Domain != "":
		return strings.ToLower(a.Domain)
	case a.IP != "":
		return a.IP
	case a.AppName != "":
		return "app:" + a.AppName
	}
	return ""
}

func recordHash(kind, key string, data []byte) string {
	h := sha256.New()
	_, _ = h.Write([]byte(kind))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(key))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

type httpxScreenshotLine struct {
	URL               string `json:"url"`
	Input             string `json:"input"`
	ScreenshotPathRel string `json:"screenshot_path_rel"`
}

// uploadScreenshots uploads the PNG files httpx wrote next to its JSONL output
// and returns a map from the normalized service URL and the input URL to the
// artifact id. httpx follows redirects and names the file after the final URL,
// so the input mapping is what lets a redirected asset keep its screenshot.
func (c *nodeClient) uploadScreenshots(ctx context.Context, claim scan.WorkClaim, workDir, outputPath string) map[string]int64 {
	ids := map[string]int64{}
	f, err := os.Open(outputPath)
	if err != nil {
		return ids
	}
	defer f.Close()
	root := filepath.Join(workDir, "output", "screenshot")
	// Decode objects instead of scanning lines: httpx can emit multi-megabyte
	// JSON when a rendered page embeds large data URIs, and a fixed line cap
	// would silently drop the screenshot path for exactly those pages.
	dec := json.NewDecoder(bufio.NewReaderSize(f, 1<<20))
	for {
		var line httpxScreenshotLine
		if err := dec.Decode(&line); err != nil {
			if !errors.Is(err, io.EOF) {
				log.Printf("[scan-node] screenshot decode work %d: %v", claim.WorkItem.ID, err)
			}
			break
		}
		if line.ScreenshotPathRel == "" {
			continue
		}
		key, _ := ingest.URL(line.URL)
		if key == "" {
			continue
		}
		if _, ok := ids[key]; ok {
			continue
		}
		rel := filepath.Clean(filepath.FromSlash(line.ScreenshotPathRel))
		if rel == "." || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		path := filepath.Join(root, rel)
		if inside, err := filepath.Rel(root, path); err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
			continue
		}
		info, err := os.Stat(path)
		if err != nil || info.Size() == 0 {
			// httpx keeps screenshot_path in its JSONL even when the headless
			// browser produced no image. Uploading the zero-byte file only
			// produces a 400 and a noisy log line, so skip it.
			continue
		}
		id, err := c.uploadArtifact(ctx, claim, path, "screenshot")
		if err != nil {
			log.Printf("[scan-node] screenshot work %d %s: %v", claim.WorkItem.ID, key, err)
			continue
		}
		if id > 0 {
			for _, raw := range []string{line.Input, line.URL} {
				if k, _ := ingest.URL(raw); k != "" {
					if _, exists := ids[k]; !exists {
						ids[k] = id
					}
				}
			}
		}
	}
	return ids
}

// attachInputScreenshots adds the screenshot of a redirect destination to the
// asset the operator actually scanned. The parser reports the final URL, which
// may have no asset row; without this the input URL stays in the missing queue
// forever even though a usable screenshot was captured.
func attachInputScreenshots(res *ingest.Result, targets []string, ids map[string]int64) {
	if res == nil || len(ids) == 0 {
		return
	}
	present := make(map[string]bool, len(res.Assets))
	for _, asset := range res.Assets {
		if key, _ := ingest.URL(asset.URL); key != "" {
			present[key] = true
		}
	}
	for _, target := range targets {
		key, _ := ingest.URL(target)
		if key == "" || present[key] {
			continue
		}
		if id := ids[key]; id > 0 {
			res.Assets = append(res.Assets, ingest.Asset{Type: "service", URL: key, ScreenshotArtifactID: id})
			present[key] = true
		}
	}
}

func (c *nodeClient) uploadArtifact(ctx context.Context, claim scan.WorkClaim, path, kind string) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("lease_epoch", strconv.FormatInt(claim.WorkItem.LeaseEpoch, 10))
	_ = mw.WriteField("node_instance_id", c.cfg.instanceID)
	_ = mw.WriteField("kind", kind)
	_ = mw.WriteField("content_type", artifactContentType(kind, path))
	part, err := mw.CreateFormFile("file", filepath.Base(path))
	if err != nil {
		return 0, err
	}
	if _, err := io.Copy(part, f); err != nil {
		return 0, err
	}
	if err := mw.Close(); err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		fmt.Sprintf("%s/work/%d/artifact", c.apiBase(), claim.WorkItem.ID), &buf)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+c.nodeToken())
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return 0, responseError(resp)
	}
	var out struct {
		Artifact struct {
			ID int64 `json:"id"`
		} `json:"artifact"`
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = json.Unmarshal(body, &out)
	return out.Artifact.ID, nil
}

func artifactContentType(kind, path string) string {
	if kind == "screenshot" || strings.EqualFold(filepath.Ext(path), ".png") {
		return "image/png"
	}
	return "application/octet-stream"
}

func (c *nodeClient) postJSON(ctx context.Context, path string, body any, auth bool) (int, []byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, nil, err
	}
	return c.postRawJSON(ctx, path, raw, auth)
}

func (c *nodeClient) postRawJSON(ctx context.Context, path string, raw []byte, auth bool) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiBase()+path, bytes.NewReader(raw))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if auth {
		req.Header.Set("Authorization", "Bearer "+c.nodeToken())
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return resp.StatusCode, out, nil
}

// getText performs one authenticated GET with a small response cap. Node
// endpoints return JSON except discovery providers, which is YAML.
func (c *nodeClient) getText(ctx context.Context, path string, auth bool) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.apiBase()+path, nil)
	if err != nil {
		return 0, nil, err
	}
	if auth {
		req.Header.Set("Authorization", "Bearer "+c.nodeToken())
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	return resp.StatusCode, out, nil
}

// discoveryProviderConfig caches the control plane's subfinder provider file
// for five minutes. The file contains API keys, so it stays in memory and is
// materialized only inside the per-work-item temp directory.
func (c *nodeClient) discoveryProviderConfig(ctx context.Context) (string, error) {
	c.providerMu.Lock()
	defer c.providerMu.Unlock()
	if !c.providerFetched.IsZero() && time.Since(c.providerFetched) < 5*time.Minute {
		return c.providerYAML, nil
	}
	status, body, err := c.getText(ctx, "/discovery-providers", true)
	if err != nil {
		return "", err
	}
	switch status {
	case http.StatusNoContent:
		c.providerYAML, c.providerFetched = "", time.Now()
		return "", nil
	case http.StatusOK:
		c.providerYAML, c.providerFetched = string(body), time.Now()
		return c.providerYAML, nil
	default:
		return "", fmt.Errorf("discovery providers status %d: %s", status, strings.TrimSpace(string(body)))
	}
}

func responseError(resp *http.Response) error {
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(out)))
}

func (c *nodeClient) reconcileContainers(ctx context.Context) {
	out, err := exec.CommandContext(ctx, c.cfg.docker, "ps", "-aq", "--filter", "label=suncrow.scan=true").Output()
	if err != nil {
		log.Printf("[scan-node] reconcile: %v", err)
		return
	}
	for _, id := range strings.Fields(string(out)) {
		inst, err := exec.CommandContext(ctx, c.cfg.docker, "inspect", "-f",
			`{{index .Config.Labels "suncrow.node_instance_id"}}`, id).Output()
		if err != nil {
			continue
		}
		if strings.TrimSpace(string(inst)) != c.cfg.instanceID {
			_ = exec.CommandContext(ctx, c.cfg.docker, "rm", "-f", id).Run()
		}
	}
}
