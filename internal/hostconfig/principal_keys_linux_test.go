//go:build linux

package hostconfig

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"testing"
)

const p1 = "00000000-0000-4000-8000-000000000003"
const p2 = "00000000-0000-4000-8000-000000000004"

func syntheticPublicKey(x byte) []byte {
	b := make([]byte, 51)
	binary.BigEndian.PutUint32(b[:4], 11)
	copy(b[4:15], "ssh-ed25519")
	binary.BigEndian.PutUint32(b[15:19], 32)
	copy(b[19:], bytes.Repeat([]byte{x}, 32))
	return []byte("ssh-ed25519 " + base64.StdEncoding.EncodeToString(b) + " test-comment\n")
}
func TestPrincipalKeyMutation(t *testing.T) {
	k, e := ParsePrincipalPublicKey(syntheticPublicKey(11))
	if e != nil || !ValidKeyFingerprint(k.Fingerprint) {
		t.Fatal(k, e)
	}
	k2, e := ParsePrincipalPublicKey(syntheticPublicKey(12))
	if e != nil {
		t.Fatal(e)
	}
	for _, raw := range [][]byte{[]byte("ssh-rsa bad"), []byte("command=\"bad\" " + string(syntheticPublicKey(11))), append(syntheticPublicKey(11), syntheticPublicKey(12)...), []byte("-----BEGIN OPENSSH PRIVATE KEY-----")} {
		if _, err := ParsePrincipalPublicKey(raw); !errors.Is(err, ErrKeyInput) {
			t.Fatal("invalid key accepted", err)
		}
	}
	raw := []byte("# managed fixture\n")
	one, keys, e := editAuthorizedKeys(raw, "add", p1, k, "")
	if e != nil || len(keys) != 1 || !bytes.Contains(one, []byte(forcedKeyPrefix+p1+`" ssh-ed25519 `)) {
		t.Fatal(e)
	}
	same, _, e := editAuthorizedKeys(one, "add", p1, k, "")
	if e != nil || !bytes.Equal(same, one) {
		t.Fatal(e)
	}
	if _, _, e = editAuthorizedKeys(one, "add", p2, k, ""); !errors.Is(e, ErrKeyConflict) {
		t.Fatal(e)
	}
	if _, _, e = editAuthorizedKeys(one, "revoke", p2, PrincipalKey{}, k.Fingerprint); !errors.Is(e, ErrKeyMissing) {
		t.Fatal(e)
	}
	two, _, e := editAuthorizedKeys(one, "add", p1, k2, "")
	if e != nil {
		t.Fatal(e)
	}
	_, keys, e = editAuthorizedKeys(two, "list", p1, PrincipalKey{}, "")
	if e != nil || len(keys) != 2 {
		t.Fatal(keys, e)
	}
	remaining, _, e := editAuthorizedKeys(two, "revoke", p1, PrincipalKey{}, k.Fingerprint)
	if e != nil || bytes.Contains(remaining, []byte(k.blob)) || !bytes.Contains(remaining, []byte(k2.blob)) || !bytes.HasPrefix(remaining, raw) {
		t.Fatal(e)
	}
	for _, bad := range [][]byte{syntheticPublicKey(11), append(bytes.Clone(one), one[len(raw):]...), bytes.TrimSuffix(one, []byte("\n")), []byte("from=\"any\" " + string(syntheticPublicKey(11)))} {
		if _, _, e = editAuthorizedKeys(bad, "add", p1, k2, ""); !errors.Is(e, ErrConfig) {
			t.Fatal("unsafe preexisting file accepted", e)
		}
	}
}
