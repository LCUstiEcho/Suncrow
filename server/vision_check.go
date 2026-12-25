package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/norma/transcript"
	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/vision"
)

const visionProbeSystemPrompt = `You are an image observation assistant. Reply with one short JSON object and nothing else.`

const visionProbeUserPrompt = `What single color is the square in this image? Reply {"color":"..."} with one word.`

func visionProbeAnswerOK(raw string) bool {
	var out struct {
		Color string `json:"color"`
	}
	if err := json.Unmarshal([]byte(stripJSONFence(raw)), &out); err != nil {
		return false
	}
	color := strings.ToLower(strings.TrimSpace(out.Color))
	return color == "red" || color == "红色"
}

var (
	visionProbeOnce  sync.Once
	visionProbeBytes []byte
)

// visionProbePNG draws a small deterministic two-colour image (red square on
// white) so the probe sends a real, valid PNG the endpoint has to decode.
func visionProbePNG() []byte {
	visionProbeOnce.Do(func() {
		img := image.NewNRGBA(image.Rect(0, 0, 48, 48))
		for x := 0; x < 48; x++ {
			for y := 0; y < 48; y++ {
				c := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
				if x >= 12 && x < 36 && y >= 12 && y < 36 {
					c = color.NRGBA{R: 220, G: 30, B: 30, A: 255}
				}
				img.SetNRGBA(x, y, c)
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err == nil {
			visionProbeBytes = buf.Bytes()
		}
	})
	return visionProbeBytes
}

// checkLLMVision sends one tiny image probe through the same capture-free
// adapter the vision tools use. OK means the endpoint accepted an image content
// block and answered with text — the token is recorded as profile verification,
// not as a task usage row.
func (s *Server) checkLLMVision(ctx context.Context, p *db.LLMProfile) llmVisionCheck {
	now := time.Now().UTC()
	fail := func(msg string) llmVisionCheck {
		return llmVisionCheck{Status: llmCheckError, CheckedAt: &now, Error: msg}
	}
	if !visionFormatSupported(p.Format) {
		return llmVisionCheck{Status: llmCheckUnsupported, CheckedAt: &now,
			Error: "the " + p.Format + " request format is not implemented by the vision adapter yet"}
	}
	cfg, err := s.llmCheckConfig(ctx, p)
	if err != nil {
		return fail(err.Error())
	}
	raw := visionProbePNG()
	if len(raw) == 0 {
		return fail("probe image could not be built")
	}
	img, err := vision.Normalize(raw)
	if err != nil {
		return fail("probe image: " + err.Error())
	}
	endpoint, err := visionEndpoint(cfg)
	if err != nil {
		return fail(err.Error())
	}
	client, err := agent.NewModelHTTPClient(cfg) // llmCheckConfig already guarded cfg
	if err != nil {
		return fail(err.Error())
	}
	release, err := s.visionGates.acquire(ctx, p.ID, p.RatePerSecond, p.RatePerMinute)
	if err != nil {
		return fail(err.Error())
	}
	defer release()
	req := vision.Request{
		Endpoint:          endpoint,
		APIKey:            cfg.APIKey,
		Model:             cfg.Model,
		MaxTokens:         32,
		MaxTokensField:    cfg.MaxTokensField,
		UserAgent:         cfg.UserAgent,
		SessionHeaderName: cfg.SessionHeaderKey,
		SessionID:         "visioncheck-" + transcript.NewSessionID(),
		HTTP:              client,
	}
	requestCtx, cancel := context.WithTimeout(ctx, visionRequestTimeout)
	defer cancel()
	start := time.Now()
	ans, err := req.Complete(requestCtx, visionProbeSystemPrompt, visionProbeUserPrompt, img)
	latency := time.Since(start)
	if err != nil {
		return llmVisionCheck{Status: llmCheckError, CheckedAt: &now, LatencyMS: latency.Milliseconds(), Error: checkErrorText(err)}
	}
	if strings.TrimSpace(ans.Text) == "" {
		return llmVisionCheck{Status: llmCheckError, CheckedAt: &now, LatencyMS: latency.Milliseconds(),
			Error: "the endpoint accepted the image but returned no text"}
	}
	if !visionProbeAnswerOK(ans.Text) {
		return llmVisionCheck{Status: llmCheckError, CheckedAt: &now, LatencyMS: latency.Milliseconds(),
			Error: "the endpoint returned text but did not identify the probe image"}
	}
	return llmVisionCheck{Status: llmCheckOK, CheckedAt: &now, LatencyMS: latency.Milliseconds()}
}
