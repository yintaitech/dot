//go:build linux

package workspace

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
)

// Fault-injected transport boundary, separate from the real SSH fixture:
// after durable Pending, loss of receipt never authorizes a new send.
func TestCommitCoordinatorUnknownAndOriginalResolve(t *testing.T) {
	h, q, live, data := checkoutHostFixture(t)
	ctx := context.Background()
	fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
		return data, nil
	}
	if _, err := checkoutInitial(ctx, h, q, fetch, -1); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(live.path, "nested/fact")
	if err := os.WriteFile(path, []byte("candidate"), 0600); err != nil {
		t.Fatal(err)
	}
	sends := 0
	var original wire.RecoveryRequest
	lost := func(_ context.Context, profile sshtransport.Profile, b, _ string, prepare func(wire.Identity, string) (sshtransport.CommitUpload, error)) (wire.RecoveryEnd, error) {
		sends++
		u, err := prepare(wire.Identity{AuthorityID: profile.AuthorityID, ActivationID: profile.ActivationID, PrincipalID: profile.PrincipalID}, b)
		if err != nil {
			t.Fatal(err)
		}
		original = u.Query
		return wire.RecoveryEnd{}, errors.New("injected lost receipt")
	}
	warn := func(string, []string) error { return nil }
	meta := binding.Metadata([]byte("initial"), nil)
	result, err := commitWorkspace(ctx, h, q, meta, nil, warn, lost, fetch)
	if !errors.Is(err, store.ErrUnknown) || result.LocalState != "PENDING" || sends != 1 || original.Request == "" {
		t.Fatal(result, err, sends)
	}
	if _, err := commitWorkspace(ctx, h, q, meta, nil, warn, lost, fetch); err == nil || sends != 1 {
		t.Fatal("pending permitted new send", err, sends)
	}
	unknown := func(_ context.Context, _ sshtransport.Profile, request wire.RecoveryRequest, _ string) (wire.RecoveryEnd, error) {
		want := original
		want.Operation = "result"
		if want != request {
			t.Fatal("original key lost", request)
		}
		return wire.RecoveryEnd{RecoveryRequest: request, Serving: request.Original, Status: "UNKNOWN", Reason: "UNKNOWN"}, nil
	}
	result, err = recoverPendingWorkspace(ctx, h, q, "result", unknown, fetch)
	if !errors.Is(err, store.ErrUnknown) || result.Query.Request != original.Request {
		t.Fatal(result, err)
	}
	resolve := func(_ context.Context, _ sshtransport.Profile, request wire.RecoveryRequest, _ string) (wire.RecoveryEnd, error) {
		want := original
		want.Operation = "resolve"
		if want != request {
			t.Fatal("original key lost", request)
		}
		return wire.RecoveryEnd{RecoveryRequest: request, Serving: request.Original, Status: "NOT_ACCEPTED", Reason: "RESOLVED"}, nil
	}
	result, err = recoverPendingWorkspace(ctx, h, q, "resolve", resolve, fetch)
	if err != nil || result.End == nil || result.End.Reason != "RESOLVED" || result.LocalState != "READY" {
		t.Fatal(result, err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "candidate" {
		t.Fatal("live file changed", got, err)
	}
	result, err = recoverPendingWorkspace(ctx, h, q, "result", unknown, fetch)
	if !errors.Is(err, ErrNoPending) || result.Latest == nil || result.Latest.Request != original.Request {
		t.Fatal(result, err)
	}
}

func TestPendingResolveAcrossApprovedActivation(t *testing.T) {
	h, q, live, data := checkoutHostFixture(t)
	ctx := context.Background()
	fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
		return data, nil
	}
	if _, err := checkoutInitial(ctx, h, q, fetch, -1); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(live.path, "nested/fact")
	if err := os.WriteFile(path, []byte("candidate"), 0600); err != nil {
		t.Fatal(err)
	}
	sends := 0
	var original wire.RecoveryRequest
	lost := func(_ context.Context, profile sshtransport.Profile, b, _ string, prepare func(wire.Identity, string) (sshtransport.CommitUpload, error)) (wire.RecoveryEnd, error) {
		sends++
		u, err := prepare(wire.Identity{AuthorityID: profile.AuthorityID, ActivationID: profile.ActivationID, PrincipalID: profile.PrincipalID}, b)
		if err != nil {
			t.Fatal(err)
		}
		original = u.Query
		return wire.RecoveryEnd{}, errors.New("injected lost receipt")
	}
	warn := func(string, []string) error { return nil }
	meta := binding.Metadata([]byte("initial"), nil)
	result, err := commitWorkspace(ctx, h, q, meta, nil, warn, lost, fetch)
	if !errors.Is(err, store.ErrUnknown) || result.LocalState != "PENDING" || sends != 1 || original.Request == "" {
		t.Fatal(result, err, sends)
	}
	if _, err := commitWorkspace(ctx, h, q, meta, nil, warn, lost, fetch); err == nil || sends != 1 {
		t.Fatal("pending permitted new send", err, sends)
	}
	unknown := func(_ context.Context, _ sshtransport.Profile, request wire.RecoveryRequest, _ string) (wire.RecoveryEnd, error) {
		want := original
		want.Operation = "result"
		if want != request {
			t.Fatal("original key lost", request)
		}
		return wire.RecoveryEnd{RecoveryRequest: request, Serving: request.Original, Status: "UNKNOWN", Reason: "UNKNOWN"}, nil
	}
	result, err = recoverPendingWorkspace(ctx, h, q, "result", unknown, fetch)
	if !errors.Is(err, store.ErrUnknown) || result.Query.Request != original.Request {
		t.Fatal(result, err)
	}
	old, err := h.Profile.Binding()
	if err != nil {
		t.Fatal(err)
	}
	key, err := base64.StdEncoding.DecodeString(h.Profile.HostKey)
	if err != nil {
		t.Fatal(err)
	}
	key[len(key)-1] ^= 1
	h.Profile.HostKey = base64.StdEncoding.EncodeToString(key)
	h.Profile.ActivationID = "77777777-7777-4777-8777-777777777777"
	active, err := h.Profile.Binding()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := recoverPendingWorkspace(ctx, h, q, "resolve", func(context.Context, sshtransport.Profile, wire.RecoveryRequest, string) (wire.RecoveryEnd, error) {
		t.Fatal("unapproved successor contacted")
		return wire.RecoveryEnd{}, nil
	}, fetch); !errors.Is(err, sshtransport.ErrAuthority) {
		t.Fatal(err)
	}
	h.Profile.Succession = &wire.Succession{Authority: h.Profile.AuthorityID, Records: []wire.SuccessionEdge{{
		Predecessor: old, Successor: active, Host: h.Profile.Host, Port: strconv.Itoa(int(h.Profile.Port)), User: h.Profile.User,
		Evidence: "isolated fixture", Approved: true, Verified: true, Fenced: true,
	}}}
	resolve := func(_ context.Context, profile sshtransport.Profile, request wire.RecoveryRequest, _ string) (wire.RecoveryEnd, error) {
		want := original
		want.Operation = "resolve"
		if want != request {
			t.Fatal("original key lost", request)
		}
		request.ActivationID = profile.ActivationID
		return wire.RecoveryEnd{RecoveryRequest: request, Serving: active, Status: "NOT_ACCEPTED", Reason: "RESOLVED"}, nil
	}
	result, err = recoverPendingWorkspace(ctx, h, q, "resolve", resolve, fetch)
	if err != nil || result.End == nil || result.End.Reason != "RESOLVED" || result.End.Original != old || result.End.Serving != active || result.LocalState != "READY" {
		t.Fatal(result, err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "candidate" {
		t.Fatal("live file changed", got, err)
	}
	result, err = recoverPendingWorkspace(ctx, h, q, "result", unknown, fetch)
	if !errors.Is(err, ErrNoPending) || result.Latest == nil || result.Latest.Request != original.Request {
		t.Fatal(result, err)
	}
}
