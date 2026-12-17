//go:build linux

package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

func crashAcceptedSnapshot(t *testing.T, d *RecordDir, p *pendingView) wire.SnapshotData {
	t.Helper()
	candidate, err := pendingCandidate(context.Background(), d, *p)
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string]history.Entry{}
	contents := map[binding.Digest][]byte{}
	for path, f := range candidate {
		entry := f.Entry
		entry.Version, _ = history.ParseUUID(testUUID(73))
		entries[path] = entry
		contents[entry.Content.Digest] = f.Bytes
	}
	pin, _ := history.ParseUUID(testUUID(70))
	digest, err := history.BaseDigest(p.Input.Scope, pin, 2, entries)
	if err != nil {
		t.Fatal(err)
	}
	return wire.SnapshotData{Manifest: wire.SnapshotManifest{Revision: pin, Sequence: 2, Entries: entries, Digest: digest}, Contents: contents}
}

func TestCommitPublicationCrashChild(t *testing.T) {
	registry := os.Getenv("DOT_TEST_COMMIT_CRASH_REGISTRY")
	if registry == "" {
		return
	}
	regID, err := ObserveRoot(registry)
	if err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("DOT_TEST_COMMIT_CRASH_LIVE")
	id, err := ObserveRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	live, err := OpenRoot(path, id)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	d, err := openInitialCheckout(registry, regID, live)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := context.Background()
	s, err := loadSelectedState(d)
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the selected real publication boundary. Existing sequence
	// tests default to rename, before the parent directory fsync.
	boundary := os.Getenv("DOT_TEST_COMMIT_CRASH_BOUNDARY")
	if boundary == "" {
		boundary = "rename"
	}
	d.replaceStep = func(name string, action func() error) error {
		if err := action(); err != nil {
			return err
		}
		if name == boundary {
			if err := unix.Kill(os.Getpid(), unix.SIGKILL); err != nil {
				return err
			}
			t.Fatal("SIGKILL did not terminate child")
		}
		return nil
	}
	switch os.Getenv("DOT_TEST_COMMIT_CRASH_PHASE") {
	case "freeze":
		_, err = localFreeze(ctx, d, live, s.Workspace)
	case "pending":
		base, e := readBase(ctx, d, s)
		if e != nil {
			t.Fatal(e)
		}
		v, e := readFrozen(ctx, d, s, base, true)
		if e != nil {
			t.Fatal(e)
		}
		meta := binding.Metadata([]byte("review"), nil)
		expect := binding.InputDigest(binding.Hash(v.Descriptor), meta)
		_, err = prepareGuardedPending(ctx, d, live, sessionAssociation{Authority: s.Authority, Principal: s.Principal}, meta, expect)
	case "terminal":
		p, e := loadPending(ctx, d, s, true)
		if e != nil {
			t.Fatal(e)
		}
		revision, transaction, seq := testUUID(70), testUUID(71), "2"
		end := wire.RecoveryEnd{RecoveryRequest: recoveryQuery(*p, "commit"), Serving: s.Authority,
			Status: "ACCEPTED", Reason: "ACCEPTED", Input: &p.Record.Input, Base: &s.Base.Revision,
			BaseSeq: &s.Base.Sequence, Revision: &revision, Sequence: &seq, Transaction: &transaction}
		_, err = recordCommitTerminal(d, s, *p, end)
	case "target", "ready":
		p, e := loadPending(ctx, d, s, true)
		if e != nil {
			t.Fatal(e)
		}
		if s.Finalization == nil || (s.Finalization.Target == nil) != (os.Getenv("DOT_TEST_COMMIT_CRASH_PHASE") == "target") {
			t.Fatal("wrong finalization phase")
		}
		snapshot := crashAcceptedSnapshot(t, d, p)
		_, err = finalizeCommit(ctx, d, s, *p, &snapshot)
	case "cleanup":
		err = finishCommitCleanup(ctx, d, s)
	default:
		t.Fatal("unknown phase")
	}
	t.Fatal("publication crash not reached", err)
}

