package store

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"sort"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

func readDetailRevision(rev history.Revision) (*wire.DetailRevision, error) {
	r := &wire.DetailRevision{ID: wireUUID(rev.ID), Sequence: strconv.FormatUint(rev.Sequence, 10),
		ChangeCount: strconv.FormatUint(rev.Count, 10), Commitment: hex.EncodeToString(rev.Digest[:])}
	if rev.Transaction == nil {
		return r, nil
	}
	t := rev.Transaction
	if err := validateMetadata(t.Metadata, true); err != nil {
		return nil, history.ErrIntegrity
	}
	tx, owner, req, input := wireUUID(t.ID), wireUUID(t.Owner), wireUUID(t.Request), hex.EncodeToString(t.Input[:])
	d := decoder{b: t.Metadata}
	d.tag("DOT-COMMIT-METADATA-V1")
	msg := string(d.field(4096))
	if d.flag() == 1 {
		c := string(d.field(32768))
		r.Context = &c
	}
	if !d.complete() {
		return nil, history.ErrIntegrity
	}
	r.Transaction, r.Owner, r.Request, r.Input, r.Message, r.Metadata = &tx, &owner, &req, &input, &msg, t.Metadata
	return r, nil
}

// Resolve explicit revisions and verify both endpoints in one consistent
// snapshot. Missing references first validate the admitted current prefix.
func detailPin(ctx context.Context, tx pgx.Tx, s history.Scope, id history.UUID, current Pin) (Pin, error) {
	var n int64
	err := tx.QueryRow(ctx, "SELECT seq FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2 AND revision_id=$3",
		append(scopeArgs(s), sqlID(id))...).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		if _, _, err := load(ctx, tx, s, current, nil); err != nil {
			return Pin{}, err
		}
		return Pin{}, ErrUnavailable
	}
	if err != nil {
		return Pin{}, err
	}
	if n < 0 || uint64(n) > current.Sequence {
		return Pin{}, history.ErrIntegrity
	}
	return Pin{ID: id, Sequence: uint64(n)}, nil
}

