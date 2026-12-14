//go:build linux

package hostconfig

import (
	"strings"
	"testing"
)

func TestClientConfigStrict(t *testing.T) {
	raw := `{"version":"1","mode":"trusted-editor","uid":"1001","registry":"/var/lib/dot/client","device":"7","inode":"8","mount":"9","stage":"/var/lib/dot/stage","workspace_parent":"/srv/work","default_profile":"fixture"}`
	got, err := parseClient([]byte(raw))
	if err != nil || got.UID != 1001 || got.RegistryID.Inode != 8 {
		t.Fatal(got, err)
	}
	for _, bad := range []string{
		strings.Replace(raw, `"uid":"1001"`, `"uid":"1001","uid":"1002"`, 1),
		strings.Replace(raw, `"uid":"1001"`, `"uid":"0"`, 1),
		strings.Replace(raw, `"mode":"trusted-editor"`, `"mode":"agent"`, 1),
		strings.Replace(raw, "/var/lib/dot/client", "/srv/work/hidden", 1),
		strings.Replace(raw, `"default_profile":"fixture"`, `"default_profile":"../fixture"`, 1),
		raw + "{}",
	} {
		if _, err := parseClient([]byte(bad)); err == nil {
			t.Fatal("unsafe config accepted", bad)
		}
	}
}
