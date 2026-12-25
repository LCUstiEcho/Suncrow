package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	"github.com/LCUstiEcho/suncrow/intercept"
)

// companyScopeBindingDigest binds the dry-run preview to the input that is not
// part of the DB impact (the reason), so a confirm call must repeat the same
// arguments the operator approved.
func companyScopeBindingDigest(previewDigest, reason string) string {
	sum := sha256.Sum256([]byte(previewDigest + "\n" + reason))
	return hex.EncodeToString(sum[:])
}

// companyScopeConfirmTTL is how long a dry-run token of add_company_scope
// (task-level callers) stays valid. A confirm call that arrives later is
// refused and the agent must run the dry-run again.
const companyScopeConfirmTTL = 10 * time.Minute

// maxCompanyScopeConfirmTokens bounds the in-memory token table; expired tokens
// are dropped on every issue.
const maxCompanyScopeConfirmTokens = 256

type companyScopeConfirm struct {
	actor   string
	digest  string
	expires time.Time
}

var (
	companyScopeConfirmMu     sync.Mutex
	companyScopeConfirmTokens = map[string]companyScopeConfirm{}
)

// companyScopeActorKey identifies the calling run (agent, task, conversation,
// session) so a token issued in one run cannot be confirmed from another.
func companyScopeActorKey(ctx context.Context) string {
	ri := RunInfoFrom(ctx)
	return fmt.Sprintf("agent=%s;task=%d;conv=%d;session=%s",
		ri.AgentKey, ri.TaskID, intercept.ConvIDFromContext(ctx), ri.SessionID)
}

// issueCompanyScopeConfirm records a new single-use token bound to the run and
// the dry-run digest of the exact change that was previewed.
func issueCompanyScopeConfirm(actor, digest string) string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	token := hex.EncodeToString(b[:])
	now := time.Now()
	companyScopeConfirmMu.Lock()
	defer companyScopeConfirmMu.Unlock()
	for k, v := range companyScopeConfirmTokens {
		if !now.Before(v.expires) {
			delete(companyScopeConfirmTokens, k)
		}
	}
	if len(companyScopeConfirmTokens) >= maxCompanyScopeConfirmTokens {
		var oldest string
		var oldestAt time.Time
		for k, v := range companyScopeConfirmTokens {
			if oldest == "" || v.expires.Before(oldestAt) {
				oldest, oldestAt = k, v.expires
			}
		}
		delete(companyScopeConfirmTokens, oldest)
	}
	companyScopeConfirmTokens[token] = companyScopeConfirm{actor: actor, digest: digest, expires: now.Add(companyScopeConfirmTTL)}
	return token
}

// takeCompanyScopeConfirm consumes a live token issued for this run. An unknown,
// expired or mismatched token is refused without touching any other token.
func takeCompanyScopeConfirm(token, actor string) (companyScopeConfirm, bool) {
	companyScopeConfirmMu.Lock()
	defer companyScopeConfirmMu.Unlock()
	rec, ok := companyScopeConfirmTokens[token]
	if !ok {
		return companyScopeConfirm{}, false
	}
	if !time.Now().Before(rec.expires) {
		delete(companyScopeConfirmTokens, token)
		return companyScopeConfirm{}, false
	}
	if rec.actor != actor {
		return companyScopeConfirm{}, false
	}
	delete(companyScopeConfirmTokens, token)
	return rec, true
}
