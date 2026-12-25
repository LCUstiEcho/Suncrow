package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/llmrec"
	"github.com/LCUstiEcho/suncrow/sandbox"
	"github.com/LCUstiEcho/suncrow/vision"
)

// Side-channel vision runtime (docs/agent-vision-tool-bypass-design.zh-CN.md).
//
// The Worker's main model is a text-only Norma Provider, so images never enter
// the agent message protocol. The inspect_image / solve_captcha tool handlers
// read one bounded image from the run directory, normalize it, and send ONE
// standalone, tool-less multimodal request to the very LLM profile the run is
// already using — through a dedicated HTTP client that shares the profile's
// endpoint, credential, proxy, guarded transport and redirect rules, but not
// the Norma provider's internal rate limiter and not the llmrec body recorder.
// Only text comes back; the call is metered into llm_usage and the task budget.

const (
	visionMaxTokensInspect = 900
	visionMaxTokensCaptcha = 120
	// visionMaxCallsPerRun bounds repeated analysis of the same screenshot in
	// one worker intent run (local OCR and model calls alike).
	visionMaxCallsPerRun = 20
	visionPromptVersion  = "v1"
	visionRequestTimeout = 90 * time.Second
)

// visionImageExt is the accepted raw file extension set. The content sniff in
// vision.Normalize is what actually decides the format; the extension only keeps
// obviously wrong paths out early (same spirit as ask_operator's set minus gif).
var visionImageExt = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".webp": true}

// visionFormatSupported reports whether the first vision adapter implements the
// profile's wire format. Both openai and ollama speak OpenAI chat/completions.
func visionFormatSupported(format string) bool {
	return format == "openai" || format == "ollama"
}

// sameVisionProfile reports whether two snapshots describe the same outbound
// image-capable route. Rate limits, prices and display names do not change the
// verified transport and are deliberately excluded.
func sameVisionProfile(a, b *db.LLMProfile) bool {
	if a == nil || b == nil {
		return false
	}
	return sameLLMRoute(a.Format, a.BaseURL, a.Proxy, b.Format, b.BaseURL, b.Proxy) &&
		strings.TrimSpace(a.Model) == strings.TrimSpace(b.Model) &&
		strings.TrimSpace(a.APIKey) == strings.TrimSpace(b.APIKey) &&
		strings.TrimSpace(a.CustomHeaders) == strings.TrimSpace(b.CustomHeaders) &&
		strings.TrimSpace(a.SessionHeaderKey) == strings.TrimSpace(b.SessionHeaderKey) &&
		strings.TrimSpace(a.UserAgent) == strings.TrimSpace(b.UserAgent)
}

// visionProfileForRun resolves the single concrete LLM profile this worker run
// actually uses, with the same precedence as the text model: agent binding →
// task chain (honouring the per-run pin) → global active profile. A model pool
// or an environment-only configuration has no single verified profile and is
// refused instead of guessing a member.
func (s *Server) visionProfileForRun(ctx context.Context) (*agentVisionProfile, error) {
	ri := agent.RunInfoFrom(ctx)
	if ri.TaskID == 0 || ri.IntentID == 0 {
		return nil, errors.New("vision tools can only be used inside a worker intent run")
	}
	if s.m == nil || s.m.pg == nil {
		return nil, errors.New("vision is unavailable: database is not ready")
	}
	rt := &taskLLMRuntime{s: s, taskID: strconv.FormatInt(ri.TaskID, 10), agentKey: ri.AgentKey}
	sel, err := rt.currentFor(ctx)
	if err != nil {
		return nil, fmt.Errorf("vision is unavailable: %v", err)
	}
	pid := sel.healthProfileID
	if pid == 0 {
		return nil, errors.New("vision is unavailable: the current model source is not a single LLM profile (model pool or environment-only); pin this agent or task to one profile with vision enabled")
	}
	p, err := s.m.pg.ProfileByID(pid)
	if err != nil || p == nil {
		return nil, errors.New("vision is unavailable: the selected LLM profile no longer exists")
	}
	if !p.SupportsVision {
		return nil, fmt.Errorf("vision is unavailable: LLM profile %q has no verified vision capability (run its vision check in System → LLM)", p.Name)
	}
	if !visionFormatSupported(p.Format) {
		return nil, fmt.Errorf("vision is unavailable: the %s request format is not implemented by the vision adapter", p.Format)
	}
	cfg, ok := s.loadProfileConfig(pid)
	if !ok {
		return nil, fmt.Errorf("vision is unavailable: LLM profile %q is missing a usable credential", p.Name)
	}
	return &agentVisionProfile{profile: p, cfg: cfg}, nil
}

