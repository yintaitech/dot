//go:build linux

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/yintaitech/dot/internal/wire"
)

func TestDetachedRecoveryGrammarAndOutput(t *testing.T) {
	original := "v1:11111111-1111-4111-8111-111111111111:22222222-2222-4222-8222-222222222222:" + strings.Repeat("a", 64)
	args := []string{"result", "--remote", "fixture", "--authority", original,
		"--repository", "00000000-0000-4000-8000-000000000001", "--strand", "00000000-0000-4000-8000-000000000002",
		"--owner", "00000000-0000-4000-8000-000000000003", "--request", "00000000-0000-4000-8000-000000000099", "--format", "json"}
	o, err := parseRecoveryArgs(args)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range [][]string{args[:len(args)-4], append(append([]string{}, args...), "--pending"), append(append([]string{}, args...), "--remote", "other")} {
		if _, err := parseRecoveryArgs(a); err == nil {
			t.Fatal("invalid recovery grammar", a)
		}
	}
	e := wire.RecoveryEnd{RecoveryRequest: o.Query, Serving: original, Status: "NOT_ACCEPTED", Reason: "RESOLVED"}
	var b bytes.Buffer
	if code := writeRecovery(&b, o, &e, ""); code != 0 ||
		!strings.Contains(b.String(), `"local_state":null`) || !strings.Contains(b.String(), `"input_digest":null`) ||
		strings.Contains(b.String(), `"accepted":`) {
		t.Fatal(code, b.String())
	}
	b.Reset()
	if code := writeRecovery(&b, o, nil, "AUTHORITY_UNVERIFIED"); code != 5 ||
		!strings.Contains(b.String(), `"authority_outcome":"UNKNOWN"`) {
		t.Fatal(code, b.String())
	}
}
