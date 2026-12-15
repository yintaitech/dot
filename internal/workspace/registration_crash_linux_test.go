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
	d, err := openRegistryV2(context.Background(), h.RegistryPath, h.RegistryID)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	binding, err := h.Profile.Binding()
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	d.step = func(name string) {
		count++
		if count == q.Cut {
			if err := unix.Kill(os.Getpid(), unix.SIGKILL); err != nil {
				t.Fatal(err)
			}
			t.Fatal("SIGKILL did not terminate child", name)
		}
	}
	live, err := openV2CheckoutRoot(context.Background(), d, h, q.Selection, binding)
	if live != nil {
		live.Close()
	}
	t.Fatal("registration crash boundary not reached", count, err)
}

func TestRootRegistrationPublicationCrash(t *testing.T) {
	for _, cut := range []int{1, 2, 3, 4, 5} {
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
			d, err := openRegistryV2(context.Background(), h.RegistryPath, h.RegistryID)
			if err != nil {
				t.Fatal(err)
			}
			claim, err := d.db.Claim(context.Background(), q.Root)
			if err != nil {
				t.Fatal(err)
			}
			reserved, err := v2AttemptText(claim.Workspace)
			if err != nil {
				t.Fatal(err)
			}
			if cut <= 3 {
				r, err := decodeV2Creation(claim)
				if err != nil || r.Path != q.Root || (r.Staged != nil) != (cut >= 2) {
					t.Fatal("wrong root reservation", r, err)
				}
				if cut <= 2 {
					if _, err = os.Stat(q.Root); !os.IsNotExist(err) {
						t.Fatal("premature live root", err)
					}
				}
			} else {
				r, err := decodeV2Registration(claim)
				if err != nil || (r.Slot != nil) != (cut == 5) {
					t.Fatal("wrong registry publication", r, err)
				}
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
			// The first three cuts retain CREATING, the latter two have
			// INITIALIZING/REGISTERED without a protected download target.
			// Wrong explicit Revision and HEAD must both fail before fetch.
			for _, wrongPin := range []string{testUUID(99), ""} {
				wrong := q
				wrong.Revision = wrongPin
				if _, e := checkoutInitial(context.Background(), h, wrong, fetch, -1); e == nil || calls != 0 {
					t.Fatal("wrong revision retry accepted or contacted authority", wrongPin, e, calls)
				}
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
