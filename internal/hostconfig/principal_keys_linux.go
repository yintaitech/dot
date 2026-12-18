//go:build linux

package hostconfig

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/yintaitech/dot/internal/history"
	"golang.org/x/sys/unix"
)

const authorizedKeysName = "authorized_keys"
const maxAuthorizedKeys = 16 * 1024 * 1024

// MaxPrincipalOrdinaryKeys limits new ordinary bindings only. It does not
// restrict read/revoke of historical files or Authority management keys.
const MaxPrincipalOrdinaryKeys = 100
const maxPublicKey = 8192
const forcedKeyPrefix = `restrict,command="/opt/dot/bin/dot serve --principal `

var ErrKeyConflict = errors.New("SSH public key already bound to another principal")
var ErrKeyInput = errors.New("invalid Ed25519 public key or fingerprint")
var ErrKeyUncertain = errors.New("SSH key publication outcome uncertain")

type PrincipalKey struct {
	Principal   string `json:"principal_id"`
	Fingerprint string `json:"fingerprint"`
	Algorithm   string `json:"algorithm"`
	blob        string
}

func canonicalPrincipal(p string) bool {
	id, err := history.ParseUUID(p)
	return err == nil && id[6]>>4 == 4 && id[8]>>6 == 2
}

// Only raw OpenSSH Ed25519 keys, exactly one line; no caller-supplied
// authorized_keys options, certificates, commands, or private key material.
func parsePublicKey(raw []byte) (PrincipalKey, error) {
	var zero PrincipalKey
	if len(raw) == 0 || len(raw) > maxPublicKey || !utf8.Valid(raw) {
		return zero, ErrKeyInput
	}
	line := strings.TrimSuffix(string(raw), "\n")
	line = strings.TrimSuffix(line, "\r")
	if strings.ContainsAny(line, "\r\n\x00") {
		return zero, ErrKeyInput
	}
	fields := strings.Fields(line)
	if len(fields) < 2 || fields[0] != "ssh-ed25519" {
		return zero, ErrKeyInput
	}
	b, e := base64.StdEncoding.Strict().DecodeString(fields[1])
	if e != nil || len(b) != 51 || base64.StdEncoding.EncodeToString(b) != fields[1] || binary.BigEndian.Uint32(b[:4]) != 11 || string(b[4:15]) != "ssh-ed25519" || binary.BigEndian.Uint32(b[15:19]) != 32 {
		return zero, ErrKeyInput
	}
	d := sha256.Sum256(b)
	return PrincipalKey{Algorithm: "ssh-ed25519", Fingerprint: "SHA256:" + base64.RawStdEncoding.EncodeToString(d[:]), blob: fields[1]}, nil
}
func ParsePrincipalPublicKey(raw []byte) (PrincipalKey, error) { return parsePublicKey(raw) }
func ValidKeyFingerprint(s string) bool {
	encoded, ok := strings.CutPrefix(s, "SHA256:")
	if !ok {
		return false
	}
	b, e := base64.RawStdEncoding.Strict().DecodeString(encoded)
	return e == nil && len(b) == 32 && base64.RawStdEncoding.EncodeToString(b) == encoded
}

type keyLine struct {
	raw []byte
	key *PrincipalKey
}

