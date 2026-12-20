package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// ServeSession dispatches a single authenticated read operation. The
// discriminator is used ONLY for routing; typed handlers revalidate the
// complete exact CONTROL and trusted identity before any protected access.
func (a Authority) ServeSession(ctx context.Context, input io.Reader, output io.Writer, trusted wire.Identity, spoolDir string, servingBinding ...string) error {
	if trusted.PrincipalID != wireUUID(a.Actor.Principal) || spoolDir == "" {
		return wire.ErrProtocol
	}
	if err := wire.ReadHello(input); err != nil {
		return err
	}
	if err := wire.WriteHelloAck(output, trusted); err != nil {
		return err
	}
	f, err := wire.ReadFrame(input)
	if err != nil || f.Type != wire.Control {
		return wire.ErrProtocol
	}
	// A client may authenticate and pause before sending its operation.
	// Recheck the live Principal at request admission, not only at SSH start.
	if err := RequireActivePrincipal(ctx, a.Conn, a.Actor.Principal); err != nil {
		return err
	}
	var route struct {
		Operation string `json:"operation"`
	}
	if err := json.Unmarshal(f.Payload, &route); err != nil {
		return wire.ErrProtocol
	}
	var prefix bytes.Buffer
	if err := wire.WriteFrame(&prefix, f); err != nil {
		return err
	}
	r := io.MultiReader(&prefix, input)
	switch route.Operation {
	case "arm_status":
		return serveARM(ctx, r, output, trusted, a.Conn, "ordinary", func(ctx context.Context, f func() error) error {
			if err := VerifyARMRole(ctx, a.Conn, "dot_runtime", a.Actor.Principal); err != nil {
				return err
			}
			return f()
		}, nil)
	case "commit":
		if len(servingBinding) < 1 {
			return wire.ErrProtocol
		}
		return a.ServeCommit(ctx, r, output, trusted, servingBinding[0], servingBinding[1:]...)
	case "result", "resolve":
		if len(servingBinding) < 1 {
			return wire.ErrProtocol
		}
		return a.ServeRecovery(ctx, r, output, trusted, servingBinding[0], servingBinding[1:]...)
	case "strand_add_v1":
		if len(servingBinding) < 1 {
			return wire.ErrProtocol
		}
		return a.ServeAdd(ctx, r, output, trusted, servingBinding[0], servingBinding[1:]...)
	case "repository_catalog", wire.RepositoryCatalogMetadataOperation, "repository_admit_v1", "strand_find_v1", "strand_list", "verify", "admin_list", "admin_grant", "admin_revoke":
		return a.ServeCatalog(ctx, r, output, trusted)
	case "show", "diff":
		return a.ServeDetail(ctx, r, output, trusted)
	case "log":
		return a.serveLogWithError(ctx, f, r, output, trusted, spoolDir)
	case "resolve_scope":
		return a.ServeScope(ctx, r, output, trusted)
	case "snapshot_batch_v1":
		return a.ServeSnapshotBatch(ctx, r, output, trusted)
	case "snapshot", "init_snapshot", "incremental_snapshot":
		return a.ServeSnapshot(ctx, r, output, trusted)
	default:
		return wire.ErrProtocol
	}
}

// ServeSnapshot admits exact pin under short scope locks, verifies full
// prefix and all bytes in a read snapshot, then reauthorizes each output.
// No grant locks are held across network writes or missing-set negotiation.
func (a Authority) ServeSnapshot(ctx context.Context, input io.Reader, output io.Writer, trusted wire.Identity) (retErr error) {
	if trusted.PrincipalID != wireUUID(a.Actor.Principal) {
		return wire.ErrProtocol
	}
	q, err := wire.ReadSnapshotRequest(input, trusted)
	if err != nil {
		return err
	}
	if q.BaseManifest == "" {
		if err := wire.RequireEOF(input); err != nil {
			return err
		}
	}
	repo, _ := history.ParseUUID(q.RepositoryID)
	strand, _ := history.ParseUUID(q.StrandID)
	s := history.Scope{Repository: repo, Strand: strand}
	admit := func(ctx context.Context) error {
		if q.Initialize {
			return a.locked(ctx, s, false, Operator, func(pgx.Tx, Role) error { return nil })
		}
		return a.AdmitRead(ctx, s)
	}
	g := &responseGuard{w: output}
	defer func() { retErr = g.diagnose(ctx, q.Operation(), retErr, admit) }()
	m, content, err := a.snapshotData(ctx, s, q)
	if err != nil {
		return err
	}
	sender := wire.NewProtectedSender(ctx, g, admit)
	if q.BaseManifest != "" {
		return wire.SendIncrementalSnapshot(sender.Send, input, q, m, content)
	}
	return wire.SendSnapshot(sender.Send, q, m, content)
}

