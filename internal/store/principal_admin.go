package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

const (
	PrincipalNameMaxBytes = wire.ARMPrincipalNameBytes
	PrincipalDefaultPage  = wire.ARMPrincipalDefaultPage
	PrincipalMaxPage      = wire.ARMPrincipalMaxPage
)

type PrincipalRecord = wire.ARMPrincipal
type PrincipalPage = wire.ARMPrincipalPage

// BootstrapPrincipal uses the existing dedicated bootstrap connection.
// Principal identity is never recycled, deleted, or granted by creation.
func BootstrapPrincipal(ctx context.Context, conn *pgx.Conn, name string) (PrincipalRecord, error) {
	return bootstrapPrincipal(ctx, conn, name, beginAuthority)
}
func bootstrapPrincipal(ctx context.Context, conn *pgx.Conn, name string, begin bootstrapBegin) (PrincipalRecord, error) {
	var zero PrincipalRecord
	if !wire.ValidARMPrincipalName(name) {
		return zero, ErrInvalidInput
	}
	tx, err := begin(ctx, conn)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback(ctx)
	id, err := history.AllocateUUID()
	if err != nil {
		return zero, err
	}
	var actual pgtype.UUID
	var label string
	err = tx.QueryRow(ctx, `INSERT INTO dot.principals(principal_id,display_label) VALUES($1,$2)
		RETURNING principal_id,display_label`, sqlID(id), name).Scan(&actual, &label)
	if errors.Is(err, pgx.ErrNoRows) {
		return zero, bootstrapNoChange(ctx, tx)
	}
	if err != nil {
		return zero, err
	}
	if !actual.Valid || uuid(actual) != id || label != name {
		return zero, bootstrapNoChange(ctx, tx)
	}
	if err = tx.Commit(ctx); err != nil {
		return zero, disclosureError(err)
	}
	return PrincipalRecord{PrincipalID: wireUUID(id), Name: label}, nil
}

// RequireActivePrincipal checks a live identity, not a historical owner.
func RequireActivePrincipal(ctx context.Context, conn *pgx.Conn, id history.UUID) error {
	var active bool
	if err := conn.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM dot.principals WHERE principal_id=$1 AND retired_at IS NULL)", sqlID(id)).Scan(&active); err != nil {
		return err
	}
	if !active {
		return ErrUnavailable
	}
	return nil
}

func BootstrapPrincipalExists(ctx context.Context, conn *pgx.Conn, id history.UUID) error {
	return RequireActivePrincipal(ctx, conn, id)
}

// PrincipalPage is a bounded administrative read, not a snapshot spanning
// multiple requests. next_after is the final emitted UUID, or empty at end.
func BootstrapListPrincipals(ctx context.Context, conn *pgx.Conn, limit int, after *history.UUID) (PrincipalPage, error) {
	return listPrincipals(ctx, conn, limit, after, false)
}
func listPrincipals(ctx context.Context, conn *pgx.Conn, limit int, after *history.UUID, retired bool) (PrincipalPage, error) {
	zero := PrincipalPage{}
	if limit < 1 || limit > PrincipalMaxPage {
		return zero, ErrInvalidInput
	}
	// The creation contract bounds new labels by 1024 bytes. A legacy
	// operator-inserted oversized label must not block discovery of its ID
	// or later entries. Indicate omission explicitly, never truncate silently.
	const fields = `SELECT principal_id,CASE WHEN octet_length(display_label)<=$1 THEN display_label ELSE NULL END,octet_length(display_label),retired_at,retired_by FROM dot.principals WHERE ((retired_at IS NOT NULL) = $2) `
	var rows pgx.Rows
	var err error
	if after == nil {
		rows, err = conn.Query(ctx, fields+"ORDER BY principal_id LIMIT $3", PrincipalNameMaxBytes, retired, limit+1)
	} else {
		rows, err = conn.Query(ctx, fields+"AND principal_id>$3 ORDER BY principal_id LIMIT $4", PrincipalNameMaxBytes, retired, sqlID(*after), limit+1)
	}
	if err != nil {
		return zero, err
	}
	defer rows.Close()
	out := PrincipalPage{Principals: make([]PrincipalRecord, 0, limit)}
	for rows.Next() {
		var id pgtype.UUID
		var label pgtype.Text
		var n int32
		var at pgtype.Timestamptz
		var by pgtype.UUID
		if err = rows.Scan(&id, &label, &n, &at, &by); err != nil {
			return zero, err
		}
		if !id.Valid || n < 0 || label.Valid && (n > 0 && !validLabel(label.String) || len(label.String) != int(n) || n > PrincipalNameMaxBytes) || !label.Valid && n <= PrincipalNameMaxBytes {
			return zero, history.ErrIntegrity
		}
		if retired != at.Valid || retired != by.Valid || (retired && (at.InfinityModifier != pgtype.Finite || uuid(by) == uuid(id))) {
			return zero, history.ErrIntegrity
		}
		if len(out.Principals) == limit {
			out.NextAfter = out.Principals[len(out.Principals)-1].PrincipalID
			continue
		}
		r := PrincipalRecord{PrincipalID: wireUUID(uuid(id))}
		if retired {
			r.RetiredAt, r.RetiredBy = at.Time.UTC().Format(time.RFC3339Nano), wireUUID(uuid(by))
		}
		if label.Valid {
			r.Name = label.String
		} else {
			r.LabelOmitted = true
			r.LabelBytes = n
		}
		out.Principals = append(out.Principals, r)
	}
	if err = rows.Err(); err != nil {
		return zero, err
	}
	return out, nil
}
