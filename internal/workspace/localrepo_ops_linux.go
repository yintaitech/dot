//go:build linux

package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/registrydb"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
	"path/filepath"
	"time"
)

type localAddIntent struct {
	Request  wire.AddRequest  `json:"request"`
	Terminal *wire.AddReceipt `json:"terminal,omitempty"`
}
type localCheckoutIntent struct {
	Requested string `json:"requested_revision"`
	Selected  string `json:"selected_revision"`
}

func checkLocalProfile(c LocalConfig, h CheckoutHost) error {
	if c.Profile != h.ProfileName || c.Principal != h.Profile.PrincipalID || !h.Profile.AllowsOriginal(c.Authority) {
		return sshtransport.ErrAuthority
	}
	return nil
}
func (r *localRepo) registerLocal(ctx context.Context, w registrydb.WorkspaceRow) error {
	table := "checkout_intent"
	if w.Phase == "ADD_INTENT" {
		table = "add_intent"
	}
	return r.db.Write(ctx, func(tx *sql.Tx) error {
		res, e := tx.ExecContext(ctx, "UPDATE workspace SET phase='REGISTERED' WHERE workspace_id=? AND phase=? AND root_anchor IS NOT NULL", w.ID, w.Phase)
		if e != nil {
			return e
		}
		n, e := res.RowsAffected()
		if e != nil || n != 1 {
			return ErrUnsafe
		}
		_, e = tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE workspace_id=?", w.ID)
		return e
	})
}
func (r *localRepo) openIntentSlot(ctx context.Context, w registrydb.WorkspaceRow) (*RecordDir, error) {
	unlock, e := r.lock(ctx, "structure", true)
	if e != nil {
		return nil, e
	}
	slot, e := r.makeSlot(w)
	unlock()
	if e != nil {
		return nil, e
	}
	defer slot.Close()
	// retries never change request or workspace identity. Blocking only on
	// this per-workspace lock; revalidate row under lock before use.
	var d *RecordDir
	for {
		d, e = LockRecords(slot.path, slot.id, true)
		if e == nil {
			break
		}
		if !errors.Is(e, unix.EWOULDBLOCK) {
			return nil, e
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}

	current, e := r.db.Workspace(ctx, w.Name)
	if e != nil || current.ID != w.ID {
		d.Close()
		return nil, ErrUnsafe
	}
	return d, nil
}
func resultState(s stateRecord) CheckoutResult {
	out := CheckoutResult{Workspace: s.Workspace, Repository: s.Repository, Strand: s.Strand, Authority: s.Authority, Principal: s.Principal}
	if s.Base != nil {
		out.Revision = s.Base.Revision
		out.Sequence, _ = parseDecimal(s.Base.Sequence)
		out.Manifest = s.Base.ManifestDigest
		out.Count, _ = parseDecimal(s.Base.Count)
	}
	return out
}
func localWriteInitial(d *RecordDir, s stateRecord) error {
	raw, e := encodeState(s)
	if e != nil {
		return e
	}
	if _, e := d.ReadRecord(); errors.Is(e, unix.ENOENT) {
		b, e := encodeRecord(raw)
		if e != nil {
			return e
		}
		if e = createLocalFile(d.root, "state", b); e != nil {
			return e
		}
		return syncDir(d.root)
	} else if e != nil {
		return e
	}
	return d.ReplaceRecord(raw)
}
func readLocalState(d *RecordDir) (stateRecord, []byte, error) {
	raw, e := d.ReadRecord()
	if e != nil {
		return stateRecord{}, nil, e
	}
	s, e := decodeState(raw)
	return s, raw, e
}

// reserveLocalAdd scans only for a new claim and never under the Repo's
// structural lock. Re-read the row after taking the short lock, and verify
// the exact open directory identity before persisting the intent.
func (r *localRepo) reserveLocalAdd(ctx context.Context, h CheckoutHost, name string, live *Root, scan func() error) (registrydb.WorkspaceRow, error) {
	scanned := false
	for {
		w, e := r.db.Workspace(ctx, name)
		if errors.Is(e, sql.ErrNoRows) && !scanned {
			if e = checkLocalProfile(r.config, h); e != nil {
				return registrydb.WorkspaceRow{}, e
			}
			if e = scan(); e != nil {
				return registrydb.WorkspaceRow{}, e
			}
			scanned = true
		} else if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return registrydb.WorkspaceRow{}, e
		}
		unlock, e := r.lock(ctx, "structure", true)
		if e != nil {
			return registrydb.WorkspaceRow{}, e
		}
		if e = live.Check(); e != nil {
			unlock()
			return registrydb.WorkspaceRow{}, e
		}
		w, e = r.db.Workspace(ctx, name)
		if errors.Is(e, sql.ErrNoRows) {
			if !scanned {
				unlock()
				continue
			}
			uid, e := history.AllocateUUID()
			if e != nil {
				unlock()
				return registrydb.WorkspaceRow{}, e
			}
			sid, e := history.AllocateUUID()
			if e != nil {
				unlock()
				return registrydb.WorkspaceRow{}, e
			}
			rid, e := history.AllocateUUID()
			if e != nil {
				unlock()
				return registrydb.WorkspaceRow{}, e
			}
			anchor, _ := json.Marshal(rootRecord(live.id))
			w = registrydb.WorkspaceRow{ID: uuidText(uid), Name: name, Strand: uuidText(sid), Phase: "ADD_INTENT", Root: anchor}
			intent := localAddIntent{Request: wire.AddRequest{Operation: "strand_add_v1", AuthorityID: h.Profile.AuthorityID, ActivationID: h.Profile.ActivationID, Original: r.config.Authority, Repository: r.config.Repository, Strand: w.Strand, Owner: r.config.Principal, Request: uuidText(rid), Name: name}}
			b, _ := json.Marshal(intent)
			e = r.db.Write(ctx, func(tx *sql.Tx) error {
				if e := registrydb.ReserveLocal(ctx, tx, w); e != nil {
					return e
				}
				_, e := tx.ExecContext(ctx, "INSERT INTO add_intent VALUES(?,?,?)", w.ID, intent.Request.Request, b)
				return e
			})
			unlock()
			return w, e
		}
		unlock()
		return w, e
	}
}

