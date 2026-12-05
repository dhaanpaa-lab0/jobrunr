// Package auth provides optional authentication for the web UI and API:
// no authentication, shared static passwords, or OIDC single sign-on. It
// supplies roles, server-side sessions with CSRF protection, and the
// middleware that enforces a per-route minimum role.
package auth

import (
	"context"
	"errors"
)

// Mode is the active authentication type.
type Mode string

const (
	ModeNone   Mode = "none"
	ModeStatic Mode = "static"
	ModeOIDC   Mode = "oidc"
)

// Valid reports whether m is a known mode.
func (m Mode) Valid() bool { return m == ModeNone || m == ModeStatic || m == ModeOIDC }

// Role is a permission level. Higher roles include everything below them.
type Role int

const (
	RoleNone     Role = iota // no access
	RoleViewer               // view job history
	RoleOperator             // submit jobs, manage output files
	RoleAdmin                // everything, including tools and server configuration
)

func (r Role) String() string {
	switch r {
	case RoleViewer:
		return "viewer"
	case RoleOperator:
		return "operator"
	case RoleAdmin:
		return "admin"
	}
	return "none"
}

// Principal is the authenticated caller of a request.
type Principal struct {
	Name string // display name / identity (user, or a label such as "static:operator")
	Role Role
	// Via says how the caller authenticated: "none" (auth disabled), "session",
	// "basic" (static password), "bearer" (JWT) or "anonymous" (no credentials;
	// only allowed to submit a job for a tool with a submission password).
	Via  string
	CSRF string // session CSRF token ("" unless Via == "session")
}

// Can reports whether the principal has at least role r.
func (p *Principal) Can(r Role) bool { return p != nil && p.Role >= r }

// SubmittedBy is the value recorded in a job's submitted_by field.
func (p *Principal) SubmittedBy() string {
	switch {
	case p == nil, p.Via == "none":
		return "anonymous"
	case p.Via == "anonymous":
		return "tool-password"
	}
	return p.Name
}

// Authenticated reports whether real credentials were presented (or auth is
// off, in which case everyone is treated as an administrator).
func (p *Principal) Authenticated() bool { return p != nil && p.Via != "anonymous" }

// BypassesToolPassword reports whether the caller's own credentials are
// enough to submit a tool that has a submission password. With auth disabled
// the tool password stays the only gate.
func (p *Principal) BypassesToolPassword() bool {
	return p != nil && p.Via != "none" && p.Via != "anonymous" && p.Role >= RoleOperator
}

type ctxKey struct{}

// WithPrincipal stores p in ctx.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// FromContext returns the request's principal, or nil outside a request.
func FromContext(ctx context.Context) *Principal {
	p, _ := ctx.Value(ctxKey{}).(*Principal)
	return p
}

// Errors.
var (
	ErrBadPassword = errors.New("incorrect password")
	ErrNoRole      = errors.New("your account has none of the roles this application accepts")
	ErrThrottled   = errors.New("too many failed attempts; try again later")
)