func parseAuthorizedKeys(raw []byte) ([]keyLine, error) {
	if len(raw) > maxAuthorizedKeys || !utf8.Valid(raw) || bytes.Contains(raw, []byte{0}) {
		return nil, ErrConfig
	}
	out := []keyLine{}
	seen := map[string]bool{}
	if len(raw) == 0 {
		return out, nil
	}
	if raw[len(raw)-1] != '\n' {
		return nil, ErrConfig
	}
	for _, line := range bytes.SplitAfter(raw, []byte{'\n'}) {
		if len(line) == 0 {
			continue
		}
		if len(line) > maxPublicKey {
			return nil, ErrConfig
		}
		trim := strings.TrimSpace(string(line))
		if trim == "" || strings.HasPrefix(trim, "#") {
			out = append(out, keyLine{raw: line})
			continue
		}
		rest, ok := strings.CutPrefix(string(line), forcedKeyPrefix)
		if !ok {
			return nil, ErrConfig
		}
		principal, pub, ok := strings.Cut(rest, `" `)
		if !ok || !canonicalPrincipal(principal) {
			return nil, ErrConfig
		}
		key, e := parsePublicKey([]byte(pub))
		if e != nil || seen[key.Fingerprint] {
			return nil, ErrConfig
		}
		key.Principal = principal
		seen[key.Fingerprint] = true
		out = append(out, keyLine{raw: line, key: &key})
	}
	return out, nil
}
func renderAuthorizedKeys(lines []keyLine) []byte {
	var b bytes.Buffer
	for _, l := range lines {
		b.Write(l.raw)
	}
	return b.Bytes()
}
func editAuthorizedKeys(raw []byte, op, principal string, key PrincipalKey, fp string) ([]byte, []PrincipalKey, error) {
	if !canonicalPrincipal(principal) && principal != "" {
		return nil, nil, ErrKeyInput
	}
	lines, err := parseAuthorizedKeys(raw)
	if err != nil {
		return nil, nil, err
	}
	list := []PrincipalKey{}
	for _, l := range lines {
		if l.key != nil && (principal == "" || l.key.Principal == principal) {
			list = append(list, *l.key)
		}
	}
	switch op {
	case "list":
		return raw, list, nil
	case "add":
		if principal == "" || key.blob == "" {
			return nil, nil, ErrKeyInput
		}
		checked, e := parsePublicKey([]byte(key.Algorithm + " " + key.blob))
		if e != nil || checked.Fingerprint != key.Fingerprint {
			return nil, nil, ErrKeyInput
		}
		for _, l := range lines {
			if l.key != nil && l.key.Fingerprint == key.Fingerprint {
				if l.key.Principal != principal {
					return nil, nil, ErrKeyConflict
				}
				return raw, []PrincipalKey{*l.key}, nil
			}
		}
		// The caller holds the stable ordinary publication lock across the
		// selected-file read, this count, and atomic publication. Check only
		// after existing-fingerprint cases so exact retries keep durability
		// semantics at/over capacity and foreign conflicts do not change.
		if len(list) >= MaxPrincipalOrdinaryKeys {
			return nil, nil, history.ErrLimit
		}
		key.Principal = principal
		line := []byte(forcedKeyPrefix + principal + `" ` + key.Algorithm + " " + key.blob + "\n")
		lines = append(lines, keyLine{raw: line, key: &key})
		next := renderAuthorizedKeys(lines)
		if len(next) > maxAuthorizedKeys {
			return nil, nil, ErrConfig
		}
		return next, []PrincipalKey{key}, nil
	case "revoke":
		if principal == "" || !ValidKeyFingerprint(fp) {
			return nil, nil, ErrKeyInput
		}
		for i, l := range lines {
			if l.key == nil || l.key.Fingerprint != fp {
				continue
			}
			if l.key.Principal != principal {
				return nil, nil, ErrKeyConflict
			}
			removed := *l.key
			lines = append(lines[:i], lines[i+1:]...)
			return renderAuthorizedKeys(lines), []PrincipalKey{removed}, nil
		}
		// The requested key is absent from the entire verified file. This
		// proves the desired absence, not any previous binding or revocation.
		// The publisher must re-establish file + directory durability.
		return raw, []PrincipalKey{{Principal: principal, Fingerprint: fp, Algorithm: "ssh-ed25519"}}, nil
	}
	return nil, nil, ErrKeyInput
}

// Operate only on the dedicated root-owned /etc/dot/authorized_keys file.
// Require it to be provisioned; don't touch user home authorized_keys,
// SSH daemon policy or private credentials. Stable lock serializes admin
// commands; the trusted operator must not edit concurrently outside it.
func ManagePrincipalKeys(op, principal string, key PrincipalKey, fp string, active func() error) ([]PrincipalKey, error) {
	if os.Geteuid() != 0 || os.Getenv("SSH_ORIGINAL_COMMAND") != "" {
		return nil, ErrConfig
	}
	dir, err := openRootDir("/etc/dot")
	if err != nil {
		return nil, err
	}
	defer unix.Close(dir)
	if op == "add" || op == "revoke" {
		guard, err := lockManagementAt(dir, true, false)
		if err != nil {
			return nil, err
		}
		if guard != nil {
			defer guard.Close()
			entries, err := readManagementAt(dir)
			if err != nil {
				return nil, err
			}
			if op == "add" {
				for _, entry := range entries {
					if entry.Fingerprint == key.Fingerprint {
						return nil, ErrKeyConflict
					}
				}
			}
		}
	}
	if op == "add" && (active == nil || active() != nil) {
		return nil, ErrConfig
	}
	return managePrincipalKeysAt(dir, op, principal, key, fp)
}
func managePrincipalKeysAt(dir int, op, principal string, key PrincipalKey, fp string) ([]PrincipalKey, error) {
	return managePrincipalKeysWithSync(dir, op, principal, key, fp, unix.Fsync)
}

