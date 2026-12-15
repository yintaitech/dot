//go:build linux

package hostconfig

import (
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// LoadBootstrapURL is deliberately separate from runtime and client
// credentials. Only the local root operator may read this configuration.
func LoadBootstrapURL() (string, error) {
	if os.Geteuid() != 0 {
		return "", ErrConfig
	}
	dir, err := openRootDir("/etc/dot")
	if err != nil {
		return "", err
	}
	defer unix.Close(dir)
	f, err := openRootFile(dir, "bootstrap.json", 0177)
	if err != nil {
		return "", err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 16385))
	if err != nil {
		return "", ErrConfig
	}
	return parseBootstrap(raw)
}

func parseBootstrap(raw []byte) (string, error) {
	m, err := parseClientObject(raw, "version", "database_url")
	if err != nil || m["version"] != "1" || !validDatabaseURL(m["database_url"]) {
		return "", ErrConfig
	}
	return m["database_url"], nil
}
