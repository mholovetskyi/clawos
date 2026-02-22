package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// AgentIdentityManager issues and stores Ed25519 identities for agent VMs.
type AgentIdentityManager struct {
	store      *IdentityStore
	signingKey ed25519.PrivateKey
	masterKey  []byte // 32 bytes for AES-256-GCM
	keyDir     string // directory for encrypted agent key files
}

func newAgentIdentityManager(store *IdentityStore, signingKey ed25519.PrivateKey, masterKey []byte, keyDir string) *AgentIdentityManager {
	return &AgentIdentityManager{
		store:      store,
		signingKey: signingKey,
		masterKey:  masterKey,
		keyDir:     keyDir,
	}
}

// IssueIdentity generates a fresh Ed25519 keypair for agentName, stores the
// encrypted private key on disk, and returns a signed JWT + base64 public key.
func (m *AgentIdentityManager) IssueIdentity(agentName string, capabilities []string) (token string, pubKeyB64 string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", fmt.Errorf("keygen: %w", err)
	}

	// Encrypt private key and persist
	keyFile := filepath.Join(m.keyDir, agentName+".key")
	if err := m.saveEncryptedKey(keyFile, priv); err != nil {
		return "", "", fmt.Errorf("save key: %w", err)
	}

	pubB64 := base64.StdEncoding.EncodeToString(pub)
	now := time.Now().UTC()
	exp := now.Add(24 * time.Hour)

	claims := ClawOSClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    "clawos-identity",
			Subject:   agentName,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
		Role:          RoleAgent,
		Capabilities:  capabilities,
		Ed25519PubKey: pubB64,
	}

	tok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims)
	signed, err := tok.SignedString(m.signingKey)
	if err != nil {
		return "", "", fmt.Errorf("sign JWT: %w", err)
	}

	rec := AgentIdentityRecord{
		AgentName: agentName,
		PublicKey: pubB64,
		KeyFile:   keyFile,
		IssuedAt:  now,
		ExpiresAt: exp,
	}
	if err := m.store.SaveAgentIdentity(rec); err != nil {
		return "", "", fmt.Errorf("store identity: %w", err)
	}

	return signed, pubB64, nil
}

// GetPublicKey returns the base64-encoded Ed25519 public key for an agent.
func (m *AgentIdentityManager) GetPublicKey(agentName string) (string, error) {
	rec, err := m.store.GetAgentIdentity(agentName)
	if err != nil {
		return "", fmt.Errorf("agent %q not found: %w", agentName, err)
	}
	return rec.PublicKey, nil
}

// saveEncryptedKey encrypts priv with AES-256-GCM using m.masterKey and writes PEM to path.
func (m *AgentIdentityManager) saveEncryptedKey(path string, priv ed25519.PrivateKey) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	block, err := aes.NewCipher(m.masterKey)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	ciphertext := gcm.Seal(nonce, nonce, priv, nil)
	pemBlock := &pem.Block{
		Type:  "CLAWOS ENCRYPTED AGENT KEY",
		Bytes: ciphertext,
	}
	return os.WriteFile(path, pem.EncodeToMemory(pemBlock), 0600)
}

// loadOrCreateSigningKey loads the Ed25519 signing key from path or generates
// a new one and writes it to path.
func loadOrCreateSigningKey(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		block, _ := pem.Decode(data)
		if block != nil && block.Type == "CLAWOS SIGNING KEY" {
			return ed25519.PrivateKey(block.Bytes), nil
		}
	}

	// Generate new key
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("keygen: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	pemBlock := &pem.Block{Type: "CLAWOS SIGNING KEY", Bytes: priv}
	if err := os.WriteFile(path, pem.EncodeToMemory(pemBlock), 0600); err != nil {
		return nil, fmt.Errorf("write signing key: %w", err)
	}
	return priv, nil
}
