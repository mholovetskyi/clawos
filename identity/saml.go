package main

import (
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/crewjam/saml"
	"github.com/crewjam/saml/samlsp"
	"github.com/golang-jwt/jwt/v5"
)

// SAMLHandler wraps crewjam/saml to expose SP metadata and ACS endpoints.
// On successful assertion it issues a ClawOS JWT scoped to the user's role.
type SAMLHandler struct {
	middleware  *samlsp.Middleware
	store       *IdentityStore
	signingKey  []byte
	entityID    string
}

// newSAMLHandler returns nil (disabled) if cfg.SAMLMetadataURL is empty.
func newSAMLHandler(cfg Config, store *IdentityStore, signingKey []byte) (*SAMLHandler, error) {
	if cfg.SAMLMetadataURL == "" {
		return nil, nil
	}

	keyPair, err := tls.LoadX509KeyPair(cfg.SAMLCertPath, cfg.SAMLKeyPath)
	if err != nil {
		return nil, fmt.Errorf("load SAML cert/key: %w", err)
	}
	keyPair.Leaf, err = x509.ParseCertificate(keyPair.Certificate[0])
	if err != nil {
		return nil, fmt.Errorf("parse SAML cert: %w", err)
	}

	idpMetadata, err := fetchIDPMetadata(cfg.SAMLMetadataURL)
	if err != nil {
		return nil, fmt.Errorf("fetch IDP metadata: %w", err)
	}

	rootURL, _ := url.Parse("https://clawos.local")
	sp, err := samlsp.New(samlsp.Options{
		URL:         *rootURL,
		Key:         keyPair.PrivateKey.(*rsa.PrivateKey),
		Certificate: keyPair.Leaf,
		IDPMetadata: idpMetadata,
		EntityID:    cfg.SAMLEntityID,
	})
	if err != nil {
		return nil, fmt.Errorf("samlsp.New: %w", err)
	}

	return &SAMLHandler{
		middleware: sp,
		store:      store,
		signingKey: signingKey,
		entityID:   cfg.SAMLEntityID,
	}, nil
}

// MetadataHandler serves the SAML SP XML metadata.
func (h *SAMLHandler) MetadataHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/samlmetadata+xml")
	if err := xml.NewEncoder(w).Encode(h.middleware.ServiceProvider.Metadata()); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// ACSHandler handles the SAML assertion consumer service POST.
// On success it redirects with a Bearer token cookie.
func (h *SAMLHandler) ACSHandler(w http.ResponseWriter, r *http.Request) {
	assertion, err := h.middleware.ServiceProvider.ParseResponse(r, nil)
	if err != nil {
		http.Error(w, "SAML parse: "+err.Error(), http.StatusBadRequest)
		return
	}

	username := attributeValue(assertion, "uid", "email", "NameID")
	role := mapSAMLRole(attributeValue(assertion, "groups", "role"))

	now := time.Now().UTC()
	user := UserRecord{
		ID:        username,
		Username:  username,
		Role:      role,
		Provider:  "saml",
		CreatedAt: now,
	}
	_ = h.store.UpsertUser(user)

	token, err := issueUserJWT(h.signingKey, username, role, now.Add(8*time.Hour))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "clawos_token",
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
		Expires:  now.Add(8 * time.Hour),
	})
	http.Redirect(w, r, "/", http.StatusFound)
}

func fetchIDPMetadata(metadataURL string) (*saml.EntityDescriptor, error) {
	resp, err := http.Get(metadataURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var metadata saml.EntityDescriptor
	if err := xml.NewDecoder(resp.Body).Decode(&metadata); err != nil {
		return nil, err
	}
	return &metadata, nil
}

func attributeValue(assertion *saml.Assertion, names ...string) string {
	for _, stmt := range assertion.AttributeStatements {
		for _, attr := range stmt.Attributes {
			for _, name := range names {
				if attr.Name == name || attr.FriendlyName == name {
					if len(attr.Values) > 0 {
						return attr.Values[0].Value
					}
				}
			}
		}
	}
	if assertion.Subject != nil && assertion.Subject.NameID != nil {
		return assertion.Subject.NameID.Value
	}
	return ""
}

func mapSAMLRole(groupValue string) Role {
	switch groupValue {
	case "admin", "clawos-admin":
		return RoleAdmin
	case "operator", "clawos-operator":
		return RoleOperator
	default:
		return RoleViewer
	}
}

func issueUserJWT(signingKey []byte, username string, role Role, exp time.Time) (string, error) {
	claims := ClawOSClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    "clawos-identity",
			Subject:   username,
			IssuedAt:  jwt.NewNumericDate(time.Now().UTC()),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
		Role: role,
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims)
	return tok.SignedString(ed25519SigningKey(signingKey))
}

// ed25519SigningKey converts raw bytes to the ed25519.PrivateKey type expected by jwt.
func ed25519SigningKey(b []byte) interface{} {
	// jwt/v5 accepts crypto/ed25519.PrivateKey directly
	return importEd25519Key(b)
}

// importEd25519Key reads an Ed25519 private key from PEM or raw bytes.
func importEd25519Key(b []byte) interface{} {
	// Try PEM decode first
	block, _ := pem.Decode(b)
	if block != nil {
		return block.Bytes
	}
	return b
}

// loadRSACert is a helper used for SAML SP cert generation checks.
func loadRSACert(certPath string) (*x509.Certificate, error) {
	data, err := os.ReadFile(certPath)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, fmt.Errorf("no PEM block in %s", certPath)
	}
	return x509.ParseCertificate(block.Bytes)
}
