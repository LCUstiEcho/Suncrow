package vision

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/Autumn-27/norma/llm"
	"github.com/LCUstiEcho/suncrow/agent"
)

// MaxResponseBytes bounds the gateway JSON reply we are willing to read. The
// reply is text only; anything larger is a broken or hostile endpoint.
const MaxResponseBytes = 2 << 20

// Request describes one standalone multimodal completion against an
// OpenAI-compatible chat/completions endpoint. It carries the connection only —
// no agent conversation, no tools.
type Request struct {
	Endpoint          string
	APIKey            string
	Model             string
	MaxTokens         int
	MaxTokensField    string // "" = max_tokens; "max_completion_tokens" = the newer OpenAI key
	UserAgent         string
	SessionHeaderName string
	SessionID         string
	HTTP              *http.Client
}

// Answer is the text the model produced plus the metered usage, if reported.
type Answer struct {
	Text     string
	Usage    llm.Usage
	HasUsage bool
}

// StatusError is a non-2xx gateway answer. It carries only the status and the
// provider's error message — never the request, which holds the image.
type StatusError struct {
	Status  int
	Message string
}

func (e *StatusError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("vision endpoint returned HTTP %d", e.Status)
	}
	return fmt.Sprintf("vision endpoint returned HTTP %d: %s", e.Status, e.Message)
}

// Complete sends one non-streaming chat/completions request with the image as
// an inline data URL and returns the assistant text. The request body (and the
// base64 image) exists only in this call.
func (r Request) Complete(ctx context.Context, system, user string, img Image) (Answer, error) {
	if r.HTTP == nil || r.Endpoint == "" || r.Model == "" {
		return Answer{}, errors.New("vision request is not configured")
	}
	if len(img.Data) == 0 || img.MIME == "" {
		return Answer{}, errors.New("vision request has no image")
	}
	dataURL := "data:" + img.MIME + ";base64," + base64.StdEncoding.EncodeToString(img.Data)
	maxField := "max_tokens"
	if r.MaxTokensField == llm.MaxTokensFieldCompletion {
		maxField = "max_completion_tokens"
	}
	body := map[string]any{
		"model":  r.Model,
		"stream": false,
		maxField: r.MaxTokens,
		"messages": []map[string]any{
			{"role": "system", "content": system},
			{"role": "user", "content": []map[string]any{
				{"type": "text", "text": user},
				{"type": "image_url", "image_url": map[string]any{"url": dataURL}},
			}},
		},
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return Answer{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.Endpoint, bytes.NewReader(payload))
	if err != nil {
		return Answer{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if r.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+r.APIKey)
	}
	if r.UserAgent != "" {
		req.Header.Set("User-Agent", r.UserAgent)
	}
	if r.SessionHeaderName != "" && r.SessionID != "" {
		agent.ApplySessionHeaders(req.Header, r.SessionHeaderName, r.SessionID)
	}
	resp, err := r.HTTP.Do(req)
	if err != nil {
		return Answer{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
		return Answer{}, &StatusError{Status: resp.StatusCode, Message: providerErrorMessage(raw)}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
	if err != nil {
		return Answer{}, err
	}
	if len(raw) > MaxResponseBytes {
		return Answer{}, errors.New("vision endpoint response is too large")
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens        int `json:"prompt_tokens"`
			CompletionTokens    int `json:"completion_tokens"`
			PromptTokensDetails *struct {
				CachedTokens int `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
		} `json:"usage"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return Answer{}, errors.New("vision endpoint returned invalid JSON")
	}
	if out.Error != nil && out.Error.Message != "" {
		return Answer{}, errors.New("vision endpoint error: " + ClipText(out.Error.Message, 200))
	}
	if len(out.Choices) == 0 {
		return Answer{}, errors.New("vision endpoint returned no choices")
	}
	ans := Answer{Text: chatContentText(out.Choices[0].Message.Content)}
	if out.Usage != nil && (out.Usage.PromptTokens > 0 || out.Usage.CompletionTokens > 0) {
		ans.HasUsage = true
		ans.Usage.InputTokens = out.Usage.PromptTokens
		ans.Usage.OutputTokens = out.Usage.CompletionTokens
		if out.Usage.PromptTokensDetails != nil {
			// prompt_tokens already includes the cached subset (OpenAI
			// semantics); llm_usage stores the subsets separately so costing
			// can subtract them from the fresh share.
			ans.Usage.CacheReadTokens = min(out.Usage.PromptTokensDetails.CachedTokens, out.Usage.PromptTokens)
		}
	}
	return ans, nil
}

// chatContentText accepts the two shapes compatible gateways return for
// assistant content: a plain string, or an array of {"type":"text","text":…}.
func chatContentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var b strings.Builder
		for _, p := range parts {
			if p.Text != "" {
				b.WriteString(p.Text)
			}
		}
		return b.String()
	}
	return ""
}

func providerErrorMessage(raw []byte) string {
	var env struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &env) == nil {
		if msg := strings.TrimSpace(env.Error.Message); msg != "" {
			return ClipText(msg, 200)
		}
		if msg := strings.TrimSpace(env.Message); msg != "" {
			return ClipText(msg, 200)
		}
	}
	return ClipText(strings.TrimSpace(string(raw)), 200)
}

// ClipText trims s to at most max runes, never splitting a UTF-8 sequence.
func ClipText(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	n := 0
	for i := range s {
		if n == max {
			return s[:i]
		}
		n++
	}
	return s
}

// EstimateUsage returns a deliberately conservative token estimate for a call
// whose provider omitted usage, so the ledger never records a paid call as
// free. Image cost uses the common ~750 px/token heuristic, prompt text four
// characters per token, and output the produced text length.
func EstimateUsage(system, user string, width, height, outputChars int) llm.Usage {
	return llm.Usage{
		InputTokens:  EstimateInputTokens(system, user, width, height),
		OutputTokens: (outputChars + 3) / 4,
	}
}

// EstimateInputTokens is the prompt-side estimate used for the pre-send budget
// check and as the input half of EstimateUsage.
func EstimateInputTokens(system, user string, width, height int) int {
	img := 0
	if width > 0 && height > 0 {
		img = (width*height + 749) / 750
	}
	txt := (len(system) + len(user) + 3) / 4
	return img + txt + 1
}
