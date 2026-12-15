package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// pinLog admits the selected identity under fresh short scope locks. The
// expensive full-prefix read runs after releasing locks. Missing explicit
// IDs are verified against the admitted current prefix, never silently
// replaced by current head for output.
func (a Authority) pinLog(ctx context.Context, s history.Scope, explicit *history.UUID) (Pin, bool, error) {
	var p Pin
	var missing bool
	err := a.locked(ctx, s, false, Operator, func(tx pgx.Tx, _ Role) error {
		var err error
		p, err = head(ctx, tx, s)
		if err != nil || explicit == nil {
			return err
		}
		var n int64
		err = tx.QueryRow(ctx, "SELECT seq FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2 AND revision_id=$3", append(scopeArgs(s), sqlID(*explicit))...).Scan(&n)
		if errors.Is(err, pgx.ErrNoRows) {
			missing = true
			return nil
		}
		if err != nil {
			return err
		}
		if n < 0 || uint64(n) > p.Sequence {
			return corrupt("log pin")
		}
		p = Pin{*explicit, uint64(n)}
		return nil
	})
	return p, missing, err
}

func wireUUID(id history.UUID) string {
	s := hex.EncodeToString(id[:])
	return s[:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:]
}

// ServeLog is an internal first read-only adapter. The caller must supply
// trusted host identity and a private operator-controlled spool directory.
// Request input must contain exactly one typed CONTROL then EOF. No public
// SSH entry point is enabled by this function.
func (a Authority) ServeLog(ctx context.Context, input io.Reader, output io.Writer, trusted wire.Identity, spoolDir string) error {
	if trusted.PrincipalID != wireUUID(a.Actor.Principal) || spoolDir == "" {
		return wire.ErrProtocol
	}
	q, err := wire.ReadLogRequest(input, trusted)
	if err != nil {
		return err
	}
	if err = wire.RequireEOF(input); err != nil {
		return err
	}
	repo, err := history.ParseUUID(q.RepositoryID)
	if err != nil {
		return err
	}
	strand, err := history.ParseUUID(q.StrandID)
	if err != nil {
		return err
	}
	s := history.Scope{Repository: repo, Strand: strand}
	var explicit *history.UUID
	if q.RevisionID != "" {
		id, err := history.ParseUUID(q.RevisionID)
		if err != nil {
			return err
		}
		explicit = &id
	}
	p, missing, err := a.pinLog(ctx, s, explicit)
	if err != nil {
		return err
	}
	var limit *uint64
	if q.Limit != 0 {
		limit = &q.Limit
	}
	if missing {
		one := uint64(1)
		limit = &one
	}
	log, err := (Reader{Conn: a.Conn}).Log(ctx, s, p, limit, q.Message)
	if err != nil {
		return err
	}
	if missing {
		return ErrUnavailable
	}
	f, err := os.CreateTemp(spoolDir, "dot-log-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	var size uint64
	line := func(b []byte) error {
		b = append(b, '\n')
		bound := 1024
		if q.Message {
			bound = wire.MaxLogLine
		}
		if len(b) > bound || uint64(len(b)) > wire.MaxSpool-size {
			return history.ErrLimit
		}
		n, err := f.Write(b)
		if err != nil {
			return err
		}
		if n != len(b) {
			return io.ErrShortWrite
		}
		_, _ = h.Write(b)
		size += uint64(n)
		return nil
	}
	b, err := wire.EncodeLogPin(wireUUID(p.ID), p.Sequence)
	if err != nil {
		return err
	}
	if err = line(b); err != nil {
		return err
	}
	for i, item := range log.Entries {
		row := wire.LogItem{
			RevisionID: wireUUID(item.RevisionID), Sequence: strconv.FormatUint(item.Sequence, 10),
			TransactionID: wireUUID(item.TransactionID), BaseRevisionID: wireUUID(item.BaseRevisionID),
			BaseSequence: strconv.FormatUint(item.BaseSequence, 10), OwnerPrincipalID: wireUUID(item.Owner),
			RequestID: wireUUID(item.Request),
		}
		if q.Message {
			if len(log.Messages) != len(log.Entries) {
				return corrupt("log message count")
			}
			b, err = json.Marshal(wire.HumanLogItem{LogItem: row, Message: log.Messages[i]})
		} else {
			b, err = wire.EncodeLogItem(row)
		}
		if err != nil {
			return err
		}
		if err = line(b); err != nil {
			return err
		}
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	spec := wire.StreamSpec{Kind: "log_items", Length: size, Digest: hex.EncodeToString(h.Sum(nil))}
	completion, err := wire.DecodeLogItems(f, q, spec)
	if err != nil || completion.ItemCount != uint64(len(log.Entries)) || completion.RevisionID != wireUUID(p.ID) {
		return corrupt("staged log")
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	sender := wire.NewProtectedSender(ctx, output, func(ctx context.Context) error {
		return a.AdmitRead(ctx, s)
	})
	if err = wire.SendStream(sender.Send, f, spec); err != nil {
		return err
	}
	return wire.WriteLogEnd(sender.Send, q, completion)
}
