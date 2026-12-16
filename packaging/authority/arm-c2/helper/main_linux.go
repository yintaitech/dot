// Test-only boundary probe. No public protocol, database, or key operations.
package main

import (
	"bytes"
	"io"
	"os"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

func probe() bool {
	if os.Getuid() != 0 || os.Geteuid() != 0 || os.Getgid() != 0 || len(os.Args) != 1 {
		return false
	}
	cwd, err := os.Getwd()
	if err != nil || cwd != "/var/empty" || os.Getenv("ARM_C2_UNTRUSTED") != "" {
		return false
	}
	const fd = 0
	domain, e := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_DOMAIN)
	typ, f := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TYPE)
	local, g := unix.Getsockname(fd)
	remote, h := unix.Getpeername(fd)
	l, lok := local.(*unix.SockaddrUnix)
	r, rok := remote.(*unix.SockaddrUnix)
	if e != nil || f != nil || g != nil || h != nil || domain != unix.AF_UNIX || typ != unix.SOCK_STREAM || !lok || !rok || l.Name != "@" || r.Name != "@" {
		return false
	}
	peer, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil || peer.Uid != 10002 || peer.Gid != 10002 {
		return false
	}
	unix.CloseOnExec(fd)
	deadline := time.Now().Add(8 * time.Second)
	var request []byte
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return false
		}
		timeout := unix.NsecToTimeval(remaining.Nanoseconds())
		if unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &timeout) != nil {
			return false
		}
		var chunk [64]byte
		var ancillary [128]byte
		n, o, flags, _, err := unix.Recvmsg(fd, chunk[:], ancillary[:], unix.MSG_CMSG_CLOEXEC)
		if o != 0 {
			messages, _ := unix.ParseSocketControlMessage(ancillary[:o])
			for _, m := range messages {
				if m.Header.Level == unix.SOL_SOCKET && m.Header.Type == unix.SCM_RIGHTS {
					fds, _ := unix.ParseUnixRights(&m)
					for _, f := range fds {
						_ = unix.Close(f)
					}
				}
			}
		}
		if err != nil || o != 0 || flags&(unix.MSG_CTRUNC|unix.MSG_TRUNC) != 0 || len(request)+n > 64 {
			return false
		}
		if n == 0 {
			break
		}
		request = append(request, chunk[:n]...)
	}
	if !bytes.Equal(request, []byte("\x00\x00\x00\x0cARM-C2-PROOF")) {
		return false
	}
	// The launcher intentionally tried to inherit FD 3 with this sentinel. Go's
	// runtime may legitimately reuse the closed number for one of its own FDs.
	if p, _ := os.Readlink("/proc/self/fd/3"); p == "/fixture/extra-fd" {
		return false
	}
	_, err = io.WriteString(os.Stdin, "C2_OK uid=10002 gid=10002 root=0 pid="+strconv.Itoa(os.Getpid())+"\n")
	return err == nil
}

func main() {
	if !probe() {
		os.Exit(1)
	}
}
