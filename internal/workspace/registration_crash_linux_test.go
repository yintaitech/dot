//go:build linux

package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

type rootCrashInput struct {
	Host      CheckoutHost
	Selection CheckoutSelection
	Cut       int
}

func TestRootRegistrationCrashChild(t *testing.T) {
	raw := os.Getenv("DOT_TEST_ROOT_REGISTRATION_CRASH")
	if raw == "" {
		return
	}
	var q rootCrashInput
	if err := json.Unmarshal([]byte(raw), &q); err != nil {
		t.Fatal(err)
	}
	h := q.Host
	d, err := LockRecords(h.RegistryPath, h.RegistryID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	binding, err := h.Profile.Binding()
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	d.replaceStep = func(name string, action func() error) error {
		if err := action(); err != nil {
			return err
		}
		if name == "rename" {
			count++
			if count == q.Cut {
				if err := unix.Kill(os.Getpid(), unix.SIGKILL); err != nil {
					return err
				}
				t.Fatal("SIGKILL did not terminate child")
			}
		}
		return nil
	}
	live, err := openCheckoutRoot(d, h, q.Selection, binding)
	if live != nil {
		live.Close()
	}
	t.Fatal("registration crash boundary not reached", count, err)
}

func TestRootRegistrationPublicationCrash(t *testing.T) {
	for _, cut := range []int{1, 2, 3, 4} {
		t.Run(strconv.Itoa(cut), func(t *testing.T) {
			h, q, _, data := checkoutHostFixture(t)
			parentPath, parent := fixtureRoot(t)
			h.WorkspaceParent, h.WorkspaceParentID = parentPath, parent.id
			q.Root = filepath.Join(parentPath, "new-root")
			raw, err := json.Marshal(rootCrashInput{Host: h, Selection: q, Cut: cut})
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestRootRegistrationCrashChild$")
			cmd.Env = append(os.Environ(), "DOT_TEST_ROOT_REGISTRATION_CRASH="+string(raw))
			output, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				t.Fatalf("expected killed child: %v: %s", err, output)
			}
			status, ok := exit.Sys().(syscall.WaitStatus)
			if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
				t.Fatalf("unexpected child status: %v: %s", exit, output)
			}
			d, err := LockRecords(h.RegistryPath, h.RegistryID, true)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			r, _, err := loadRegistry(d)
			if err != nil {
				t.Fatal(err)
			}
			var reserved string
			if cut <= 2 {
				if r.Creating == nil || len(r.Entries) != 0 || r.Creating.Path != q.Root ||
					(r.Creating.Staged != nil) != (cut == 2) {
					t.Fatal("wrong root reservation", r)
				}
				reserved = r.Creating.Workspace
				if _, err := os.Stat(q.Root); !os.IsNotExist(err) {
					t.Fatal("premature live root", err)
				}
			} else {
				if r.Creating != nil || len(r.Entries) != 1 ||
					(r.Entries[0].Slot != nil) != (cut == 4) {
					t.Fatal("wrong registry publication", r)
				}
				reserved = r.Entries[0].Workspace
				names, err := os.ReadDir(q.Root)
				if err != nil || len(names) != 0 {
					t.Fatal("premature live materialization", names, err)
				}
			}
			d.Close()
			calls := 0
			fetch := func(_ context.Context, _ sshtransport.Profile, _ string, req wire.SnapshotRequest, _ string) (wire.SnapshotData, error) {
				calls++
				if req.RepositoryID != q.Repository || req.StrandID != q.Strand || req.RevisionID != q.Revision {
					t.Fatal("changed remote association", req)
				}
				return data, nil
			}
			got, err := checkoutInitial(context.Background(), h, q, fetch, -1)
			if err != nil || got.Workspace != reserved || got.Revision != q.Revision || calls != 1 {
				t.Fatal("did not recover exact reservation", got, err, calls)
			}
			b, err := os.ReadFile(filepath.Join(q.Root, "nested/fact"))
			if err != nil || string(b) != "verified bytes" {
				t.Fatal("wrong target bytes", b, err)
			}
			t.Logf("ROOT_REGISTRATION_CRASH publication=%d recovered", cut)
		})
	}
}