func LocalAdd(ctx context.Context, h CheckoutHost, name string) (out CheckoutResult, already bool, err error) {
	stage := "open"
	defer func() {
		if err != nil {
			err = fmt.Errorf("add %s: %w", stage, err)
		}
	}()
	var z CheckoutResult
	if !history.ValidStrandName(name) {
		return z, false, store.ErrInvalidInput
	}
	r, e := openLocalRepo(ctx, filepath.Dir(h.RegistryPath), true)
	if e != nil {
		return z, false, e
	}
	defer r.Close()
	stage = "live-root"
	live, e := openLocalRoot(filepath.Join(r.root, name))
	if e != nil {
		return z, false, e
	}
	defer live.Close()
	stage = "reserve"
	w, e := r.reserveLocalAdd(ctx, h, name, live, func() error {
		// Reject unsafe/nonrepresentable imports before any remote create.
		_, err := live.scanForImport(ctx, map[string]store.File{}, []string{}, nil)
		return err
	})
	if e != nil {
		return z, false, e
	}
	if w.Phase == "REGISTERED" {
		d, s, e := r.openRecord(w, live, false)
		if e != nil {
			return z, false, e
		}
		d.Close()
		return resultState(s), true, nil
	}
	if w.Phase != "ADD_INTENT" {
		return z, false, ErrAddIncomplete
	}
	if e = checkLocalProfile(r.config, h); e != nil {
		return z, false, e
	}
	// Serialize one exact intent under its stable workspace lock.
	stage = "slot"
	d, e := r.openIntentSlot(ctx, w)
	if e != nil {
		return z, false, e
	}
	defer d.Close()
	w, e = r.db.Workspace(ctx, name)
	if e != nil {
		return z, false, e
	}
	if w.Phase == "REGISTERED" {
		s, _, e := readLocalState(d)
		if e != nil || !r.matchesLocalState(s, w, live) {
			return z, false, ErrUnsafe
		}
		return resultState(s), true, nil
	}
	if w.Phase != "ADD_INTENT" {
		return z, false, ErrUnsafe
	}
	stage = "anchor"
	var anchor diskRoot
	if decodeStrictJSON(w.Root, &anchor) != nil || anchor.Device != decimalText(live.id.Device) || anchor.Inode != decimalText(live.id.Inode) {
		return z, false, ErrUnsafe
	}
	stage = "intent"
	var raw []byte
	var intent localAddIntent
	if e = r.db.QueryRow(ctx, "SELECT body FROM add_intent WHERE workspace_id=?", w.ID).Scan(&raw); e != nil || decodeStrictJSON(raw, &intent) != nil {
		return z, false, ErrUnsafe
	}
	q := intent.Request
	if q.Repository != r.config.Repository || q.Strand != w.Strand || q.Name != name || q.Owner != r.config.Principal || q.Original != r.config.Authority {
		return z, false, ErrUnsafe
	}
	stage = "remote-add"
	if intent.Terminal == nil {
		q.AuthorityID, q.ActivationID = h.Profile.AuthorityID, h.Profile.ActivationID
		receipt, e := sshtransport.RunAdd(ctx, h.Profile, q, h.StageDir)
		if e != nil {
			// A diagnostic is not a persisted REJECTED receipt. Keep the exact original intent.
			return z, false, errors.Join(store.ErrUnknown, e)
		}
		if !receipt.Valid(q) {
			return z, false, store.ErrUnknown
		}
		intent.Terminal = &receipt
		raw, _ = json.Marshal(intent)
		if e = r.db.Write(ctx, func(tx *sql.Tx) error {
			_, e := tx.ExecContext(ctx, "UPDATE add_intent SET body=? WHERE workspace_id=?", raw, w.ID)
			return e
		}); e != nil {
			return z, false, e
		}
	}
	stage = "terminal"
	t := intent.Terminal
	if !t.Valid(t.Query) || t.Digest != intent.Request.Digest() {
		return z, false, ErrUnsafe
	}
	if t.Outcome == "REJECTED" {
		// Definitive rejection is durable server-side. Release only the
		// local claim, never delete business files. Slot must have no state.
		if _, e = d.ReadRecord(); e == nil || !errors.Is(e, unix.ENOENT) {
			return z, false, ErrUnsafe
		}
		unlock, e := r.lock(ctx, "structure", true)
		if e != nil {
			return z, false, e
		}
		defer unlock()
		if e = retireEmptyAddSlot(r, d, w); e != nil {
			return z, false, e
		}
		e = r.db.Write(ctx, func(tx *sql.Tx) error {
			if _, e := tx.ExecContext(ctx, "DELETE FROM add_intent WHERE workspace_id=?", w.ID); e != nil {
				return e
			}
			_, e := tx.ExecContext(ctx, "DELETE FROM workspace WHERE workspace_id=? AND phase='ADD_INTENT'", w.ID)
			return e
		})
		if e != nil {
			return z, false, e
		}
		return z, false, ErrNameConflict
	}
	stage = "initial-state"
	s, b, e := readLocalState(d)
	if errors.Is(e, unix.ENOENT) {
		req := wire.SnapshotRequest{AuthorityID: h.Profile.AuthorityID, ActivationID: h.Profile.ActivationID, RepositoryID: r.config.Repository, StrandID: w.Strand, RevisionID: t.Genesis, CheckHead: true, KnownRevision: t.Genesis, KnownSequence: "0"}
		stage = "genesis-fetch"
		var snap wire.SnapshotData
		snap, e = sshtransport.RunSnapshot(ctx, h.Profile, r.config.Authority, req, h.StageDir)
		if e != nil {
			return z, false, e
		}
		if snap.Manifest.Sequence != 0 || uuidText(snap.Manifest.Revision) != t.Genesis || len(snap.Manifest.Entries) != 0 || len(snap.Contents) != 0 {
			return z, false, history.ErrIntegrity
		}
		stage = "genesis-state"
		s = r.newState(w, live)
		if e = s.acceptCheckedHead(snap.Manifest); e != nil {
			return z, false, e
		}
		ref, _, err := prepareBase(s, snap.Manifest.Revision, 0, snap.Manifest.Digest, map[string]store.File{})
		if err != nil {
			return z, false, err
		}
		s.InitTarget = ref
		if e = localWriteInitial(d, s); e != nil {
			return z, false, e
		}
		s, b, e = readLocalState(d)
	}
	stage = "state-check"
	if e != nil || !r.matchesLocalState(s, w, live) {
		return z, false, ErrUnsafe
	}
	var gitRules bool
	if s.Phase == "INITIALIZING" {
		if s.InitTarget == nil || s.InitTarget.Revision != t.Genesis {
			return z, false, ErrUnsafe
		}
		stage = "genesis-publication"
		if e = publishGenesis(ctx, d, live, s, b, &gitRules); e != nil {
			return z, false, e
		}
		s, _, e = readLocalState(d)
	}
	stage = "ready-check"
	if e != nil || s.Phase != "READY" || s.Base == nil || s.Base.Revision != t.Genesis {
		return z, false, ErrUnsafe
	}
	stage = "register"
	if e = r.registerLocal(ctx, w); e != nil {
		return z, false, e
	}
	result := resultState(s)
	result.GitRules = gitRules
	return result, false, nil
}
func (r *localRepo) checkoutRoot(ctx context.Context, w registrydb.WorkspaceRow) (*Root, registrydb.WorkspaceRow, error) {
	path := filepath.Join(r.root, w.Name)
	if len(w.Root) != 0 {
		live, e := openLocalRoot(path)
		if errors.Is(e, unix.ENOENT) {
			var a diskRoot
			if decodeStrictJSON(w.Root, &a) != nil {
				return nil, w, ErrUnsafe
			}
			staged, e := openChild(r.dot, "checkout-"+w.ID)
			if e != nil {
				return nil, w, e
			}
			defer staged.Close()
			if a.Device != decimalText(staged.id.Device) || a.Inode != decimalText(staged.id.Inode) {
				return nil, w, ErrUnsafe
			}
			parent, e := openLocalRoot(r.root)
			if e != nil {
				return nil, w, e
			}
			defer parent.Close()
			if e = unix.Renameat2(r.dot.fd, "checkout-"+w.ID, parent.fd, w.Name, unix.RENAME_NOREPLACE); e != nil {
				return nil, w, e
			}
			if e = syncDir(parent); e != nil {
				return nil, w, e
			}
			if e = syncDir(r.dot); e != nil {
				return nil, w, e
			}
			live, e = openLocalRoot(path)
		}
		if e != nil {
			return nil, w, e
		}
		var a diskRoot
		if decodeStrictJSON(w.Root, &a) != nil || a.Device != decimalText(live.id.Device) || a.Inode != decimalText(live.id.Inode) {
			live.Close()
			return nil, w, ErrUnsafe
		}
		return live, w, nil
	}
	// Create private staged root, record identity, then publish without
	// overwrite. Retry never adopts a different non-empty directory.
	p, e := openLocalRoot(r.root)
	if e != nil {
		return nil, w, e
	}
	defer p.Close()
	stagedName := "checkout-" + w.ID
	if e = unix.Mkdirat(r.dot.fd, stagedName, 0700); e != nil && !errors.Is(e, unix.EEXIST) {
		return nil, w, e
	}
	staged, e := openChild(r.dot, stagedName)
	if e != nil {
		return nil, w, e
	}
	defer staged.Close()
	if e = syncDir(staged); e != nil {
		return nil, w, e
	}
	if e = syncDir(r.dot); e != nil {
		return nil, w, e
	}
	w.Root, _ = json.Marshal(rootRecord(staged.id))
	if e = r.db.Write(ctx, func(tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx, "UPDATE workspace SET root_anchor=? WHERE workspace_id=? AND root_anchor IS NULL", w.Root, w.ID)
		return e
	}); e != nil {
		return nil, w, e
	}
	if e = unix.Renameat2(r.dot.fd, stagedName, p.fd, w.Name, unix.RENAME_NOREPLACE); e != nil {
		return nil, w, e
	}
	if e = syncDir(p); e != nil {
		return nil, w, e
	}
	if e = syncDir(r.dot); e != nil {
		return nil, w, e
	}
	live, e := openLocalRoot(path)
	return live, w, e
}
func LocalCheckout(ctx context.Context, h CheckoutHost, name, revision string, update bool) (CheckoutResult, error) {
	return localCheckout(ctx, h, name, revision, update, sshtransport.RunSnapshot)
}
func localCheckout(ctx context.Context, h CheckoutHost, name, revision string, update bool, fetch snapshotFetch) (CheckoutResult, error) {
	var z CheckoutResult
	if fetch == nil {
		return z, store.ErrInvalidInput
	}
	if !history.ValidStrandName(name) || revision != "" && !validUUID(revision) || update && revision != "" {
		return z, store.ErrInvalidInput
	}
	r, e := openLocalRepo(ctx, filepath.Dir(h.RegistryPath), true)
	if e != nil {
		return z, e
	}
	defer r.Close()
	if e = checkLocalProfile(r.config, h); e != nil {
		return z, e
	}
	w, e := r.db.Workspace(ctx, name)
	if errors.Is(e, sql.ErrNoRows) {
		if update {
			return z, ErrUnmanaged
		}
		result, e := sshtransport.RunCatalog(ctx, h.Profile, r.config.Authority, wire.CatalogRequest{Operation: "strand_find_v1", AuthorityID: h.Profile.AuthorityID, ActivationID: h.Profile.ActivationID, RepositoryID: r.config.Repository, Name: name}, h.StageDir)
		if e != nil {
			return z, e
		}
		if len(result.Strands) != 1 {
			return z, ErrUnsafe
		}
		m := result.Strands[0]
		uid, e := history.AllocateUUID()
		if e != nil {
			return z, e
		}
		w = registrydb.WorkspaceRow{ID: uuidText(uid), Name: name, Strand: m.StrandID, Phase: "CHECKOUT_INTENT"}
		live, e := openLocalRoot(filepath.Join(r.root, name))
		if e == nil {
			if _, e = live.List(".", 0); e != nil {
				live.Close()
				return z, ErrUnsafe
			}
			w.Root, _ = json.Marshal(rootRecord(live.id))
			live.Close()
		} else if !errors.Is(e, unix.ENOENT) {
			return z, e
		}
		chosen := revision
		if chosen == "" {
			chosen = m.RevisionID
		}
		intent := localCheckoutIntent{Requested: revision, Selected: chosen}
		b, _ := json.Marshal(intent)
		unlock, e := r.lock(ctx, "structure", true)
		if e != nil {
			return z, e
		}
		e = r.db.Write(ctx, func(tx *sql.Tx) error {
			if e := registrydb.ReserveLocal(ctx, tx, w); e != nil {
				return e
			}
			_, e := tx.ExecContext(ctx, "INSERT INTO checkout_intent VALUES(?,?)", w.ID, b)
			return e
		})
		unlock()
		if e != nil {
			return z, e
		}
	} else if e != nil {
		return z, e
	}
	if w.Phase == "REGISTERED" {
		live, e := openLocalRoot(filepath.Join(r.root, name))
		if e != nil {
			return z, e
		}
		defer live.Close()
		d, s, e := r.openRecord(w, live, true)
		if e != nil {
			return z, e
		}
		defer d.Close()
		return updateSelected(ctx, d, live, s, h, CheckoutSelection{Root: live.path, Repository: s.Repository, Strand: s.Strand, Revision: revision}, sshtransport.RunSnapshot, -1, sshtransport.RunIncrementalSnapshot)
	}
	if w.Phase != "CHECKOUT_INTENT" {
		return z, ErrAddIncomplete
	}
	if update {
		return z, ErrUnmanaged
	}
	d, e := r.openIntentSlot(ctx, w)
	if e != nil {
		return z, e
	}
	defer d.Close()
	var b []byte
	var in localCheckoutIntent
	if e = r.db.QueryRow(ctx, "SELECT body FROM checkout_intent WHERE workspace_id=?", w.ID).Scan(&b); e != nil || decodeStrictJSON(b, &in) != nil || in.Requested != revision || !validUUID(in.Selected) {
		return z, ErrUnsafe
	}
	live, w, e := r.checkoutRoot(ctx, w)
	if e != nil {
		return z, e
	}
	defer live.Close()
	s, _, e := readLocalState(d)
	if errors.Is(e, unix.ENOENT) {
		s = r.newState(w, live)
		if e = localWriteInitial(d, s); e != nil {
			return z, e
		}
	} else if e != nil || !r.matchesLocalState(s, w, live) {
		return z, ErrUnsafe
	}
	if s.Phase == "INITIALIZING" {
		recovered, e := recoverStagedCheckout(d, live, s)
		if e != nil {
			return z, e
		}
		if !recovered {
			if _, e = live.List(".", 0); e != nil {
				return z, ErrUnsafe
			}
			req := wire.SnapshotRequest{AuthorityID: h.Profile.AuthorityID, ActivationID: h.Profile.ActivationID, RepositoryID: r.config.Repository, StrandID: w.Strand, RevisionID: in.Selected}
			// An interrupted first checkout may already have persisted a
			// checked head, even before any base or staged journal exists.
			s.checkedRequest(&req)
			snap, e := fetch(ctx, h.Profile, r.config.Authority, req, h.StageDir)
			if e != nil {
				return z, e
			}
			files, e := filesFromSnapshot(req, snap)
			if e != nil {
				return z, e
			}
			if e = s.acceptCheckedHead(snap.Manifest); e != nil {
				return z, e
			}
			if e = localWriteInitial(d, s); e != nil {
				return z, e
			}
			if e = beginInitialCheckout(ctx, d, live, snap.Manifest.Revision, snap.Manifest.Sequence, snap.Manifest.Digest, files); e != nil {
				return z, e
			}
		}
	}
	s, _, e = readLocalState(d)
	if e != nil {
		return z, e
	}
	if s.Phase == "MATERIALIZING" {
		done, e := resumeInitialCheckout(ctx, d, live, -1)
		if e != nil || !done {
			return z, ErrUnsafe
		}
		s, _, e = readLocalState(d)
	}
	if e != nil || s.Phase != "READY" || s.Base == nil || s.Base.Revision != in.Selected {
		return z, ErrUnsafe
	}
	if e = r.registerLocal(ctx, w); e != nil {
		return z, e
	}
	return resultState(s), nil
}

