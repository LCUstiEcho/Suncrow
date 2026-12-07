package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/server/perm"
)

// Principal is the authenticated user and service-side session behind one
// request. Role permissions are resolved from User.Role, never from the JWT.
type Principal struct {
	User    *db.User
	Session *db.UserSession
}

// Permissions resolves the role from the database user, never from the JWT.
func (p *Principal) Permissions() perm.Perm {
	if p == nil || p.User == nil {
		return 0
	}
	return perm.ForRole(p.User.Role)
}

type principalContextKey struct{}

// withPrincipal returns a request whose context carries p.
func withPrincipal(r *http.Request, p *Principal) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), principalContextKey{}, p))
}

// principalFromContext returns the identity injected by requireAuth, or nil
// for public routes.
func principalFromContext(r *http.Request) *Principal {
	p, _ := r.Context().Value(principalContextKey{}).(*Principal)
	return p
}

// requestPrincipal prefers the identity requireAuth already resolved and
// falls back to resolving the bearer token again. The fallback keeps direct
// handler tests working; production requests always have a context principal.
func (s *Server) requestPrincipal(r *http.Request) *Principal {
	if p := principalFromContext(r); p != nil {
		return p
	}
	return s.principal(r)
}

func (s *Server) principalFromClaims(claims *sessionClaims) (*Principal, error) {
	if s.m == nil || s.m.pg == nil || claims == nil || claims.ID == "" {
		return nil, errors.New("no session store")
	}
	userID, err := strconv.ParseInt(claims.Subject, 10, 64)
	if err != nil || userID <= 0 {
		return nil, fmt.Errorf("invalid subject %q", claims.Subject)
	}
	session, err := s.m.pg.GetSession(claims.ID)
	if err != nil {
		return nil, err
	}
	if session == nil || session.UserID != userID || !session.Active(time.Now()) {
		return nil, errors.New("session is not active")
	}
	user, err := s.m.pg.GetUserByID(userID)
	if err != nil {
		return nil, err
	}
	if user == nil || user.DisabledAt != nil {
		return nil, errors.New("user is disabled or missing")
	}
	return &Principal{User: user, Session: session}, nil
}

// authenticate resolves a bearer token to a principal. Legacy signature-only
// tokens are accepted only under server.TestMain; production requires the
// server-side session referenced by jti.
func (s *Server) authenticate(tokenStr string) (*Principal, error) {
	claims, ok := parseSessionJWT(tokenStr, s.jwtKey)
	if !ok {
		return nil, errors.New("invalid token")
	}
	if claims.Legacy {
		if !allowLegacyTestJWTs || s.pwdState.Load() == pwdUnreadable || !verifyJWT(tokenStr, s.jwtKey, s.pwdVersion.Load()) {
			return nil, errors.New("legacy token is not accepted")
		}
		return &Principal{User: &db.User{Username: claims.Subject, Role: "admin"}}, nil
	}
	return s.principalFromClaims(claims)
}

// principal returns the authenticated request identity, or nil when the
// bearer token is absent, invalid, revoked, expired or belongs to a disabled
// user.
func (s *Server) principal(r *http.Request) *Principal {
	p, err := s.authenticate(extractToken(r))
	if err != nil {
		return nil
	}
	return p
}
