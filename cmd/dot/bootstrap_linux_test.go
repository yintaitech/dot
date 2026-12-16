//go:build linux

package main

import "testing"

func TestBootstrapArgs(t *testing.T) {
	admin := "00000000-0000-4000-8000-000000000003"
	args := []string{"admin", "repository", "create", "--name", "fixture/customers", "--admin", admin}
	o, err := parseBootstrapArgs(args)
	if err != nil || o.Name != "fixture/customers" || o.Admin[15] != 3 {
		t.Fatal(o, err)
	}
	for _, suffix := range [][]string{{"--remote", "fixture"}, {"--admin", admin}, {"--database-url", "untrusted"}} {
		if _, err := parseBootstrapArgs(append(append([]string{}, args...), suffix...)); err == nil {
			t.Fatal("invalid operator args", suffix)
		}
	}
}

func TestBootstrapRequiresAdminOnlyForRepository(t *testing.T) {
	admin := "00000000-0000-4000-8000-000000000003"
	for _, args := range [][]string{
		{"admin", "repository", "create", "--name", "fixture/customers"},
		{"admin", "repository", "create", "--name", "fixture/customers", "--owner", admin},
		{"admin", "namespace", "create", "--name", "fixture", "--admin", admin},
	} {
		if _, err := parseBootstrapArgs(args); err == nil {
			t.Fatal("invalid arguments accepted", args)
		}
	}
	if o, err := parseBootstrapArgs([]string{"admin", "namespace", "create", "--name", "fixture"}); err != nil || !o.Namespace {
		t.Fatal(o, err)
	}
}
