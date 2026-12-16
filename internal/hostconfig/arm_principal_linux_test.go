//go:build linux

package hostconfig

import (
	"bytes"
	"testing"
)

func TestARMPrincipalFeatureExactGate(t *testing.T) {
	a, b := "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	raw := []byte(`{"version":"1","authority_id":"11111111-1111-4111-8111-111111111111","activation_id":"22222222-2222-4222-8222-222222222222","principal_management":true,"ordinary_key_management":false}`)
	if !parseARMPrincipalGate(raw, a, b) {
		t.Fatal("principal-only fixture rejected")
	}
	if parseARMPrincipalGate(raw, a, a) {
		t.Fatal("mismatched activation accepted")
	}
	for _, invalid := range [][]byte{
		nil, append(bytes.Clone(raw), []byte(` {}`)...),
		bytes.ReplaceAll(raw, []byte(`"principal_management":true`), []byte(`"principal_management":false`)),
		bytes.ReplaceAll(raw, []byte(`"principal_management":true`), []byte(`"principal_management":null`)),
		bytes.ReplaceAll(raw, []byte(`"principal_management":true`), []byte(`"principal_management":false,"principal_management":true`)),
		bytes.ReplaceAll(raw, []byte(`"ordinary_key_management":false`), []byte(`"ordinary_key_management":true`)),
		bytes.ReplaceAll(raw, []byte(`"ordinary_key_management":false`), []byte(`"ordinary_key_management":false,"path":"/tmp/helper"`)),
	} {
		if parseARMPrincipalGate(invalid, a, b) {
			t.Fatalf("invalid or disabled gate: %s", invalid)
		}
	}
}
