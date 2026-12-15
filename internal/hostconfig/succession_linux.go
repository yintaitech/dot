//go:build linux

package hostconfig

import (
	"io"

	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

// The existing root-owned /etc/dot directory is the trust boundary.
// Missing chain permits only exact binding. Malformed/present insecure
// chain is never silently treated as absent.
func loadSuccession(authority, active string) (*wire.Succession, error) {
	if !validUUID(authority) {
		return nil, ErrConfig
	}
	dir, err := openRootDir("/etc/dot")
	if err != nil {
		return nil, err
	}
	defer unix.Close(dir)
	name := "succession-" + authority + ".json"
	var st unix.Stat_t
	if err := unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW); err == unix.ENOENT {
		return nil, nil
	} else if err != nil {
		return nil, ErrConfig
	}
	f, err := openRootFile(dir, name, 0137)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 16385))
	if err != nil {
		return nil, ErrConfig
	}
	s, err := wire.ParseSuccession(raw)
	if err != nil || s.Authority != authority || !s.Active(active) {
		return nil, ErrConfig
	}
	return s, nil
}

func attachSuccession(p sshtransport.Profile) (sshtransport.Profile, error) {
	b, err := p.Binding()
	if err != nil {
		return sshtransport.Profile{}, ErrConfig
	}
	p.Succession, err = loadSuccession(p.AuthorityID, b)
	if err != nil || !p.AllowsOriginal(b) {
		return sshtransport.Profile{}, ErrConfig
	}
	return p, nil
}

func (c Config) RecoveryBindings() ([]string, error) {
	b := "v1:" + c.AuthorityID + ":" + c.ActivationID + ":" + c.HostKeySHA256
	s, err := loadSuccession(c.AuthorityID, b)
	if err != nil {
		return nil, err
	}
	out := []string{b}
	if s != nil {
		out = append(out, s.Predecessors(b)...)
	}
	return out, nil
}
