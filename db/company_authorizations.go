package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
)

// CompanyAuthorization is the legal authorization window for testing a
// company. It is deliberately separate from company_scope: scope describes
// asset ownership, authorization describes whether the operator may act now.
type CompanyAuthorization struct {
	ID               int64              `json:"id"`
	CompanyID        int64              `json:"company_id"`
	AuthorizedBy     string             `json:"authorized_by"`
	AuthorizationRef string             `json:"authorization_ref"`
	StartsAt         time.Time          `json:"starts_at"`
	EndsAt           time.Time          `json:"ends_at"`
	Status           string             `json:"status"`
	DocumentURL      string             `json:"document_url,omitempty"`
	Scope            AuthorizationScope `json:"scope"`
	RevokedBy        string             `json:"revoked_by,omitempty"`
	RevokedAt        *time.Time         `json:"revoked_at,omitempty"`
	CreatedAt        time.Time          `json:"created_at"`
	Active           bool               `json:"active"`
	ScopeEntries     int                `json:"scope_entries"`
}

// AuthorizationScope is the normalized projection of the stored
// scope_snapshot. An empty scope means "use the approved company_scope"; a
// non-empty scope can only narrow that set.
type AuthorizationScope struct {
	Domains []string `json:"domains"`
	CIDRs   []string `json:"cidrs"`
}

// CompanyAuthorizationStatus is the compact authorization state surfaced next
// to risk review and verification. Risk matches never depend on it, but active
// verification does, so the UI needs a cheap way to explain the prerequisite.
type CompanyAuthorizationStatus struct {
	State            string `json:"state"`
	AuthorizationRef string `json:"authorization_ref,omitempty"`
	StartsAt         string `json:"starts_at,omitempty"`
	EndsAt           string `json:"ends_at,omitempty"`
}

// AllowsHost matches a target host against the stored scope with the same
// rules as ProxyScopeAllowsTarget. An empty scope inherits the approved
// company scope, so it covers every host of that company.
func (s AuthorizationScope) AllowsHost(host string) bool {
	if len(s.Domains) == 0 && len(s.CIDRs) == 0 {
		return true
	}
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSuffix(h, "]"), "["), ".")
	if h == "" {
		return false
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		addr = addr.Unmap()
		for _, cidr := range s.CIDRs {
			prefix, err := netip.ParsePrefix(cidr)
			if err == nil && prefix.Contains(addr) {
				return true
			}
		}
		return false
	}
	for _, domain := range s.Domains {
		domain = strings.ToLower(strings.TrimSpace(domain))
		domain = strings.TrimSuffix(domain, ".")
		if domain != "" && (h == domain || strings.HasSuffix(h, "."+domain)) {
			return true
		}
	}
	return false
}

type CompanyAuthorizationCreate struct {
	AuthorizedBy     string             `json:"authorized_by"`
	AuthorizationRef string             `json:"authorization_ref"`
	StartsAt         time.Time          `json:"starts_at"`
	EndsAt           time.Time          `json:"ends_at"`
	DocumentURL      string             `json:"document_url"`
	Scope            AuthorizationScope `json:"scope"`
}

var (
	ErrCompanyAuthorizationNotFound = errors.New("company authorization not found")
	ErrCompanyAuthorizationInvalid  = errors.New("invalid company authorization")
	ErrCompanyAuthorizationConflict = errors.New("company authorization conflicts with an existing record")
)

const (
	maxAuthorizationRefRunes  = 160
	maxAuthorizationByRunes   = 160
	maxAuthorizationURLRunes  = 2048
	maxAuthorizationScopeRows = 4096
)

type CompanyAuthorizationStore struct{ db *DB }

// Authorizations returns the company authorization store.
func (d *DB) Authorizations() *CompanyAuthorizationStore {
	return &CompanyAuthorizationStore{db: d}
}

