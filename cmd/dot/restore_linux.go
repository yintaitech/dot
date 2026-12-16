//go:build linux

package main

import (
	"context"
	"os"
	"time"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/workspace"
)

func runRestore(args []string) int {
	observe := make([]string, 0, len(args))
	var expected string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--expect-base":
			if i+1 == len(args) || expected != "" {
				return writeInvalidArgs(args)
			}
			i++
			if _, e := history.ParseUUID(args[i]); e != nil {
				return writeInvalidArgs(args)
			}
			expected = args[i]
		case "restore":
			observe = append(observe, "diff")
		case "--format", "--workspace":
			if i+1 == len(args) {
				return writeInvalidArgs(args)
			}
			observe = append(observe, args[i], args[i+1])
			i++
		default:
			return writeInvalidArgs(args)
		}
	}
	o, e := parseObserveArgs(observe)
	if e != nil || expected == "" {
		return writeInvalidArgs(args)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()
	res, e := workspace.RestoreLocal(ctx, o.Path, o.Implicit, expected)
	return writeWorkspaceResult(os.Stdout, "restore", o.Format, res, e)
}
