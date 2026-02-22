package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// TestVerifyImages_Disabled verifies that VerifyImages is a no-op when
// no signing key is configured (Phase 1/2 behaviour).
func TestVerifyImages_Disabled(t *testing.T) {
	cfg := &DaemonConfig{
		SigningPubKeyHex:  "",
		SigningPubKeyFile: "",
		KernelSigPath:    "",
		RootHashSigPath:  "",
	}
	if err := VerifyImages(cfg); err != nil {
		t.Fatalf("expected no error when signing disabled, got: %v", err)
	}
}

// TestVerifyImages_ValidSignature verifies that a correctly signed kernel
// and root hash pass verification.
//
// Ed25519 signs the raw message directly — no SHA-256 pre-hashing.
// This matches how sign-agent-image.sh uses `openssl pkeyutl -sign -rawin`
// and how verify.go calls ed25519.Verify(pubKey, rawData, sig).
func TestVerifyImages_ValidSignature(t *testing.T) {
	// Generate a fresh Ed25519 key pair
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()

	// ── Create a fake kernel file and sign it (raw — no pre-hashing) ─────────
	kernelData := []byte("fake-vmlinux-binary-content")
	kernelPath := filepath.Join(dir, "vmlinux")
	os.WriteFile(kernelPath, kernelData, 0644)

	kernelSig := ed25519.Sign(priv, kernelData) // raw message, not digest
	kernelSigPath := kernelPath + ".sig"
	os.WriteFile(kernelSigPath, kernelSig, 0644)

	// ── Create a fake root hash and sign it (raw UTF-8 bytes) ────────────────
	rootHash := "abc123deadbeef"
	rootHashSig := ed25519.Sign(priv, []byte(rootHash)) // raw bytes
	rootHashSigPath := filepath.Join(dir, "roothash.sig")
	os.WriteFile(rootHashSigPath, rootHashSig, 0644)

	// ── Write public key hex to a file ────────────────────────────────────────
	pubHex := hex.EncodeToString(pub)
	pubKeyFile := filepath.Join(dir, "signing.pub")
	os.WriteFile(pubKeyFile, []byte(pubHex), 0644)

	cfg := &DaemonConfig{
		KernelPath:        kernelPath,
		RootHash:          rootHash,
		KernelSigPath:     kernelSigPath,
		RootHashSigPath:   rootHashSigPath,
		SigningPubKeyFile: pubKeyFile,
	}

	if err := VerifyImages(cfg); err != nil {
		t.Fatalf("expected valid signatures to pass: %v", err)
	}
}

// TestVerifyImages_TamperedKernel verifies that a modified kernel is rejected.
func TestVerifyImages_TamperedKernel(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	dir := t.TempDir()

	// Sign the original kernel (raw bytes)
	originalData := []byte("original-kernel")
	kernelPath := filepath.Join(dir, "vmlinux")
	os.WriteFile(kernelPath, originalData, 0644)

	sig := ed25519.Sign(priv, originalData) // raw message
	sigPath := kernelPath + ".sig"
	os.WriteFile(sigPath, sig, 0644)

	// Tamper with the kernel after signing
	os.WriteFile(kernelPath, []byte("tampered-kernel"), 0644)

	pubHex := hex.EncodeToString(pub)
	pubKeyFile := filepath.Join(dir, "signing.pub")
	os.WriteFile(pubKeyFile, []byte(pubHex), 0644)

	cfg := &DaemonConfig{
		KernelPath:        kernelPath,
		KernelSigPath:     sigPath,
		SigningPubKeyFile: pubKeyFile,
	}

	if err := VerifyImages(cfg); err == nil {
		t.Fatal("expected tampered kernel to fail verification, but it passed")
	} else {
		t.Logf("correctly rejected tampered kernel: %v", err)
	}
}

// TestVerifyImages_WrongKey verifies that a signature from a different key is rejected.
func TestVerifyImages_WrongKey(t *testing.T) {
	_, signerPriv, _ := ed25519.GenerateKey(rand.Reader)
	verifierPub, _, _ := ed25519.GenerateKey(rand.Reader) // different key pair

	dir := t.TempDir()

	kernelData := []byte("kernel-data")
	kernelPath := filepath.Join(dir, "vmlinux")
	os.WriteFile(kernelPath, kernelData, 0644)

	// Sign with signerPriv (raw), but verify with verifierPub (mismatch)
	sig := ed25519.Sign(signerPriv, kernelData)
	sigPath := kernelPath + ".sig"
	os.WriteFile(sigPath, sig, 0644)

	pubHex := hex.EncodeToString(verifierPub)
	pubKeyFile := filepath.Join(dir, "signing.pub")
	os.WriteFile(pubKeyFile, []byte(pubHex), 0644)

	cfg := &DaemonConfig{
		KernelPath:        kernelPath,
		KernelSigPath:     sigPath,
		SigningPubKeyFile: pubKeyFile,
	}

	if err := VerifyImages(cfg); err == nil {
		t.Fatal("expected wrong-key signature to fail, but it passed")
	} else {
		t.Logf("correctly rejected wrong-key signature: %v", err)
	}
}

// TestVerifyImages_HexPubKeyEnvVar verifies that CLAWOS_SIGNING_PUBKEY (hex in
// env) works as an alternative to the file-based key.
func TestVerifyImages_HexPubKeyEnvVar(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	dir := t.TempDir()

	kernelData := []byte("kernel-via-env-key")
	kernelPath := filepath.Join(dir, "vmlinux")
	os.WriteFile(kernelPath, kernelData, 0644)

	// Raw Ed25519 signature (no pre-hashing)
	sig := ed25519.Sign(priv, kernelData)
	sigPath := kernelPath + ".sig"
	os.WriteFile(sigPath, sig, 0644)

	cfg := &DaemonConfig{
		KernelPath:       kernelPath,
		KernelSigPath:    sigPath,
		SigningPubKeyHex: hex.EncodeToString(pub), // hex inline, no file
	}

	if err := VerifyImages(cfg); err != nil {
		t.Fatalf("expected hex env-var key to pass: %v", err)
	}
}
