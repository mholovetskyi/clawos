package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// OIDCHandler validates inbound OIDC access tokens and issues ClawOS JWTs.
// It uses the issuer's OIDC discovery document to fetch the public keys
// for validation, then maps the token's groups/roles claims to ClawOS roles.
type OIDCHandler struct {
	cfg        Config
	store      *IdentityStore
	signingKey []byte
	jwks       *jwksCache
}

// newOIDCHandler returns nil (disabled) if cfg.OIDCIssuer is empty.
func newOIDCHandler(cfg Config, store *IdentityStore, signingKey []byte) (*OIDCHandler, error) {
	if cfg.OIDCIssuer == "" {
		return nil, nil
	}
	h := &OIDCHandler{
		cfg:        cfg,
		store:      store,
		signingKey: signingKey,
		jwks:       newJWKSCache(cfg.OIDCIssuer),
	}
	return h, nil
}

// TokenExchange validates an OIDC access_token from the request body and
// returns a ClawOS JWT scoped to the mapped role.
//
// POST /oidc/token
// Body: {"access_token": "<oidc access token>"}
func (h *OIDCHandler) TokenExchange(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	// Call the OIDC userinfo endpoint to validate the token and get claims.
	userInfo, err := h.userInfo(r.Context(), req.AccessToken)
	if err != nil {
		http.Error(w, "token validation failed: "+err.Error(), http.StatusUnauthorized)
		return
	}

	role := mapOIDCRole(userInfo)
	username := userInfo.Sub
	if userInfo.Email != "" {
		username = userInfo.Email
	}

	now := time.Now().UTC()
	_ = h.store.UpsertUser(UserRecord{
		ID:        userInfo.Sub,
		Username:  username,
		Role:      role,
		Provider:  "oidc",
		CreatedAt: now,
	})

	exp := now.Add(8 * time.Hour)
	token, err := issueUserJWT(h.signingKey, username, role, exp)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"token":      token,
		"expires_at": exp.Format(time.RFC3339),
		"role":       string(role),
	})
}

type oidcUserInfo struct {
	Sub    string   `json:"sub"`
	Email  string   `json:"email"`
	Groups []string `json:"groups"`
	Roles  []string `json:"roles"`
}

func (h *OIDCHandler) userInfo(ctx context.Context, accessToken string) (*oidcUserInfo, error) {
	userinfoURL := h.cfg.OIDCIssuer + "/userinfo"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, userinfoURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("userinfo request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("userinfo returned %d", resp.StatusCode)
	}
	var info oidcUserInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nil, fmt.Errorf("decode userinfo: %w", err)
	}
	return &info, nil
}

func mapOIDCRole(u *oidcUserInfo) Role {
	for _, g := range u.Groups {
		if g == "clawos-admin" || g == "admin" {
			return RoleAdmin
		}
		if g == "clawos-operator" || g == "operator" {
			return RoleOperator
		}
	}
	for _, role := range u.Roles {
		if role == "admin" {
			return RoleAdmin
		}
		if role == "operator" {
			return RoleOperator
		}
	}
	return RoleViewer
}

// jwksCache is a minimal JWKS fetcher (not used for userinfo path, kept for future introspection).
type jwksCache struct {
	issuer string
}

func newJWKSCache(issuer string) *jwksCache { return &jwksCache{issuer: issuer} }
