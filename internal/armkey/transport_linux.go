//go:build linux

// Package armkey is the private, one-shot ARM ordinary-key transport. It
// exposes no listener, configurable launcher, or general privileged command.
package armkey

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"time"

	"github.com/yintaitech/dot/internal/e4metrics"
	"github.com/yintaitech/dot/internal/hostconfig"
	"golang.org/x/sys/unix"
)

const (
	requestLimit    = 4 << 10
	responseLimit   = 32 << 20
	operationBudget = 15 * time.Second
)

var errInvalid = errors.New("invalid private key-helper exchange")

type result struct {
	Version       string                    `json:"version"`
	Operation     string                    `json:"operation"`
	Target        string                    `json:"target_principal_id"`
	RequestDigest string                    `json:"request_sha256"`
	Status        string                    `json:"status"`
	Keys          []hostconfig.PrincipalKey `json:"keys"`
}

type socketReader struct{ socket *net.UnixConn }

func (r socketReader) Read(b []byte) (int, error) {
	var ancillary [1024]byte
	n, o, flags, _, e := r.socket.ReadMsgUnix(b, ancillary[:])
	if o != 0 {
		messages, _ := unix.ParseSocketControlMessage(ancillary[:o])
		for _, m := range messages {
			if m.Header.Level == unix.SOL_SOCKET && m.Header.Type == unix.SCM_RIGHTS {
				fds, _ := unix.ParseUnixRights(&m)
				for _, fd := range fds {
					_ = unix.Close(fd)
				}
			}
		}
	}
	if o != 0 || flags&(unix.MSG_CTRUNC|unix.MSG_TRUNC) != 0 {
		return 0, errInvalid
	}
	// net.UnixConn.ReadMsgUnix wraps a real stream EOF in net.OpError.
	if n == 0 && (e == nil || errors.Is(e, io.EOF)) {
		e = io.EOF
	}
	return n, e
}

func readObject(s *net.UnixConn, v any, limit int) (string, error) {
	r := socketReader{s}
	var header [4]byte
	if _, e := io.ReadFull(r, header[:]); e != nil {
		return "", e
	}
	n := binary.BigEndian.Uint32(header[:])
	if n == 0 || n > uint32(limit) {
		return "", errInvalid
	}
	raw := make([]byte, n)
	if _, e := io.ReadFull(r, raw); e != nil {
		return "", e
	}
	var digest [32]byte
	if _, e := io.ReadFull(r, digest[:]); e != nil {
		return "", e
	}
	if sha256.Sum256(raw) != digest || json.Unmarshal(raw, v) != nil {
		return "", errInvalid
	}
	canonical, e := json.Marshal(v)
	if e != nil || !bytes.Equal(raw, canonical) {
		return "", errInvalid
	}
	var extra [1]byte
	if n, e := r.Read(extra[:]); n != 0 || e != io.EOF {
		return "", errInvalid
	}
	return hex.EncodeToString(digest[:]), nil
}

func writeObject(s *net.UnixConn, v any, limit int) (string, error) {
	raw, e := json.Marshal(v)
	if e != nil || len(raw) > limit {
		return "", errInvalid
	}
	digest := sha256.Sum256(raw)
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(raw)))
	for _, buf := range [][]byte{header[:], raw, digest[:]} {
		if n, e := s.Write(buf); e != nil || n != len(buf) {
			return "", errInvalid
		}
	}
	if e = s.CloseWrite(); e != nil {
		return "", e
	}
	return hex.EncodeToString(digest[:]), nil
}

func unixConn(file *os.File) (*net.UnixConn, error) {
	c, e := net.FileConn(file)
	if e != nil {
		return nil, e
	}
	s, ok := c.(*net.UnixConn)
	if !ok {
		c.Close()
		return nil, errInvalid
	}
	return s, nil
}

func privatePeer() bool {
	if os.Getuid() != 0 || os.Geteuid() != 0 || os.Getgid() != 0 || os.Getegid() != 0 || len(os.Args) != 1 {
		return false
	}
	cwd, e := os.Getwd()
	if e != nil || cwd != "/var/empty" {
		return false
	}
	d, e := unix.GetsockoptInt(0, unix.SOL_SOCKET, unix.SO_DOMAIN)
	t, f := unix.GetsockoptInt(0, unix.SOL_SOCKET, unix.SO_TYPE)
	a, g := unix.Getsockname(0)
	b, h := unix.Getpeername(0)
	aa, aOK := a.(*unix.SockaddrUnix)
	bb, bOK := b.(*unix.SockaddrUnix)
	if e != nil || f != nil || g != nil || h != nil || d != unix.AF_UNIX || t != unix.SOCK_STREAM || !aOK || !bOK || aa.Name != "@" || bb.Name != "@" {
		return false
	}
	u, e := user.Lookup("dot-admin")
	if e != nil {
		return false
	}
	p, e := unix.GetsockoptUcred(0, unix.SOL_SOCKET, unix.SO_PEERCRED)
	return e == nil && p.Uid != 0 && strconv.FormatUint(uint64(p.Uid), 10) == u.Uid && strconv.FormatUint(uint64(p.Gid), 10) == u.Gid
}

