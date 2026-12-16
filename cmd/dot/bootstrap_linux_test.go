//go:build linux

package main

import "testing"

func TestBootstrapArgs(t *testing.T) {
	owner := "00000000-0000-4000-8000-000000000003"
	args := []string{"admin", "repository", "create", "--name", "fixture/customers", "--owner", owner}
	o, err := parseBootstrapArgs(args)
	if err != nil || o.Name != "fixture/customers" {
		t.Fatal(o, err)
	}
	for _, suffix := range [][]string{{"--remote", "fixture"}, {"--owner", owner}, {"--database-url", "untrusted"}} {
		if _, err := parseBootstrapArgs(append(append([]string{}, args...), suffix...)); err == nil {
			t.Fatal("invalid operator args", suffix)
		}
	}
}