// agentVisionProfile is the resolved single profile for one vision call.
type agentVisionProfile struct {
	profile *db.LLMProfile
	cfg     agent.Config
}

// visionOutcome is what a completed vision call contributes to the tool result.
type visionOutcome struct {
	Text        string
	ProfileID   int64
	ProfileName string
	Model       string
	Format      string
	Usage       llm.Usage
	HasUsage    bool
	LatencyMS   int
}

// visionEndpoint returns the chat/completions URL for an OpenAI-compatible
// profile. cfg.BaseURL is already normalised by agent.ConfigFrom (and carries
// the Ollama /v1 suffix); an empty openai BaseURL falls back to the same env /
// public default Norma would use.
func visionEndpoint(cfg agent.Config) (string, error) {
	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" && cfg.Format == llm.FormatOpenAI {
		base = strings.TrimSpace(os.Getenv("OPENAI_BASE_URL"))
		if base == "" {
			base = "https://api.openai.com/v1"
		}
	}
	if base == "" {
		return "", errors.New("vision is unavailable: the LLM profile has no base URL")
	}
	base = strings.TrimSuffix(strings.TrimRight(base, "/"), "/chat/completions")
	return base + "/chat/completions", nil
}

// runVision executes one side-channel multimodal call. It resolves the run's
// current profile fresh on every call, enforces the per-run call cap, the
// pre-send budget estimate and the per-profile vision gate, sends the request
// with the guarded capture-free client, and meters usage into llm_usage and the
// task budget. Failures never touch the text provider's health, quota or
// rotation state.
func (s *Server) runVision(ctx context.Context, purpose, system, user string, img vision.Image, maxTokens int) (visionOutcome, error) {
	ri := agent.RunInfoFrom(ctx)
	if ri.TaskID == 0 || ri.IntentID == 0 {
		return visionOutcome{}, errors.New("vision tools can only be used inside a worker intent run")
	}
	if !s.visionRunTake(ri.TaskID, ri.IntentID) {
		return visionOutcome{}, fmt.Errorf("this worker run has reached its vision call limit (%d)", visionMaxCallsPerRun)
	}
	resolved, err := s.visionProfileForRun(ctx)
	if err != nil {
		return visionOutcome{}, err
	}
	return s.executeVision(ctx, ri, resolved.profile, resolved.cfg, purpose, system, user, img, maxTokens)
}

