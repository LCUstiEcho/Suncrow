package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

const (
	assetGapRefreshDebounce  = 5 * time.Second
	assetGapRefreshMaxWait   = 60 * time.Second
	assetGapRefreshLeaseTime = 5 * time.Minute
)

type AssetGapRefreshClaim struct {
	OwnerScopeID int64
	CompanyID    int64
	Plane        string
	RequestedSeq int64
}

// MarkExternalAssetGapRefresh queues one debounced refresh for each company
// scope owning one of the completed external assets. Requests coalesce while a
// refresh is already pending or in flight: a new sequence number is taken only
// when the scope is idle, or once per in-flight lease so changes that arrive
// during that lease schedule exactly one follow-up refresh.
func (d *DB) MarkExternalAssetGapRefresh(ctx context.Context, assetIDs []int64) (int64, error) {
	if len(assetIDs) == 0 {
		return 0, nil
	}
	result, err := d.ExecContext(ctx, `
WITH scoped AS (
    SELECT DISTINCT r.owner_scope_id
    FROM assets a
    JOIN asset_refs r
      ON r.plane = 'external' AND r.local_id = a.id
    JOIN asset_owner_scopes s
      ON s.id = r.owner_scope_id AND s.kind = 'company' AND s.company_id > 0
    WHERE a.id = ANY($1::bigint[])
)
INSERT INTO asset_gap_refresh_state(
    owner_scope_id, plane, requested_seq, completed_seq,
    first_requested_at, last_requested_at, available_at, updated_at
)
SELECT owner_scope_id, 'external', 1, 0,
       now(), now(), now() + make_interval(secs => $2), now()
FROM scoped
ON CONFLICT (owner_scope_id, plane) DO UPDATE SET
    requested_seq = CASE
        WHEN asset_gap_refresh_state.requested_seq = asset_gap_refresh_state.completed_seq
          OR (asset_gap_refresh_state.lease_owner <> ''
              AND asset_gap_refresh_state.requested_seq = asset_gap_refresh_state.completed_seq + 1)
            THEN asset_gap_refresh_state.requested_seq + 1
        ELSE asset_gap_refresh_state.requested_seq
    END,
    first_requested_at = CASE
        WHEN asset_gap_refresh_state.requested_seq = asset_gap_refresh_state.completed_seq
          OR (asset_gap_refresh_state.lease_owner <> ''
              AND asset_gap_refresh_state.requested_seq = asset_gap_refresh_state.completed_seq + 1)
            THEN now()
        ELSE COALESCE(asset_gap_refresh_state.first_requested_at, now())
    END,
    last_requested_at = now(),
    available_at = LEAST(
        CASE
            WHEN asset_gap_refresh_state.requested_seq = asset_gap_refresh_state.completed_seq
              OR (asset_gap_refresh_state.lease_owner <> ''
                  AND asset_gap_refresh_state.requested_seq = asset_gap_refresh_state.completed_seq + 1)
                THEN now()
            ELSE COALESCE(asset_gap_refresh_state.first_requested_at, now())
        END + make_interval(secs => $3),
        now() + make_interval(secs => $2)
    ),
    updated_at = now()`,
		assetIDs, assetGapRefreshDebounce.Seconds(), assetGapRefreshMaxWait.Seconds())
	if err != nil {
		return 0, err
	}
	affected, _ := result.RowsAffected()
	return affected, nil
}

// MarkAllExternalAssetGapRefresh is used after a global offline materialization
// pass that reports counts but not the identities of every affected asset. It
// coalesces with pending and in-flight requests the same way.
func (d *DB) MarkAllExternalAssetGapRefresh(ctx context.Context) (int64, error) {
	result, err := d.ExecContext(ctx, `
INSERT INTO asset_gap_refresh_state(
    owner_scope_id, plane, requested_seq, completed_seq,
    first_requested_at, last_requested_at, available_at, updated_at
)
SELECT s.id, 'external', 1, 0,
       now(), now(), now() + make_interval(secs => $1), now()
FROM asset_owner_scopes s
WHERE s.kind = 'company' AND s.company_id > 0
ON CONFLICT (owner_scope_id, plane) DO UPDATE SET
    requested_seq = CASE
        WHEN asset_gap_refresh_state.requested_seq = asset_gap_refresh_state.completed_seq
          OR (asset_gap_refresh_state.lease_owner <> ''
              AND asset_gap_refresh_state.requested_seq = asset_gap_refresh_state.completed_seq + 1)
            THEN asset_gap_refresh_state.requested_seq + 1
        ELSE asset_gap_refresh_state.requested_seq
    END,
    first_requested_at = CASE
        WHEN asset_gap_refresh_state.requested_seq = asset_gap_refresh_state.completed_seq
          OR (asset_gap_refresh_state.lease_owner <> ''
              AND asset_gap_refresh_state.requested_seq = asset_gap_refresh_state.completed_seq + 1)
            THEN now()
        ELSE COALESCE(asset_gap_refresh_state.first_requested_at, now())
    END,
    last_requested_at = now(),
    available_at = LEAST(
        CASE
            WHEN asset_gap_refresh_state.requested_seq = asset_gap_refresh_state.completed_seq
              OR (asset_gap_refresh_state.lease_owner <> ''
                  AND asset_gap_refresh_state.requested_seq = asset_gap_refresh_state.completed_seq + 1)
                THEN now()
            ELSE COALESCE(asset_gap_refresh_state.first_requested_at, now())
        END + make_interval(secs => $2),
        now() + make_interval(secs => $1)
    ),
    updated_at = now()`,
		assetGapRefreshDebounce.Seconds(), assetGapRefreshMaxWait.Seconds())
	if err != nil {
		return 0, err
	}
	affected, _ := result.RowsAffected()
	return affected, nil
}

