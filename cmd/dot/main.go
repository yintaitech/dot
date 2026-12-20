// E3 candidate: initial Checkout uses a trusted-editor host configuration.
package main

import (
	"encoding/json"
	"fmt"
	"github.com/yintaitech/dot/internal/e4metrics"
	"github.com/yintaitech/dot/internal/hostconfig"
	"os"
)

// Set at build time by the release workflow; local engineering builds retain the existing default.
var buildVersion = "0.0.0-e3"

func measuredExit(code int) { hostconfig.CleanupClientScratch(); e4metrics.Finish(code); os.Exit(code) }

func main() {
	if len(os.Args) >= 2 && os.Args[1] == "serve-management" {
		measuredExit(runServeManagement(os.Args[2:]))
	}
	if len(os.Args) >= 2 && os.Args[1] == "serve" {
		measuredExit(runServe(os.Args[2:]))
	}
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("dot " + buildVersion)
		return
	}
	if len(os.Args) == 1 || len(os.Args) == 2 && (os.Args[1] == "--help" || os.Args[1] == "-h") {
		fmt.Print(topLevelHelp)
		return
	}
	if help, ok := commandHelpText(os.Args[1:]); ok {
		fmt.Print(help)
		return
	}
	if len(os.Args) >= 3 && os.Args[1] == "verify" && os.Args[2] == "--authority" {
		measuredExit(runOfflineVerify(os.Args[1:]))
	}
	if len(os.Args) >= 3 && os.Args[1] == "admin" && os.Args[2] == "registry" {
		measuredExit(runClientRegistry(os.Args[1:]))
	}
	if n := armRoute(os.Args[1:]); n > 0 {
		measuredExit(runARM(os.Args[1:], n))
	}
	if len(os.Args) >= 4 && os.Args[1] == "admin" && os.Args[2] == "principal" {
		measuredExit(runPrincipalAdmin(os.Args[1:]))
	}
	if len(os.Args) >= 4 && os.Args[1] == "admin" && (os.Args[2] == "repository" || os.Args[2] == "namespace") {
		measuredExit(runRepositoryCreate(os.Args[1:]))
	}
	args := os.Args[1:]
	route := commandRoute(args)
	if route == "checkout" || route == "clone" || route == "add" {
		measuredExit(runRepoLifecycle(args))
	}
	if route == "log" || route == "commit" || route == "freeze" || route == "detail" || route == "observe" || route == "restore" {
		converted, e := positionalDirectory(args)
		if e != nil {
			measuredExit(writeInvalidArgs(args))
		}
		args = converted
	}
	switch route {
	case "catalog":
		measuredExit(runCatalog(args))
	case "log":
		measuredExit(runLog(args))
	case "commit":
		measuredExit(runCommit(args))
	case "recovery":
		measuredExit(runRecovery(args))
	case "freeze":
		measuredExit(runFreeze(args))
	case "detail":
		measuredExit(runDetail(args))
	case "restore":
		measuredExit(runRestore(args))
	case "observe":
		measuredExit(runObserve(args))

	}
	fmt.Fprintln(os.Stderr, "UNSUPPORTED: operation not enabled")
	measuredExit(2)
}

// Fail closed with the ordinary machine-readable error envelope even when
// positional normalization rejects input before the typed command parser.
func invalidArgEnvelope(args []string) (string, map[string]any) {
	format, command := "human", ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		if valueOption(a) || a == "--confirm-instance" {
			if i+1 >= len(args) {
				break
			}
			if a == "--format" {
				format = args[i+1]
			}
			i++
			continue
		}
		if command == "" {
			command = a
		}
	}
	env := map[string]any{"schema": "dot-cli/1", "command": command, "status": "INVALID_INPUT"}
	return format, env
}
func writeInvalidArgs(args []string) int {
	format, env := invalidArgEnvelope(args)
	if format == "json" || format == "jsonl" {
		if format == "jsonl" {
			env["type"] = "error"
		}
		if e := json.NewEncoder(os.Stdout).Encode(env); e != nil {
			return 7
		}
	} else {
		if _, e := fmt.Fprintln(os.Stderr, "INVALID_INPUT"); e != nil {
			return 7
		}
	}
	return 2
}

// Only options with a value can precede the public command. Consume their
// values, even when a path, name or profile is itself a command word.
// Individual command parsers remain responsible for the exact grammar.
func valueOption(s string) bool {
	switch s {
	case "--asset", "--asset-version", "--authority", "--context", "--expect", "--expect-base", "--features", "--format", "--from", "--from-version", "--limit", "--message", "--name", "--output", "--owner", "--path", "--principal", "--remote", "--repository", "--request", "--revision", "--role", "--strand", "--to", "--to-version", "--transaction", "--workspace", "-m":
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
		case "restore":
			return "restore"
		case "show":
			return "detail"
		case "diff":
			if historicalDiffArgs(args) {
				return "detail"
			}
			return "observe"
		case "status":
			return "observe"
		case "clone":
			return "clone"
		case "add":
			return "add"
		case "checkout", "init", "update":
			return "checkout"
		default:
			return ""
		}
	}
	return ""
}

const topLevelHelp = `Usage: dot [--format human|json|jsonl] <command> [options]

Start a workspace
  clone    Copy a Repository and its current Strand snapshots
  init     Bind an existing directory to an empty Repository
  add      Create and enroll one directory as a Strand (not file staging)
  checkout Retrieve an existing Strand or an exact revision

Inspect and update
  status   Show local workspace or Repository state
  diff     Compare changes
  update   Advance one clean Strand
  log      Read accepted history
  show     Inspect a revision or asset

Review and commit
  freeze   Freeze a candidate for review
  commit   Submit changes in one Strand
  result   Check the outcome of an original request
  resolve  Resolve the original request; can permanently reject a missing request
  restore  Discard unsubmitted changes only if the expected base matches

Remote and administration
  remote      Check an authenticated SSH profile
  repository  Query the remote Repository catalog
  strand      List Strands you can access
  admin       Manage authorized repositories, principals, or keys

Run 'dot <command> -h' or 'dot <command> --help' for command-specific help.
Run 'dot --version' for the build version.
`