// executeVision runs one already-resolved vision call: pre-send budget check,
// per-profile vision gate, guarded capture-free HTTP request, metering. Split
// from runVision so tests can drive it with a concrete profile and fake
// endpoint without constructing a task chain.
func (s *Server) executeVision(ctx context.Context, ri agent.RunInfo, p *db.LLMProfile, cfg agent.Config, purpose, system, user string, img vision.Image, maxTokens int) (visionOutcome, error) {
	estimate := vision.EstimateInputTokens(system, user, img.Width, img.Height) + maxTokens
	if !s.visionBudgetAllows(strconv.FormatInt(ri.TaskID, 10), estimate) {
		return visionOutcome{}, errors.New("the task budget cannot cover this image call")
	}
	endpoint, err := visionEndpoint(cfg)
	if err != nil {
		return visionOutcome{}, err
	}
	release, err := s.visionGates.acquire(ctx, p.ID, p.RatePerSecond, p.RatePerMinute)
	if err != nil {
		return visionOutcome{}, err
	}
	defer release()
	client, err := agent.NewModelHTTPClient(s.guardModelConfig(cfg))
	if err != nil {
		return visionOutcome{}, err
	}
	requestCtx, cancel := context.WithTimeout(ctx, visionRequestTimeout)
	defer cancel()
	sessionID := transcript.SessionIDFrom(ctx)
	if sessionID == "" {
		sessionID = fmt.Sprintf("vision-task-%d-intent-%d", ri.TaskID, ri.IntentID)
	}
	req := vision.Request{
		Endpoint:          endpoint,
		APIKey:            cfg.APIKey,
		Model:             cfg.Model,
		MaxTokens:         maxTokens,
		MaxTokensField:    cfg.MaxTokensField,
		UserAgent:         cfg.UserAgent,
		SessionHeaderName: cfg.SessionHeaderKey,
		SessionID:         sessionID,
		HTTP:              client,
	}
	uctx := llmrec.WithTaskID(ctx, strconv.FormatInt(ri.TaskID, 10))
	if ri.AgentKey != "" {
		uctx = llmrec.WithWorker(uctx, ri.AgentKey)
	}
	start := time.Now()
	ans, err := req.Complete(requestCtx, system, user, img)
	latency := int(time.Since(start).Milliseconds())
	usage, hasUsage := ans.Usage, ans.HasUsage
	status := "ok"
	if err != nil {
		status = "error"
		usage, hasUsage = vision.EstimateUsage(system, user, img.Width, img.Height, 0), false
	} else if !ans.HasUsage {
		usage, hasUsage = vision.EstimateUsage(system, user, img.Width, img.Height, len(ans.Text)), false
	}
	llmrec.RecordUsageOnly(uctx, s.m.pg, cfg.Model, p.Name, usage, latency, status)
	log.Printf("[vision] task=%d intent=%d purpose=%s profile=%d model=%s format=%s sha=%s bytes=%d prompt=%s latency_ms=%d status=%s usage_reported=%t tokens=%d/%d",
		ri.TaskID, ri.IntentID, purpose, p.ID, cfg.Model, p.Format, img.SHA256, len(img.Data), visionPromptVersion, latency, status, hasUsage, usage.InputTokens, usage.OutputTokens)
	if err != nil {
		return visionOutcome{}, err
	}
	return visionOutcome{
		Text:        ans.Text,
		ProfileID:   p.ID,
		ProfileName: p.Name,
		Model:       cfg.Model,
		Format:      p.Format,
		Usage:       ans.Usage,
		HasUsage:    ans.HasUsage,
		LatencyMS:   latency,
	}, nil
}

// visionBudgetAllows reports whether the task's remaining budget can cover the
// estimated input tokens. Mirrors the engine's fail-closed rule: an unreadable
// ledger refuses the call; no ledger (unlimited) allows it.
func (s *Server) visionBudgetAllows(taskID string, estTokens int) bool {
	if s.engine == nil {
		return true
	}
	l, err := s.engine.budgetFor(taskID)
	if err != nil {
		return false
	}
	if l == nil {
		return true
	}
	st := l.State()
	if st.Remaining.Tokens == agent.Unlimited {
		return true
	}
	return st.Remaining.Tokens >= int64(estTokens)
}

func (s *Server) visionRunTake(taskID, intentID int64) bool {
	c := &s.visionCounter
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.counts == nil {
		c.counts = map[string]int{}
	}
	if len(c.counts) > 4096 {
		c.counts = map[string]int{}
	}
	key := strconv.FormatInt(taskID, 10) + ":" + strconv.FormatInt(intentID, 10)
	if c.counts[key] >= visionMaxCallsPerRun {
		return false
	}
	c.counts[key]++
	return true
}

