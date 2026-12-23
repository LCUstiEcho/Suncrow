package db

import (
	"database/sql"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/text/unicode/norm"
)

// Users, identity-provider links and sessions (migration 0029_users.sql).
// Nothing outside this package calls these yet: login still uses the single
// Suncrow account in settings (server/auth.go).

// User sources: the only values the users.source CHECK allows.
const (
	UserSourceLocal = "local"
	UserSourceOIDC  = "oidc"
	UserSourceSAML  = "saml"
	UserSourceLDAP  = "ldap"
	UserSourceSCIM  = "scim"

	UserRoleOperator = "operator"
	UserRoleViewer   = "viewer"
	UserRoleAdmin    = "admin"
)

var (
	ErrUsernameTaken   = errors.New("a user with this username already exists")
	ErrIdentityLinked  = errors.New("this identity is already linked to a user")
	ErrUserInvalid     = errors.New("invalid user")
	ErrSessionIDNeeded = errors.New("session id is required")
	// ErrUserDisabled: no session is created for a disabled or missing user.
	ErrUserDisabled = errors.New("user is disabled or does not exist")
	// ErrLastBreakGlass: the last enabled break-glass account cannot be
	// disabled, or no one could sign in when SSO is down.
	ErrLastBreakGlass = errors.New("the last enabled break-glass user cannot be disabled")
	// ErrLastAdmin: the last enabled administrator cannot be disabled or
	// demoted, or no one could manage the installation.
	ErrLastAdmin = errors.New("the last enabled admin cannot be disabled or demoted")
	// ErrBreakGlassAdmin: the break-glass account must stay an administrator
	// even when another administrator exists.
	ErrBreakGlassAdmin = errors.New("the break-glass user must remain an admin")
	// ErrSelfRoleChange: an admin cannot change their own role, even when
	// another enabled admin exists.
	ErrSelfRoleChange = errors.New("you cannot change your own role")
	// ErrUserCredentialsChanged: the password hash changed between the
	// password check and the session insert, so no session was created.
	ErrUserCredentialsChanged = errors.New("user credentials changed during sign-in")
)

// userAdminMutationLock serializes role and disable changes. The checks below
// span several rows (last admin, last break-glass) and would otherwise be racy
// even with a target-row lock.
const userAdminMutationLock int64 = 7337741005

// Limits the users and user_sessions CHECK constraints enforce; the store
// functions apply them first so a caller gets ErrUserInvalid or a cut value
// instead of a constraint error.
const (
	UsernameMaxChars    = 128 // users_username_limits
	DisplayNameMaxChars = 128 // enforced in the store; the column is unrestricted TEXT
	EmailMaxChars       = 254 // enforced in the store; the column is unrestricted TEXT
	SessionUserAgentMax = 512 // bytes, user_sessions_user_agent_len
	SessionClientIPMax  = 64  // bytes, user_sessions_client_ip_len
)

// normalizeUsername trims and NFC-normalizes a username. Store functions
// normalize before writing and before looking a user up, so canonically
// equivalent spellings cannot create two accounts.
func normalizeUsername(username string) string {
	return norm.NFC.String(strings.TrimSpace(username))
}

// validUsername checks a normalized username against users_username_nonblank
// and users_username_limits.
func validUsername(username string) error {
	if username == "" {
		return fmt.Errorf("%w: username is required", ErrUserInvalid)
	}
	if utf8.RuneCountInString(username) > UsernameMaxChars {
		return fmt.Errorf("%w: username is longer than %d characters", ErrUserInvalid, UsernameMaxChars)
	}
	if !utf8.ValidString(username) || strings.IndexFunc(username, unicode.IsControl) >= 0 {
		return fmt.Errorf("%w: username contains a control character", ErrUserInvalid)
	}
	return nil
}

func validUserRole(role string) bool {
	return role == UserRoleOperator || role == UserRoleViewer || role == UserRoleAdmin
}

// validDisplayName checks a display name. Empty is allowed (the UI falls back
// to the username); the value must be valid UTF-8 without control characters
// and no longer than DisplayNameMaxChars characters.
func validDisplayName(name string) error {
	if !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return fmt.Errorf("%w: display name contains a control character", ErrUserInvalid)
	}
	if utf8.RuneCountInString(name) > DisplayNameMaxChars {
		return fmt.Errorf("%w: display name is longer than %d characters", ErrUserInvalid, DisplayNameMaxChars)
	}
	return nil
}

