//go:build linux

package hostconfig

import (
	"strings"
	"testing"
)

func TestOfflineConfigRequiresDisabledMatchingAuthority(t *testing.T) {
	disabled := strings.Replace(sample, `"enabled":true`, `"enabled":false`, 1)
	if _, err := parse([]byte(disabled)); err == nil {
		t.Fatal("disabled runtime accepted")
	}
	if _, err := parseAuthority([]byte(sample), false); err == nil {
		t.Fatal("enabled offline accepted")
	}
	a, err := parseAuthority([]byte(disabled), false)
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"version":"1","authority_id":"11111111-1111-4111-8111-111111111111","activation_id":"22222222-2222-4222-8222-222222222222","database_url":"postgresql://verify:synthetic@db.example.invalid:5432/dot?sslmode=verify-full&sslrootcert=/etc/dot/rds-ca.pem","maintenance_evidence":"fixture-fence"}`
	got, err := parseOffline([]byte(raw), a)
	if err != nil || got.RuntimeLogin != "fixture" || got.Evidence != "fixture-fence" {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(raw, "verify:synthetic", "fixture:synthetic", 1),
		strings.Replace(raw, "db.example.invalid", "other.example.invalid", 1),
		strings.Replace(raw, ":5432/dot?", ":5432/other?", 1),
		strings.Replace(raw, "fixture-fence", "", 1),
		strings.Replace(raw, "22222222-2222-4222-8222-222222222222", "33333333-3333-4333-8333-333333333333", 1),
		strings.Replace(raw, "verify-full", "require", 1),
		raw + "{}",
	} {
		if _, err := parseOffline([]byte(bad), a); err == nil {
			t.Fatal("invalid maintenance config accepted")
		}
	}
}
