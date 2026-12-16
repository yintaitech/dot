//go:build linux

package hostconfig

import (
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/workspace"
	"os"
	"path/filepath"
	"strings"
)

// Client trust is independent of repository storage. Old config can
// supply trust settings during development, but no old Registry paths are
// opened or used to locate state. New configs need only uid/default alias.
func loadRepoTrust() (uint32, string, error) {
	raw, e := readClientFile("/etc/dot", "client.json")
	if e != nil {
		return 0, "", ErrConfig
	}
	m, e := parseClientObject(raw, "version", "mode", "uid", "default_profile")
	if e == nil && m["version"] == "2" && m["mode"] == "trusted-editor" {
		uid, e := configDecimal(m["uid"], 32)
		if e == nil && uid != 0 && uint32(uid) == uint32(os.Geteuid()) && profileName(m["default_profile"]) {
			return uint32(uid), m["default_profile"], nil
		}
		return 0, "", ErrConfig
	}
	legacy, e := parseClient(raw)
	if e != nil || legacy.UID != uint32(os.Geteuid()) {
		return 0, "", ErrConfig
	}
	return legacy.UID, legacy.DefaultProfile, nil
}

var repoScratch []string

// Each process owns one transient transfer namespace; no workspace state
// or accepting intent exists there. Removing an empty owned dir is safe.
func CleanupClientScratch() {
	for _, p := range repoScratch {
		_ = os.Remove(p)
	}
	repoScratch = nil
}
func newRepoScratch() (string, error) {
	p, e := os.MkdirTemp("/tmp", "dot-client-")
	if e != nil {
		return "", e
	}
	repoScratch = append(repoScratch, p)
	return p, nil
}
func LoadRepoProfile(alias string) (sshtransport.Profile, string, string, error) {
	var z sshtransport.Profile
	uid, def, e := loadRepoTrust()
	if e != nil {
		return z, "", "", e
	}
	if alias == "" {
		alias = def
	}
	// The operator-configured default may select credentials for its exact
	// endpoint when several trusted profiles share the host and SSH user.
	// Never select a default for a different endpoint.
	if user, host, ok := strings.Cut(alias, "@"); ok {
		if raw, err := readClientFile("/etc/dot/profiles", def+".json"); err == nil {
			if p, err := parseClientProfile(raw); err == nil && p.User == user && p.Host == host {
				alias = def
			}
		}
	}
	alias, e = selectClientProfile(alias)
	if e != nil {
		return z, "", "", e
	}
	raw, e := readClientFile("/etc/dot/profiles", alias+".json")
	if e != nil {
		return z, "", "", e
	}
	p, e := parseClientProfile(raw)
	if e != nil || checkPrivateClientPath(p.IdentityFile, uid, false) != nil {
		return z, "", "", ErrConfig
	}
	p, e = attachSuccession(p)
	if e != nil {
		return z, "", "", e
	}
	stage, e := newRepoScratch()
	return p, alias, stage, e
}
func RepoCheckoutHost(c workspace.LocalConfig, root string) (workspace.CheckoutHost, error) {
	var h workspace.CheckoutHost
	p, alias, stage, e := LoadRepoProfile(c.Profile)
	if e != nil {
		return h, e
	}
	if alias != c.Profile || p.PrincipalID != c.Principal || !p.AllowsOriginal(c.Authority) || strings.HasPrefix(p.IdentityFile, root+"/") {
		return h, ErrConfig
	}
	registry := filepath.Join(root, ".dot")
	id, e := workspace.ObserveRoot(registry)
	if e != nil {
		return h, e
	}
	return workspace.CheckoutHost{RegistryPath: registry, RegistryID: id, StageDir: stage, ProfileName: alias, Profile: p}, nil
}
