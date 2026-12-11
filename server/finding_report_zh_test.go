package server

import (
	"context"
	"iter"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
)

type reportZhProvider struct {
	request llm.CompletionRequest
	session string
	reply   string
	stop    string
	err     error
}

func (p *reportZhProvider) Stream(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(func(llm.StreamEvent, error) bool) {}
}

func (p *reportZhProvider) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	p.request = req
	p.session = transcript.SessionIDFrom(ctx)
	if p.err != nil {
		return llm.Message{}, "", llm.Usage{}, p.err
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
	if len(p.request.System) != 1 || !strings.Contains(p.request.System[0], "untrusted data") {
		t.Fatalf("translation system prompt missing untrusted-data guard: %#v", p.request.System)
	}
	if len(p.request.Messages) != 1 || !strings.Contains(p.request.Messages[0].Text(), "English body.") {
		t.Fatalf("source report missing from request: %#v", p.request.Messages)
	}
	if p.request.Thinking != "disabled" {
		t.Fatalf("translation must disable thinking, got %q", p.request.Thinking)
	}
	if p.session == "" {
		t.Fatal("translation must carry a session id for session-header gateways")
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