// Call-scoped test seam for the actual post-rename directory sync boundary.
func managePrincipalKeysWithSync(dir int, op, principal string, key PrincipalKey, fp string, syncDirectory func(int) error) ([]PrincipalKey, error) {
	dfd, err := unix.Openat(dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, ErrConfig
	}
	defer unix.Close(dfd)
	lock, err := unix.Openat(dir, "authorized_keys.lock", unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, ErrConfig
	}
	defer unix.Close(lock)
	var st unix.Stat_t
	if unix.Fstat(lock, &st) != nil || st.Uid != 0 || st.Nlink != 1 || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&07777 != 0600 {
		return nil, ErrConfig
	}
	if err = unix.Flock(lock, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return nil, ErrConfig
	}
	var currentLock unix.Stat_t
	if unix.Fstatat(dir, "authorized_keys.lock", &currentLock, unix.AT_SYMLINK_NOFOLLOW) != nil || currentLock.Dev != st.Dev || currentLock.Ino != st.Ino {
		return nil, ErrConfig
	}
	f, err := openRootFile(dir, authorizedKeysName, 0133)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var old unix.Stat_t
	if unix.Fstat(int(f.Fd()), &old) != nil || old.Size < 0 || old.Size > maxAuthorizedKeys || old.Mode&07777 != 0644 {
		return nil, ErrConfig
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxAuthorizedKeys+1))
	if err != nil || int64(len(raw)) != old.Size {
		return nil, ErrConfig
	}
	next, keys, err := editAuthorizedKeys(raw, op, principal, key, fp)
	if err != nil {
		return nil, err
	}
	if err := publishKeyFile(dir, dfd, authorizedKeysName, f, old, raw, next, op != "list", syncDirectory); err != nil {
		return nil, err
	}
	return keys, nil
}

func publishKeyFile(dir, dfd int, name string, f *os.File, old unix.Stat_t, raw, next []byte, write bool, syncDirectory func(int) error) error {
	if bytes.Equal(next, raw) {
		if write {
			if !selectedKeyFileAt(dir, name, old) || f.Sync() != nil || syncDirectory(dfd) != nil || !selectedKeyFileAt(dir, name, old) {
				return ErrKeyUncertain
			}
		}
		return nil
	}
	// Stage in the same protected directory; preserve owner/mode; publish one
	// complete file, then fsync directory. Failure after rename is uncertain.
	id, err := history.AllocateUUID()
	if err != nil {
		return err
	}
	temp := name + ".tmp-" + base64.RawURLEncoding.EncodeToString(id[:])
	fd, err := unix.Openat(dir, temp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return ErrConfig
	}
	tmp := os.NewFile(uintptr(fd), temp)
	defer tmp.Close()
	defer unix.Unlinkat(dir, temp, 0)
	n, err := tmp.Write(next)
	if err != nil || n != len(next) {
		return ErrConfig
	}
	if unix.Fchown(fd, 0, int(old.Gid)) != nil || unix.Fchmod(fd, 0644) != nil || tmp.Sync() != nil {
		return ErrConfig
	}
	if !selectedKeyFileAt(dir, name, old) {
		return ErrConfig
	}
	if unix.Renameat(dir, temp, dir, name) != nil {
		return ErrConfig
	}
	var published unix.Stat_t
	if unix.Fstat(fd, &published) != nil || !selectedKeyFileAt(dir, name, published) || syncDirectory(dfd) != nil || !selectedKeyFileAt(dir, name, published) {
		return ErrKeyUncertain
	}
	return nil
}

// Read only explicit public key source; do not follow a leaf symlink or
// special file. Parsing never returns user-supplied comment or secret bytes.
func ReadPrincipalPublicKey(path string) (PrincipalKey, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return PrincipalKey{}, ErrKeyInput
	}
	f := os.NewFile(uintptr(fd), "public-key")
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Size < 0 || st.Size > maxPublicKey {
		return PrincipalKey{}, ErrKeyInput
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxPublicKey+1))
	if err != nil || int64(len(raw)) != st.Size {
		return PrincipalKey{}, ErrKeyInput
	}
	return parsePublicKey(raw)
}

// Stat the currently selected name without following links; compare exact
// identity and metadata before and after the durability barrier.
func selectedKeyFileAt(dir int, name string, expected unix.Stat_t) bool {
	var current unix.Stat_t
	return unix.Fstatat(dir, name, &current, unix.AT_SYMLINK_NOFOLLOW) == nil && current.Dev == expected.Dev && current.Ino == expected.Ino && current.Mode == expected.Mode && current.Size == expected.Size && current.Mtim == expected.Mtim && current.Ctim == expected.Ctim && current.Nlink == 1 && current.Uid == 0
}
