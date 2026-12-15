// E3 candidate: initial Checkout uses a trusted-editor host configuration.
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) >= 2 && os.Args[1] == "serve" {
		os.Exit(runServe(os.Args[2:]))
	}
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("dot 0.0.0-e3")
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--help" {
		fmt.Println("Dot E3 engineering candidate: checkout / init / update / status / diff / show / freeze / commit / log / result / resolve / strand / verify / admin (trusted-editor workspace candidate)")
		return
	}
	if len(os.Args) >= 3 && os.Args[1] == "verify" && os.Args[2] == "--authority" {
		os.Exit(runOfflineVerify(os.Args[1:]))
	}
	if len(os.Args) >= 4 && os.Args[1] == "admin" && os.Args[2] == "repository" {
		os.Exit(runRepositoryCreate(os.Args[1:]))
	}
	args := os.Args[1:]
	switch commandRoute(args) {
	case "catalog":
		os.Exit(runCatalog(args))
	case "log":
		os.Exit(runLog(args))
	case "commit":
		os.Exit(runCommit(args))
	case "recovery":
		os.Exit(runRecovery(args))
	case "freeze":
		os.Exit(runFreeze(args))
	case "detail":
		os.Exit(runDetail(args))
	case "observe":
		os.Exit(runObserve(args))
	case "checkout":
		os.Exit(runCheckout(args))
	}
	fmt.Fprintln(os.Stderr, "UNSUPPORTED: operation not enabled")
	os.Exit(2)
}

// Only options with a value can precede the public command. Consume their
// values, even when a path, name or profile is itself a command word.
// Individual command parsers remain responsible for the exact grammar.
func valueOption(s string) bool {
	switch s {
	case "--asset", "--asset-version", "--authority", "--context", "--expect", "--format", "--from", "--from-version", "--limit", "--message", "--name", "--output", "--owner", "--path", "--principal", "--remote", "--repository", "--request", "--revision", "--role", "--strand", "--to", "--to-version", "--transaction", "--workspace", "-m":
		return true
	}
	return false
}

func hasOption(args []string, names ...string) bool {
	for i := 0; i < len(args); i++ {
		a := args[i]
		for _, name := range names {
			if a == name {
				return true
			}
		}
		if valueOption(a) {
			i++
		}
	}
	return false
}

func commandRoute(args []string) string {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if valueOption(a) {
			i++
			continue
		}
		switch a {
		case "strand", "admin", "verify":
			return "catalog"
		case "log":
			return "log"
		case "commit":
			return "commit"
		case "result", "resolve":
			if hasOption(args, "--pending") {
				return "commit"
			}
			return "recovery"
		case "freeze":
			return "freeze"
		case "show":
			return "detail"
		case "diff":
			if historicalDiffArgs(args) {
				return "detail"
			}
			return "observe"
		case "status":
			return "observe"
		case "checkout", "init", "update":
			return "checkout"
		default:
			return ""
		}
	}
	return ""
}
