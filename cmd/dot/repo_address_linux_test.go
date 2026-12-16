//go:build linux

package main

import "testing"

func TestRepositoryAddress(t *testing.T) {
	for _, tc := range []struct {
		address, endpoint, repo string
		valid                   bool
	}{
		{"dot@host:yintaitech/customers.dot", "dot@host", "yintaitech/customers", true},
		{"dot@host:yintaitech.dot", "", "", false},
		{"dotfixture@127.0.0.1:fixture/customer-data.dot", "dotfixture@127.0.0.1", "fixture/customer-data", true},
		{"production:customers", "", "", false},
		{"dot@host:yintaitech", "", "", false},
		{"dot@host:yintaitech.git", "", "", false},
		{"dot@host:../customers.dot", "", "", false},
		{"dot@host:.dot", "", "", false},
		{"dot@host:a/b/c.dot", "", "", false},
		{"dot@host:customers.dot/other", "", "", false},
		{"dot@@host:customers.dot", "", "", false},
	} {
		endpoint, repo, err := repositoryAddress(tc.address)
		if (err == nil) != tc.valid || tc.valid && (endpoint != tc.endpoint || repo != tc.repo) {
			t.Errorf("%q: %q %q %v", tc.address, endpoint, repo, err)
		}
	}
}

func TestInvalidPositionalEnvelope(t *testing.T) {
	args := []string{"--format", "jsonl", "log", "--remote", "fixture", "--limit"}
	if _, e := positionalDirectory(args); e == nil {
		t.Fatal("missing limit was accepted")
	}
	format, env := invalidArgEnvelope(args)
	if format != "jsonl" || env["command"] != "log" || env["status"] != "INVALID_INPUT" || env["data"] != nil {
		t.Fatal(format, env)
	}
}
