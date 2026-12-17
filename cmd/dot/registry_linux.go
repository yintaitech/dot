//go:build linux

package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/yintaitech/dot/internal/workspace"
)

func runClientRegistry(args []string) int {
	if len(args) != 3 || args[0] != "admin" || args[1] != "registry" || (args[2] != "init" && args[2] != "verify") {
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()
	if args[2] == "init" {
		return 2
	}
	cwd, e := os.Getwd()
	if e != nil {
		return 2
	}
	root, e := workspace.FindLocalRepo(cwd)
	if e != nil {
		return 2
	}
	if e := workspace.VerifyLocalRepo(ctx, root); e != nil {
		fmt.Fprintln(os.Stderr, "DENIED_OR_UNAVAILABLE: registry initialization or verification failed")
		return 3
	}
	if _, e := fmt.Fprintln(checkedHumanWriter{os.Stdout}, "Local registry verified."); e != nil {
		return 5
	}
	return 0
}
