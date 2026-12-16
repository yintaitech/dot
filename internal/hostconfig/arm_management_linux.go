//go:build linux

package hostconfig

import (
	"io"
	"os"
	"os/user"
	"strconv"

	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

type ManagementConfig struct {
	Identity                wire.Identity
	Fingerprint, Enrollment string
	DatabaseURL             string
	Binding                 ARMBinding
}

func LoadManagement(args []string, original string) (ManagementConfig, error) {
	var c ManagementConfig
	if os.Geteuid() == 0 || original != ManagementCommand || len(args) != 6 ||
		args[0] != "--principal" || !canonicalPrincipal(args[1]) ||
		args[2] != "--fingerprint" || !ValidKeyFingerprint(args[3]) ||
		args[4] != "--enrollment" || !canonicalPrincipal(args[5]) {
		return c, ErrConfig
	}
	u, e := user.Lookup("dot-admin")
	if e != nil || u.Uid != strconv.Itoa(os.Geteuid()) {
		return c, ErrConfig
	}
	dir, e := openRootDir("/etc/dot")
	if e != nil {
		return c, e
	}
	defer unix.Close(dir)
	f, e := openRootFile(dir, "management.json", 0137)
	if e != nil {
		return c, e
	}
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(int(f.Fd()), &st) != nil || st.Mode&07777 != 0640 || strconv.FormatUint(uint64(st.Gid), 10) != u.Gid {
		return c, ErrConfig
	}
	raw, e := io.ReadAll(io.LimitReader(f, 16385))
	if e != nil {
		return c, e
	}

	m, e := parseClientObject(raw, "version", "authority_id", "activation_id", "uid", "database_url")
	if e != nil || m["version"] != "1" || m["uid"] != u.Uid || !validUUID(m["authority_id"]) ||
		!validUUID(m["activation_id"]) || !validDatabaseURL(m["database_url"]) {
		return c, ErrConfig
	}
	b, e := LoadARMBinding(m["authority_id"], m["activation_id"])
	if e != nil || b == nil {
		return c, ErrConfig
	}
	return ManagementConfig{Identity: wire.Identity{PrincipalID: args[1], AuthorityID: m["authority_id"], ActivationID: m["activation_id"]},
		Fingerprint: args[3], Enrollment: args[5], DatabaseURL: m["database_url"], Binding: *b}, nil
}