func Serve() int {
	os.Clearenv()
	if !privatePeer() {
		return 1
	}
	unix.CloseOnExec(0)
	s, e := unixConn(os.Stdin)
	if e != nil {
		return 1
	}
	_ = os.Stdin.Close()
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), operationBudget)
	defer cancel()
	_ = s.SetReadDeadline(time.Now().Add(2 * time.Second))
	var i hostconfig.ARMKeyIntent
	digest, e := readObject(s, &i, requestLimit)
	if e != nil {
		return 1
	}
	if _, ok := i.ParsedKey(); !ok {
		return 1
	}
	status, keys := hostconfig.RunARMOrdinaryKey(ctx, i)
	if status == "" || ctx.Err() != nil {
		return 1
	}
	if keys == nil {
		keys = []hostconfig.PrincipalKey{}
	}
	until, _ := ctx.Deadline()
	_ = s.SetWriteDeadline(until)
	_, e = writeObject(s, result{"1", i.Operation, i.Target, digest, status, keys}, responseLimit)
	if e != nil {
		return 1
	}
	return 0
}

// Launch passes only one connected socket as stdin to the exact sudo command.
// Any incomplete response or helper exit leaves the outcome unknown, even if
// helper publication could have happened before the transport failure.
func Launch(ctx context.Context, i hostconfig.ARMKeyIntent) (string, []hostconfig.PrincipalKey, error) {
	if _, ok := i.ParsedKey(); !ok {
		return "", nil, errInvalid
	}
	fd, e := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if e != nil {
		return "", nil, e
	}
	left := os.NewFile(uintptr(fd[0]), "arm-key-request")
	defer left.Close()
	child := os.NewFile(uintptr(fd[1]), "arm-key-helper")
	defer child.Close()
	s, e := unixConn(left)
	if e != nil {
		return "", nil, e
	}
	_ = left.Close()
	defer s.Close()
	ctx, cancel := context.WithTimeout(ctx, operationBudget)
	defer cancel()
	cmd := exec.Command("/usr/bin/sudo", "-n", "--", hostconfig.ARMKeyHelperExecutable)
	cmd.Stdin = child
	cmd.Dir = "/var/empty"
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	e4metrics.Count("arm_sudo_helper_launches", 1)
	if e = cmd.Start(); e != nil {
		return "", nil, e
	}
	_ = child.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	stop := context.AfterFunc(ctx, func() { _ = s.Close(); _ = cmd.Process.Signal(unix.SIGTERM) })
	defer stop()
	until, _ := ctx.Deadline()
	_ = s.SetDeadline(until)
	digest, e := writeObject(s, i, requestLimit)
	var r result
	if e == nil {
		_, e = readObject(s, &r, responseLimit)
	}
	if e != nil {
		_ = s.Close()
		_ = cmd.Process.Signal(unix.SIGTERM)
	}
	select {
	case wait := <-done:
		if e != nil || wait != nil || ctx.Err() != nil {
			return "", nil, errInvalid
		}
	case <-ctx.Done():
		_ = s.Close()
		_ = cmd.Process.Signal(unix.SIGTERM)
		<-done // fixed sudo policy command timeout and C2 supervision
		return "", nil, errInvalid
	}
	if r.Version != "1" || r.Operation != i.Operation || r.Target != i.Target || r.RequestDigest != digest || r.Keys == nil || len(r.Keys) > 100000 {
		return "", nil, errInvalid
	}
	switch r.Status {
	case "OK":
		if i.Operation == "add" && len(r.Keys) != 1 || i.Operation == "revoke" && len(r.Keys) > 1 {
			return "", nil, errInvalid
		}
	case "DENIED_OR_UNAVAILABLE", "RETRYABLE", "CONFLICT", "LIMIT_EXCEEDED":
		if len(r.Keys) != 0 {
			return "", nil, errInvalid
		}
	default:
		return "", nil, errInvalid
	}
	k, _ := i.ParsedKey()
	seen := map[string]bool{}
	for _, row := range r.Keys {
		if row.Principal != i.Target || row.Algorithm != "ssh-ed25519" || !hostconfig.ValidKeyFingerprint(row.Fingerprint) || seen[row.Fingerprint] ||
			i.Operation == "add" && row.Fingerprint != k.Fingerprint || i.Operation == "revoke" && row.Fingerprint != i.Fingerprint {
			return "", nil, errInvalid
		}
		seen[row.Fingerprint] = true
	}
	return r.Status, r.Keys, nil
}

// PackageReady asks the installed sudo policy about the same exact executable
// and no arguments. The opt-in image has one generated, digest-specific rule;
// the helper additionally re-verifies the protected gate and package itself.
func PackageReady(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/sudo", "-n", "-l", "--", hostconfig.ARMKeyHelperExecutable)
	cmd.Dir = "/var/empty"
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	e4metrics.Count("arm_sudo_policy_checks", 1)
	return cmd.Run() == nil
}