// visionRunCounter counts vision calls per task:intent in this process. It is
// a cost guard, not an authorization record; a restart simply forgets counts.
type visionRunCounter struct {
	mu     sync.Mutex
	counts map[string]int
}

// visionGateSet holds one visionGate per LLM profile. The gate serialises
// vision calls for that profile (one in flight), then paces them so successive
// calls stay at least max(RatePerSecond, RatePerMinute) apart. This limiter is
// independent of the Norma text provider's internal limiter: the profile's
// total outbound rate can reach text rate + vision rate. That boundary is
// deliberate and documented (docs/agent-vision-tool-bypass-design.zh-CN.md §4.4).
type visionGateSet struct {
	mu   sync.Mutex
	gate map[int64]*visionGate
}

type visionGate struct {
	sem  chan struct{}
	mu   sync.Mutex
	last time.Time
}

func (g *visionGateSet) acquire(ctx context.Context, profileID int64, rps, rpm float64) (func(), error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	g.mu.Lock()
	if g.gate == nil {
		g.gate = map[int64]*visionGate{}
	}
	gt := g.gate[profileID]
	if gt == nil {
		gt = &visionGate{sem: make(chan struct{}, 1)}
		g.gate[profileID] = gt
	}
	g.mu.Unlock()
	select {
	case gt.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	release := func() { <-gt.sem }
	interval := visionPaceInterval(rps, rpm)
	for {
		gt.mu.Lock()
		wait := time.Duration(0)
		if interval > 0 && !gt.last.IsZero() {
			wait = time.Until(gt.last.Add(interval))
		}
		if wait <= 0 {
			gt.last = time.Now()
			gt.mu.Unlock()
			return release, nil
		}
		gt.mu.Unlock()
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			release()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

// visionPaceInterval turns a profile's request rates into the minimum spacing
// between two vision calls. It is deliberately conservative (no bursts).
func visionPaceInterval(rps, rpm float64) time.Duration {
	var interval time.Duration
	if rps > 0 {
		interval = max(interval, time.Duration(float64(time.Second)/rps))
	}
	if rpm > 0 {
		interval = max(interval, time.Duration(float64(time.Minute)/rpm))
	}
	return interval
}

// readRunImageBytes reads one image from the worker intent's run directory.
// Remote tasks read the runner workspace through TaskFS with a single bounded
// read; panel-local tasks read under the task root with the same os.Root and
// symlink rules ask_operator uses. The two paths never fall back to each other.
func (s *Server) readRunImageBytes(ctx context.Context, taskID, intentID int64, src string) ([]byte, error) {
	runName := "i" + strconv.FormatInt(intentID, 10)
	if intentID <= 0 {
		runName = "main"
	}
	taskIDStr := strconv.FormatInt(taskID, 10)
	if provider, ok := s.sandboxClient.(TaskFSProvider); ok {
		fs, err := provider.TaskFS(ctx, taskIDStr)
		if err != nil {
			return nil, errors.New("image not readable: the remote worker workspace is unavailable")
		}
		if fs != nil {
			return readRemoteRunImage(ctx, fs, runName, src)
		}
	}
	return s.readLocalRunImage(taskID, runName, src)
}

// readRemoteRunImage reads rel from the remote task workspace with the 10 MiB
// ceiling. Only paths relative to the run directory are accepted: an absolute
// path means something different inside the runner container.
func readRemoteRunImage(ctx context.Context, fs sandbox.TaskFS, runName, src string) ([]byte, error) {
	rel, err := visionImageRel("", runName, src, false)
	if err != nil {
		return nil, err
	}
	lim, ok := fs.(interface {
		ReadFileLimit(ctx context.Context, path string, maxBytes int64) ([]byte, error)
	})
	if !ok {
		return nil, errors.New("image not readable: this worker's file service cannot perform a bounded read")
	}
	data, err := lim.ReadFileLimit(ctx, filepath.ToSlash(rel), vision.MaxInputBytes)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, fmt.Errorf("image not readable: %v", err)
	}
	if len(data) > vision.MaxInputBytes {
		return nil, fmt.Errorf("image too large (%d bytes, max %d)", len(data), vision.MaxInputBytes)
	}
	return data, nil
}

// readLocalRunImage is stageAskOperatorImage's read-only half: task root via
// os.Root, run directory must be a real directory, no symlinks in the path, one
// open handle reads the same regular file that was inspected.
func (s *Server) readLocalRunImage(taskID int64, runName, src string) ([]byte, error) {
	if s.m == nil || strings.TrimSpace(s.m.dir) == "" {
		return nil, errors.New("image not readable")
	}
	taskRel := filepath.Join("tasks", strconv.FormatInt(taskID, 10))
	dataRoot, err := os.OpenRoot(s.m.dir)
	if err != nil {
		return nil, errors.New("image not readable")
	}
	defer dataRoot.Close()
	taskRoot, err := dataRoot.OpenRoot(taskRel)
	if err != nil {
		return nil, errors.New("image not readable")
	}
	defer taskRoot.Close()
	runInfo, err := taskRoot.Lstat(runName)
	if err != nil || runInfo.Mode()&os.ModeSymlink != 0 || !runInfo.IsDir() {
		return nil, errors.New("image_path must stay inside the run directory")
	}
	rel, err := visionImageRel(filepath.Join(s.m.dir, taskRel), runName, src, true)
	if err != nil {
		return nil, err
	}
	if err := askOperatorRejectSymlinks(taskRoot, rel); err != nil {
		return nil, err
	}
	st, err := taskRoot.Lstat(rel)
	if err != nil || !st.Mode().IsRegular() {
		return nil, errors.New("image not readable")
	}
	if st.Size() > vision.MaxInputBytes {
		return nil, fmt.Errorf("image too large (%s, max 10MB)", humanBytes(st.Size()))
	}
	f, err := openAskOperatorImage(taskRoot, rel, st)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, vision.MaxInputBytes+1))
	if err != nil {
		return nil, errors.New("image not readable")
	}
	if len(data) > vision.MaxInputBytes {
		return nil, fmt.Errorf("image too large (%d bytes, max %d)", len(data), vision.MaxInputBytes)
	}
	return data, nil
}

