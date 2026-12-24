package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/intercept"
)

// destructConfirmTTL is how long a dry-run token of delete_assets_by_host stays
// valid. A confirm call that arrives later is refused and the agent must run
// the dry-run again.
const destructConfirmTTL = 10 * time.Minute

// maxDestructConfirmTokens bounds the in-memory token table; expired tokens are
// dropped on every issue.
const maxDestructConfirmTokens = 256

// destructConfirm is one issued dry-run confirmation token: it is bound to the
// normalized host, the digest of the matched asset set the dry-run showed, and
// the run that asked for it.
type destructConfirm struct {
	host    string
	digest  string
	actor   string
	expires time.Time
}

// destructActorKey identifies the calling run (agent, task, conversation) so a
// token issued in one run cannot be confirmed from another.
func destructActorKey(ctx context.Context) string {
	ri := agent.RunInfoFrom(ctx)
	return fmt.Sprintf("agent=%s;task=%d;conv=%d", ri.AgentKey, ri.TaskID, intercept.ConvIDFromContext(ctx))
}

// destructConversationID is the chat conversation that called the tool, or 0
// for a task run; recorded in the deletion audit row.
func destructConversationID(ctx context.Context) int64 {
	return intercept.ConvIDFromContext(ctx)
}

// issueDestructConfirm records a new single-use token for host/digest/actor.
func (s *Server) issueDestructConfirm(host, digest, actor string) string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	token := hex.EncodeToString(b[:])
	now := time.Now()
	s.destructMu.Lock()
	defer s.destructMu.Unlock()
	if s.destructTokens == nil {
		s.destructTokens = map[string]destructConfirm{}
	}
	for k, v := range s.destructTokens {
		if !now.Before(v.expires) {
			delete(s.destructTokens, k)
		}
	}
	if len(s.destructTokens) >= maxDestructConfirmTokens {
		// Evict the token that expires first; a refused confirm only means the
		// agent has to run the dry-run again.
		var oldest string
		var oldestAt time.Time
		for k, v := range s.destructTokens {
			if oldest == "" || v.expires.Before(oldestAt) {
				oldest, oldestAt = k, v.expires
			}
		}
		delete(s.destructTokens, oldest)
	}
	s.destructTokens[token] = destructConfirm{host: host, digest: digest, actor: actor, expires: now.Add(destructConfirmTTL)}
	return token
}

// takeDestructConfirm reports whether token is a live token issued for this
// host and run. A matched token is consumed (single use) whether or not the
// deletion that follows succeeds; an unknown, expired or mismatched token is
// refused without touching any other token.
func (s *Server) takeDestructConfirm(token, host, actor string) (destructConfirm, bool) {
	s.destructMu.Lock()
	defer s.destructMu.Unlock()
	rec, ok := s.destructTokens[token]
	if !ok {
		return destructConfirm{}, false
	}
	if !time.Now().Before(rec.expires) {
		delete(s.destructTokens, token)
		return destructConfirm{}, false
	}
	if rec.host != host || rec.actor != actor {
		return destructConfirm{}, false
	}
	delete(s.destructTokens, token)
	return rec, true
}
