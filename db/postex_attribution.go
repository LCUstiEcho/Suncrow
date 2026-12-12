package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

var (
	ErrPostexNotC2             = errors.New("operation only applies to C2 sessions")
	ErrPostexAttribution       = errors.New("invalid session attribution")
	ErrPostexAttributionManual = errors.New("operator_attested requires a SystemAdmin, note and user id")
)

type PostexAttributionInput struct {
	AssetID int64
	Note    string
	Actor   string
	UserID  int64
	Manual  bool
}

// AttachPostexSessionAsset confirms a C2 session's asset. Identity matching is
// the default; operator_attested is an explicit SystemAdmin-only exception and
// is always recorded in the attribution snapshot.
func (d *DB) AttachPostexSessionAsset(ctx context.Context, sessionID int64, in PostexAttributionInput) (*PostexSession, error) {
	if in.AssetID <= 0 {
		return nil, fmt.Errorf("%w: asset_id is required", ErrPostexAttribution)
	}
	s, err := d.GetPostexSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if s.Kind != "c2" {
		return nil, ErrPostexNotC2
	}
	if s.Status == "killed" {
		return nil, fmt.Errorf("%w: killed sessions are terminal", ErrPostexAttribution)
	}
	owner, err := d.AssetCompany(in.AssetID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: asset %d does not exist", ErrPostexAttribution, in.AssetID)
		}
		return nil, err
	}
	if owner != s.CompanyID {
		return nil, fmt.Errorf("%w: asset company %d does not match session company %d", ErrPostexAttribution, owner, s.CompanyID)
	}
	note := strings.TrimSpace(in.Note)
	actor := strings.TrimSpace(in.Actor)
	targetHost := s.TargetHost
	source := s.TargetHostSource
	if targetHost == "" {
		derived, err := d.AssetTargetHost(in.AssetID)
		if err != nil {
			return nil, err
		}
		if derived == "" {
			return nil, fmt.Errorf("%w: asset %d has no usable target host", ErrPostexAttribution, in.AssetID)
		}
		targetHost = derived
		source = "asset"
	}
	method := "identity_match"
	if in.Manual {
		if note == "" || actor == "" || in.UserID <= 0 {
			return nil, ErrPostexAttributionManual
		}
		method = "operator_attested"
	} else {
		ok, err := d.AssetMatchesTarget(in.AssetID, targetHost, 0, true)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("%w: target %s does not match asset %d", ErrPostexAttachmentMismatch, targetHost, in.AssetID)
		}
		if source == "" {
			source = "hostname"
		}
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var userArg any
	attributedBy := ""
	if method == "operator_attested" {
		userArg = in.UserID
		attributedBy = actor
	}
	_, err = tx.ExecContext(ctx, `
UPDATE postex_sessions
SET asset_id=$2, attribution_status='confirmed', attribution_method=$3,
    attribution_note=$4, attributed_by=$5, attributed_by_user_id=$6,
    attributed_at=CASE WHEN $3='operator_attested' THEN now() ELSE NULL END,
    attribution_revision=attribution_revision+1,
    target_host=$7, target_host_source=$8,
    updated_at=now()
WHERE id=$1 AND kind='c2'`, sessionID, in.AssetID, method, note, attributedBy, userArg, targetHost, source)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetPostexSession(ctx, sessionID)
}

// ErrPostexAttachmentMismatch is separate from a malformed request so the API
// can return the target_approval_pending-style guidance without suggesting a
// silent auto-attach.
var ErrPostexAttachmentMismatch = errors.New("session target does not match asset")

// DetachPostexSessionAsset removes confirmed attribution from a C2 session.
// Existing action snapshots are immutable; unstarted actions are denied.
func (d *DB) DetachPostexSessionAsset(ctx context.Context, sessionID int64) (*PostexSession, error) {
	s, err := d.GetPostexSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if s.Kind != "c2" {
		return nil, ErrPostexNotC2
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `
UPDATE postex_sessions
SET asset_id=NULL, attribution_status='unattributed', attribution_method='',
    attribution_note='', attributed_by='', attributed_by_user_id=NULL,
    attributed_at=NULL, attribution_revision=attribution_revision+1,
    target_host='', target_host_source='',
    updated_at=now()
WHERE id=$1 AND kind='c2'`, sessionID)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE postex_actions SET status='denied', finished_at=now(), error='session detached'
WHERE session_id=$1 AND status IN ('awaiting_approval','queued','dispatching')`, sessionID); err != nil {
		return nil, err
	}
	if err := denyPendingApprovalsForScopeTx(ctx, tx, "session", sessionID, "session detached"); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetPostexSession(ctx, sessionID)
}

// ValidateOperatorAttestation rechecks the durable subject of a manual C2
// attribution at dispatch time. Display names and request bodies are not
// trusted; demotion or deletion of the attesting admin fails closed.
func (d *DB) ValidateOperatorAttestation(ctx context.Context, userID int64) (bool, error) {
	if userID <= 0 {
		return false, nil
	}
	var ok bool
	err := d.QueryRowContext(ctx, `
SELECT role='admin' AND disabled_at IS NULL
FROM users WHERE id=$1`, userID).Scan(&ok)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return ok, err
}
