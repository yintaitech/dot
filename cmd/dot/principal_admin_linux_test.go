//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/store"
	"io"
	"strings"
	"testing"
)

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

func TestPrincipalListPaginationArgsAndWorstPage(t *testing.T) {
	p := "00000000-0000-4000-8000-000000000003"
	o, e := parsePrincipalArgs([]string{"admin", "principal", "list", "--limit", "17", "--after", p, "--format", "json"})
	if e != nil || o.Limit != 17 || o.After == nil {
		t.Fatal(o, e)
	}
	for _, a := range [][]string{{"admin", "principal", "list", "--limit", "0"}, {"admin", "principal", "list", "--limit", "4097"}, {"admin", "principal", "list", "--limit", "01"}, {"admin", "principal", "list", "--after", "invalid"}, {"admin", "principal", "create", "--name", "x", "--limit", "1"}, {"admin", "principal", "key", "list", "--after", p}} {
		if _, e := parsePrincipalArgs(a); e == nil {
			t.Fatal("invalid paging accepted", a)
		}
	}
	// Worst JSON escape expansion at exact limit: 6 bytes per label byte.
	// Include the actual machine envelope and a continuation UUID.
	labels := strings.Repeat("\x01", store.PrincipalNameMaxBytes)
	page := store.PrincipalPage{Principals: make([]store.PrincipalRecord, store.PrincipalMaxPage), NextAfter: p}
	for i := range page.Principals {
		page.Principals[i] = store.PrincipalRecord{PrincipalID: fmt.Sprintf("00000000-0000-4000-8000-%012x", i+1), Name: labels}
	}
	raw, e := json.Marshal(map[string]any{"schema": "dot-cli/1", "command": "admin principal list", "type": "complete", "status": "OK", "data": page})
	if e != nil || len(raw)+1 > maxLogJSON {
		t.Fatal("bounded worst page exceeds output cap", len(raw), e)
	}
}

type principalShortWriter struct{ max int }

func (w principalShortWriter) Write(p []byte) (int, error) {
	if len(p) > w.max {
		return w.max, nil
	}
	return len(p), nil
}

type principalFailedWriter struct{}

func (principalFailedWriter) Write([]byte) (int, error) { return 0, errors.New("output unavailable") }
func TestPrincipalHumanOutputFailure(t *testing.T) {
	p := store.PrincipalRecord{PrincipalID: "00000000-0000-4000-8000-000000000003", Name: "agent"}
	page := store.PrincipalPage{Principals: []store.PrincipalRecord{p}, NextAfter: p.PrincipalID}
	key := []hostconfig.PrincipalKey{{Principal: p.PrincipalID, Fingerprint: "SHA256:fixture", Algorithm: "ssh-ed25519"}}
	for _, data := range []any{p, page, key} {
		if n := writePrincipalOutput(principalFailedWriter{}, io.Discard, principalOptions{Format: "human"}, data, nil); n != 5 {
			t.Fatal("lost output reported success", n)
		}
	}
	var normal bytes.Buffer
	if n := writePrincipalOutput(&normal, io.Discard, principalOptions{Format: "human"}, page, nil); n != 0 {
		t.Fatal(n)
	}
	ix := strings.Index(normal.String(), "NEXT_AFTER ")
	if ix <= 0 {
		t.Fatal(normal.String())
	}
	if n := writePrincipalOutput(principalShortWriter{max: ix}, io.Discard, principalOptions{Format: "human"}, page, nil); n != 5 {
		t.Fatal("lost cursor reported success", n)
	}
	if n := writePrincipalOutput(io.Discard, principalFailedWriter{}, principalOptions{Format: "human"}, nil, store.ErrInvalidInput); n != 5 {
		t.Fatal("lost error output", n)
	}
}
