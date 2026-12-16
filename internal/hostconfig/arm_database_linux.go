//go:build linux

package hostconfig

import (
	"context"
	"io"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"golang.org/x/sys/unix"
)

// ARMBinding is a trusted witness, not a credential or a database-freshness
// assertion. Bootstrap, management and runtime each verify their own session.
type ARMBinding struct {
	AuthorityID, ActivationID string
	Host, Database, SystemID  string
	Port                      uint16
	OID                       uint32
}

func readARMFile(name string, forbidden uint32) ([]byte, error) {
	dir, err := openRootDir("/etc/dot")
	if err != nil {
		return nil, err
	}
	defer unix.Close(dir)
	f, err := openRootFile(dir, name, forbidden)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 16385))
}

// The protected file is the single enable switch for both lanes. Absence
// means disabled; malformed or unreadable records are not absence.
func LoadARMBinding(authority, activation string) (*ARMBinding, error) {
	dir, err := openRootDir("/etc/dot")
	if err != nil {
		return nil, err
	}
	defer unix.Close(dir)
	var st unix.Stat_t
	err = unix.Fstatat(dir, "database-binding.json", &st, unix.AT_SYMLINK_NOFOLLOW)
	if err == unix.ENOENT {
		return nil, nil
	}
	if err != nil {
		return nil, ErrConfig
	}
	raw, err := readARMFile("database-binding.json", 0022)
	if err != nil {
		return nil, err
	}
	b, err := parseARMBinding(raw)
	if err != nil {
		return nil, err
	}
	if (authority != "" && b.AuthorityID != authority) || (activation != "" && b.ActivationID != activation) {
		return nil, ErrConfig
	}
	return &b, nil
}
func parseARMBinding(raw []byte) (ARMBinding, error) {
	m, err := parseClientObject(raw, "version", "authority_id", "activation_id", "host", "port", "database", "system_identifier", "database_oid")
	if err != nil {
		return ARMBinding{}, ErrConfig
	}
	port, ep := configDecimal(m["port"], 16)
	oid, eo := configDecimal(m["database_oid"], 32)
	sys, es := configDecimal(m["system_identifier"], 64)
	if m["version"] != "1" || !validUUID(m["authority_id"]) || !validUUID(m["activation_id"]) ||
		ep != nil || eo != nil || es != nil || port == 0 || oid == 0 || sys == 0 || m["host"] == "" ||
		m["database"] == "" || strings.ContainsAny(m["host"], ",/% \\[]\t\n\r") ||
		strings.ToLower(m["host"]) != m["host"] {
		return ARMBinding{}, ErrConfig
	}
	return ARMBinding{AuthorityID: m["authority_id"], ActivationID: m["activation_id"], Host: m["host"], Database: m["database"], SystemID: m["system_identifier"], Port: uint16(port), OID: uint32(oid)}, nil
}
func (b ARMBinding) verifyConfig(cfg *pgx.ConnConfig) error {
	if cfg.TLSConfig == nil || cfg.TLSConfig.InsecureSkipVerify || cfg.TLSConfig.ServerName != b.Host ||
		cfg.Host != b.Host || cfg.Port != b.Port || cfg.Database != b.Database || len(cfg.Fallbacks) != 0 {
		return ErrConfig
	}
	return nil
}

func (b ARMBinding) Verify(ctx context.Context, conn *pgx.Conn, role string) error {
	if e := b.verifyConfig(conn.Config()); e != nil {
		return e
	}
	var actualRole, db, system, oid string
	var safeLogin bool
	err := conn.QueryRow(ctx, `SELECT current_user, pg_catalog.current_database(),
		c.system_identifier::text, d.oid::text,
		l.rolcanlogin AND NOT x.rolcanlogin AND NOT l.rolinherit AND NOT x.rolinherit
		AND NOT (l.rolsuper OR l.rolcreaterole OR l.rolcreatedb OR l.rolreplication OR l.rolbypassrls)
		AND NOT (x.rolsuper OR x.rolcreaterole OR x.rolcreatedb OR x.rolreplication OR x.rolbypassrls)
		AND NOT pg_catalog.pg_has_role(l.oid, d.datdba, 'MEMBER')
		AND (SELECT count(*) FROM pg_catalog.pg_auth_members m WHERE m.member=l.oid)=1
		AND EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m
			WHERE m.member=l.oid AND m.roleid=x.oid
			AND NOT m.admin_option AND NOT m.inherit_option AND m.set_option)
		AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m WHERE m.member=x.oid)
		FROM pg_catalog.pg_control_system() c
		JOIN pg_catalog.pg_database d ON d.datname=pg_catalog.current_database()
		JOIN pg_catalog.pg_roles l ON l.rolname=session_user
		JOIN pg_catalog.pg_roles x ON x.rolname=$1`, role).Scan(&actualRole, &db, &system, &oid, &safeLogin)

	if err != nil || !safeLogin || actualRole != role || db != b.Database || system != b.SystemID || oid != strconv.FormatUint(uint64(b.OID), 10) {
		return ErrConfig
	}
	return nil
}

// Local ARM-disabled bootstrap retains the pre-ARM independent configuration.
func VerifyBootstrapBinding(ctx context.Context, conn *pgx.Conn) error {
	b, err := LoadARMBinding("", "")
	if err != nil || b == nil {
		return err
	}
	raw, err := readARMFile("authority.json", 0137)
	if err != nil {
		return err
	}
	c, err := parseAuthority(raw, true)
	if err != nil || b.AuthorityID != c.AuthorityID || b.ActivationID != c.ActivationID {
		return ErrConfig
	}
	return b.Verify(ctx, conn, "dot_bootstrap")
}