// List returns every authorization for a company, newest window first. Expired
// rows remain visible; Active reflects the time window and revocation.
func (s *CompanyAuthorizationStore) List(ctx context.Context, companyID int64) ([]CompanyAuthorization, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("%w: company_id is required", ErrCompanyAuthorizationInvalid)
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, company_id, authorized_by, authorization_ref, starts_at, ends_at,
       status, COALESCE(document_url,''), scope_snapshot, revoked_by, revoked_at,
       created_at
FROM company_authorizations
WHERE company_id=$1
ORDER BY ends_at DESC, id DESC`, companyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CompanyAuthorization{}
	now := time.Now()
	for rows.Next() {
		item, err := scanCompanyAuthorization(rows, now)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// Status summarizes the most relevant authorization window for a company. It
// prefers a currently active window, then the newest window by end time, and
// classifies the result as active / scheduled / expired / revoked / missing.
func (s *CompanyAuthorizationStore) Status(ctx context.Context, companyID int64) (CompanyAuthorizationStatus, error) {
	if companyID <= 0 {
		return CompanyAuthorizationStatus{State: "missing"}, nil
	}
	var (
		status           string
		ref              string
		startsAt, endsAt time.Time
	)
	err := s.db.QueryRowContext(ctx, `
SELECT status, authorization_ref, starts_at, ends_at
FROM company_authorizations
WHERE company_id=$1
ORDER BY CASE WHEN status='active' AND starts_at<=now() AND ends_at>now() THEN 0 ELSE 1 END,
         ends_at DESC, id DESC
LIMIT 1`, companyID).Scan(&status, &ref, &startsAt, &endsAt)
	if errors.Is(err, sql.ErrNoRows) {
		return CompanyAuthorizationStatus{State: "missing"}, nil
	}
	if err != nil {
		return CompanyAuthorizationStatus{}, err
	}
	out := CompanyAuthorizationStatus{
		AuthorizationRef: ref,
		StartsAt:         startsAt.UTC().Format(time.RFC3339),
		EndsAt:           endsAt.UTC().Format(time.RFC3339),
	}
	now := time.Now().UTC()
	switch {
	case status != "active":
		out.State = "revoked"
	case now.Before(startsAt):
		out.State = "scheduled"
	case !now.Before(endsAt):
		out.State = "expired"
	default:
		out.State = "active"
	}
	return out, nil
}

// Get returns one authorization, scoped to the company in the URL so a
// mismatched path cannot read another company's record.
func (s *CompanyAuthorizationStore) Get(ctx context.Context, companyID, id int64) (*CompanyAuthorization, error) {
	if companyID <= 0 || id <= 0 {
		return nil, ErrCompanyAuthorizationNotFound
	}
	row := s.db.QueryRowContext(ctx, `
SELECT id, company_id, authorized_by, authorization_ref, starts_at, ends_at,
       status, COALESCE(document_url,''), scope_snapshot, revoked_by, revoked_at,
       created_at
FROM company_authorizations
WHERE company_id=$1 AND id=$2`, companyID, id)
	item, err := scanCompanyAuthorization(row, time.Now())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrCompanyAuthorizationNotFound
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

// Create validates and stores one authorization window. The scope snapshot is
// normalized (wildcards rejected, CIDRs masked, domains lowercased) before it
// is persisted so ProbeScope and the executor read the same representation.
func ValidateCompanyAuthorizationCreate(in CompanyAuthorizationCreate) error {
	probe := in
	_, _, err := validateCompanyAuthorizationCreate(&probe, time.Now())
	return err
}

func (s *CompanyAuthorizationStore) Create(
	ctx context.Context, companyID int64, in CompanyAuthorizationCreate, actor string,
) (*CompanyAuthorization, error) {
	if companyID <= 0 {
		return nil, fmt.Errorf("%w: company_id is required", ErrCompanyAuthorizationInvalid)
	}
	now := time.Now()
	scope, raw, err := validateCompanyAuthorizationCreate(&in, now)
	if err != nil {
		return nil, err
	}
	if in.AuthorizationRef == "" {
		in.AuthorizationRef = generateAuthorizationRef(now)
	}
	if actor = strings.TrimSpace(actor); actor == "" {
		actor = in.AuthorizedBy
	}
	if actor == "" {
		actor = "operator"
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM companies WHERE id=$1)`, companyID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrCompanyNotFound
	}
	var id int64
	err = tx.QueryRowContext(ctx, `
INSERT INTO company_authorizations
    (company_id, authorized_by, authorization_ref, starts_at, ends_at, status,
     document_url, scope_snapshot)
VALUES ($1,$2,$3,$4,$5,'active',$6,$7::jsonb)
RETURNING id`,
		companyID, in.AuthorizedBy, in.AuthorizationRef, in.StartsAt.UTC(),
		in.EndsAt.UTC(), in.DocumentURL, string(raw)).Scan(&id)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, fmt.Errorf("%w: authorization_ref %q already exists for this company", ErrCompanyAuthorizationConflict, in.AuthorizationRef)
		}
		return nil, err
	}
	if err := recordAuditTx(ctx, tx, auditEntry{
		ActorType: "user", ActorID: actor, CompanyID: companyID,
		Action: "company.authorization.create", Target: in.AuthorizationRef,
		After: map[string]any{
			"authorization_id": id,
			"starts_at":        in.StartsAt.UTC(),
			"ends_at":          in.EndsAt.UTC(),
			"domains":          scope.Domains,
			"cidrs":            scope.CIDRs,
		},
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(ctx, companyID, id)
}

func validateCompanyAuthorizationCreate(
	in *CompanyAuthorizationCreate, now time.Time,
) (AuthorizationScope, []byte, error) {
	if in == nil {
		return AuthorizationScope{}, nil, fmt.Errorf("%w: request is required", ErrCompanyAuthorizationInvalid)
	}
	in.AuthorizedBy = strings.TrimSpace(in.AuthorizedBy)
	in.AuthorizationRef = strings.TrimSpace(in.AuthorizationRef)
	in.DocumentURL = strings.TrimSpace(in.DocumentURL)
	switch {
	case in.AuthorizedBy == "" || len([]rune(in.AuthorizedBy)) > maxAuthorizationByRunes:
		return AuthorizationScope{}, nil, fmt.Errorf("%w: authorized_by is required (max %d characters)", ErrCompanyAuthorizationInvalid, maxAuthorizationByRunes)
	case len([]rune(in.AuthorizationRef)) > maxAuthorizationRefRunes:
		return AuthorizationScope{}, nil, fmt.Errorf("%w: authorization_ref is too long (max %d characters)", ErrCompanyAuthorizationInvalid, maxAuthorizationRefRunes)
	case len([]rune(in.DocumentURL)) > maxAuthorizationURLRunes:
		return AuthorizationScope{}, nil, fmt.Errorf("%w: document_url is too long", ErrCompanyAuthorizationInvalid)
	case in.StartsAt.IsZero() || in.EndsAt.IsZero():
		return AuthorizationScope{}, nil, fmt.Errorf("%w: starts_at and ends_at are required", ErrCompanyAuthorizationInvalid)
	case !in.EndsAt.After(in.StartsAt):
		return AuthorizationScope{}, nil, fmt.Errorf("%w: ends_at must be after starts_at", ErrCompanyAuthorizationInvalid)
	case !in.EndsAt.After(now):
		return AuthorizationScope{}, nil, fmt.Errorf("%w: an authorization that has already ended cannot be created", ErrCompanyAuthorizationInvalid)
	case in.EndsAt.Sub(in.StartsAt) > 3*365*24*time.Hour:
		return AuthorizationScope{}, nil, fmt.Errorf("%w: authorization window exceeds three years", ErrCompanyAuthorizationInvalid)
	}
	scope, raw, err := normalizeAuthorizationScopeInput(in.Scope)
	if err != nil {
		return AuthorizationScope{}, nil, err
	}
	return scope, raw, nil
}

// generateAuthorizationRef produces an operator-friendly default reference.
// Callers that have a contract or ticket number can supply their own value.
func generateAuthorizationRef(now time.Time) string {
	var suffix [4]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return fmt.Sprintf("AUTH-%s-%d", now.UTC().Format("20060102-150405"), now.UnixNano()%1000000)
	}
	return fmt.Sprintf("AUTH-%s-%s", now.UTC().Format("20060102-150405"), strings.ToUpper(hex.EncodeToString(suffix[:])))
}

