//go:build linux

package workspace

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/registrydb"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

func reviewLocalRepo(t *testing.T) (CheckoutHost, *localRepo) {
	t.Helper()
	ctx := context.Background()
	h, _, _, _ := checkoutHostFixture(t)
	root, live := fixtureRoot(t)
	original, e := h.Profile.Binding()
	if e != nil {
		t.Fatal(e)
	}
	c := LocalConfig{Version: 4, Instance: testUUID(80), Repository: testUUID(1), Label: "fixture/review", Principal: h.Profile.PrincipalID, Authority: original, Profile: h.ProfileName, Kind: "clone", Target: root, Root: rootRecord(live.id)}
	r, e := createLocalRepo(ctx, root, c)
	if e != nil {
		t.Fatal(e)
	}
	if e = r.finishPrivate(ctx, strings.Repeat("a", 64), 0); e != nil {
		r.Close()
		t.Fatal(e)
	}
	r.Close()
	r, e = openLocalRepo(ctx, root, false)
	if e != nil {
		t.Fatal(e)
	}
	if e = r.publishReady(ctx); e != nil {
		r.Close()
		t.Fatal(e)
	}
	t.Cleanup(r.Close)
	h.RegistryPath, h.RegistryID = r.dot.path, r.dot.id
	return h, r
}

func TestLocalCheckoutRecoveredKnownHead(t *testing.T) {
	ctx := context.Background()
	h, r := reviewLocalRepo(t)
	livePath := filepath.Join(r.root, "customer")
	if e := os.Mkdir(livePath, 0700); e != nil {
		t.Fatal(e)
	}
	live, e := openLocalRoot(livePath)
	if e != nil {
		t.Fatal(e)
	}
	defer live.Close()
	root, _ := json.Marshal(rootRecord(live.id))
	w := registrydb.WorkspaceRow{ID: testUUID(81), Name: "customer", Strand: testUUID(2), Phase: "CHECKOUT_INTENT", Root: root}
	in := localCheckoutIntent{Selected: testUUID(20)}
	body, _ := json.Marshal(in)
	if e = r.db.Write(ctx, func(tx *sql.Tx) error {
		if e := registrydb.ReserveLocal(ctx, tx, w); e != nil {
			return e
		}
		_, e := tx.ExecContext(ctx, "INSERT INTO checkout_intent VALUES(?,?)", w.ID, body)
		return e
	}); e != nil {
		t.Fatal(e)
	}
	// Persist the exact state from the interrupted point after first HEAD
	// validation, before a staging journal/base is ever created.
	d, e := r.openIntentSlot(ctx, w)
	if e != nil {
		t.Fatal(e)
	}
	s := r.newState(w, live)
	s.KnownHead = &wire.LogPin{RevisionID: testUUID(90), Sequence: "10"}
	if e = localWriteInitial(d, s); e != nil {
		d.Close()
		t.Fatal(e)
	}
	before, e := d.ReadRecord()
	d.Close()
	if e != nil {
		t.Fatal(e)
	}
	calls := 0
	fetch := func(_ context.Context, _ sshtransport.Profile, _ string, q wire.SnapshotRequest, _ string) (wire.SnapshotData, error) {
		calls++
		// In the replaced R10 under a higher R12 history, exact R10/A must
		// be sent to the trusted Authority, which rejects the changed prefix.
		if !q.CheckHead || q.KnownRevision != testUUID(90) || q.KnownSequence != "10" || q.RevisionID != in.Selected {
			t.Fatalf("lost recovered anchor: %+v", q)
		}
		return wire.SnapshotData{}, history.ErrIntegrity
	}
	if _, e = localCheckout(ctx, h, w.Name, "", false, fetch); !errors.Is(e, history.ErrIntegrity) || calls != 1 {
		t.Fatal(e, calls)
	}
	d, e = r.openIntentSlot(ctx, w)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	after, e := d.ReadRecord()
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("known state changed", e)
	}
	got, e := r.db.Workspace(ctx, w.Name)
	if e != nil || got.Phase != "CHECKOUT_INTENT" {
		t.Fatal(got, e)
	}
	if _, e = live.List(".", 0); e != nil {
		t.Fatal("unexpected changed business files", e)
	}
}

