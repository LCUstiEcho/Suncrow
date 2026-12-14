package server

import (
	"context"
	"errors"
	"iter"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
)

type reportZhProvider struct {
	requests []llm.CompletionRequest
	session  string
	reply    string
	stop     string
	errs     []error
}

func (p *reportZhProvider) Stream(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(func(llm.StreamEvent, error) bool) {}
}

func (p *reportZhProvider) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	p.requests = append(p.requests, req)
	p.session = transcript.SessionIDFrom(ctx)
	if len(p.errs) > 0 {
		err := p.errs[0]
		p.errs = p.errs[1:]
		if err != nil {
			return llm.Message{}, "", llm.Usage{}, err
		}
	}
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock(p.reply)}}, p.stop, llm.Usage{}, nil
}

func TestTranslateFindingReportContractAndWrapper(t *testing.T) {
	p := &reportZhProvider{
		reply: "```markdown\n## 概述\n\n英文报告的正文。\n\n```bash\ncurl -sS https://example.com\n```\n```",
		stop:  "end_turn",
	}
	got, err := translateFindingReport(t.Context(), p, "## Overview\n\nEnglish body.")
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(got, "```markdown") || strings.Count(got, "```") != 2 {
		t.Fatalf("outer wrapper was not removed: %q", got)
	}
	if !strings.Contains(got, "```bash\ncurl -sS https://example.com\n```") {
		t.Fatalf("inner code block changed: %q", got)
	}
	if len(p.requests) != 1 {
		t.Fatalf("translation calls = %d, want 1", len(p.requests))
	}
	request := p.requests[0]
	if len(request.System) != 1 || !strings.Contains(request.System[0], "untrusted data") {
		t.Fatalf("translation system prompt missing untrusted-data guard: %#v", request.System)
	}
	if len(request.Messages) != 1 || !strings.Contains(request.Messages[0].Text(), "English body.") {
		t.Fatalf("source report missing from request: %#v", request.Messages)
	}
	if request.Thinking != "" {
		t.Fatalf("translation must leave thinking at the provider default, got %q", request.Thinking)
	}
	if request.MaxTokens != findingReportZHMaxTokens {
		t.Fatalf("translation max tokens = %d, want %d", request.MaxTokens, findingReportZHMaxTokens)
	}
	if p.session == "" {
		t.Fatal("translation must carry a session id for session-header gateways")
	}
}

func TestTranslateFindingReportRetriesUnsupportedOptionalField(t *testing.T) {
	p := &reportZhProvider{
		reply: "## 概述\n\n中文正文。",
		stop:  "end_turn",
		errs:  []error{errors.New("400 未注册的请求参数: max_tokens"), nil},
	}
	got, err := translateFindingReport(t.Context(), p, "## Overview\n\nEnglish body.")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "中文正文") {
		t.Fatalf("unexpected translation: %q", got)
	}
	if len(p.requests) != 2 {
		t.Fatalf("translation calls = %d, want 2", len(p.requests))
	}
	if p.requests[0].MaxTokens != findingReportZHMaxTokens {
		t.Fatalf("first max tokens = %d, want %d", p.requests[0].MaxTokens, findingReportZHMaxTokens)
	}
	if p.requests[1].MaxTokens != 0 {
		t.Fatalf("retry max tokens = %d, want 0", p.requests[1].MaxTokens)
	}
}

func TestTranslateFindingReportRejectsEmptyAndTruncated(t *testing.T) {
	if _, err := translateFindingReport(t.Context(), &reportZhProvider{reply: "   ", stop: "end_turn"}, "source"); err == nil {
		t.Fatal("empty translation must fail")
	}
	if _, err := translateFindingReport(t.Context(), &reportZhProvider{reply: "部分翻译", stop: "max_tokens"}, "source"); err == nil {
		t.Fatal("truncated translation must fail")
	}
}
