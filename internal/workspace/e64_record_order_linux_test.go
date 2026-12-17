//go:build linux

package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// recordCrashOracle independently replays successful filesystem operations.
// Before a directory barrier the old or replaced entry may be durable. An
// entry naming a newly written inode is safe only after its bytes are synced.
// After a success acknowledgment only the exact new selection is admissible.
func recordCrashOracle(events []string, acknowledged bool) bool {
	var written, bytesStable, visible, entryStable bool
	for _, event := range events {
		switch event {
		case "write":
			written = true
		case "file-sync":
			if !written {
				return false
			}
			bytesStable = true
		case "rename":
			visible = true
			if !bytesStable {
				return false
			}
		case "dir-sync":
			if !visible {
				return false
			}
			entryStable = true
		default:
			return false
		}
	}
	return !acknowledged || entryStable
}

func TestE64RecordPersistenceOrdering(t *testing.T) {
	if os.Getenv("DOT_E6_DURABILITY_RECOVERY") != "1" {
		t.Skip("explicit E6.4 software persistence acceptance")
	}
	for _, cut := range []string{"", "write", "file-sync", "rename", "dir-sync"} {
		name := cut
		if name == "" {
			name = "complete"
		}
		t.Run(name, func(t *testing.T) {
			dir, root := initRecordFaultFixture(t)
			d, err := LockRecords(dir, root.id, true)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			trace := []string{}
			err = d.replaceRecord([]byte("new"), func(n string, action func() error) error {
				if n == cut {
					return unix.EIO
				}
				if e := action(); e != nil {
					return e
				}
				trace = append(trace, n)
				return nil
			})
			if cut == "" && err != nil || cut != "" && !errors.Is(err, unix.EIO) {
				t.Fatal("unexpected publication outcome", err, trace)
			}
			if !recordCrashOracle(trace, err == nil) {
				t.Fatal("real publication violates durable dependency graph", trace)
			}
			for n := 0; n <= len(trace); n++ {
				if !recordCrashOracle(trace[:n], false) {
					t.Fatal("unsafe intermediate crash prefix", trace[:n])
				}
			}
			want := "old"
			if cut == "" || cut == "dir-sync" {
				want = "new"
			}
			if cut == "rename" || cut == "dir-sync" {
				if e := d.ReplaceRecord([]byte("unauthorized")); e == nil {
					t.Fatal("uncertain handle authorized publication")
				}
			}
			d.Close()
			// The real second process kill is distinct from the loss model.
			killRecordChild(t, dir, "recover", "file-sync", want)
			checkSelectedRecord(t, dir, root, want)
			raw, e := os.ReadFile(filepath.Join(dir, "state"))
			if e != nil {
				t.Fatal(e)
			}
			got, e := decodeRecord(raw)
			if e != nil || string(got) != want {
				t.Fatal("restarted selection differs from exact expected bytes", e)
			}
		})
	}
	for _, bad := range [][]string{
		{"write", "rename", "dir-sync"},
		{"write", "rename", "file-sync", "dir-sync"},
		{"write", "file-sync", "rename"},
		{"write", "file-sync", "dir-sync", "rename"},
	} {
		if recordCrashOracle(bad, true) {
			t.Fatal("negative control accepted", bad)
		}
	}
	t.Log("E6_W04_RECORD_ORDER real_steps=true allowed_loss_model=true omission_and_reversal_rejected=true second_fault=true")
}