// EnqueueStaleExternalGapRefreshes is the reconciliation fallback for lost
// completion notifications and scope changes that happened outside callbacks.
func (d *DB) EnqueueStaleExternalGapRefreshes(ctx context.Context, staleAfter time.Duration) (int64, error) {
	if staleAfter <= 0 {
		staleAfter = 30 * time.Minute
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck

	inserted, err := tx.ExecContext(ctx, `
INSERT INTO asset_gap_refresh_state(
    owner_scope_id, plane, requested_seq, completed_seq,
    first_requested_at, last_requested_at, available_at, updated_at
)
SELECT s.id, 'external', 1, 0, now(), now(), now(), now()
FROM asset_owner_scopes s
WHERE s.kind = 'company' AND s.company_id > 0
ON CONFLICT (owner_scope_id, plane) DO NOTHING`)
	if err != nil {
		return 0, err
	}
	updated, err := tx.ExecContext(ctx, `
UPDATE asset_gap_refresh_state state
SET requested_seq = requested_seq + 1,
    first_requested_at = now(),
    last_requested_at = now(),
    available_at = now(),
    updated_at = now()
FROM asset_owner_scopes scope
WHERE state.owner_scope_id = scope.id
  AND state.plane = 'external'
  AND scope.kind = 'company' AND scope.company_id > 0
  AND state.requested_seq = state.completed_seq
  AND (state.last_success_at IS NULL OR state.last_success_at < now() - make_interval(secs => $1))`,
		staleAfter.Seconds())
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	insertedCount, _ := inserted.RowsAffected()
	updatedCount, _ := updated.RowsAffected()
	return insertedCount + updatedCount, nil
}

func (d *DB) ClaimExternalAssetGapRefresh(
	ctx context.Context,
	leaseOwner string,
	lease time.Duration,
) (*AssetGapRefreshClaim, error) {
	if lease <= 0 {
		lease = assetGapRefreshLeaseTime
	}
	row := d.QueryRowContext(ctx, `
WITH candidate AS (
    SELECT state.owner_scope_id, state.plane, state.requested_seq
    FROM asset_gap_refresh_state state
    JOIN asset_owner_scopes scope ON scope.id = state.owner_scope_id
    WHERE state.plane = 'external'
      AND state.requested_seq > state.completed_seq
      AND state.available_at <= now()
      AND (state.lease_until IS NULL OR state.lease_until <= now())
      AND scope.kind = 'company' AND scope.company_id > 0
    ORDER BY state.available_at, state.owner_scope_id
    LIMIT 1
    FOR UPDATE OF state SKIP LOCKED
)
UPDATE asset_gap_refresh_state state
SET lease_owner = $1,
    lease_until = now() + make_interval(secs => $2),
    attempt_count = state.attempt_count + 1,
    updated_at = now()
FROM candidate
WHERE state.owner_scope_id = candidate.owner_scope_id
  AND state.plane = candidate.plane
RETURNING state.owner_scope_id, state.plane, state.requested_seq`,
		leaseOwner, lease.Seconds())
	claim := &AssetGapRefreshClaim{}
	if err := row.Scan(&claim.OwnerScopeID, &claim.Plane, &claim.RequestedSeq); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	if err := d.QueryRowContext(ctx, `
SELECT company_id FROM asset_owner_scopes
WHERE id = $1 AND kind = 'company'`, claim.OwnerScopeID).Scan(&claim.CompanyID); err != nil {
		return nil, fmt.Errorf("resolve claimed gap refresh scope: %w", err)
	}
	return claim, nil
}

func (d *DB) CompleteExternalAssetGapRefresh(ctx context.Context, claim *AssetGapRefreshClaim, leaseOwner string) error {
	if claim == nil {
		return nil
	}
	_, err := d.ExecContext(ctx, `
UPDATE asset_gap_refresh_state
SET completed_seq = GREATEST(completed_seq, $3),
    lease_owner = '',
    lease_until = NULL,
    attempt_count = 0,
    last_error = '',
    last_success_at = now(),
    updated_at = now()
WHERE owner_scope_id = $1 AND plane = $2 AND lease_owner = $4`,
		claim.OwnerScopeID, claim.Plane, claim.RequestedSeq, leaseOwner)
	return err
}

func (d *DB) FailExternalAssetGapRefresh(
	ctx context.Context,
	claim *AssetGapRefreshClaim,
	leaseOwner string,
	runErr error,
) error {
	if claim == nil {
		return nil
	}
	message := ""
	if runErr != nil {
		message = runErr.Error()
	}
	_, err := d.ExecContext(ctx, `
UPDATE asset_gap_refresh_state
SET lease_owner = '',
    lease_until = NULL,
    last_error = LEFT($4, 2000),
    available_at = now() + make_interval(secs => LEAST(300, 15 * attempt_count)),
    updated_at = now()
WHERE owner_scope_id = $1 AND plane = $2 AND lease_owner = $3`,
		claim.OwnerScopeID, claim.Plane, leaseOwner, message)
	return err
}
