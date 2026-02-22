//go:build linux

package main

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"log"
	"net"
	"os"
	"syscall"
)

// listenVsock accepts connections on the vsock host socket (CID 2, given port).
// Each connection carries framed JSON route requests: 4-byte LE length + body.
// This is Linux-only because AF_VSOCK (40) is a Linux kernel socket family.
func listenVsock(port uint32, router *Router) {
	// AF_VSOCK = 40 on Linux; VMADDR_CID_HOST = 2
	const AF_VSOCK = 40
	const VMADDR_CID_HOST = 2

	fd, err := syscall.Socket(AF_VSOCK, syscall.SOCK_STREAM, 0)
	if err != nil {
		log.Printf("vsock socket: %v (vsock may not be available)", err)
		return
	}
	defer syscall.Close(fd)

	// sockaddr_vm layout: uint16 family, uint16 reserved1, uint32 port, uint32 cid, [4]uint8 padding
	// Encoded as raw bytes and passed via unsafe pointer to the kernel.
	addr := make([]byte, 16)
	binary.LittleEndian.PutUint16(addr[0:2], AF_VSOCK)
	binary.LittleEndian.PutUint16(addr[2:4], 0)
	binary.LittleEndian.PutUint32(addr[4:8], port)
	binary.LittleEndian.PutUint32(addr[8:12], VMADDR_CID_HOST)

	if err := syscall.Bind(fd, &syscall.RawSockaddrAny{
		Addr: *(*[112]int8)(addr),
	}); err != nil {
		log.Printf("vsock bind: %v", err)
		return
	}
	if err := syscall.Listen(fd, 16); err != nil {
		log.Printf("vsock listen: %v", err)
		return
	}

	f := os.NewFile(uintptr(fd), "vsock")
	ln, err := net.FileListener(f)
	if err != nil {
		log.Printf("vsock FileListener: %v", err)
		return
	}
	defer ln.Close()
	log.Printf("vsock listening on CID 2 port %d", port)

	for {
		conn, err := ln.Accept()
		if err != nil {
			log.Printf("vsock accept: %v", err)
			return
		}
		go handleVsockConn(conn, router)
	}
}

func handleVsockConn(conn net.Conn, router *Router) {
	defer conn.Close()
	for {
		var length uint32
		if err := binary.Read(conn, binary.LittleEndian, &length); err != nil {
			if err != io.EOF {
				log.Printf("vsock read length: %v", err)
			}
			return
		}
		buf := make([]byte, length)
		if _, err := io.ReadFull(conn, buf); err != nil {
			log.Printf("vsock read body: %v", err)
			return
		}
		var req RouteRequest
		if err := json.Unmarshal(buf, &req); err != nil {
			log.Printf("vsock parse: %v", err)
			continue
		}
		resp, err := router.Route(req, agentID())
		if err != nil {
			log.Printf("vsock route error: %v", err)
		}
		out, _ := json.Marshal(resp)
		_ = binary.Write(conn, binary.LittleEndian, uint32(len(out)))
		_, _ = conn.Write(out)
	}
}
