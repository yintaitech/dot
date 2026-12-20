package store

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/yintaitech/dot/internal/e4metrics"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// ARMAdmission serializes a bounded local observation or mutation against
// credential revocation. It must never wrap client input or output.
type ARMAdmission func(context.Context, func() error) error

// ErrARMContention can only be raised by admission before the operation
// closure runs. No database result may masquerade as a guard refusal.
var ErrARMContention = errors.New("management admission guard busy")

func VerifyARMRole(ctx context.Context, c *pgx.Conn, role string, actor history.UUID) error {
	var ok bool
	e := c.QueryRow(ctx, `SELECT current_user=$1 AND
		pg_catalog.to_regclass('dot.namespaces') IS NOT NULL AND
		pg_catalog.to_regclass('dot.repository_grants') IS NOT NULL AND
		pg_catalog.has_table_privilege(current_user,'dot.namespaces','SELECT') AND
		pg_catalog.has_table_privilege(current_user,'dot.repository_grants','SELECT') AND
		($1<>'dot_bootstrap' OR (
			pg_catalog.has_table_privilege(current_user,'dot.namespaces','INSERT') AND
			pg_catalog.has_table_privilege(current_user,'dot.repositories','INSERT') AND
			pg_catalog.has_table_privilege(current_user,'dot.repository_grants','INSERT'))) AND
		EXISTS (SELECT 1 FROM dot.principals WHERE principal_id=$2 AND retired_at IS NULL)`, role, sqlID(actor)).Scan(&ok)
	if e != nil {
		return e
	}
	if !ok {
		return ErrUnavailable
	}
	return nil
}
func beginARMTransaction(ctx context.Context, c *pgx.Conn) (pgx.Tx, error) {
	tx, e := c.Begin(ctx)
	if e != nil {
		return nil, e
	}
	if _, e = tx.Exec(ctx, "SET LOCAL lock_timeout='2s'; SET LOCAL statement_timeout='10s'; SET LOCAL synchronous_commit=on"); e != nil {
		tx.Rollback(ctx)
		return nil, e
	}
	return tx, nil
}

