package store

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/yintaitech/dot/internal/history"
)

const (
	PrincipalNameMaxBytes = 1024
	PrincipalDefaultPage  = 1000
	PrincipalMaxPage      = 4096
)

type PrincipalRecord struct {
	PrincipalID  string `json:"principal_id"`
	Name         string `json:"display_label"`
	LabelOmitted bool   `json:"display_label_omitted,omitempty"`
	LabelBytes   int32  `json:"display_label_bytes,omitempty"`
}

// BootstrapPrincipal uses the existing dedicated bootstrap connection.
// Principal identity is never recycled, deleted, or granted by creation.
func BootstrapPrincipal(ctx context.Context, conn *pgx.Conn, name string) (PrincipalRecord, error) {
	var zero PrincipalRecord
	if !validLabel(name) || len(name) > PrincipalNameMaxBytes {
		return zero, ErrInvalidInput
	}
	tx, err := beginAuthority(ctx, conn)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback(ctx)
	id, err := history.AllocateUUID()
	if err != nil {
		return zero, err
	}
	if _, err = tx.Exec(ctx, "INSERT INTO dot.principals(principal_id,display_label) VALUES($1,$2)", sqlID(id), name); err != nil {
		return zero, err
	}
	if err = tx.Commit(ctx); err != nil {
		return zero, disclosureError(err)
	}
	return PrincipalRecord{PrincipalID: wireUUID(id), Name: name}, nil
}
func BootstrapPrincipalExists(ctx context.Context, conn *pgx.Conn, id history.UUID) error {
	var exists bool
	if err := conn.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM dot.principals WHERE principal_id=$1)", sqlID(id)).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrUnavailable
	}
	return nil
}

// PrincipalPage is a bounded administrative read, not a snapshot spanning
// multiple requests. next_after is the final emitted UUID, or empty at end.
type PrincipalPage struct {
	Principals []PrincipalRecord `json:"principals"`
	NextAfter  string            `json:"next_after"`
}

func BootstrapListPrincipals(ctx context.Context, conn *pgx.Conn, limit int, after *history.UUID) (PrincipalPage, error) {
	zero := PrincipalPage{}
	if limit < 1 || limit > PrincipalMaxPage {
		return zero, ErrInvalidInput
	}
	// The creation contract bounds new labels by 1024 bytes. A legacy
	// operator-inserted oversized label must not block discovery of its ID
	// or later entries. Indicate omission explicitly, never truncate silently.
	const fields = `SELECT principal_id,CASE WHEN octet_length(display_label)<=$1 THEN display_label ELSE NULL END,octet_length(display_label) FROM dot.principals `
	var rows pgx.Rows
	var err error
	if after == nil {
		rows, err = conn.Query(ctx, fields+"ORDER BY principal_id LIMIT $2", PrincipalNameMaxBytes, limit+1)
	} else {
		rows, err = conn.Query(ctx, fields+"WHERE principal_id>$2 ORDER BY principal_id LIMIT $3", PrincipalNameMaxBytes, sqlID(*after), limit+1)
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
		if err = rows.Scan(&id, &label, &n); err != nil {
			return zero, err
		}
		if !id.Valid || n < 0 || label.Valid && (n > 0 && !validLabel(label.String) || len(label.String) != int(n) || n > PrincipalNameMaxBytes) || !label.Valid && n <= PrincipalNameMaxBytes {
			return zero, history.ErrIntegrity
		}
		if len(out.Principals) == limit {
			out.NextAfter = out.Principals[len(out.Principals)-1].PrincipalID
			continue
		}
		r := PrincipalRecord{PrincipalID: wireUUID(uuid(id))}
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
