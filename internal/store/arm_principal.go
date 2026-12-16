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
	return BootstrapListPrincipals(ctx, conn, q.PrincipalLimit(), after)
}