func TestLocalAddScanOutsideStructureLock(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	h, r := reviewLocalRepo(t)
	makeMember := func(name string) *Root {
		t.Helper()
		p := filepath.Join(r.root, name)
		if e := os.Mkdir(p, 0700); e != nil {
			t.Fatal(e)
		}
		live, e := openLocalRoot(p)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { live.Close() })
		return live
	}
	first, second := makeMember("first"), makeMember("second")
	other, e := openLocalRepo(ctx, r.root, true)
	if e != nil {
		t.Fatal(e)
	}
	defer other.Close()
	w, e := r.reserveLocalAdd(ctx, h, "first", first, func() error {
		// A sibling gets its own claim while the first scan is held open.
		bounded, done := context.WithTimeout(ctx, time.Second)
		defer done()
		x, e := other.reserveLocalAdd(bounded, h, "second", second, func() error { return nil })
		if e != nil {
			return e
		}
		if x.Phase != "ADD_INTENT" {
			return ErrUnsafe
		}
		return nil
	})
	if e != nil || w.Phase != "ADD_INTENT" {
		t.Fatal(w, e)
	}
	// Changing the exact root between scan and registration must fail and
	// cannot reserve the replacement directory.
	replaced := makeMember("replaced")
	if _, e = r.reserveLocalAdd(ctx, h, "replaced", replaced, func() error {
		if e := os.Rename(replaced.path, replaced.path+"-old"); e != nil {
			return e
		}
		return os.Mkdir(replaced.path, 0700)
	}); e == nil {
		t.Fatal("replacement directory was adopted")
	}
	if _, e = r.db.Workspace(ctx, "replaced"); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal(e)
	}
}

func TestLocalPublishConflictCleanup(t *testing.T) {
	parentPath, parent := fixtureRoot(t)
	target := filepath.Join(parentPath, "customer")
	if e := os.Mkdir(target, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(target, "facts.md"), []byte("winner"), 0600); e != nil {
		t.Fatal(e)
	}
	tmp, e := os.MkdirTemp(parentPath, ".dot-init-")
	if e != nil {
		t.Fatal(e)
	}
	loser, e := openLocalRoot(tmp)
	if e != nil {
		t.Fatal(e)
	}
	defer loser.Close()
	if e = os.WriteFile(filepath.Join(tmp, "unpublished"), []byte("loser"), 0600); e != nil {
		t.Fatal(e)
	}
	uncertain, e := localPublishRename(parent, filepath.Base(tmp), parent, filepath.Base(target))
	if uncertain || !errors.Is(e, unix.EEXIST) {
		t.Fatal("no-replace conflict classification", uncertain, e)
	}
	discardPrivateClone(parent, loser)
	if _, e = os.Stat(tmp); !os.IsNotExist(e) {
		t.Fatal("loser retained", e)
	}
	if got, e := os.ReadFile(filepath.Join(target, "facts.md")); e != nil || string(got) != "winner" {
		t.Fatal("winner affected", e)
	}
	tmp, e = os.MkdirTemp(parentPath, ".dot-init-")
	if e != nil {
		t.Fatal(e)
	}
	uncertain, e = localPublishRename(parent, filepath.Base(tmp), parent, "published")
	if !uncertain || e != nil {
		t.Fatal("publication classification", uncertain, e)
	}
	if _, e = os.Stat(filepath.Join(parentPath, "published")); e != nil {
		t.Fatal(e)
	}
}

