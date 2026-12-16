//go:build linux

// dot-key-helper is the optional, private one-shot root entry point. It has
// no argument parser, local or remote command router, or public output.
package main

import (
	"os"

	"github.com/yintaitech/dot/internal/armkey"
)

func main() { os.Exit(armkey.Serve()) }
