//go:build !linux

package main

import "log"

// listenVsock is a no-op on non-Linux platforms. AF_VSOCK is a Linux-only
// socket family; on macOS/Windows the orchestrator falls back to HTTP-only mode.
func listenVsock(port uint32, router *Router) {
	log.Printf("vsock not supported on this platform (Linux only); skipping port %d", port)
}
