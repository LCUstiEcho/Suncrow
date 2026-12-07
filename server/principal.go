package server

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

// Principal is the authenticated user and service-side session behind one
// request. Role permissions are resolved from User.Role, never from the JWT.
type Principal struct {
	User    *db.User
	Session *db.UserSession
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

// principal returns the authenticated request identity, or nil when the
// bearer token is absent, invalid, revoked, expired or belongs to a disabled
// user.
func (s *Server) principal(r *http.Request) *Principal {
	claims, ok := parseSessionJWT(extractToken(r), s.jwtKey)
	if !ok {
		return nil
	}
	p, err := s.principalFromClaims(claims)
	if err != nil {
		return nil
	}
	return p
}
