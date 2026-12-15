//go:build linux

package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
)

func TestInitialCheckoutRollForward(t *testing.T) {
	_, regRoot := fixtureRoot(t)
	if e := InitializeRegistryV2(context.Background(), regRoot.path, regRoot.id); e != nil {
		t.Fatal(e)
	}
	reg, e := openRegistryV2(context.Background(), regRoot.path, regRoot.id)
	if e != nil {
		t.Fatal(e)
	}
	_, live := fixtureRoot(t)
	authority := "v1:" + testUUID(11) + ":" + testUUID(12) + ":" + strings.Repeat("a", 64)
	initial := stateRecord{Version: 1, Workspace: testUUID(88), RootPath: live.path, Root: rootRecord(live.id), Repository: testUUID(1), Strand: testUUID(2), Principal: testUUID(3), Authority: authority, Profile: "fixture", Phase: "INITIALIZING", Carry: []string{}}
	head := ""
	if e := reserveV2Existing(context.Background(), reg, live, initial, &head); e != nil {
		t.Fatal(e)
	}
	unlock, e := reg.claimLock(initial.Workspace)
	if e != nil {
		t.Fatal(e)
	}
	_, e = finishV2Registration(context.Background(), reg, live, initial)
	unlock()
	if e != nil {
		t.Fatal(e)
	}
	reg.Close()
	d, err := openInitialCheckout(regRoot.path, regRoot.id, live)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	asset, _ := history.ParseUUID(testUUID(20))
	version, _ := history.ParseUUID(testUUID(21))
	pin, _ := history.ParseUUID(testUUID(22))
	repo, _ := history.ParseUUID(testUUID(1))
	strand, _ := history.ParseUUID(testUUID(2))
	data := []byte("exact target")
	entry := history.Entry{Asset: asset, Version: version, Content: history.Content{Digest: binding.Hash(data), Length: uint64(len(data))}}
	files := map[string]store.File{"nested/fact": {Entry: entry, Bytes: data}}
	digest, err := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, pin, 1, map[string]history.Entry{"nested/fact": entry})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := beginInitialCheckout(ctx, d, live, pin, 1, digest, files); err != nil {
		t.Fatal(err)
	}
	if done, err := resumeInitialCheckout(ctx, d, live, 1); err != nil || done {
		t.Fatal(done, err)
	}
	// Simulate process death after the file rename but before cursor publication.
	stage, err := openChild(d.root, "checkout")
	if err != nil {
		t.Fatal(err)
	}
	actions := checkoutActions(files)
	_, err = applyCheckoutAction(live, stage, actions[1], 1, files, false)
	stage.Close()
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	d, err = openInitialCheckout(regRoot.path, regRoot.id, live)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	unexpected := filepath.Join(live.path, "unknown")
	if err := os.WriteFile(unexpected, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if done, err := resumeInitialCheckout(ctx, d, live, -1); err == nil || done {
		t.Fatal("unexpected live bytes accepted")
	}
	if got, err := os.ReadFile(unexpected); err != nil || string(got) != "preserve" {
		t.Fatal("unexpected bytes removed", err)
	}
	if err := os.Remove(unexpected); err != nil {
		t.Fatal(err)
	}
	if done, err := resumeInitialCheckout(ctx, d, live, -1); err != nil || !done {
		t.Fatal(done, err)
	}
	raw, err := d.ReadRecord()
	if err != nil {
		t.Fatal(err)
	}
	s, err := decodeState(raw)
	if err != nil || s.Phase != "READY" || s.Base == nil || s.Base.Revision != uuidText(pin) {
		t.Fatal(s, err)
	}
	scan, err := readyScan(ctx, d, live, s.Workspace)
	if err != nil || len(scan.Changes) != 0 {
		t.Fatal(scan, err)
	}
}