func retireEmptyAddSlot(r *localRepo, d *RecordDir, w registrydb.WorkspaceRow) error {
	names, e := d.root.List(".", 2)
	if e != nil {
		return e
	}
	if len(names) != 2 || names[0] != "generations" || names[1] != "lock" {
		return ErrUnsafe
	}
	g, e := openChild(d.root, "generations")
	if e != nil {
		return e
	}
	names, e = g.List(".", 0)
	g.Close()
	if e != nil || len(names) != 0 {
		return ErrUnsafe
	}
	if e = unix.Unlinkat(d.root.fd, "generations", unix.AT_REMOVEDIR); e != nil {
		return e
	}
	if e = unix.Unlinkat(d.root.fd, "lock", 0); e != nil {
		return e
	}
	parent, e := openChild(r.dot, "workspaces")
	if e != nil {
		return e
	}
	defer parent.Close()
	var st unix.Stat_t
	if e = unix.Fstatat(parent.fd, w.ID, &st, unix.AT_SYMLINK_NOFOLLOW); e != nil || uint64(st.Dev) != d.root.id.Device || st.Ino != d.root.id.Inode {
		return ErrUnsafe
	}
	if e = unix.Unlinkat(parent.fd, w.ID, unix.AT_REMOVEDIR); e != nil {
		return e
	}
	return syncDir(parent)
}
