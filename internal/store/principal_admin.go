package store

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

type PrincipalRecord struct {
	PrincipalID string `json:"principal_id"`
	Name        string `json:"display_label"`
}

// BootstrapPrincipal uses the existing dedicated bootstrap connection.
// Principal identity is never recycled, deleted, or granted by creation.
func BootstrapPrincipal(ctx context.Context, conn *pgx.Conn, name string) (PrincipalRecord, error) {
	var zero PrincipalRecord
	if !validLabel(name) || len(name) > 1024 {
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
func BootstrapListPrincipals(ctx context.Context, conn *pgx.Conn) ([]PrincipalRecord, error) {
	out := []PrincipalRecord{}
	rows, err := conn.Query(ctx, "SELECT principal_id,display_label FROM dot.principals ORDER BY principal_id LIMIT $1", wire.MaxCatalogRows+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id pgtype.UUID
		var name string
		if err = rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		if !id.Valid || !validLabel(name) {
			return nil, history.ErrIntegrity
		}
		out = append(out, PrincipalRecord{PrincipalID: wireUUID(uuid(id)), Name: name})
		if len(out) > wire.MaxCatalogRows {
			return nil, history.ErrLimit
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
