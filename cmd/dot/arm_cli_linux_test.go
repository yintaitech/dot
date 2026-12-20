//go:build linux

package main

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestARMCLIExactSelection(t *testing.T) {
	cases := [][]string{
		{"repository", "catalog", "--remote", "profile", "--name", "ns/repo"},
		{"repository", "catalog", "--remote", "profile", "--name", "ns/repo", "--features", "commit_metadata"},
		{"remote", "status", "--remote", "profile", "--features", "commit_metadata"},
		{"admin", "authority", "list", "--format", "jsonl"},
		{"admin", "repository", "list", "--remote", "admin", "--namespace", "ns"},
		{"remote", "status", "--remote", "profile", "--format", "json"},
	}
	for _, a := range cases {
		n := armRoute(a)
		if n == 0 {
			t.Fatalf("no ARM route for %v", a)
		}
		if _, e := parseARMOptions(a, n); e != nil {
			t.Fatalf("%v rejected: %v", a, e)
		}
	}
	a := []string{"repository", "catalog", "--remote", "dot@host", "--format", "json"}
	o, e := parseARMOptions(a, 2)
	if e == nil || o.format != "json" {
		t.Fatal("invalid selector or machine format")
	}
}

type armBrokenOutput struct{}

func (armBrokenOutput) Write([]byte) (int, error) { return 0, errors.New("output unavailable") }
func TestARMNoDeliverySuccessOnBrokenOutput(t *testing.T) {
	e := armEnvelope{Status: "OK", Outcome: "ACCEPTED", Data: map[string]string{"id": "id"}}
	for _, format := range []string{"json", "jsonl", "human"} {
		o := armOptions{format: format, command: "admin namespace create"}
		if got := writeARMOutput(armBrokenOutput{}, io.Discard, o, e, []any{"id"}, nil); got != 5 {
			t.Fatalf("%s returned %d", format, got)
		}
	}
	var b bytes.Buffer
	o := armOptions{format: "jsonl", command: "remote status"}
	if got := writeARMOutput(&b, io.Discard, o, armEnvelope{Status: "UNKNOWN"}, nil, nil); got != 5 || strings.Contains(b.String(), `"type":"complete"`) {
		t.Fatal("failure reported as complete")
	}
}

func TestARMReviewedFailureExitCodes(t *testing.T) {
	for status, want := range map[string]int{"CONFLICT": 4, "UNKNOWN": 5, "INTEGRITY_ERROR": 6, "RETRYABLE": 8} {
		if got := armStatusCode(status); got != want {
			t.Fatalf("%s returned %d", status, got)
		}
	}
}

func TestARMPrincipalExplicitRemoteOnly(t *testing.T) {
	a := []string{"admin", "principal", "create", "--remote", "production-admin", "--name", "Sales"}
	if armRoute(a) != 3 {
		t.Fatal("explicit remote Principal create was not routed")
	}
	if _, e := parseARMOptions(a, 3); e != nil {
		t.Fatal(e)
	}
	if armRoute([]string{"admin", "principal", "create", "--name", "Sales"}) != 0 {
		t.Fatal("local Principal path was shadowed")
	}
	if armRoute([]string{"admin", "principal", "key", "add", "--principal", "11111111-1111-4111-8111-111111111111", "--key-file", "./local.pub"}) != 0 {
		t.Fatal("host-local key add was shadowed")
	}
	for _, op := range []string{"add", "list", "revoke"} {
		withRemote := []string{"admin", "principal", "key", op, "--remote", "production-admin"}
		if armRoute(withRemote) != 4 {
			t.Fatalf("explicit remote %s was not routed", op)
		}
		if _, e := parseARMOptions(withRemote, 4); e == nil {
			t.Fatalf("remote %s accepted missing target", op)
		}
		complete := append(withRemote, "--principal", "11111111-1111-4111-8111-111111111111")
		if op == "add" {
			complete = append(complete, "--key-file", "./local.pub")
		}
		if op == "revoke" {
			complete = append(complete, "--fingerprint", "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
		}
		if _, e := parseARMOptions(complete, 4); e != nil {
			t.Fatalf("valid remote %s: %v", op, e)
		}
	}
	a = []string{"admin", "principal", "list", "--remote", "production-admin", "--limit", "4097", "--format", "json"}
	o, e := parseARMOptions(a, 3)
	if e == nil || o.format != "json" {
		t.Fatal("invalid page limit did not preserve machine format")
	}
}

func TestCatalogMetadataFeatureSelection(t *testing.T) {
	base := []string{"repository", "catalog", "--remote", "profile", "--name", "ns/repo"}
	for _, feature := range []string{"unknown", "principal_retirement"} {
		if _, err := parseARMOptions(append(append([]string{}, base...), "--features", feature), 2); err == nil {
			t.Fatal("accepted invalid catalog feature", feature)
		}
	}
	o, err := parseARMOptions(base, 2)
	if err != nil || o.features != "" {
		t.Fatal("legacy command no longer defaults to the legacy query", o, err)
	}
}
