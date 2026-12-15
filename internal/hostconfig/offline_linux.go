//go:build linux

package hostconfig

import (
	"io"
	"net/url"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

type OfflineConfig struct {
	AuthorityID   string
	ActivationID  string
	DatabaseURL   string
	RuntimeLogin  string
	Evidence      string
}

func parseOffline(raw []byte, authority Config) (OfflineConfig, error) {
	m, err := parseClientObject(raw, "version", "authority_id", "activation_id", "database_url", "maintenance_evidence")
	if err != nil || m["version"] != "1" || m["authority_id"] != authority.AuthorityID ||
		m["activation_id"] != authority.ActivationID || !validDatabaseURL(m["database_url"]) ||
		strings.TrimSpace(m["maintenance_evidence"]) == "" || len(m["maintenance_evidence"]) > 4096 {
		return OfflineConfig{}, ErrConfig
	}
	a, err := url.Parse(authority.DatabaseURL)
	if err != nil || !validDatabaseURL(authority.DatabaseURL) {
		return OfflineConfig{}, ErrConfig
	}
	b, err := url.Parse(m["database_url"])
	if err != nil || a.Host != b.Host || a.Path != b.Path || a.User.Username() == b.User.Username() {
		return OfflineConfig{}, ErrConfig
	}
	return OfflineConfig{AuthorityID: authority.AuthorityID, ActivationID: authority.ActivationID,
		DatabaseURL: m["database_url"], RuntimeLogin: a.User.Username(), Evidence: m["maintenance_evidence"]}, nil
}

// LoadOfflineVerify is local root only. It requires the existing admission
// config to be disabled and an independent, root-only maintenance credential.
// The evidence reference is operator-supplied, not a proof of external fencing.
func LoadOfflineVerify() (OfflineConfig, error) {
	if os.Geteuid() != 0 || os.Getenv("SSH_ORIGINAL_COMMAND") != "" {
		return OfflineConfig{}, ErrConfig
	}
	dir, err := openRootDir("/etc/dot")
	if err != nil {
		return OfflineConfig{}, err
	}
	defer unix.Close(dir)
	read := func(name string, forbidden uint32) ([]byte, error) {
		f, err := openRootFile(dir, name, forbidden)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return io.ReadAll(io.LimitReader(f, 16385))
	}
	raw, err := read("authority.json", 0137)
	if err != nil {
		return OfflineConfig{}, err
	}
	a, err := parseAuthority(raw, false)
	if err != nil {
		return OfflineConfig{}, err
	}
	raw, err = read("offline-verify.json", 0177)
	if err != nil {
		return OfflineConfig{}, err
	}
	c, err := parseOffline(raw, a)
	if err != nil {
		return OfflineConfig{}, err
	}
	ca, err := openRootFile(dir, "rds-ca.pem", 0022)
	if err != nil {
		return OfflineConfig{}, err
	}
	ca.Close()
	return c, nil
}