// Revoke stops a still-active authorization. Revocation is immediate and
// idempotent only in the sense that a second call reports the current state.
func (s *CompanyAuthorizationStore) Revoke(
	ctx context.Context, companyID, id int64, reason, actor string,
) (*CompanyAuthorization, error) {
	if companyID <= 0 || id <= 0 {
		return nil, ErrCompanyAuthorizationNotFound
	}
	reason = strings.TrimSpace(reason)
	if len([]rune(reason)) > 512 {
		reason = string([]rune(reason)[:512])
	}
	actor = strings.TrimSpace(actor)
	if actor == "" {
		actor = "operator"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var status string
	var ref string
	err = tx.QueryRowContext(ctx, `
SELECT status, authorization_ref FROM company_authorizations
WHERE company_id=$1 AND id=$2 FOR UPDATE`, companyID, id).Scan(&status, &ref)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrCompanyAuthorizationNotFound
	}
	if err != nil {
		return nil, err
	}
	if status != "active" {
		return nil, fmt.Errorf("%w: authorization is already %s", ErrCompanyAuthorizationConflict, status)
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE company_authorizations
SET status='revoked', revoked_by=$3, revoked_at=now()
WHERE company_id=$1 AND id=$2`, companyID, id, actor); err != nil {
		return nil, err
	}
	if err := recordAuditTx(ctx, tx, auditEntry{
		ActorType: "user", ActorID: actor, CompanyID: companyID,
		Action: "company.authorization.revoke", Target: ref,
		After: map[string]any{"authorization_id": id, "reason": reason},
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(ctx, companyID, id)
}

// ActiveReservationsExist reports whether a company currently has a usable
// authorization window. It is used by preflight before any runner selection.
func (s *CompanyAuthorizationStore) Active(ctx context.Context, companyID int64) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `
SELECT EXISTS (
    SELECT 1 FROM company_authorizations
    WHERE company_id=$1 AND status='active'
      AND starts_at <= now() AND ends_at > now()
)`, companyID).Scan(&exists)
	return exists, err
}

type authorizationScanner interface {
	Scan(dest ...any) error
}

func scanCompanyAuthorization(row authorizationScanner, now time.Time) (CompanyAuthorization, error) {
	var (
		item    CompanyAuthorization
		raw     []byte
		revoked sql.NullTime
	)
	if err := row.Scan(
		&item.ID, &item.CompanyID, &item.AuthorizedBy, &item.AuthorizationRef,
		&item.StartsAt, &item.EndsAt, &item.Status, &item.DocumentURL, &raw,
		&item.RevokedBy, &revoked, &item.CreatedAt,
	); err != nil {
		return item, err
	}
	if revoked.Valid {
		t := revoked.Time
		item.RevokedAt = &t
	}
	scope, err := parseAuthorizationScope(raw)
	if err != nil {
		return item, err
	}
	item.Scope = AuthorizationScope{Domains: []string{}, CIDRs: []string{}}
	for _, entry := range scope {
		switch entry.Kind {
		case "domain":
			item.Scope.Domains = append(item.Scope.Domains, entry.Value)
		case "cidr":
			item.Scope.CIDRs = append(item.Scope.CIDRs, entry.Value)
		}
	}
	item.ScopeEntries = len(scope)
	item.Active = item.Status == "active" && !now.Before(item.StartsAt) && now.Before(item.EndsAt)
	if item.Status == "active" && !now.Before(item.EndsAt) {
		item.Status = "expired"
	}
	if item.Status == "active" && now.Before(item.StartsAt) {
		item.Status = "scheduled"
	}
	return item, nil
}

func normalizeAuthorizationScopeInput(in AuthorizationScope) (AuthorizationScope, []byte, error) {
	if len(in.Domains) > maxAuthorizationScopeRows || len(in.CIDRs) > maxAuthorizationScopeRows {
		return AuthorizationScope{}, nil, fmt.Errorf("%w: scope snapshot is too large", ErrCompanyAuthorizationInvalid)
	}
	rawIn, err := json.Marshal(struct {
		Domains []string `json:"domains"`
		CIDRs   []string `json:"cidrs"`
	}{Domains: in.Domains, CIDRs: in.CIDRs})
	if err != nil {
		return AuthorizationScope{}, nil, err
	}
	entries, err := parseAuthorizationScope(rawIn)
	if err != nil {
		return AuthorizationScope{}, nil, fmt.Errorf("%w: %v", ErrCompanyAuthorizationInvalid, err)
	}
	scope := AuthorizationScope{Domains: []string{}, CIDRs: []string{}}
	for _, entry := range entries {
		switch entry.Kind {
		case "domain":
			scope.Domains = append(scope.Domains, entry.Value)
		case "cidr":
			scope.CIDRs = append(scope.CIDRs, entry.Value)
		}
	}
	raw, err := json.Marshal(scope)
	if err != nil {
		return AuthorizationScope{}, nil, err
	}
	return scope, raw, nil
}
