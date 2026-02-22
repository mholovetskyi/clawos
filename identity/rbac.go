package main

import (
	"errors"
	"net/http"

	"github.com/golang-jwt/jwt/v5"
)

// Role identifies the level of access granted to a human user or agent.
type Role string

const (
	RoleAdmin    Role = "admin"
	RoleOperator Role = "operator"
	RoleViewer   Role = "viewer"
	RoleAgent    Role = "agent"
)

// Permission is a fine-grained capability string.
type Permission string

const (
	PermAgentsSpawn   Permission = "agents:spawn"
	PermAgentsStop    Permission = "agents:stop"
	PermAuditView     Permission = "audit:view"
	PermSkillsInstall Permission = "skills:install"
	PermGroupsManage  Permission = "groups:manage"
	PermMessagesRoute Permission = "messages:route"
)

// RolePermissions maps each role to its allowed permissions.
var RolePermissions = map[Role][]Permission{
	RoleAdmin:    {PermAgentsSpawn, PermAgentsStop, PermAuditView, PermSkillsInstall, PermGroupsManage, PermMessagesRoute},
	RoleOperator: {PermAgentsSpawn, PermAgentsStop, PermAuditView, PermGroupsManage},
	RoleViewer:   {PermAuditView},
	RoleAgent:    {PermMessagesRoute},
}

// HasPermission reports whether role r includes permission p.
func HasPermission(r Role, p Permission) bool {
	for _, allowed := range RolePermissions[r] {
		if allowed == p {
			return true
		}
	}
	return false
}

// ClawOSClaims are the JWT claims issued by the identity manager.
type ClawOSClaims struct {
	jwt.RegisteredClaims
	Role         Role     `json:"role"`
	Capabilities []string `json:"capabilities,omitempty"`
	Ed25519PubKey string  `json:"ed25519_pub,omitempty"`
}

// RequirePermission returns an HTTP middleware that validates the Bearer JWT
// and checks that the caller's role includes the required permission.
func RequirePermission(signingKey []byte, p Permission) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tokenStr := bearerToken(r)
			if tokenStr == "" {
				http.Error(w, "missing authorization", http.StatusUnauthorized)
				return
			}
			claims := &ClawOSClaims{}
			_, err := jwt.ParseWithClaims(tokenStr, claims, func(t *jwt.Token) (interface{}, error) {
				if _, ok := t.Method.(*jwt.SigningMethodEd25519); !ok {
					return nil, errors.New("unexpected signing method")
				}
				return signingKey, nil
			})
			if err != nil {
				http.Error(w, "invalid token: "+err.Error(), http.StatusUnauthorized)
				return
			}
			if !HasPermission(claims.Role, p) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func bearerToken(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if len(auth) > 7 && auth[:7] == "Bearer " {
		return auth[7:]
	}
	return ""
}
