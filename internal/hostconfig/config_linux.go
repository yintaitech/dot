//go:build linux

// Package hostconfig loads operator-controlled authority configuration.
// It does not discover configuration in environment variables or workspaces.
package hostconfig

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

const ConfigPath = "/etc/dot/authority.json"
const CAPath = "/etc/dot/rds-ca.pem"
const SpoolPath = "/var/lib/dot/spool"
const RemoteCommand = "/opt/dot/bin/dot serve"

var ErrConfig = errors.New("authority configuration unavailable")

type Config struct {
	AuthorityID   string
	ActivationID  string
	HostKeySHA256 string
	RuntimeUID    uint32
	DatabaseURL   string
}

func validUUID(s string) bool {
	id, err := history.ParseUUID(s)
	return err == nil && id != (history.UUID{})
}

func validDatabaseURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "postgresql" || u.Hostname() == "" || u.Port() == "" ||
		u.User == nil || u.User.Username() == "" || u.Path == "" || u.Path == "/" || u.Fragment != "" {
		return false
	}
	password, ok := u.User.Password()
	port, portErr := strconv.ParseUint(u.Port(), 10, 16)
	if !ok || password == "" || portErr != nil || port == 0 || strings.ContainsAny(u.Hostname(), ",%/") {
		return false
	}
	q, err := url.ParseQuery(u.RawQuery)
	return err == nil && len(q) == 2 && len(q["sslmode"]) == 1 && q.Get("sslmode") == "verify-full" &&
		len(q["sslrootcert"]) == 1 && q.Get("sslrootcert") == CAPath
}

// parse requires an exact field set and rejects duplicate keys, nulls,
// noncanonical IDs, unknown fields and trailing JSON.
func parse(p []byte) (Config, error) {
	return parseAuthority(p, true)
}

func parseAuthority(p []byte, enabled bool) (Config, error) {
	if len(p) == 0 || len(p) > 16384 || !utf8.Valid(p) {
		return Config{}, ErrConfig
	}
	d := json.NewDecoder(bytes.NewReader(p))
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return Config{}, ErrConfig
	}
	fields := map[string]json.RawMessage{}
	for d.More() {
		t, err = d.Token()
		key, ok := t.(string)
		if err != nil || !ok {
			return Config{}, ErrConfig
		}
		switch key {
		case "enabled", "authority_id", "activation_id", "host_key_sha256", "runtime_uid", "database_url":
		default:
			return Config{}, ErrConfig
		}
		if _, exists := fields[key]; exists {
			return Config{}, ErrConfig
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return Config{}, ErrConfig
		}
		fields[key] = value
	}
	t, err = d.Token()
	if err != nil || t != json.Delim('}') || len(fields) != 6 || string(fields["enabled"]) != strconv.FormatBool(enabled) {
		return Config{}, ErrConfig
	}
	if _, err = d.Token(); err != io.EOF {
		return Config{}, ErrConfig
	}
	var c Config
	for key, dest := range map[string]*string{
		"authority_id": &c.AuthorityID, "activation_id": &c.ActivationID,
		"host_key_sha256": &c.HostKeySHA256, "database_url": &c.DatabaseURL,
	} {
		v := fields[key]
		if len(v) == 0 || v[0] != '"' || json.Unmarshal(v, dest) != nil {
			return Config{}, ErrConfig
		}
	}
	n, err := strconv.ParseUint(string(fields["runtime_uid"]), 10, 32)
	if err != nil || n == 0 || n == 4294967295 {
		return Config{}, ErrConfig
	}
	c.RuntimeUID = uint32(n)
	hash, err := hex.DecodeString(c.HostKeySHA256)
	if err != nil || len(hash) != 32 || hex.EncodeToString(hash) != c.HostKeySHA256 ||
		!validUUID(c.AuthorityID) || !validUUID(c.ActivationID) || !validDatabaseURL(c.DatabaseURL) {
		return Config{}, ErrConfig
	}
	return c, nil
}

// openRootDir walks fixed absolute operator paths, never following symlinks.
// Every ancestor must be root-owned and not group/world writable.
func openRootDir(path string) (int, error) {
	fd, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, ErrConfig
	}
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		var st unix.Stat_t
		if unix.Fstat(fd, &st) != nil || st.Uid != 0 || st.Mode&0022 != 0 {
			unix.Close(fd)
			return -1, ErrConfig
		}
		next, err := unix.Openat(fd, part, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(fd)
		if err != nil {
			return -1, ErrConfig
		}
		fd = next
	}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != 0 || st.Mode&0022 != 0 {
		unix.Close(fd)
		return -1, ErrConfig
	}
	return fd, nil
}

func openRootFile(dir int, name string, forbidden uint32) (*os.File, error) {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, ErrConfig
	}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != 0 ||
		st.Mode&forbidden != 0 || st.Nlink != 1 {
		unix.Close(fd)
		return nil, ErrConfig
	}
	return os.NewFile(uintptr(fd), name), nil
}

func checkSpool(uid uint32) error {
	dir, err := openRootDir("/var/lib/dot")
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	fd, err := unix.Openat(dir, "spool", unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return ErrConfig
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != uid || st.Mode&0777 != 0700 {
		return ErrConfig
	}
	return nil
}

// Load uses fixed paths only. A disabled, missing or insecure configuration
// fails closed before connecting to PostgreSQL or emitting a handshake.
func Load() (Config, error) {
	dir, err := openRootDir("/etc/dot")
	if err != nil {
		return Config{}, err
	}
	defer unix.Close(dir)
	f, err := openRootFile(dir, "authority.json", 0137)
	if err != nil {
		return Config{}, err
	}
	defer f.Close()
	p, err := io.ReadAll(io.LimitReader(f, 16385))
	if err != nil {
		return Config{}, ErrConfig
	}
	c, err := parse(p)
	if err != nil || c.RuntimeUID != uint32(os.Geteuid()) {
		return Config{}, ErrConfig
	}
	ca, err := openRootFile(dir, "rds-ca.pem", 0022)
	if err != nil {
		return Config{}, err
	}
	ca.Close()
	if err = checkSpool(c.RuntimeUID); err != nil {
		return Config{}, err
	}
	return c, nil
}

// ForcedIdentity uses only the literal forced-command argument installed
// by the operator as identity. SSH_ORIGINAL_COMMAND is a client-controlled
// string used solely to reject anything other than the fixed command.
func (c Config) ForcedIdentity(args []string, original string, uid uint32) (wire.Identity, error) {
	if uid == 0 || uid != c.RuntimeUID || original != RemoteCommand || len(args) != 2 ||
		args[0] != "--principal" || !validUUID(args[1]) {
		return wire.Identity{}, ErrConfig
	}
	return wire.Identity{PrincipalID: args[1], AuthorityID: c.AuthorityID, ActivationID: c.ActivationID}, nil
}