func (r Reader) detail(ctx context.Context, s history.Scope, q wire.DetailRequest, admitted Pin) (wire.DetailResult, []byte, error) {
	out := wire.DetailResult{Query: q, Manifest: []wire.DetailEntry{}, Versions: []wire.DetailVersion{}, Changes: []wire.DetailChange{}}
	var data []byte
	first, _ := history.ParseUUID(q.First)
	err := r.read(ctx, func(tx pgx.Tx) error {
		p := admitted
		var from, to Pin
		var earlier *Pin
		if q.Mode == "revision" {
			var err error
			from, err = detailPin(ctx, tx, s, first, admitted)
			if err != nil {
				return err
			}
			p = from
			if q.Operation == "diff" {
				second, _ := history.ParseUUID(q.Second)
				to, err = detailPin(ctx, tx, s, second, admitted)
				if err != nil {
					return err
				}
				low, high := from, to
				if low.Sequence > high.Sequence {
					low, high = high, low
				}
				p, earlier = high, &low
			}
		}
		v, low, err := load(ctx, tx, s, p, earlier)
		if err != nil {
			return err
		}
		out.Pin, out.PinSequence = wireUUID(p.ID), strconv.FormatUint(p.Sequence, 10)
		if q.Operation == "diff" {
			out.Comparison = "not_supported"
			if q.Mode == "version" {
				second, _ := history.ParseUUID(q.Second)
				a, aok := v.Version(first)
				b, bok := v.Version(second)
				if !aok || !bok {
					return ErrUnavailable
				}
				x, y := wire.DetailVersionOf(a), wire.DetailVersionOf(b)
				out.FromVersion, out.ToVersion = &x, &y
				c := history.CompareVersions(a, b)
				out.Operation, out.Changes = c.Operation, wire.DetailChangesOf(c.Changes)
				return nil
			}
			high, err := v.Snapshot(p.ID, p.Sequence)
			if err != nil {
				return err
			}
			if from.Sequence > to.Sequence {
				low, high = high, low
			}
			out.From = &wire.LogPin{RevisionID: wireUUID(from.ID), Sequence: strconv.FormatUint(from.Sequence, 10)}
			out.To = &wire.LogPin{RevisionID: wireUUID(to.ID), Sequence: strconv.FormatUint(to.Sequence, 10)}
			out.Changes = wire.DetailChangesOf(history.Diff(low, high))
			return nil
		}
		switch q.Mode {
		case "revision":
			m, err := v.Snapshot(p.ID, p.Sequence)
			if err != nil {
				return err
			}
			revs, err := revisions(ctx, tx, s, p.Sequence, p.Sequence)
			if err != nil {
				return err
			}
			out.Revision, err = readDetailRevision(revs[0])
			if err != nil {
				return err
			}
			if q.Path != "" {
				e, ok := m[q.Path]
				if !ok {
					return ErrUnavailable
				}
				row := wire.DetailEntryOf(q.Path, e)
				out.Manifest, out.Selected = []wire.DetailEntry{row}, &row.Content
				if q.Raw {
					data, err = readBytes(ctx, tx, s, e.Content)
				}
				return err
			}
			paths := make([]string, 0, len(m))
			for path := range m {
				paths = append(paths, path)
			}
			sort.Strings(paths)
			for _, path := range paths {
				out.Manifest = append(out.Manifest, wire.DetailEntryOf(path, m[path]))
			}
		case "version":
			e, ok := v.Version(first)
			if !ok {
				return ErrUnavailable
			}
			row := wire.DetailVersionOf(e)
			out.Versions, out.Selected = []wire.DetailVersion{row}, row.Content
			if q.Raw {
				if e.Content == nil {
					return ErrUnavailable
				}
				data, err = readBytes(ctx, tx, s, *e.Content)
			}
			return err
		case "asset":
			vs, ok := v.AssetVersions(first)
			if !ok {
				return ErrUnavailable
			}
			for _, e := range vs {
				out.Versions = append(out.Versions, wire.DetailVersionOf(e))
			}
		case "transaction":
			var seq int64
			err := tx.QueryRow(ctx, "SELECT seq FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2 AND transaction_id=$3 AND seq<=$4",
				append(scopeArgs(s), sqlID(first), int64(p.Sequence))...).Scan(&seq)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrUnavailable
			}
			if err != nil {
				return err
			}
			if seq <= 0 {
				return history.ErrIntegrity
			}
			revs, err := revisions(ctx, tx, s, uint64(seq), uint64(seq))
			if err != nil {
				return err
			}
			out.Revision, err = readDetailRevision(revs[0])
			if err != nil {
				return err
			}
			for _, e := range v.RevisionVersions(uint64(seq)) {
				out.Versions = append(out.Versions, wire.DetailVersionOf(e))
			}
		default:
			return ErrInvalidInput
		}
		return nil
	})
	if err != nil {
		return wire.DetailResult{}, nil, err
	}
	return out, data, nil
}

func (a Authority) ServeDetail(ctx context.Context, input io.Reader, output io.Writer, trusted wire.Identity) error {
	if trusted.PrincipalID != wireUUID(a.Actor.Principal) {
		return wire.ErrProtocol
	}
	q, err := wire.ReadDetailRequest(input, trusted)
	if err != nil || wire.RequireEOF(input) != nil {
		return wire.ErrProtocol
	}
	repo, _ := history.ParseUUID(q.RepositoryID)
	strand, _ := history.ParseUUID(q.StrandID)
	s := history.Scope{Repository: repo, Strand: strand}
	p, _, err := a.pinLog(ctx, s, nil)
	var r wire.DetailResult
	var data []byte
	if err == nil {
		r, data, err = (Reader{Conn: a.Conn}).detail(ctx, s, q, p)
	}
	if err != nil {
		status := ""
		if errors.Is(err, ErrUnavailable) {
			status = wire.ErrLogDenied.Error()
		} else if errors.Is(err, history.ErrIntegrity) || errors.Is(err, history.ErrLimit) {
			if a.AdmitRead(ctx, s) != nil {
				status = wire.ErrLogDenied.Error()
			} else if errors.Is(err, history.ErrIntegrity) {
				status = wire.ErrLogIntegrity.Error()
			} else {
				status = wire.ErrLogLimit.Error()
			}
		}
		if status != "" {
			if e := wire.WriteDetailError(output, q.Operation, status); e != nil {
				return e
			}
		}
		return err
	}
	sender := wire.NewProtectedSender(ctx, output, func(ctx context.Context) error {
		return a.AdmitRead(ctx, s)
	})
	return wire.SendDetail(sender.Send, q, r, data)
}
