//go:build linux

package hostconfig

import (
	"errors"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

const sample = `{"enabled":true,"authority_id":"11111111-1111-4111-8111-111111111111","activation_id":"22222222-2222-4222-8222-222222222222","host_key_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","runtime_uid":1234,"database_url":"postgresql://fixture:synthetic@db.example.invalid:5432/dot?sslmode=verify-full&sslrootcert=/etc/dot/rds-ca.pem"}`

func TestConfigStrict(t *testing.T) {
	c, err := parse([]byte(sample))
	if err != nil || c.RuntimeUID != 1234 {
		t.Fatal("valid config rejected", err)
	}
	for _, p := range []string{
		strings.Replace(sample, `"enabled":true`, `"enabled":false`, 1),
		strings.Replace(sample, `"enabled":true`, `"enabled":true,"enabled":true`, 1),
		strings.Replace(sample, `"runtime_uid":1234`, `"runtime_uid":0`, 1),
		strings.Replace(sample, `"runtime_uid":1234`, `"runtime_uid":null`, 1),
		strings.Replace(sample, `"runtime_uid":1234`, `"runtime_uid":4294967296`, 1),
		strings.Replace(sample, "verify-full", "require", 1),
		strings.Replace(sample, "verify-full", "verify-full&sslmode=disable", 1),
		strings.Replace(sample, "/etc/dot/rds-ca.pem", "/tmp/ca.pem", 1),
		strings.Replace(sample, "fixture:synthetic@", "fixture@", 1),
		strings.Replace(sample, "db.example.invalid", "a.example,b.example", 1),
		strings.TrimSuffix(sample, "}") + `,"unknown":1}`,
		sample + "{}",
	} {
		if _, err = parse([]byte(p)); !errors.Is(err, ErrConfig) {
			t.Fatal("invalid config accepted")
		}
	}
}

func TestForcedIdentity(t *testing.T) {
	c, err := parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	p := "33333333-3333-4333-8333-333333333333"
	args := []string{"--principal", p}
	id, err := c.ForcedIdentity(args, RemoteCommand, 1234)
	if err != nil || id.PrincipalID != p || id.AuthorityID != c.AuthorityID || id.ActivationID != c.ActivationID {
		t.Fatal(id, err)
	}
	for _, tc := range []struct {
		args     []string
		original string
		uid      uint32
	}{
		{args, "sh", 1234},
		{args, RemoteCommand + " --principal " + p, 1234},
		{args, RemoteCommand, 0},
		{args, RemoteCommand, 1235},
		{[]string{"--principal", "bad"}, RemoteCommand, 1234},
		{[]string{"--principal", p, "extra"}, RemoteCommand, 1234},
	} {
		if _, err := c.ForcedIdentity(tc.args, tc.original, tc.uid); !errors.Is(err, ErrConfig) {
			t.Fatal("invalid forced command accepted")
		}
	}
}

func TestRootFileChecks(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root-owned disposable fixture requires root")
	}
	dir := t.TempDir()
	d, err := unix.Open(dir, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(d)
	p := dir + "/config"
	if err = os.WriteFile(p, []byte(sample), 0640); err != nil {
		t.Fatal(err)
	}
	f, err := openRootFile(d, "config", 0137)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err = os.Chmod(p, 0660); err != nil {
		t.Fatal(err)
	}
	if _, err = openRootFile(d, "config", 0137); !errors.Is(err, ErrConfig) {
		t.Fatal("writable config accepted")
	}
	if err = os.Symlink(p, dir+"/link"); err != nil {
		t.Fatal(err)
	}
	if _, err = openRootFile(d, "link", 0137); !errors.Is(err, ErrConfig) {
		t.Fatal("symlink accepted")
	}
	if err = unix.Mkfifo(dir+"/fifo", 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = openRootFile(d, "fifo", 0137); !errors.Is(err, ErrConfig) {
		t.Fatal("nonregular config accepted")
	}
}
