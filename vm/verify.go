package main

// Phase 3: chain-of-trust image verification.
//
// Before starting any Firecracker VM, vm-launcher optionally verifies that
// the kernel binary and dm-verity root hash were signed by the operator's
// Ed25519 private key. This prevents tampered or unsigned images from running.
//
// Ed25519 signs the raw message directly (the algorithm does its own internal
// hashing). Do NOT pre-hash with SHA-256 before passing to Sign/Verify.
//
// Environment variables:
//
//	CLAWOS_SIGNING_PUBKEY       — hex-encoded Ed25519 public key (32 bytes → 64 hex chars)
//	CLAWOS_SIGNING_PUBKEY_FILE  — path to file containing the hex key (overrides env var)
//	CLAWOS_KERNEL_SIG           — path to vmlinux.sig
//	CLAWOS_ROOTHASH_SIG         — path to roothash.txt.sig

import (
	"crypto/ed25519"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
)

// VerifyImages checks the Ed25519 signatures of the kernel and root hash
// (if signing is configured). Returns nil when verification passes or when
// signing is not configured. Returns an error if a signature is present but
// verification fails — the caller must refuse to boot in that case.
func VerifyImages(cfg *DaemonConfig) error {
	pubKey, err := loadSigningPubKey(cfg)
	if err != nil {
		return fmt.Errorf("load signing public key: %w", err)
	}
	if pubKey == nil {
		// Signing not configured — boot without verification (Phase 1/2 behaviour)
		return nil
	}

	// Verify kernel signature
	if cfg.KernelSigPath != "" {
		if err := verifyFileSignature(pubKey, cfg.KernelPath, cfg.KernelSigPath); err != nil {
			return fmt.Errorf("kernel signature verification failed: %w", err)
		}
	}

	// Verify root hash signature (if dm-verity is also enabled)
	if cfg.RootHash != "" && cfg.RootHashSigPath != "" {
		if err := verifyRootHashSignature(pubKey, cfg.RootHash, cfg.RootHashSigPath); err != nil {
			return fmt.Errorf("root hash signature verification failed: %w", err)
		}
	}

	return nil
}

// loadSigningPubKey returns the Ed25519 public key from config, or nil if
// signing is not configured.
func loadSigningPubKey(cfg *DaemonConfig) (ed25519.PublicKey, error) {
	hexKey := cfg.SigningPubKeyHex

	// File overrides the env var
	if cfg.SigningPubKeyFile != "" {
		data, err := os.ReadFile(cfg.SigningPubKeyFile)
		if err != nil {
			return nil, fmt.Errorf("read signing pub key file %s: %w", cfg.SigningPubKeyFile, err)
		}
		hexKey = strings.TrimSpace(string(data))
	}

	if hexKey == "" {
		return nil, nil // signing not configured
	}

	keyBytes, err := hex.DecodeString(hexKey)
	if err != nil {
		return nil, fmt.Errorf("decode signing public key hex: %w", err)
	}
	if len(keyBytes) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("signing public key must be %d bytes, got %d", ed25519.PublicKeySize, len(keyBytes))
	}

	return ed25519.PublicKey(keyBytes), nil
}

// verifyFileSignature verifies that sigPath contains a valid Ed25519 signature
// over the raw content of filePath.
//
// The signing script uses `openssl pkeyutl -sign -rawin` which passes the raw
// file bytes to Ed25519 without any external pre-hashing. We match this by
// passing the raw file content directly to ed25519.Verify.
func verifyFileSignature(pubKey ed25519.PublicKey, filePath, sigPath string) error {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("read file %s: %w", filePath, err)
	}

	sig, err := os.ReadFile(sigPath)
	if err != nil {
		return fmt.Errorf("read signature %s: %w", sigPath, err)
	}

	// Ed25519 operates on the raw message — no external digest step.
	if !ed25519.Verify(pubKey, data, sig) {
		return fmt.Errorf("invalid signature for %s (sig: %s)", filePath, sigPath)
	}
	return nil
}

// verifyRootHashSignature verifies that sigPath contains a valid Ed25519 signature
// over the raw UTF-8 bytes of rootHash.
func verifyRootHashSignature(pubKey ed25519.PublicKey, rootHash, sigPath string) error {
	sig, err := os.ReadFile(sigPath)
	if err != nil {
		return fmt.Errorf("read root hash signature %s: %w", sigPath, err)
	}

	if !ed25519.Verify(pubKey, []byte(rootHash), sig) {
		return fmt.Errorf("invalid root hash signature (sig: %s)", sigPath)
	}
	return nil
}