// A remount/container restart can assign a different mount ID to the same
// inode and device. Use a deterministic persisted old mount value; actual
// restart integration independently exercises the kernel's mount namespace.
func TestLocalObserveAfterMountRenumber(t *testing.T) {
	ctx := context.Background()
	_, r := reviewLocalRepo(t)
	name := "customer"
	path := filepath.Join(r.root, name)
	if e := os.Mkdir(path, 0700); e != nil {
		t.Fatal(e)
	}
	live, e := openLocalRoot(path)
	if e != nil {
		t.Fatal(e)
	}
	defer live.Close()
	oldID := live.id
	oldID.Mount++
	if oldID.Mount == 0 {
		oldID.Mount = 1
	}
	s, manifest := readyFixture(path, oldID)
	s.Version = 2
	s.RootPath = name
	s.Authority = r.config.Authority
	s.Principal = r.config.Principal
	s.Profile = r.config.Profile
	s.KnownHead = &wire.LogPin{RevisionID: s.Base.Revision, Sequence: s.Base.Sequence}
	anchor, e := json.Marshal(s.Root)
	if e != nil {
		t.Fatal(e)
	}
	w := registrydb.WorkspaceRow{ID: s.Workspace, Name: name, Strand: s.Strand, Phase: "REGISTERED", Root: anchor}
	if e = r.db.Write(ctx, func(tx *sql.Tx) error { return registrydb.ReserveLocal(ctx, tx, w) }); e != nil {
		t.Fatal(e)
	}
	slot, e := r.makeSlot(w)
	if e != nil {
		t.Fatal(e)
	}
	defer slot.Close()
	gen := filepath.Join(slot.path, "generations", s.Base.Generation.ID)
	if e = os.MkdirAll(filepath.Join(gen, "files"), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(filepath.Join(slot.path, "packages"), 0700); e != nil {
		t.Fatal(e)
	}
	for p, data := range map[string][]byte{
		filepath.Join(gen, "manifest"):          manifest,
		filepath.Join(gen, "files", "facts.md"): []byte("old"),
		filepath.Join(path, "facts.md"):         []byte("reviewed"),
	} {
		if e = os.WriteFile(p, data, 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e = writeLocalState(slot, s); e != nil {
		t.Fatal(e)
	}
	got, e := observeLocalRegistered(ctx, r.dot.path, path)
	if e != nil || got.Phase != "READY" || !got.Dirty || got.Revision != s.Base.Revision {
		t.Fatal("READY mount renumber", got, e)
	}
	d, _, e := r.openRecord(w, live, true)
	if e != nil {
		t.Fatal(e)
	}
	view, e := localFreeze(ctx, d, live, s.Workspace)
	if e != nil {
		d.Close()
		t.Fatal(e)
	}
	meta := binding.Metadata([]byte("reviewed candidate"), nil)
	expect := binding.InputDigest(binding.Hash(view.Descriptor), meta)
	pending, e := prepareGuardedPending(ctx, d, live, sessionAssociation{Authority: s.Authority, Principal: s.Principal}, meta, expect)
	if e != nil {
		d.Close()
		t.Fatal(e)
	}
	before, e := d.ReadRecord()
	d.Close()
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(path, "facts.md"), []byte("later live edit"), 0600); e != nil {
		t.Fatal(e)
	}
	got, e = observeLocalRegistered(ctx, r.dot.path, path)
	if e != nil || got.Phase != "PENDING" || got.PendingKey == nil || got.PendingInput != pending.Record.Input || !got.Dirty {
		t.Fatal("PENDING mount renumber", got, e)
	}
	d, _, e = r.openRecord(w, live, false)
	if e != nil {
		t.Fatal(e)
	}
	after, e := d.ReadRecord()
	d.Close()
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("observation changed pending", e)
	}
	// Replacing the live root is NOT a mount renumber and remains unsafe.
	if e = os.Rename(path, path+"-old"); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(path, 0700); e != nil {
		t.Fatal(e)
	}
	if _, e = observeLocalRegistered(ctx, r.dot.path, path); !errors.Is(e, ErrUnsafe) {
		t.Fatal("replacement directory accepted", e)
	}
}