// snapshotData uses the same exact pin admission, history and content validation in both transports.
func (a Authority) snapshotData(ctx context.Context, s history.Scope, q wire.SnapshotRequest) (wire.SnapshotManifest, map[binding.Digest][]byte, error) {
	var err error
	var explicit *history.UUID
	if q.RevisionID != "" {
		id, err := history.ParseUUID(q.RevisionID)
		if err != nil {
			return wire.SnapshotManifest{}, nil, err
		}
		explicit = &id
	}
	var p Pin
	var checked Pin
	var files map[string]File
	if q.CheckHead {
		if err = a.AdmitRead(ctx, s); err != nil {
			return wire.SnapshotManifest{}, nil, err
		}
		files, p, checked, err = (Reader{Conn: a.Conn}).ReadContinuousSnapshotBytes(ctx, s, q)
		if err != nil {
			return wire.SnapshotManifest{}, nil, err
		}
	} else {
		var missing bool
		if q.Initialize {
			err = a.locked(ctx, s, false, Operator, func(tx pgx.Tx, _ Role) error {
				var e error
				p, e = head(ctx, tx, s)
				if e != nil {
					return e
				}
				if p.Sequence != 0 {
					return ErrUnavailable
				}
				return nil
			})
		} else {
			p, missing, err = a.pinLog(ctx, s, explicit)
		}
		if err != nil {
			return wire.SnapshotManifest{}, nil, err
		}
		files, err = (Reader{Conn: a.Conn}).ReadSnapshotBytes(ctx, s, p)
		if err != nil {
			return wire.SnapshotManifest{}, nil, err
		}
		if missing {
			return wire.SnapshotManifest{}, nil, ErrUnavailable
		}
	}
	if _, err := ParseIgnore(files[".dotignore"].Bytes); err != nil {
		return wire.SnapshotManifest{}, nil, history.ErrIntegrity
	}
	entries := make(map[string]history.Entry, len(files))
	content := make(map[binding.Digest][]byte, len(files))
	for path, f := range files {
		entries[path] = f.Entry
		if old, ok := content[f.Entry.Content.Digest]; ok && !bytes.Equal(old, f.Bytes) {
			return wire.SnapshotManifest{}, nil, history.ErrIntegrity
		}
		content[f.Entry.Content.Digest] = f.Bytes
	}
	d, err := history.BaseDigest(s, p.ID, p.Sequence, entries)
	if err != nil {
		return wire.SnapshotManifest{}, nil, err
	}
	m := wire.SnapshotManifest{Revision: p.ID, Sequence: p.Sequence, Entries: entries, Digest: d}
	if q.CheckHead {
		m.CheckedHead = wireUUID(checked.ID)
		m.CheckedSequence = strconv.FormatUint(checked.Sequence, 10)
	}
	return m, content, nil
}

// Preserve the internal adapter's no-output-on-error contract. At the
// public SSH boundary a pre-disclosure failure can carry a sanitized code.
// After any result frame has been attempted, close incomplete instead.
type responseGuard struct {
	w         io.Writer
	attempted bool
}

func (g *responseGuard) Write(p []byte) (int, error) {
	g.attempted = true
	return g.w.Write(p)
}

// Once even a partial frame has been attempted, close incomplete. Remote
// integrity is disclosable only to a freshly authorized reader or owner.
func (g *responseGuard) diagnose(ctx context.Context, op string, cause error, admit func(context.Context) error) error {
	if cause == nil || g.attempted || ctx.Err() != nil {
		return cause
	}
	code := wire.ErrRemoteDenied
	switch {
	case errors.Is(cause, ErrUnavailable):
	case errors.Is(cause, history.ErrIntegrity):
		if err := admit(ctx); err == nil {
			code = wire.ErrRemoteIntegrity
		} else if !errors.Is(err, ErrUnavailable) {
			return cause
		}
	default:
		return cause
	}
	if err := wire.WriteDiagnostic(g, op, code); err != nil {
		return err
	}
	return cause
}

func (a Authority) serveLogWithError(ctx context.Context, f wire.Frame, input io.Reader, output io.Writer, trusted wire.Identity, spoolDir string) error {
	g := &responseGuard{w: output}
	err := a.ServeLog(ctx, input, g, trusted, spoolDir)
	if err == nil || g.attempted {
		return err
	}
	var raw bytes.Buffer
	if wire.WriteFrame(&raw, f) != nil {
		return err
	}
	q, parseErr := wire.ReadLogRequest(&raw, trusted)
	if parseErr != nil {
		return err
	}
	status := ""
	if errors.Is(err, ErrUnavailable) {
		status = wire.ErrLogDenied.Error()
	} else if errors.Is(err, history.ErrIntegrity) || errors.Is(err, history.ErrLimit) {
		repo, _ := history.ParseUUID(q.RepositoryID)
		strand, _ := history.ParseUUID(q.StrandID)
		if a.AdmitRead(ctx, history.Scope{Repository: repo, Strand: strand}) != nil {
			status = wire.ErrLogDenied.Error()
		} else if errors.Is(err, history.ErrIntegrity) {
			status = wire.ErrLogIntegrity.Error()
		} else {
			status = wire.ErrLogLimit.Error()
		}
	}
	if status != "" {
		if e := wire.WriteLogError(output, status); e != nil {
			return e
		}
	}
	return err
}
