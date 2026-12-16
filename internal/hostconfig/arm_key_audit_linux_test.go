//go:build linux

package hostconfig

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestARMKeyAuditRequiresCanonicalCompletedPairs(t *testing.T) {
	r := armAuditRecord{Attempt: "11111111-1111-4111-8111-111111111111", Actor: "22222222-2222-4222-8222-222222222222", Target: "33333333-3333-4333-8333-333333333333", UTC: "2026-01-01T00:00:00Z", Operation: "list", Disposition: "ADMITTED"}
	line := func(r armAuditRecord) string {
		b, e := json.Marshal(r)
		if e != nil {
			t.Fatal(e)
		}
		return string(b) + "\n"
	}
	admitted := line(r)
	r.Disposition = "OK"
	terminal := line(r)
	for _, valid := range []string{"", admitted + terminal, strings.Repeat(admitted+terminal, 10)} {
		if e := validateARMAudit(strings.NewReader(valid)); e != nil {
			t.Fatalf("valid pair: %v", e)
		}
	}
	r.Target = r.Actor
	for _, invalid := range []string{admitted, terminal, admitted + line(r), admitted + strings.TrimSuffix(terminal, "\n"), admitted + strings.Replace(terminal, `"disposition":"OK"`, `"disposition":"OK","disposition":"OK"`, 1), strings.Repeat("x", armAuditRecordLimit) + "\n"} {
		if e := validateARMAudit(bytes.NewBufferString(invalid)); e == nil {
			t.Fatal("accepted unresolved or unbound audit tail")
		}
	}
}