// visionImageRel maps image_path onto a path relative to the task root.
// Relative paths resolve from runName (i<intentID>); an absolute path is only
// accepted for panel-local tasks and must land inside the run directory.
// "..", paths outside the run directory and non-image extensions are refused.
func visionImageRel(taskDir, runName, src string, allowAbs bool) (string, error) {
	src = strings.TrimSpace(src)
	if src == "" {
		return "", errors.New("image_path is required")
	}
	ext := strings.ToLower(filepath.Ext(src))
	if !visionImageExt[ext] {
		return "", fmt.Errorf("image_path must be a png/jpg/jpeg/webp file, got %q", filepath.Base(src))
	}
	if slices.Contains(strings.Split(filepath.ToSlash(src), "/"), "..") {
		return "", errors.New("image_path must stay inside the run directory")
	}
	var rel string
	if filepath.IsAbs(src) {
		if !allowAbs {
			return "", errors.New("image_path must be a path relative to your run directory")
		}
		r, err := filepath.Rel(taskDir, filepath.Clean(src))
		if err != nil {
			return "", errors.New("image_path must stay inside the run directory")
		}
		rel = r
	} else {
		rel = filepath.Join(runName, src)
	}
	if !filepath.IsLocal(rel) || (rel != runName && !strings.HasPrefix(rel, runName+string(filepath.Separator))) {
		return "", errors.New("image_path must stay inside the run directory")
	}
	return rel, nil
}
