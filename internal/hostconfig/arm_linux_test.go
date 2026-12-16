//go:build linux

package hostconfig

import (
	"bytes"
	"errors"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestARMBindingStrictWitness(t *testing.T) {
	raw := []byte(`{"version":"1","authority_id":"11111111-1111-4111-8111-111111111111","activation_id":"22222222-2222-4222-8222-222222222222","host":"pg","port":"5432","database":"test","system_identifier":"7654650123400000000","database_oid":"1234"}`)
	if b, e := parseARMBinding(raw); e != nil || b.Port != 5432 || b.OID != 1234 {
		t.Fatalf("%+v %v", b, e)
	}
	for _, mut := range [][]byte{
		bytes.ReplaceAll(raw, []byte(`"pg"`), []byte(`"pG"`)),
		bytes.ReplaceAll(raw, []byte(`"1234"`), []byte(`"01234"`)),
		bytes.ReplaceAll(raw, []byte(`"5432"`), []byte(`"5432","port":"5432"`)),
		bytes.ReplaceAll(raw, []byte(`"pg"`), []byte(`"pg,elsewhere"`)),
		append(append([]byte{}, raw...), raw...),
	} {
		if _, e := parseARMBinding(mut); e == nil {
			t.Fatal("invalid witness accepted")
		}
	}
}

func TestARMGuardRealFileContention(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("trusted fixture requires root-owned file")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, managementLock), nil, 0644); err != nil {
		t.Fatal(err)
	}
	d, e := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer unix.Close(d)
	lock, e := lockManagementAt(d, true, true)
	if e != nil {
		t.Fatal(e)
	}
	defer lock.Close()
	start := time.Now()
	if f, e := lockManagementAt(d, false, true); !errors.Is(e, ErrManagementBusy) {
		if f != nil {
			f.Close()
		}
		t.Fatalf("guard admitted during exclusive lock: %v", e)
	}
	if time.Since(start) < 150*time.Millisecond {
		t.Fatal("guard did not wait within its bound")
	}
	if e = lock.Close(); e != nil {
		t.Fatal(e)
	}
	f, e := lockManagementAt(d, false, true)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
}
