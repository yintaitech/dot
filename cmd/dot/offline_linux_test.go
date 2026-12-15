//go:build linux

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/yintaitech/dot/internal/hostconfig"
)

func TestOfflineVerifyGrammarAndClaims(t *testing.T) {
	if f, err := parseOfflineArgs([]string{"verify", "--authority", "--format", "json"}); err != nil || f != "json" {
		t.Fatal(f, err)
	}
	for _, a := range [][]string{{"verify", "--authority", "--remote", "x"}, {"verify", "--authority", "--repository", "x"}, {"verify", "--authority", "--database-url", "x"}} {
		if _, err := parseOfflineArgs(a); err == nil {
			t.Fatal("invalid offline grammar", a)
		}
	}
	var b bytes.Buffer
	c := hostconfig.OfflineConfig{AuthorityID: "a", ActivationID: "b", Evidence: "test", DatabaseURL: "private"}
	if code := writeOfflineResult(&b, "json", "OK", 0, c); code != 0 ||
		!strings.Contains(b.String(), `"continuity_verified":false`) || !strings.Contains(b.String(), `"external_fencing_verified":false`) ||
		strings.Contains(b.String(), "private") {
		t.Fatal(code, b.String())
	}
}
