//go:build linux

// EasyTier healthcheck verifies installed Helper IPC readiness without executing Core.
package main

import (
	"context"
	"easytier.desktop/internal/ipc"
	"encoding/json"
	"fmt"
	"os"
	"time"
)

func main() {
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "healthcheck accepts no arguments")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var result json.RawMessage
	if err := ipc.New(ipc.DefaultEndpoint()).Call(ctx, "Hello", struct{}{}, &result); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(string(result))
}
