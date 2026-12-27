//go:build integration && linux

// Command test-harness exposes the real Helper over a private test socket.
// It is excluded from every production build and forces no-TUN mode.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"easytier.desktop/internal/ipc"
	"easytier.desktop/internal/service"
)

func main() {
	state := flag.String("state", "", "private absolute test-state directory")
	binaries := flag.String("binaries", "", "verified bundled binaries directory")
	socket := flag.String("socket", "", "private absolute test socket")
	flag.Parse()
	if !filepath.IsAbs(*state) || !filepath.IsAbs(*binaries) || !filepath.IsAbs(*socket) {
		log.Fatal("all test paths must be absolute")
	}
	if err := os.MkdirAll(filepath.Dir(*socket), 0700); err != nil {
		log.Fatal(err)
	}
	svc, err := service.New(service.Options{StateDir: *state, BinaryDir: *binaries, NoTUN: true, Trusted: false})
	if err != nil {
		log.Fatal(err)
	}
	defer svc.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	fmt.Println("TEST HARNESS: real Helper; no TUN; never install as system service")
	if err := ipc.Serve(ctx, ipc.Options{Endpoint: *socket, AllowedUID: uint32(os.Geteuid()), Handler: svc.Handle}); err != nil {
		log.Fatal(err)
	}
}
