//go:build linux

// dot-key-helper is the optional, private one-shot root entry point. It has
// no argument parser, local or remote command router, or public output.
package main

import (
	"os"

	"github.com/yintaitech/dot/internal/armkey"
	"github.com/yintaitech/dot/internal/e4metrics"
)

func main() { code := armkey.Serve(); e4metrics.FinishRole("key-helper", code); os.Exit(code) }
