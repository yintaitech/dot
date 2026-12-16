//go:build linux

package hostconfig

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"github.com/yintaitech/dot/internal/history"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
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
	if _, _, e = editAuthorizedKeys(one, "revoke", p2, PrincipalKey{}, k.Fingerprint); !errors.Is(e, ErrKeyConflict) {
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

func TestPrincipalKeyRevokeDurabilityRecovery(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("disposable root-owned file fixture")
	}
	path := t.TempDir()
	k, e := ParsePrincipalPublicKey(syntheticPublicKey(21))
	if e != nil {
		t.Fatal(e)
	}
	other, e := ParsePrincipalPublicKey(syntheticPublicKey(22))
	if e != nil {
		t.Fatal(e)
	}
	raw, _, e := editAuthorizedKeys([]byte("# retained comment\n"), "add", p1, k, "")
	if e != nil {
		t.Fatal(e)
	}
	raw, _, e = editAuthorizedKeys(raw, "add", p2, other, "")
	if e != nil {
		t.Fatal(e)
	}
	target := filepath.Join(path, authorizedKeysName)
	if e = os.WriteFile(target, raw, 0644); e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(target, 0644); e != nil {
		t.Fatal(e)
	}
	dir, e := unix.Open(path, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer unix.Close(dir)
	want, _, e := editAuthorizedKeys(raw, "revoke", p1, PrincipalKey{}, k.Fingerprint)
	if e != nil {
		t.Fatal(e)
	}
	calls := 0
	failSync := func(_ int) error {
		calls++
		disk, err := os.ReadFile(target)
		if err != nil || !bytes.Equal(disk, want) {
			t.Fatal("fault did not occur after actual rename", err)
		}
		return unix.EIO
	}
	if _, e = managePrincipalKeysWithSync(dir, "revoke", p1, PrincipalKey{}, k.Fingerprint, failSync); !errors.Is(e, ErrKeyUncertain) || calls != 1 {
		t.Fatal(e, calls)
	}
	// A failed durability barrier on an already absent binding is still uncertain.
	if _, e = managePrincipalKeysWithSync(dir, "revoke", p1, PrincipalKey{}, k.Fingerprint, failSync); !errors.Is(e, ErrKeyUncertain) || calls != 2 {
		t.Fatal(e, calls)
	}
	keys, e := managePrincipalKeysWithSync(dir, "revoke", p1, PrincipalKey{}, k.Fingerprint, func(fd int) error { calls++; return unix.Fsync(fd) })
	if e != nil || calls != 3 || len(keys) != 1 || keys[0].Principal != p1 || keys[0].Fingerprint != k.Fingerprint {
		t.Fatal(keys, e, calls)
	}
	disk, e := os.ReadFile(target)
	if e != nil || !bytes.Equal(disk, want) {
		t.Fatal("recovery changed unrelated bytes", e)
	}
	// Reassignment after the first uncertain revoke is not permission to
	// remove another Principal's active binding on retry.
	if _, e = managePrincipalKeysAt(dir, "add", p1, k, ""); e != nil {
		t.Fatal(e)
	}
	if _, e = managePrincipalKeysWithSync(dir, "revoke", p1, PrincipalKey{}, k.Fingerprint, failSync); !errors.Is(e, ErrKeyUncertain) {
		t.Fatal(e)
	}
	if _, e = managePrincipalKeysAt(dir, "add", p2, k, ""); e != nil {
		t.Fatal(e)
	}
	reassigned, _ := os.ReadFile(target)
	if _, e = managePrincipalKeysWithSync(dir, "revoke", p1, PrincipalKey{}, k.Fingerprint, func(int) error { t.Fatal("wrong binding reached fsync"); return nil }); !errors.Is(e, ErrKeyConflict) {
		t.Fatal(e)
	}
	disk, e = os.ReadFile(target)
	if e != nil || !bytes.Equal(disk, reassigned) {
		t.Fatal("wrong binding altered file", e)
	}
}

func TestPrincipalOrdinaryKeyCapHistoricAndIndependent(t *testing.T) {
	key := func(n byte) PrincipalKey {
		t.Helper()
		k, e := ParsePrincipalPublicKey(syntheticPublicKey(n))
		if e != nil {
			t.Fatal(e)
		}
		return k
	}
	// Model a historic registry on disk without calling the new creation cap.
	var historic bytes.Buffer
	for n := byte(1); n <= 101; n++ {
		k := key(n)
		historic.WriteString(forcedKeyPrefix + p1 + `" ssh-ed25519 ` + k.blob + "\n")
	}
	raw := historic.Bytes()
	_, legacy, e := editAuthorizedKeys(raw, "list", p1, PrincipalKey{}, "")
	if e != nil || len(legacy) != 101 {
		t.Fatal(len(legacy), e)
	}
	equal, _, e := editAuthorizedKeys(raw, "add", p1, key(101), "")
	if e != nil || !bytes.Equal(raw, equal) {
		t.Fatal("legacy exact repeat", e)
	}
	if _, _, e = editAuthorizedKeys(raw, "add", p1, key(102), ""); !errors.Is(e, history.ErrLimit) {
		t.Fatal("legacy growth", e)
	}
	if _, _, e = editAuthorizedKeys(raw, "add", p2, key(101), ""); !errors.Is(e, ErrKeyConflict) {
		t.Fatal("cross identity collision", e)
	}
	withOther, _, e := editAuthorizedKeys(raw, "add", p2, key(103), "")
	if e != nil || !bytes.HasPrefix(withOther, raw) {
		t.Fatal("independent capacity", e)
	}
	at100, _, e := editAuthorizedKeys(withOther, "revoke", p1, PrincipalKey{}, key(101).Fingerprint)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = editAuthorizedKeys(at100, "add", p1, key(102), ""); !errors.Is(e, history.ErrLimit) {
		t.Fatal("at cap", e)
	}
	at99, _, e := editAuthorizedKeys(at100, "revoke", p1, PrincipalKey{}, key(100).Fingerprint)
	if e != nil {
		t.Fatal(e)
	}
	filled, _, e := editAuthorizedKeys(at99, "add", p1, key(102), "")
	if e != nil {
		t.Fatal("99 to 100", e)
	}
	_, scoped, e := editAuthorizedKeys(filled, "list", p1, PrincipalKey{}, "")
	if e != nil || len(scoped) != 100 {
		t.Fatal(len(scoped), e)
	}
}