func TestCommitPublicationCrashSequence(t *testing.T) {
	h, q, live, snapshot := checkoutHostFixture(t)
	ctx := context.Background()
	fetch := func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error) {
		return snapshot, nil
	}
	if _, err := checkoutInitial(ctx, h, q, fetch, -1); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(live.path, "nested/fact")
	if err := os.WriteFile(path, []byte("frozen"), 0600); err != nil {
		t.Fatal(err)
	}
	var original pendingRecord
	var request, target string
	for _, phase := range []string{"freeze", "pending", "terminal", "target", "ready", "cleanup"} {
		t.Run(phase, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestCommitPublicationCrashChild$")
			cmd.Env = append(os.Environ(),
				"DOT_TEST_COMMIT_CRASH_REGISTRY="+h.RegistryPath,
				"DOT_TEST_COMMIT_CRASH_LIVE="+live.path,
				"DOT_TEST_COMMIT_CRASH_PHASE="+phase,
			)
			output, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				t.Fatalf("phase did not crash: %v: %s", err, output)
			}
			status, ok := exit.Sys().(syscall.WaitStatus)
			if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
				t.Fatalf("unexpected child status: %v: %s", exit, output)
			}
			d, err := openInitialCheckout(h.RegistryPath, h.RegistryID, live)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			s, err := loadSelectedState(d)
			if err != nil {
				t.Fatal(err)
			}
			switch phase {
			case "freeze":
				if s.Phase != "READY" || s.Package == nil || s.Pending != nil {
					t.Fatal("wrong frozen state", s)
				}
				base, err := readBase(ctx, d, s)
				if err != nil {
					t.Fatal(err)
				}
				v, err := readFrozen(ctx, d, s, base, true)
				if err != nil {
					t.Fatal(err)
				}
				request = v.Package.Request
				if request != s.Package.ID {
					t.Fatal("frozen key mismatch")
				}
				if err := os.WriteFile(path, []byte("later"), 0600); err != nil {
					t.Fatal(err)
				}
			case "pending", "terminal", "target":
				if s.Pending == nil || s.Pending.ID != request {
					t.Fatal("lost original pending key", s)
				}
				p, err := loadPending(ctx, d, s, true)
				if err != nil {
					t.Fatal(err)
				}
				if phase == "pending" {
					if s.Phase != "PENDING" || s.Finalization != nil {
						t.Fatal("wrong pending state", s)
					}
					original = p.Record
					meta := binding.Metadata([]byte("review"), nil)
					if _, err := prepareGuardedPending(ctx, d, live, sessionAssociation{Authority: s.Authority, Principal: s.Principal}, meta, p.Input.Digest); err == nil {
						t.Fatal("reopened pending authorized another preparation")
					}
				} else {
					if !sameJSON(original, p.Record) || s.Phase != "TERMINAL_FINALIZING" || s.Finalization == nil ||
						s.Finalization.Observation.End.Status != "ACCEPTED" {
						t.Fatal("terminal association changed", s)
					}
					if phase == "target" {
						if s.Finalization.Target == nil {
							t.Fatal("lost reserved target")
						}
						target = s.Finalization.Target.Generation.ID
					} else if s.Finalization.Target != nil {
						t.Fatal("premature target reservation")
					}
				}
				candidate, err := pendingCandidate(ctx, d, *p)
				if err != nil || string(candidate["nested/fact"].Bytes) != "frozen" {
					t.Fatal("approved bytes changed", err)
				}
			case "ready", "cleanup":
				if s.Phase != "READY" || s.Base == nil || s.Base.Revision != testUUID(70) ||
					s.Base.Generation.ID != target || s.Pending != nil || s.Finalization != nil || s.LatestCommit == nil ||
					!sameJSON(s.LatestCommit.Record, original) || s.CommitCleanup != (phase == "ready") {
					t.Fatal("wrong final state", s)
				}
				base, err := readBase(ctx, d, s)
				if err != nil || string(base["nested/fact"].Bytes) != "frozen" {
					t.Fatal("accepted base changed", err)
				}
				if phase == "ready" && os.Getenv("DOT_E6_DURABILITY_RECOVERY") == "1" {
					raw, err := d.ReadRecord()
					if err != nil {
						t.Fatal(err)
					}
					files := map[string][]byte{}
					for _, name := range []string{
						filepath.Join("pending", request, "manifest"),
						filepath.Join("packages", original.Package.ID, "manifest"),
						filepath.Join("generations", original.Base.Generation.ID, "manifest"),
					} {
						b, err := os.ReadFile(filepath.Join(d.root.path, name))
						if err != nil {
							t.Fatal(err)
						}
						files[name] = b
					}
					for _, failed := range []string{"file-sync", "dir-sync"} {
						// Reopen under a real lock for each recovery attempt, as
						// the production caller must after an uncertain publish.
						if failed == "dir-sync" {
							d.Close()
							d, err = openInitialCheckout(h.RegistryPath, h.RegistryID, live)
							if err != nil {
								t.Fatal(err)
							}
							defer d.Close()
						}
						err := d.syncSelectedRecordSteps(raw, func(name string, step func() error) error {
							if name == failed {
								return unix.EIO
							}
							return step()
						})
						if !errors.Is(err, unix.EIO) || !errors.Is(finishCommitCleanup(ctx, d, s), ErrUnsafe) ||
							!errors.Is(d.ReplaceRecord(raw), ErrUnsafe) {
							t.Fatal("failed recovery resync left publication or cleanup admissible", failed, err)
						}
						after, err := d.ReadRecord()
						if err != nil || string(after) != string(raw) {
							t.Fatal("selected bytes changed after failure", err)
						}
						for name, want := range files {
							b, err := os.ReadFile(filepath.Join(d.root.path, name))
							if err != nil || string(b) != string(want) {
								t.Fatal("recovery removed required protected bytes", name, err)
							}
						}
					}
					t.Log("E6_W04_RESYNC_FAILURE file_and_directory_eio=true publish_blocked=true cleanup_blocked=true exact_objects_retained=true")
				}
			}
			b, err := os.ReadFile(path)
			if err != nil || string(b) != "later" {
				t.Fatal("post-freeze live edit lost", b, err)
			}
			t.Logf("COMMIT_PUBLICATION_CRASH %s recovered", phase)
		})
		if t.Failed() {
			return
		}
	}
}
