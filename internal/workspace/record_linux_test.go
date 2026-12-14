//go:build linux

package workspace

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRecordEnvelope(t *testing.T) {
	payload := []byte(`{"version":1}`)
	raw, err := encodeRecord(payload)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeRecord(raw)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatal(got, err)
	}
	for _, offset := range []int{0, 8, 40} {
		bad := bytes.Clone(raw)
		bad[offset] ^= 1
		if _, err := decodeRecord(bad); err == nil {
			t.Fatal("corrupt record accepted", offset)
		}
	}
	if _, err := decodeRecord(raw[:len(raw)-1]); err == nil {
		t.Fatal("truncated record accepted")
	}
}

func TestRecordReplacement(t *testing.T) {
	dir, root := fixtureRoot(t)
	old := []byte("old")
	raw, err := encodeRecord(old)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"lock": nil, "state": raw} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	shared, err := LockRecords(dir, root.id, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := shared.ReplaceRecord([]byte("new")); err == nil {
		t.Fatal("shared lock authorized replacement")
	}
	if other, err := LockRecords(dir, root.id, true); err == nil {
		other.Close()
		t.Fatal("exclusive lock acquired while shared lock held")
	}
	shared.Close()
	exclusive, err := LockRecords(dir, root.id, true)
	if err != nil {
		t.Fatal(err)
	}
	defer exclusive.Close()
	if err := exclusive.ReplaceRecord([]byte("new")); err != nil {
		t.Fatal(err)
	}
	got, err := exclusive.ReadRecord()
	if err != nil || !bytes.Equal(got, []byte("new")) {
		t.Fatal(got, err)
	}
	exclusive.Close()
	reopened, err := LockRecords(dir, root.id, true)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err = reopened.ReadRecord()
	if err != nil || !bytes.Equal(got, []byte("new")) {
		t.Fatal(got, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state"), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := reopened.ReplaceRecord(old); err == nil {
		t.Fatal("corrupt state silently replaced")
	}
	got, err = os.ReadFile(filepath.Join(dir, "state"))
	if err != nil || !bytes.Equal(got, []byte("corrupt")) {
		t.Fatal("corrupt evidence not preserved", got, err)
	}
}

func TestSyncSelectedRecord(t *testing.T) {
	dir, root := fixtureRoot(t)
	payload := []byte("selected")
	raw, err := encodeRecord(payload)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"lock": nil, "state": raw} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	shared, err := LockRecords(dir, root.id, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := shared.syncSelectedRecord(payload); err == nil {
		t.Fatal("shared lock authorized sync")
	}
	shared.Close()
	exclusive, err := LockRecords(dir, root.id, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := exclusive.syncSelectedRecord(payload); err != nil {
		t.Fatal(err)
	}
	if err := exclusive.syncSelectedRecord([]byte("wrong")); err == nil {
		t.Fatal("wrong selected state accepted")
	}
	if err := exclusive.ReplaceRecord(payload); err == nil {
		t.Fatal("failed barrier did not poison handle")
	}
	exclusive.Close()
	reopened, err := LockRecords(dir, root.id, true)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.syncSelectedRecord(payload); err != nil {
		t.Fatal(err)
	}
}
