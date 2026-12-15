//go:build linux

package main

import "testing"

func TestPrincipalArgs(t *testing.T) {
	p := "00000000-0000-4000-8000-000000000003"
	for _, args := range [][]string{{"admin", "principal", "create", "--name", "agent"}, {"admin", "principal", "list"}, {"admin", "principal", "key", "add", "--principal", p, "--key-file", "/tmp/public.pub"}, {"admin", "principal", "key", "list", "--principal", p}} {
		if _, e := parsePrincipalArgs(args); e != nil {
			t.Fatal(args, e)
		}
	}
	for _, args := range [][]string{{"admin", "principal", "create", "--principal", p}, {"admin", "principal", "create", "--name", "agent", "--remote", "fixture"}, {"admin", "principal", "key", "add", "--principal", p}, {"admin", "principal", "key", "revoke", "--principal", p, "--fingerprint", "bad"}, {"admin", "principal", "key", "list", "--key-file", "file"}} {
		if _, e := parsePrincipalArgs(args); e == nil {
			t.Fatal("accepted", args)
		}
	}
}