func armInventory(ctx context.Context, c *pgx.Conn, actor history.UUID, q wire.ARMRequest) ([]wire.ARMItem, error) {
	tx, e := beginARMTransaction(ctx, c)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback(ctx)
	var rows pgx.Rows
	if q.Operation == "arm_namespace_list" {
		rows, e = tx.Query(ctx, `SELECT namespace_id,name FROM dot.namespaces ORDER BY namespace_id LIMIT $1`, wire.MaxARMRows+1)
	} else {
		// The presence row distinguishes a missing namespace from an existing
		// namespace containing no repositories, in the same statement snapshot.
		rows, e = tx.Query(ctx, `SELECT n.namespace_id,r.repository_id,n.name||'/'||r.name,coalesce(g.role,0)
		FROM dot.namespaces n LEFT JOIN dot.repositories r ON r.namespace_id=n.namespace_id
		LEFT JOIN dot.repository_grants g ON g.repository_id=r.repository_id AND g.principal_id=$1
		WHERE ($2='' OR n.name=$2) AND ($2<>'' OR r.repository_id IS NOT NULL)
		ORDER BY r.repository_id LIMIT $3`, sqlID(actor), q.Name, wire.MaxARMRows+1)
	}
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []wire.ARMItem{}
	present := false
	for rows.Next() {
		present = true
		if len(out) == wire.MaxARMRows {
			return nil, history.ErrLimit
		}
		var ns, repo pgtype.UUID
		item := wire.ARMItem{}
		if q.Operation == "arm_namespace_list" {
			e = rows.Scan(&ns, &item.Name)
		} else {
			var name pgtype.Text
			var role int16
			e = rows.Scan(&ns, &repo, &name, &role)
			if e == nil && !repo.Valid {
				continue
			}
			if e == nil && (!name.Valid || (role != 0 && role != 2 && role != 3)) {
				return nil, history.ErrIntegrity
			}
			item.RepositoryID, item.Name, item.Role = wireUUID(uuid(repo)), name.String, roleText(Role(role))
			item.NamespaceName, _, _ = history.SplitRepositoryName(item.Name)
			if role == 0 {
				item.Role = "none"
			}
		}
		if e != nil {
			return nil, e
		}
		if !ns.Valid {
			return nil, history.ErrIntegrity
		}
		item.NamespaceID = wireUUID(uuid(ns))
		out = append(out, item)
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	if q.Operation == "arm_repository_list" && q.Name != "" && !present {
		return nil, ErrUnavailable
	}
	return out, tx.Commit(ctx)
}
func armCreate(ctx context.Context, c *pgx.Conn, q wire.ARMRequest) (wire.ARMItem, error) {
	item := wire.ARMItem{Name: q.Name}
	if q.Operation == "arm_namespace_create" {
		id, e := bootstrapNamespace(ctx, c, q.Name, beginARMTransaction)
		item.NamespaceID = wireUUID(id)
		return item, e
	}
	admin, _ := history.ParseUUID(q.Admin)
	id, e := bootstrapRepository(ctx, c, q.Name, admin, beginARMTransaction)
	if e != nil {
		return item, e
	}
	var ns pgtype.UUID
	e = c.QueryRow(ctx, "SELECT namespace_id FROM dot.repositories WHERE repository_id=$1", sqlID(id)).Scan(&ns)
	if e != nil || !ns.Valid {
		return wire.ARMItem{}, ErrUnknown
	}
	item.NamespaceID, item.RepositoryID, item.Admin = wireUUID(uuid(ns)), wireUUID(id), q.Admin
	item.NamespaceName, _, _ = history.SplitRepositoryName(item.Name)
	return item, nil
}

var errARMPrincipalInUse = errors.New("principal has active repository grants")

func armKnownStatus(e error) string {
	var pg *pgconn.PgError
	switch {
	case errors.Is(e, errARMPrincipalInUse):
		return "CONFLICT"
	case errors.Is(e, ErrARMContention):
		return "RETRYABLE"
	case errors.Is(e, ErrUnavailable):
		return "DENIED_OR_UNAVAILABLE"
	case errors.Is(e, history.ErrIntegrity):
		return "INTEGRITY_ERROR"
	case errors.Is(e, history.ErrLimit):
		return "LIMIT_EXCEEDED"
	case errors.As(e, &pg) && pg.Code == "23505" && pg.SchemaName == "dot" &&
		(pg.ConstraintName == "repository_namespace_name" || pg.ConstraintName == "namespaces_name_key"):
		return "CONFLICT"
	}
	return ""
}

// ServeManagementSession never reaches the ordinary runtime dispatcher.
// Authenticated actor comes exclusively from the fixed forced command.
type ARMKeyService struct {
	// CanRetire must run inside the active management admission guard.
	CanRetire func(string) error
	Enabled   func() bool
	Run       func(context.Context, wire.ARMRequest) (string, []wire.ARMKey, error)
}

func ServeManagementSession(ctx context.Context, r io.Reader, w io.Writer, id wire.Identity, c *pgx.Conn, admit ARMAdmission, principalGate func() bool, keys ...ARMKeyService) error {
	if wire.ReadHello(r) != nil {
		return wire.ErrProtocol
	}
	if e := admit(ctx, func() error { return nil }); e != nil {
		return e
	}
	if e := wire.WriteHelloAck(w, id); e != nil {
		return e
	}
	return serveARM(ctx, r, w, id, c, "management", admit, principalGate, keys...)
}
func serveARM(ctx context.Context, r io.Reader, w io.Writer, id wire.Identity, c *pgx.Conn, lane string, admit ARMAdmission, principalGate func() bool, keys ...ARMKeyService) error {
	q, e := wire.ReadARMRequest(r, id)
	if e != nil || (lane == "ordinary" && q.Operation != "arm_status") {
		return wire.ErrProtocol
	}
	actor, e := history.ParseUUID(id.PrincipalID)
	if e != nil {
		return wire.ErrProtocol
	}
	available := func(ctx context.Context) bool {
		return lane == "management" && principalGate != nil && principalGate() && armPrincipalAvailable(ctx, c)
	}
	keysAvailable := func() bool { return lane == "management" && len(keys) == 1 && keys[0].Enabled() }
	result := wire.ARMResult{Query: q.ResultQuery(), Status: "OK", Items: []wire.ARMItem{}}
	var advertised, keyAdvertised, retirementAdvertised bool
	retirementAvailable := func(ctx context.Context) bool {
		return lane == "management" && len(keys) == 1 && keys[0].CanRetire != nil && armRetirementAvailable(ctx, c)
	}
	e = admit(ctx, func() error {
		if q.Operation == "arm_status" {
			e4metrics.Count("arm_status_sessions", 1)
			advertised, keyAdvertised = available(ctx), keysAvailable()
			retirementAdvertised = advertised && q.FeatureSet == wire.ARMRetirementCapability && retirementAvailable(ctx)
			capabilities := wire.ARMRetirementCapabilities(lane, advertised, keyAdvertised, retirementAdvertised)
			if lane == "ordinary" && q.FeatureSet == wire.CatalogMetadataFeature {
				capabilities = wire.ARMCatalogMetadataCapabilities()
			}
			result.Remote = &wire.ARMStatus{AuthorityID: id.AuthorityID, ActivationID: id.ActivationID, PrincipalID: id.PrincipalID,
				Lane: lane, Database: "AVAILABLE", Protocol: "1", Capabilities: capabilities}
		} else if q.Key() {
			keyAdvertised = keysAvailable()
			if !keyAdvertised {
				return ErrUnavailable
			}
		} else if q.Principal() {
			if q.Operation == "arm_principal_list" {
				e4metrics.Count("arm_principal_page_sessions", 1)
			}
			if !available(ctx) {
				return ErrUnavailable
			}
			if (q.Operation == "arm_principal_retire" || q.Operation == "arm_principal_list_retired") && !retirementAvailable(ctx) {
				return ErrUnavailable
			}
			var page wire.ARMPrincipalPage
			var err error
			if q.Operation == "arm_principal_retire" {
				if len(keys) != 1 || keys[0].CanRetire == nil || keys[0].CanRetire(q.TargetPrincipal) != nil {
					return ErrUnavailable
				}
				page, err = retireARMPrincipal(ctx, c, actor, q)
			} else {
				page, err = armPrincipal(ctx, c, q)
			}
			if err != nil {
				return err
			}
			result.PrincipalPage = &page
		} else if q.Mutation() {
			item, x := armCreate(ctx, c, q)
			if x != nil {
				return x
			}
			result.Items = append(result.Items, item)
		} else {
			var x error
			result.Items, x = armInventory(ctx, c, actor, q)
			return x
		}
		return nil
	})
	if e != nil {
		status := armKnownStatus(e)
		if status == "" {
			return e
		}
		result.Status, result.Items, result.Remote, result.PrincipalPage = status, []wire.ARMItem{}, nil, nil
	}
	if e == nil && q.Key() {
		// No enrollment/DB guard is inherited or held while the helper runs.
		status, items, x := keys[0].Run(ctx, q)
		if x != nil {
			return x
		}
		result.Status = status
		if status == "OK" {
			result.Keys = &items
		}
	}
	protect := wire.NewProtectedSender(ctx, w, func(ctx context.Context) error {
		check := func(ctx context.Context) error {
			return admit(ctx, func() error {
				if (result.Remote != nil && available(ctx) != advertised) ||
					(result.PrincipalPage != nil && !available(ctx)) ||
					(result.Remote != nil && advertised && q.FeatureSet == wire.ARMRetirementCapability && retirementAvailable(ctx) != retirementAdvertised) ||
					(result.Remote != nil || q.Key()) && keysAvailable() != keyAdvertised {
					return ErrUnavailable
				}
				return nil
			})
		}
		err := check(ctx)
		if result.Status != "RETRYABLE" || !errors.Is(err, ErrARMContention) {
			return err
		}
		// The accepting closure never ran. Wait at most once within a
		// separate short response budget to freshly authenticate this
		// sanitized refusal. If revocation wins or the guard stays
		// contended, no complete diagnostic is possible: fail UNKNOWN.
		limit, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		for errors.Is(err, ErrARMContention) && limit.Err() == nil {
			err = check(limit)
		}
		return err
	})
	err := wire.SendARMResult(protect.Send, result, q, id)
	// The sender checks this limit before admitting any response frames.
	// Reads over the bounded result budget receive an explicit refusal, not
	// a fictitious empty list or an unexplained transport failure.
	if !q.Mutation() && errors.Is(err, history.ErrLimit) {
		refusal := wire.ARMResult{Query: q.ResultQuery(), Status: "LIMIT_EXCEEDED", Items: []wire.ARMItem{}}
		return wire.SendARMResult(protect.Send, refusal, q, id)
	}
	return err
}
