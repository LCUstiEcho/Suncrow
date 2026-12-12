// Package perm defines the capabilities an API route can require and the
// capability sets of the fixed roles.
package perm

import "strings"

// Perm is a set of capabilities. A route records exactly one capability; a
// principal holds a set. The zero value means "not set", and a route without
// a capability is denied.
type Perm uint16

const (
	// Public routes are served without a session (sign-in, health, ready).
	Public Perm = 1 << iota
	// Self covers the caller's own profile, password and sessions.
	Self
	// View covers read-only business data.
	View
	// Operate covers running and controlling tasks, chat, browser and scans.
	Operate
	// ApproveTask covers approvals scoped to one task or conversation.
	ApproveTask
	// ApprovePolicy covers cross-task and global authorization changes.
	ApprovePolicy
	// Workspace covers reading task workspace files.
	Workspace
	// SystemAdmin covers system configuration, secrets and infrastructure.
	SystemAdmin
	// UserAdmin covers users, roles and authentication audit.
	UserAdmin
	// C2Operate covers controlling an already-ingested C2 session. It is
	// deliberately separate from Operate: being allowed to run scans does not
	// grant the right to drive an implant.
	C2Operate
)

const (
	// Operator is the fixed role for people who run and approve work inside a
	// task, but cannot change global policy or system configuration.
	Operator = Self | View | Operate | ApproveTask | Workspace
	// Viewer is a read-only role: it can see business data and its own profile
	// but cannot run tasks, approve work, read workspace files or change policy.
	Viewer = Self | View
	// All is every capability an admin holds. It deliberately excludes Public.
	All = Operator | ApprovePolicy | SystemAdmin | UserAdmin | C2Operate
)

var names = []struct {
	p    Perm
	name string
}{
	{Public, "public"},
	{Self, "self"},
	{View, "view"},
	{Operate, "operate"},
	{ApproveTask, "approve_task"},
	{ApprovePolicy, "approve_policy"},
	{Workspace, "workspace"},
	{SystemAdmin, "system_admin"},
	{UserAdmin, "user_admin"},
	{C2Operate, "c2_operate"},
}

// Has reports whether p contains every capability in need.
func (p Perm) Has(need Perm) bool {
	return p&need == need
}

// ForRole maps a stored users.role value to its capability set. Unknown and
// empty roles get no capabilities.
func ForRole(role string) Perm {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "admin":
		return All
	case "operator":
		return Operator
	case "viewer":
		return Viewer
	}
	return 0
}

func (p Perm) String() string {
	if p == 0 {
		return "none"
	}
	parts := p.List()
	if len(parts) == 0 {
		return "unknown"
	}
	return strings.Join(parts, "+")
}

// List returns the capability names contained in p in declaration order.
func (p Perm) List() []string {
	var parts []string
	for _, entry := range names {
		if p.Has(entry.p) {
			parts = append(parts, entry.name)
		}
	}
	return parts
}
