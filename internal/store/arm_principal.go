package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// Gate this ability independently of B and the future ordinary-key helper.
// Uses fixed schema and grant checks under the freshly admitted management role.
func armPrincipalAvailable(ctx context.Context, conn *pgx.Conn) bool {
	var ok bool
	e := conn.QueryRow(ctx, `SELECT current_user='dot_bootstrap'
		AND pg_catalog.has_table_privilege(current_user,'dot.principals','SELECT')
		AND pg_catalog.has_table_privilege(current_user,'dot.principals','INSERT')
		AND EXISTS (SELECT 1 FROM pg_catalog.pg_attribute
			WHERE attrelid='dot.principals'::regclass AND attname='display_label'
			AND atttypid='pg_catalog.text'::regtype AND NOT attisdropped)`).Scan(&ok)
	return e == nil && ok
}
func armRetirementAvailable(ctx context.Context, conn *pgx.Conn) bool {
	var ok bool
	e := conn.QueryRow(ctx, `SELECT COALESCE(pg_catalog.has_function_privilege(current_user,
		pg_catalog.to_regprocedure('dot.retire_principal(uuid,uuid)'), 'EXECUTE'), false)`).Scan(&ok)
	return e == nil && ok
}

func armPrincipal(ctx context.Context, conn *pgx.Conn, q wire.ARMRequest) (wire.ARMPrincipalPage, error) {
	if q.Operation == "arm_principal_create" {
		r, e := bootstrapPrincipal(ctx, conn, q.Name, beginARMTransaction)
		if e != nil {
			return wire.ARMPrincipalPage{}, e
		}
		return wire.ARMPrincipalPage{Principals: []wire.ARMPrincipal{r}}, nil
	}
	var after *history.UUID
	if q.After != "" {
		id, e := history.ParseUUID(q.After)
		if e != nil {
			return wire.ARMPrincipalPage{}, e
		}
		after = &id
	}
	return listPrincipals(ctx, conn, q.PrincipalLimit(), after, q.Operation == "arm_principal_list_retired")
}

func retireARMPrincipal(ctx context.Context, conn *pgx.Conn, actor history.UUID, q wire.ARMRequest) (wire.ARMPrincipalPage, error) {
	target, err := history.ParseUUID(q.TargetPrincipal)
	if err != nil || target == actor {
		return wire.ARMPrincipalPage{}, ErrUnavailable
	}
	tx, err := beginARMTransaction(ctx, conn)
	if err != nil {
		return wire.ARMPrincipalPage{}, err
	}
	defer tx.Rollback(ctx)
	var outcome string
	if err = tx.QueryRow(ctx, "SELECT dot.retire_principal($1,$2)", sqlID(target), sqlID(actor)).Scan(&outcome); err != nil {
		return wire.ARMPrincipalPage{}, err
	}
	switch outcome {
	case "RETIRED", "ALREADY_RETIRED":
		if err = tx.Commit(ctx); err != nil {
			return wire.ARMPrincipalPage{}, disclosureError(err)
		}
		return wire.ARMPrincipalPage{Principals: []wire.ARMPrincipal{{PrincipalID: q.TargetPrincipal}}}, nil
	case "HAS_REPOSITORY_GRANTS":
		return wire.ARMPrincipalPage{}, errARMPrincipalInUse
	case "UNAVAILABLE":
		return wire.ARMPrincipalPage{}, ErrUnavailable
	default:
		return wire.ARMPrincipalPage{}, history.ErrIntegrity
	}
}
