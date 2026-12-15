//go:build linux

package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/yintaitech/dot/internal/hostconfig"
)

func runClientRegistry(args []string) int {
	if len(args) != 3 || args[0] != "admin" || args[1] != "registry" || (args[2] != "init" && args[2] != "verify") {
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()
	if e := hostconfig.ClientRegistry(ctx, args[2] == "init"); e != nil {
		fmt.Fprintln(os.Stderr, "DENIED_OR_UNAVAILABLE: registry initialization or verification failed")
		return 3
	}
	if _, e := fmt.Fprintln(os.Stdout, "OK"); e != nil {
		return 5
	}
	return 0
}
