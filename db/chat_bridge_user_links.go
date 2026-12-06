package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ChatBridgeUserLink maps one chat-platform sender to the Suncrow user whose
// permission decides whether the sender's approval button counts.
type ChatBridgeUserLink struct {
	Kind         string    `json:"kind"`
	ChatUserID   string    `json:"chat_user_id"`
	UserID       int64     `json:"user_id"`
	Username     string    `json:"username"`
	DisplayName  string    `json:"display_name"`
	Role         string    `json:"role"`
	UserDisabled bool      `json:"user_disabled"`
	LinkedBy     *int64    `json:"linked_by,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// ErrChatBridgeUserLinkInvalid is returned for a blank bridge kind or chat
// user id.
var ErrChatBridgeUserLinkInvalid = errors.New("invalid chat bridge user link")

const chatBridgeUserLinkCols = `l.kind, l.chat_user_id, l.user_id, u.username, u.display_name,
u.role, u.disabled_at IS NOT NULL, l.linked_by, l.created_at`

func scanChatBridgeUserLink(row interface{ Scan(...any) error }) (*ChatBridgeUserLink, error) {
	var link ChatBridgeUserLink
	if err := row.Scan(&link.Kind, &link.ChatUserID, &link.UserID, &link.Username,
		&link.DisplayName, &link.Role, &link.UserDisabled, &link.LinkedBy, &link.CreatedAt); err != nil {
		return nil, err
	}
	return &link, nil
}

// GetChatBridgeUserLink returns the link for one chat sender, or nil when none
// exists. The joined user fields let approval handlers reject disabled users
// without a second query.
func (d *DB) GetChatBridgeUserLink(ctx context.Context, kind, chatUserID string) (*ChatBridgeUserLink, error) {
	kind = strings.TrimSpace(kind)
	chatUserID = strings.TrimSpace(chatUserID)
	if kind == "" || chatUserID == "" {
		return nil, ErrChatBridgeUserLinkInvalid
	}
	link, err := scanChatBridgeUserLink(d.QueryRowContext(ctx, `SELECT `+chatBridgeUserLinkCols+`
FROM chat_bridge_user_links l
JOIN users u ON u.id = l.user_id
WHERE l.kind=$1 AND l.chat_user_id=$2`, kind, chatUserID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return link, err
}

// ListChatBridgeUserLinks returns every linked sender for one bridge kind.
func (d *DB) ListChatBridgeUserLinks(ctx context.Context, kind string) ([]ChatBridgeUserLink, error) {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		return nil, ErrChatBridgeUserLinkInvalid
	}
	rows, err := d.QueryContext(ctx, `SELECT `+chatBridgeUserLinkCols+`
FROM chat_bridge_user_links l
JOIN users u ON u.id = l.user_id
WHERE l.kind=$1
ORDER BY l.chat_user_id`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatBridgeUserLink
	for rows.Next() {
		link, err := scanChatBridgeUserLink(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *link)
	}
	return out, rows.Err()
}

// SetChatBridgeUserLink creates or replaces the mapping for one chat sender.
// The target must be an existing Suncrow user; the foreign key enforces that.
func (d *DB) SetChatBridgeUserLink(ctx context.Context, kind, chatUserID string, userID int64, linkedBy *int64) (*ChatBridgeUserLink, error) {
	kind = strings.TrimSpace(kind)
	chatUserID = strings.TrimSpace(chatUserID)
	if kind == "" || chatUserID == "" || userID <= 0 {
		return nil, fmt.Errorf("%w: kind, chat user id and user id are required", ErrChatBridgeUserLinkInvalid)
	}
	if _, err := d.ExecContext(ctx, `INSERT INTO chat_bridge_user_links(kind, chat_user_id, user_id, linked_by)
VALUES($1, $2, $3, $4)
ON CONFLICT (kind, chat_user_id) DO UPDATE
SET user_id=EXCLUDED.user_id, linked_by=EXCLUDED.linked_by, created_at=now()`,
		kind, chatUserID, userID, linkedBy); err != nil {
		return nil, err
	}
	return d.GetChatBridgeUserLink(ctx, kind, chatUserID)
}

// DeleteChatBridgeUserLink removes one mapping. It reports whether a row was
// removed; unlinked senders cannot approve anything.
func (d *DB) DeleteChatBridgeUserLink(ctx context.Context, kind, chatUserID string) (bool, error) {
	kind = strings.TrimSpace(kind)
	chatUserID = strings.TrimSpace(chatUserID)
	if kind == "" || chatUserID == "" {
		return false, ErrChatBridgeUserLinkInvalid
	}
	res, err := d.ExecContext(ctx, `DELETE FROM chat_bridge_user_links WHERE kind=$1 AND chat_user_id=$2`, kind, chatUserID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