// validEmail checks an optional email address: at most EmailMaxChars bytes,
// valid UTF-8, no control characters, and a bare addr-spec (no display name
// or angle brackets). nil and an empty string mean "no email".
func validEmail(email *string) error {
	if email == nil {
		return nil
	}
	v := *email
	if v == "" {
		return nil
	}
	if !utf8.ValidString(v) || strings.IndexFunc(v, unicode.IsControl) >= 0 {
		return fmt.Errorf("%w: email contains a control character", ErrUserInvalid)
	}
	if len(v) > EmailMaxChars {
		return fmt.Errorf("%w: email is longer than %d bytes", ErrUserInvalid, EmailMaxChars)
	}
	addr, err := mail.ParseAddress(v)
	if err != nil || addr.Name != "" || addr.Address != v {
		return fmt.Errorf("%w: email is not a valid address", ErrUserInvalid)
	}
	return nil
}

// cutUTF8 returns s cut to at most max bytes, on a character boundary, as
// valid UTF-8.
func cutUTF8(s string, max int) string {
	s = strings.ToValidUTF8(s, "")
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// User is one row of users. PasswordHash is "" when the user has no local
// password (an SSO-only account).
type User struct {
	ID                 int64      `json:"id"`
	Username           string     `json:"username"`
	DisplayName        string     `json:"display_name"`
	Email              *string    `json:"email,omitempty"`
	PasswordHash       string     `json:"-"`
	Source             string     `json:"source"`
	IsBreakGlass       bool       `json:"is_break_glass"`
	Role               string     `json:"role"`
	MustChangePassword bool       `json:"must_change_password"`
	PasswordChangedAt  *time.Time `json:"password_changed_at,omitempty"`
	CreatedBy          *int64     `json:"created_by,omitempty"`
	DisabledAt         *time.Time `json:"disabled_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
	LastLoginAt        *time.Time `json:"last_login_at,omitempty"`
}

// NewUser holds the fields CreateUser writes. An empty PasswordHash stores
// NULL; an empty Source means local. The break-glass flag is set only by the
// migration seed, never through this API.
type NewUser struct {
	Username           string
	DisplayName        string
	Email              *string
	PasswordHash       string
	Source             string
	Role               string
	MustChangePassword bool
	CreatedBy          *int64
}

const userCols = `id, username, display_name, email, COALESCE(password_hash, ''), source, is_break_glass,
role, must_change_password, password_changed_at, created_by, disabled_at, created_at, updated_at, last_login_at`

func scanUser(row interface{ Scan(...any) error }) (*User, error) {
	var u User
	if err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Email, &u.PasswordHash, &u.Source,
		&u.IsBreakGlass, &u.Role, &u.MustChangePassword, &u.PasswordChangedAt, &u.CreatedBy,
		&u.DisabledAt, &u.CreatedAt, &u.UpdatedAt, &u.LastLoginAt); err != nil {
		return nil, err
	}
	return &u, nil
}

// getUser runs a single-row user query and returns nil, nil when no row matches.
func (d *DB) getUser(query string, args ...any) (*User, error) {
	u, err := scanUser(d.QueryRow(query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return u, err
}

func userUniqueViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == constraint
}

func userCheckViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23514" && pgErr.ConstraintName == constraint
}

// CreateUser inserts a user. The username is trimmed and must not be empty,
// longer than UsernameMaxChars characters or hold a control character
// (ErrUserInvalid); a username that differs from an existing one only in
// letter case is refused with ErrUsernameTaken. Only a local user may have a
// password (ErrUserInvalid otherwise).
func (d *DB) CreateUser(n NewUser) (*User, error) {
	username := normalizeUsername(n.Username)
	if err := validUsername(username); err != nil {
		return nil, err
	}
	if err := validDisplayName(n.DisplayName); err != nil {
		return nil, err
	}
	if err := validEmail(n.Email); err != nil {
		return nil, err
	}
	source := n.Source
	if source == "" {
		source = UserSourceLocal
	}
	if n.PasswordHash != "" && source != UserSourceLocal {
		return nil, fmt.Errorf("%w: only a local user can have a password", ErrUserInvalid)
	}
	role := n.Role
	if role == "" {
		role = UserRoleOperator
	}
	if !validUserRole(role) {
		return nil, fmt.Errorf("%w: role must be viewer, operator or admin", ErrUserInvalid)
	}
	if n.MustChangePassword && n.PasswordHash == "" {
		return nil, fmt.Errorf("%w: a forced password change requires a local password", ErrUserInvalid)
	}
	u, err := scanUser(d.QueryRow(`INSERT INTO users
(username, display_name, email, password_hash, source, role, must_change_password, created_by, password_changed_at)
VALUES ($1, $2, $3, NULLIF($4, ''), $5, $6, $7, $8,
        CASE WHEN NULLIF($4, '') IS NULL THEN NULL ELSE now() END)
RETURNING `+userCols, username, n.DisplayName, n.Email, n.PasswordHash, source, role, n.MustChangePassword, n.CreatedBy))
	if userUniqueViolation(err, "uq_users_username_lower") {
		return nil, ErrUsernameTaken
	}
	return u, err
}

// GetUserByID returns the user, or nil when there is none.
func (d *DB) GetUserByID(id int64) (*User, error) {
	return d.getUser(`SELECT `+userCols+` FROM users WHERE id=$1`, id)
}

// GetUserByUsername matches the username case-insensitively, as the unique
// index does, and returns nil when there is no such user. Disabled users are
// returned too: the caller decides what a disabled account may do.
func (d *DB) GetUserByUsername(username string) (*User, error) {
	return d.getUser(`SELECT `+userCols+` FROM users WHERE lower(username)=lower($1)`, normalizeUsername(username))
}

// UserListFilter selects users for the admin list. An empty field does not
// filter. Cursor is the last id of the previous page (0 starts at the top).
type UserListFilter struct {
	Query  string
	Role   string
	Status string // "active" or "disabled"
	Limit  int
	Cursor int64
	Offset int
}

// UserSummary is one admin-list row: the account plus its number of active
// sessions.
type UserSummary struct {
	User
	ActiveSessions int `json:"active_sessions"`
}

// UserListSummary aggregates the whole filtered user list, independent of the
// current page. It backs the header counters of the user management page.
type UserListSummary struct {
	Total          int `json:"total"`
	Administrators int `json:"administrators"`
	Disabled       int `json:"disabled"`
	ActiveSessions int `json:"active_sessions"`
}

// ListUsers returns users ordered by id, filtered by a case-insensitive
// username/display-name/email search, role and status.
func (d *DB) ListUsers(f UserListFilter) ([]UserSummary, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	query := strings.TrimSpace(f.Query)
	role := strings.TrimSpace(f.Role)
	status := strings.TrimSpace(f.Status)
	if role != "" && !validUserRole(role) {
		return nil, fmt.Errorf("%w: role must be viewer, operator or admin", ErrUserInvalid)
	}
	if status != "" && status != "active" && status != "disabled" {
		return nil, fmt.Errorf("%w: status must be active or disabled", ErrUserInvalid)
	}
	rows, err := d.Query(`
SELECT `+userCols+`,
       (SELECT count(*) FROM user_sessions s
         WHERE s.user_id=users.id AND s.revoked_at IS NULL AND s.expires_at > now())
FROM users
WHERE ($1 = '' OR username ILIKE '%' || $1 || '%'
       OR display_name ILIKE '%' || $1 || '%'
       OR COALESCE(email, '') ILIKE '%' || $1 || '%')
  AND ($2 = '' OR role = $2)
  AND ($3 = '' OR ($3 = 'active' AND disabled_at IS NULL)
                 OR ($3 = 'disabled' AND disabled_at IS NOT NULL))
  AND ($4 = 0 OR id > $4)
ORDER BY id
LIMIT $5 OFFSET $6`, query, role, status, f.Cursor, limit, max(f.Offset, 0))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserSummary
	for rows.Next() {
		var u User
		var active int
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Email, &u.PasswordHash, &u.Source,
			&u.IsBreakGlass, &u.Role, &u.MustChangePassword, &u.PasswordChangedAt, &u.CreatedBy,
			&u.DisabledAt, &u.CreatedAt, &u.UpdatedAt, &u.LastLoginAt, &active); err != nil {
			return nil, err
		}
		out = append(out, UserSummary{User: u, ActiveSessions: active})
	}
	return out, rows.Err()
}

// SummarizeUsers counts the filtered user list regardless of paging.
func (d *DB) SummarizeUsers(f UserListFilter) (UserListSummary, error) {
	query := strings.TrimSpace(f.Query)
	role := strings.TrimSpace(f.Role)
	status := strings.TrimSpace(f.Status)
	if role != "" && !validUserRole(role) {
		return UserListSummary{}, fmt.Errorf("%w: role must be viewer, operator or admin", ErrUserInvalid)
	}
	if status != "" && status != "active" && status != "disabled" {
		return UserListSummary{}, fmt.Errorf("%w: status must be active or disabled", ErrUserInvalid)
	}
	var s UserListSummary
	err := d.QueryRow(`
WITH filtered AS (
  SELECT id, role, disabled_at
  FROM users
  WHERE ($1 = '' OR username ILIKE '%' || $1 || '%'
         OR display_name ILIKE '%' || $1 || '%'
         OR COALESCE(email, '') ILIKE '%' || $1 || '%')
    AND ($2 = '' OR role = $2)
    AND ($3 = '' OR ($3 = 'active' AND disabled_at IS NULL)
                   OR ($3 = 'disabled' AND disabled_at IS NOT NULL))
)
SELECT (SELECT count(*) FROM filtered),
       (SELECT count(*) FROM filtered WHERE role = 'admin'),
       (SELECT count(*) FROM filtered WHERE disabled_at IS NOT NULL),
       (SELECT count(*) FROM user_sessions s
          JOIN filtered u ON u.id = s.user_id
         WHERE s.revoked_at IS NULL AND s.expires_at > now())`, query, role, status).
		Scan(&s.Total, &s.Administrators, &s.Disabled, &s.ActiveSessions)
	if err != nil {
		return UserListSummary{}, err
	}
	return s, nil
}

// UpdateUserProfile changes the display name and email. The username, role,
// source and password are not touched. ok is false when the user does not
// exist.
func (d *DB) UpdateUserProfile(id int64, displayName string, email *string) (ok bool, err error) {
	if err := validDisplayName(displayName); err != nil {
		return false, err
	}
	if err := validEmail(email); err != nil {
		return false, err
	}
	res, err := d.Exec(`UPDATE users SET display_name=$2, email=$3, updated_at=now() WHERE id=$1`, id, displayName, email)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// CountActiveSessions returns how many signed-in sessions a user has.
func (d *DB) CountActiveSessions(userID int64) (int, error) {
	var n int
	err := d.QueryRow(`SELECT count(*) FROM user_sessions
WHERE user_id=$1 AND revoked_at IS NULL AND expires_at > now()`, userID).Scan(&n)
	return n, err
}

// HasLocalPassword reports whether any local account can sign in. It is the
// initialized check for GET /api/auth/status.
func (d *DB) HasLocalPassword() (bool, error) {
	var ok bool
	err := d.QueryRow(`SELECT EXISTS (
SELECT 1 FROM users WHERE source='local' AND password_hash IS NOT NULL
)`).Scan(&ok)
	return ok, err
}

// InitializeBreakGlassPassword sets the first password on the enabled
// break-glass account. It returns nil, nil when setup is no longer allowed
// (the account is missing, disabled, not break-glass, or already has a
// password), so concurrent initialization has exactly one winner.
func (d *DB) InitializeBreakGlassPassword(hash string) (*User, error) {
	if hash == "" {
		return nil, fmt.Errorf("%w: password hash is required", ErrUserInvalid)
	}
	u, err := scanUser(d.QueryRow(`UPDATE users
SET password_hash=$1, password_changed_at=now(), must_change_password=FALSE, updated_at=now()
WHERE lower(username)='suncrow' AND is_break_glass AND source='local'
  AND disabled_at IS NULL AND password_hash IS NULL
RETURNING `+userCols, hash))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return u, err
}

// MarkUserLogin records a successful sign-in without changing updated_at,
// which tracks account edits rather than activity.
func (d *DB) MarkUserLogin(id int64) error {
	_, err := d.Exec(`UPDATE users SET last_login_at=now() WHERE id=$1`, id)
	return err
}

// SetUserPassword stores a new bcrypt hash; an empty hash clears the local
// password. A user from an identity provider cannot get one
// (ErrUserInvalid, users_password_local_only). It does not revoke sessions:
// the caller does that with RevokeUserSessions when the change must sign the
// user out. ok is false when the user does not exist.
func (d *DB) SetUserPassword(id int64, hash string) (ok bool, err error) {
	res, err := d.Exec(`UPDATE users
SET password_hash=NULLIF($2, ''),
    password_changed_at=CASE WHEN NULLIF($2, '') IS NULL THEN NULL ELSE now() END,
    updated_at=now()
WHERE id=$1`, id, hash)
	if userCheckViolation(err, "users_password_local_only") {
		return false, fmt.Errorf("%w: only a local user can have a password", ErrUserInvalid)
	}
	if userCheckViolation(err, "users_must_change_has_password") {
		return false, fmt.Errorf("%w: cannot clear a password that is marked for change", ErrUserInvalid)
	}
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SetUserRole changes the single role of a user. It refuses to demote the last
// enabled administrator (ErrLastAdmin) and never lets a break-glass account
// leave the admin role (ErrBreakGlassAdmin). ok is false when the user does
// not exist.
func (d *DB) SetUserRole(id int64, role string) (ok bool, err error) {
	if !validUserRole(role) {
		return false, fmt.Errorf("%w: role must be viewer, operator or admin", ErrUserInvalid)
	}
	tx, err := d.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	if _, err := tx.Exec(`SELECT pg_advisory_xact_lock($1)`, userAdminMutationLock); err != nil {
		return false, err
	}
	var currentRole string
	var isBreakGlass bool
	var disabledAt *time.Time
	err = tx.QueryRow(`SELECT role, is_break_glass, disabled_at FROM users WHERE id=$1 FOR UPDATE`, id).
		Scan(&currentRole, &isBreakGlass, &disabledAt)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if isBreakGlass && role != UserRoleAdmin {
		return false, ErrBreakGlassAdmin
	}
	if currentRole == role {
		return true, tx.Commit()
	}
	if currentRole == UserRoleAdmin && role != UserRoleAdmin && disabledAt == nil {
		var otherAdmins int
		if err := tx.QueryRow(`SELECT count(*) FROM users
WHERE role='admin' AND disabled_at IS NULL AND id <> $1`, id).Scan(&otherAdmins); err != nil {
			return false, err
		}
		if otherAdmins == 0 {
			return false, ErrLastAdmin
		}
	}
	res, err := tx.Exec(`UPDATE users SET role=$2, updated_at=now() WHERE id=$1`, id, role)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	return true, tx.Commit()
}

// AdminUserUpdate is one admin-side edit of a user's profile and role.
// ActorUserID is the acting admin; when it equals ID the role must stay
// unchanged (ErrSelfRoleChange).
type AdminUserUpdate struct {
	ID          int64
	DisplayName string
	Email       *string
	Role        string
	ActorUserID *int64
	ActorID     string
	RemoteAddr  string
}

// AdminUpdateUser applies the profile and role change and writes the
// user.update / user.role_change audit rows in one transaction. It returns the
// updated user, or nil when the user does not exist. The role guards match
// SetUserRole (last enabled admin, break-glass must stay admin); changing
// one's own role is refused with ErrSelfRoleChange.
func (d *DB) AdminUpdateUser(upd AdminUserUpdate) (*User, bool, error) {
	if err := validDisplayName(upd.DisplayName); err != nil {
		return nil, false, err
	}
	if err := validEmail(upd.Email); err != nil {
		return nil, false, err
	}
	if !validUserRole(upd.Role) {
		return nil, false, fmt.Errorf("%w: role must be viewer, operator or admin", ErrUserInvalid)
	}
	tx, err := d.Begin()
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	if _, err := tx.Exec(`SELECT pg_advisory_xact_lock($1)`, userAdminMutationLock); err != nil {
		return nil, false, err
	}
	current, err := scanUser(tx.QueryRow(`SELECT `+userCols+` FROM users WHERE id=$1 FOR UPDATE`, upd.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	roleChanged := current.Role != upd.Role
	if roleChanged {
		if upd.ActorUserID != nil && *upd.ActorUserID == upd.ID {
			return nil, false, ErrSelfRoleChange
		}
		if current.IsBreakGlass && upd.Role != UserRoleAdmin {
			return nil, false, ErrBreakGlassAdmin
		}
		if current.Role == UserRoleAdmin && upd.Role != UserRoleAdmin && current.DisabledAt == nil {
			var otherAdmins int
			if err := tx.QueryRow(`SELECT count(*) FROM users
WHERE role='admin' AND disabled_at IS NULL AND id <> $1`, upd.ID).Scan(&otherAdmins); err != nil {
				return nil, false, err
			}
			if otherAdmins == 0 {
				return nil, false, ErrLastAdmin
			}
		}
	}
	updated, err := scanUser(tx.QueryRow(`UPDATE users
SET role=$2, display_name=$3, email=$4, updated_at=now()
WHERE id=$1
RETURNING `+userCols, upd.ID, upd.Role, upd.DisplayName, upd.Email))
	if err != nil {
		return nil, false, err
	}
	before := map[string]any{"display_name": current.DisplayName, "email": current.Email, "role": current.Role}
	after := map[string]any{"display_name": updated.DisplayName, "email": updated.Email, "role": updated.Role}
	if err := recordUserAudit(tx, upd.ActorUserID, upd.ActorID, "user.update", current.Username, before, after, upd.RemoteAddr); err != nil {
		return nil, false, err
	}
	if roleChanged {
		if err := recordUserAudit(tx, upd.ActorUserID, upd.ActorID, "user.role_change", current.Username, current.Role, updated.Role, upd.RemoteAddr); err != nil {
			return nil, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return updated, roleChanged, nil
}

// DisableUser marks the user disabled and revokes all of its sessions in the
// same transaction, so a disabled user keeps no working session. Disabling a
// disabled user keeps the first disabled_at. ok is false when the user does
// not exist. The last enabled break-glass user and the last enabled
// administrator are not disabled. A server that caches session checks must
// drop its cache after calling this.
func (d *DB) DisableUser(id int64) (ok bool, err error) {
	tx, err := d.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	if _, err := tx.Exec(`SELECT pg_advisory_xact_lock($1)`, userAdminMutationLock); err != nil {
		return false, err
	}
	var role string
	var isBreakGlass bool
	var disabledAt *time.Time
	err = tx.QueryRow(`SELECT role, is_break_glass, disabled_at FROM users WHERE id=$1 FOR UPDATE`, id).
		Scan(&role, &isBreakGlass, &disabledAt)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if disabledAt != nil {
		if _, err := tx.Exec(`UPDATE user_sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, id); err != nil {
			return false, err
		}
		return true, tx.Commit()
	}
	if isBreakGlass {
		var otherBreakGlass int
		if err := tx.QueryRow(`SELECT count(*) FROM users
WHERE is_break_glass AND disabled_at IS NULL AND id <> $1`, id).Scan(&otherBreakGlass); err != nil {
			return false, err
		}
		if otherBreakGlass == 0 {
			return false, ErrLastBreakGlass
		}
	}
	if role == UserRoleAdmin {
		var otherAdmins int
		if err := tx.QueryRow(`SELECT count(*) FROM users
WHERE role='admin' AND disabled_at IS NULL AND id <> $1`, id).Scan(&otherAdmins); err != nil {
			return false, err
		}
		if otherAdmins == 0 {
			return false, ErrLastAdmin
		}
	}
	res, err := tx.Exec(`UPDATE users SET disabled_at=COALESCE(disabled_at, now()), updated_at=now() WHERE id=$1`, id)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	if _, err := tx.Exec(`UPDATE user_sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, id); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// EnableUser clears disabled_at. It does not recreate sessions; the user must
// sign in again. ok is false when the user does not exist.
func (d *DB) EnableUser(id int64) (ok bool, err error) {
	res, err := d.Exec(`UPDATE users SET disabled_at=NULL, updated_at=now() WHERE id=$1`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ResetUserPassword stores a new local password and optionally requires the
// user to change it at next sign-in. The password change and session
// revocation commit together, so an old session cannot outlive the reset.
func (d *DB) ResetUserPassword(id int64, hash string, mustChange bool) (ok bool, err error) {
	if hash == "" {
		return false, fmt.Errorf("%w: password hash is required", ErrUserInvalid)
	}
	tx, err := d.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	res, err := tx.Exec(`UPDATE users
SET password_hash=$2,
    password_changed_at=now(),
    must_change_password=$3,
    updated_at=now()
WHERE id=$1`, id, hash, mustChange)
	if userCheckViolation(err, "users_password_local_only") {
		return false, fmt.Errorf("%w: only a local user can have a password", ErrUserInvalid)
	}
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	if _, err := tx.Exec(`UPDATE user_sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, id); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// ChangeUserPassword updates the user's own password and clears a pending
// forced change. Every session except keepSessionID is revoked in the same
// transaction, so a password change signs out the other devices.
func (d *DB) ChangeUserPassword(id int64, hash, keepSessionID string) (ok bool, err error) {
	if hash == "" {
		return false, fmt.Errorf("%w: password hash is required", ErrUserInvalid)
	}
	tx, err := d.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	res, err := tx.Exec(`UPDATE users
SET password_hash=$2, password_changed_at=now(), must_change_password=FALSE, updated_at=now()
WHERE id=$1`, id, hash)
	if userCheckViolation(err, "users_password_local_only") {
		return false, fmt.Errorf("%w: only a local user can have a password", ErrUserInvalid)
	}
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	if _, err := tx.Exec(`UPDATE user_sessions SET revoked_at=now()
WHERE user_id=$1 AND id <> $2 AND revoked_at IS NULL`, id, keepSessionID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// LinkIdentity links the account subject at identity provider providerID to
// the user. An identity belongs to one user only: linking one that is already
// linked, to this user or another, returns ErrIdentityLinked. Callers must
// never pick userID by matching the provider's email or username (see the
// comment on user_identities in 0029_users.sql).
func (d *DB) LinkIdentity(userID int64, providerID, subject string) error {
	if providerID == "" || subject == "" {
		return fmt.Errorf("%w: provider and subject are required", ErrUserInvalid)
	}
	_, err := d.Exec(`INSERT INTO user_identities (user_id, provider_id, subject) VALUES ($1, $2, $3)`, userID, providerID, subject)
	if userUniqueViolation(err, "uq_user_identities_provider_subject") {
		return ErrIdentityLinked
	}
	return err
}

// GetUserByIdentity returns the user linked to subject at providerID, or nil
// when the identity is not linked. The match is exact: subjects are opaque.
func (d *DB) GetUserByIdentity(providerID, subject string) (*User, error) {
	return d.getUser(`SELECT `+userCols+` FROM users
WHERE id = (SELECT user_id FROM user_identities WHERE provider_id=$1 AND subject=$2)`, providerID, subject)
}

// UserIdentity is one identity-provider link shown in the user manager.
type UserIdentity struct {
	ID         int64     `json:"id"`
	UserID     int64     `json:"user_id"`
	ProviderID string    `json:"provider_id"`
	Subject    string    `json:"subject"`
	CreatedAt  time.Time `json:"created_at"`
}

// ListUserIdentities returns the identity links for a user, oldest first.
func (d *DB) ListUserIdentities(userID int64) ([]UserIdentity, error) {
	rows, err := d.Query(`SELECT id, user_id, provider_id, subject, created_at
FROM user_identities WHERE user_id=$1 ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserIdentity
	for rows.Next() {
		var identity UserIdentity
		if err := rows.Scan(&identity.ID, &identity.UserID, &identity.ProviderID, &identity.Subject, &identity.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, identity)
	}
	return out, rows.Err()
}

// UnlinkIdentity removes one identity from one user. The user_id predicate
// keeps an administrator from deleting another user's link through a guessed
// identity id. ok is false when the identity does not exist for that user.
func (d *DB) UnlinkIdentity(userID, identityID int64) (ok bool, err error) {
	res, err := d.Exec(`DELETE FROM user_identities WHERE id=$1 AND user_id=$2`, identityID, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// UserSession is one row of user_sessions. ID is the session token's jti.
type UserSession struct {
	ID         string     `json:"id"`
	UserID     int64      `json:"user_id"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	LastSeenAt time.Time  `json:"last_seen_at"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	UserAgent  string     `json:"user_agent"`
	ClientIP   string     `json:"client_ip"`
	// UserDisabled is set when the session's user is disabled (GetSession).
	UserDisabled bool `json:"user_disabled,omitempty"`
}

// Active reports whether the session is neither revoked nor expired at now,
// and its user is not disabled.
func (s *UserSession) Active(now time.Time) bool {
	return s.RevokedAt == nil && !s.UserDisabled && now.Before(s.ExpiresAt)
}

// CreateSession records a new session for an existing, enabled user
// (ErrUserDisabled otherwise). The caller generates id (the token's jti)
// from a cryptographic random source. userAgent is cut to
// SessionUserAgentMax and clientIP to SessionClientIPMax bytes.
func (d *DB) CreateSession(id string, userID int64, expiresAt time.Time, userAgent, clientIP string) (*UserSession, error) {
	if id == "" {
		return nil, ErrSessionIDNeeded
	}
	s := UserSession{ID: id, UserID: userID, ExpiresAt: expiresAt,
		UserAgent: cutUTF8(userAgent, SessionUserAgentMax), ClientIP: cutUTF8(clientIP, SessionClientIPMax)}
	err := d.QueryRow(`INSERT INTO user_sessions (id, user_id, expires_at, user_agent, client_ip)
SELECT $1, id, $3, $4, $5 FROM users WHERE id=$2 AND disabled_at IS NULL
RETURNING created_at, expires_at, last_seen_at`, s.ID, s.UserID, s.ExpiresAt, s.UserAgent, s.ClientIP).Scan(
		&s.CreatedAt, &s.ExpiresAt, &s.LastSeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserDisabled
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// CreateSessionChecked behaves like CreateSession but only inserts the
// session when the user's password_hash still equals expectedPasswordHash.
// It closes the gap between a successful bcrypt check and the insert: if the
// password was changed in between, the old password cannot mint a session
// (ErrUserCredentialsChanged); a disabled or missing user stays
// ErrUserDisabled.
func (d *DB) CreateSessionChecked(id string, userID int64, expiresAt time.Time, userAgent, clientIP, expectedPasswordHash string) (*UserSession, error) {
	if id == "" {
		return nil, ErrSessionIDNeeded
	}
	if expectedPasswordHash == "" {
		return nil, fmt.Errorf("%w: expected password hash is required", ErrUserInvalid)
	}
	s := UserSession{ID: id, UserID: userID, ExpiresAt: expiresAt,
		UserAgent: cutUTF8(userAgent, SessionUserAgentMax), ClientIP: cutUTF8(clientIP, SessionClientIPMax)}
	err := d.QueryRow(`INSERT INTO user_sessions (id, user_id, expires_at, user_agent, client_ip)
SELECT $1, id, $3, $4, $5 FROM users
WHERE id=$2 AND disabled_at IS NULL AND password_hash=$6
RETURNING created_at, expires_at, last_seen_at`, s.ID, s.UserID, s.ExpiresAt, s.UserAgent, s.ClientIP, expectedPasswordHash).Scan(
		&s.CreatedAt, &s.ExpiresAt, &s.LastSeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		var disabled bool
		var hash string
		lookupErr := d.QueryRow(`SELECT disabled_at IS NOT NULL, COALESCE(password_hash, '') FROM users WHERE id=$1`, userID).Scan(&disabled, &hash)
		if lookupErr != nil && !errors.Is(lookupErr, sql.ErrNoRows) {
			return nil, lookupErr
		}
		if errors.Is(lookupErr, sql.ErrNoRows) || disabled {
			return nil, ErrUserDisabled
		}
		if hash != expectedPasswordHash {
			return nil, ErrUserCredentialsChanged
		}
		return nil, ErrUserDisabled
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// GetSession returns the session, revoked or expired ones and those of a
// disabled user included (check Active), or nil when there is none. Callers
// must treat nil as an invalid session: a token whose row is gone is not
// valid.
func (d *DB) GetSession(id string) (*UserSession, error) {
	var s UserSession
	err := d.QueryRow(`SELECT s.id, s.user_id, s.created_at, s.expires_at, s.last_seen_at, s.revoked_at,
	s.user_agent, s.client_ip, u.disabled_at IS NOT NULL
FROM user_sessions s JOIN users u ON u.id = s.user_id
WHERE s.id=$1`, id).Scan(
		&s.ID, &s.UserID, &s.CreatedAt, &s.ExpiresAt, &s.LastSeenAt, &s.RevokedAt, &s.UserAgent, &s.ClientIP, &s.UserDisabled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// ListUserSessions returns the user's active sessions, most recently seen
// first.
func (d *DB) ListUserSessions(userID int64) ([]UserSession, error) {
	rows, err := d.Query(`SELECT id, user_id, created_at, expires_at, last_seen_at, revoked_at,
	user_agent, client_ip
FROM user_sessions
WHERE user_id=$1 AND revoked_at IS NULL AND expires_at > now()
ORDER BY last_seen_at DESC, created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserSession
	for rows.Next() {
		var s UserSession
		if err := rows.Scan(&s.ID, &s.UserID, &s.CreatedAt, &s.ExpiresAt, &s.LastSeenAt,
			&s.RevokedAt, &s.UserAgent, &s.ClientIP); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// TouchSession sets last_seen_at to now on an active session. ok is false when
// the session does not exist, is revoked, has expired or belongs to a
// disabled user; nothing is written then.
func (d *DB) TouchSession(id string) (ok bool, err error) {
	res, err := d.Exec(`UPDATE user_sessions s SET last_seen_at=now()
FROM users u
WHERE s.id=$1 AND u.id=s.user_id AND u.disabled_at IS NULL
  AND s.revoked_at IS NULL AND s.expires_at > now()`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RevokeSession revokes one session. ok is false when the session does not
// exist or was already revoked; the first revoked_at is kept.
func (d *DB) RevokeSession(id string) (ok bool, err error) {
	res, err := d.Exec(`UPDATE user_sessions SET revoked_at=now() WHERE id=$1 AND revoked_at IS NULL`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RevokeUserSession revokes one session only when it belongs to userID. A
// session of another user reads as not found.
func (d *DB) RevokeUserSession(userID int64, id string) (ok bool, err error) {
	res, err := d.Exec(`UPDATE user_sessions SET revoked_at=now()
WHERE id=$1 AND user_id=$2 AND revoked_at IS NULL`, id, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RevokeOtherUserSessions revokes every active session of the user except
// keepID and returns how many it revoked.
func (d *DB) RevokeOtherUserSessions(userID int64, keepID string) (int64, error) {
	res, err := d.Exec(`UPDATE user_sessions SET revoked_at=now()
WHERE user_id=$1 AND id <> $2 AND revoked_at IS NULL`, userID, keepID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// RevokeUserSessions revokes every session of the user that is not revoked yet
// and returns how many it revoked.
func (d *DB) RevokeUserSessions(userID int64) (int64, error) {
	res, err := d.Exec(`UPDATE user_sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, userID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteExpiredSessions deletes the sessions that have expired by the
// database clock, revoked or not, and returns how many it deleted. It uses
// now(), as TouchSession does, so a server clock ahead of the database cannot
// delete a session the database still treats as live. A session that is
// revoked but not yet expired is kept, so it still reads as revoked.
func (d *DB) DeleteExpiredSessions() (int64, error) {
	res, err := d.Exec(`DELETE FROM user_sessions WHERE expires_at <= now()`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
