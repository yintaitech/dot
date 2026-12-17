//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestCommandRouteConsumesOptionValues(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--workspace", "status", "freeze", "--format", "json"}, "freeze"},
		{[]string{"--workspace", "diff", "freeze"}, "freeze"},
		{[]string{"--workspace", "log", "freeze"}, "freeze"},
		{[]string{"freeze", "--workspace", "status"}, "freeze"},
		{[]string{"--remote", "freeze", "log"}, "log"},
		{[]string{"--workspace", "--from", "diff"}, "observe"},
		{[]string{"diff", "--from", "log", "--to", "status"}, "detail"},
		{[]string{"result", "--remote", "--pending"}, "recovery"},
		{[]string{"--workspace", "result", "resolve", "--pending"}, "commit"},
		{[]string{"--workspace", "freeze"}, ""},
		{[]string{"--unknown", "freeze"}, ""},
	} {
		if got := commandRoute(tc.args); got != tc.want {
			t.Errorf("route %v = %q, want %q", tc.args, got, tc.want)
		}
	}
}

func TestCLIHelpInvocation(t *testing.T) {
	if os.Getenv("DOT_TEST_TOP_LEVEL_HELP") == "1" {
		for i, arg := range os.Args {
			if arg == "--" {
				os.Args = append([]string{"dot"}, os.Args[i+1:]...)
				main()
				os.Exit(0)
			}
		}
		os.Exit(99)
	}

	invoke := func(args ...string) (string, string, int) {
		t.Helper()
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestCLIHelpInvocation$", "--"}, args...)...)
		cmd.Env = append(os.Environ(), "DOT_TEST_TOP_LEVEL_HELP=1")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			if exit, ok := err.(*exec.ExitError); ok {
				return stdout.String(), stderr.String(), exit.ExitCode()
			}
			t.Fatal(err)
		}
		return stdout.String(), stderr.String(), 0
	}
	for _, args := range [][]string{nil, {"--help"}, {"-h"}} {
		stdout, stderr, code := invoke(args...)
		if code != 0 || stderr != "" || stdout != topLevelHelp {
			t.Fatalf("%v: code=%d stdout=%q stderr=%q", args, code, stdout, stderr)
		}
		for _, fragment := range []string{"Usage: dot", "Start a workspace", "Inspect and update", "Review and commit", "Remote and administration", "  result   ", "  resolve  ", "  remote      ", "  repository  ", "  strand      ", "  admin       ", "[--format human|json|jsonl]", "command-specific help"} {
			if !strings.Contains(stdout, fragment) {
				t.Errorf("missing help text %q", fragment)
			}
		}
	}
	for name := range commandHelp {
		t.Run(name, func(t *testing.T) {
			args := strings.Fields(name)
			want, ok := commandHelpText(append(append([]string{}, args...), "-h"))
			if !ok || !strings.HasPrefix(want, "Usage: dot "+name) || !strings.Contains(want, "-h, --help") {
				t.Fatal("missing command help", name, want)
			}
			for _, flag := range []string{"-h", "--help"} {
				stdout, stderr, code := invoke(append(append([]string{}, args...), flag)...)
				if code != 0 || stderr != "" || stdout != want {
					t.Fatalf("%s %s: code=%d stdout=%q stderr=%q", name, flag, code, stdout, stderr)
				}
			}
		})
	}
	if got, ok := commandHelpText([]string{"commit", "-m", "--help"}); ok || got != "" {
		t.Fatal("message value misinterpreted as help")
	}
	var stdout, stderr string
	var code int
	for _, args := range [][]string{{"not-a-dot-command", "--format", "json"}, {"--help", "--format", "json"}} {
		stdout, stderr, code = invoke(args...)
		if code != 2 || stdout != "" || stderr != "UNSUPPORTED: operation not enabled\n" {
			t.Fatalf("%v: unsupported contract changed; code=%d stdout=%q stderr=%q", args, code, stdout, stderr)
		}
	}
	stdout, stderr, code = invoke("log", "--limit", "0", "--format", "json")
	var output struct {
		Status string
	}
	if code != 2 || stderr != "" || json.Unmarshal([]byte(stdout), &output) != nil || output.Status != "INVALID_INPUT" {
		t.Fatalf("machine contract changed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}
