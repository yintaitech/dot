// Package sshtransport is the internal OpenSSH adapter. Profiles must be
// loaded from trusted client configuration, never from agent-controlled input.
package sshtransport

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

var ErrAuthority = errors.New("AUTHORITY_UNVERIFIED")

// Initial adapter supports one explicitly pinned raw Ed25519 host key.
// Succession is loaded only from protected operator configuration.
type Profile struct {
	Host         string
	Port         uint16
	User         string
	IdentityFile string
	HostKey      string // canonical base64 SSH public key wire blob
	AuthorityID  string
	ActivationID string
	PrincipalID  string
	Succession   *wire.Succession
}

func validID(s string) bool {
	id, err := history.ParseUUID(s)
	return err == nil && id != (history.UUID{})
}

func safeToken(s string, extra string) bool {
	if s == "" || s[0] == '-' {
		return false
	}
	for i := range s {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune(extra, rune(c))) {
			return false
		}
	}
	return true
}

func safePath(s string) bool {
	return filepath.IsAbs(s) && filepath.Clean(s) == s && safeToken(s, "/._-")
}

func keyBlob(s string) ([]byte, error) {
	b, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil || base64.StdEncoding.EncodeToString(b) != s || len(b) != 51 ||
		binary.BigEndian.Uint32(b[:4]) != 11 || string(b[4:15]) != "ssh-ed25519" ||
		binary.BigEndian.Uint32(b[15:19]) != 32 {
		return nil, ErrAuthority
	}
	return b, nil
}

func (p Profile) Binding() (string, error) {
	if p.Port == 0 || len(p.Host) > 253 || !(net.ParseIP(p.Host) != nil || safeToken(p.Host, ".-")) ||
		!safeToken(p.User, "_-") || !safePath(p.IdentityFile) ||
		!validID(p.AuthorityID) || !validID(p.ActivationID) || !validID(p.PrincipalID) {
		return "", ErrAuthority
	}
	b, err := keyBlob(p.HostKey)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return "v1:" + p.AuthorityID + ":" + p.ActivationID + ":" + hex.EncodeToString(h[:]), nil
}

// sshArgs uses no shell, implicit SSH configuration, shared connection,
// agent, proxy or TOFU. The generated known_hosts file contains precisely
// one alias and one key; OpenSSH itself authenticates possession of that key.
func (p Profile) sshArgs(knownHosts string) ([]string, error) {
	if _, err := p.Binding(); err != nil || !safePath(knownHosts) {
		return nil, ErrAuthority
	}
	return p.sshArgsFor(knownHosts, "/opt/dot/bin/dot serve")
}
func (p Profile) sshArgsFor(knownHosts, command string) ([]string, error) {
	if _, err := p.Binding(); err != nil || !safePath(knownHosts) {
		return nil, ErrAuthority
	}
	switch command {
	case "/opt/dot/bin/dot serve", "/opt/dot/bin/dot serve-management":
	default:
		return nil, ErrAuthority
	}
	return []string{
		"-F", "/dev/null", "-T",
		"-oBatchMode=yes", "-oStrictHostKeyChecking=yes",
		"-oHostKeyAlgorithms=ssh-ed25519", "-oHostKeyAlias=dot-pinned-authority",
		"-oUserKnownHostsFile=" + knownHosts, "-oGlobalKnownHostsFile=/dev/null",
		"-oUpdateHostKeys=no", "-oCheckHostIP=no", "-oVerifyHostKeyDNS=no",
		"-oKnownHostsCommand=none", "-oCanonicalizeHostname=no",
		"-oProxyCommand=none", "-oProxyJump=none",
		"-oControlMaster=no", "-oControlPath=none",
		"-oIdentityAgent=none", "-oIdentitiesOnly=yes",
		"-oPreferredAuthentications=publickey",
		"-oForwardAgent=no", "-oClearAllForwardings=yes", "-oRequestTTY=no",
		"-oConnectTimeout=10", "-oServerAliveInterval=15", "-oServerAliveCountMax=3",
		"-i", p.IdentityFile, "-p", strconv.Itoa(int(p.Port)), "-l", p.User,
		"--", p.Host, command,
	}, nil
}

func (p Profile) AllowsOriginal(original string) bool {
	active, err := p.Binding()
	if err != nil {
		return false
	}
	if p.Succession == nil {
		return original == active
	}
	if !p.Succession.Allows(original, active) {
		return false
	}
	last := p.Succession.Records[len(p.Succession.Records)-1]
	return last.Host == p.Host && last.Port == strconv.Itoa(int(p.Port)) && last.User == p.User
}
