//go:build linux

package sshtransport

import (
	"errors"
	"os"
	"runtime"
	"strconv"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// This is a disposable isolated Agent process, NOT a general Agent
// launcher or a permission declaration. The trusted fixture owns its
// lifecycle; only its assigned live root is reachable after chroot.
func TestIsolatedAgentProbe(t *testing.T) {
	if os.Getenv("DOT_AGENT_PROBE") != "1" {
		t.Skip("disposable Agent isolation fixture only")
	}
	if os.Getenv("DOT_E3_SSH_FIXTURE") != "1" || os.Geteuid() != 0 {
		t.Fatal("invalid fixture identity")
	}
	uid, err := strconv.Atoi(os.Getenv("DOT_AGENT_UID"))
	if err != nil || uid <= 0 {
		t.Fatal("invalid Agent uid")
	}
	gid, err := strconv.Atoi(os.Getenv("DOT_AGENT_GID"))
	if err != nil || gid <= 0 {
		t.Fatal("invalid Agent gid")
	}
	phase := os.Getenv("DOT_AGENT_PHASE")
	if phase != "first" && phase != "later" {
		t.Fatal("invalid edit phase")
	}
	// The trusted launcher must not pass inherited file, directory or
	// socket handles into the Agent. A shell may carry its own script fd.
	// Close such handles while still in the trusted preamble, then prove
	// they are absent. Go runtime anonymous epoll/eventfd remain intact.
	closed := 0
	for _, closeInherited := range []bool{true, false} {
		fds, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range fds {
			fd, err := strconv.Atoi(e.Name())
			if err != nil || fd < 3 {
				continue
			}
			var st unix.Stat_t
			err = unix.Fstat(fd, &st)
			if errors.Is(err, unix.EBADF) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			switch st.Mode & unix.S_IFMT {
			case unix.S_IFREG, unix.S_IFDIR, unix.S_IFSOCK:
				if !closeInherited {
					t.Fatal("protected descriptor survived trusted preamble", fd)
				}
				if err := unix.Close(fd); err != nil {
					t.Fatal(err)
				}
				closed++
			}
		}
	}
	t.Logf("trusted preamble closed %d inherited handles before Agent entry", closed)
	runtime.LockOSThread()
	if err := unix.Chroot("/client-fs/work/agent-fixture/catalog child"); err != nil {
		t.Fatal(err)
	}
	if err := unix.Chdir("/"); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setgroups([]int{}); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setgid(gid); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setuid(uid); err != nil {
		t.Fatal(err)
	}
	if os.Getuid() != uid || os.Geteuid() != uid || os.Getgid() != gid || os.Getegid() != gid {
		t.Fatal("identity drop failed")
	}
	groups, err := unix.Getgroups()
	if err != nil || len(groups) != 0 {
		t.Fatal("supplementary groups retained", err)
	}
	hdr := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var caps [2]unix.CapUserData
	if err := unix.Capget(&hdr, &caps[0]); err != nil || caps != ([2]unix.CapUserData{}) {
		t.Fatal("Agent retained capability", err)
	}
	if err := unix.Setuid(0); err == nil {
		t.Fatal("Agent retained root")
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	// Reject creation of network endpoints, io_uring bypass and execution
	// of programs. Apply to all Go threads; fail closed if not supported.
	// The fixture has no procfs/dev mount and never passes network sockets.
	arch := uint32(unix.AUDIT_ARCH_X86_64)
	if runtime.GOARCH == "arm64" {
		arch = unix.AUDIT_ARCH_AARCH64
	} else if runtime.GOARCH != "amd64" {
		t.Fatal("unsupported fixture architecture")
	}
	code := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 4},
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jt: 1, K: arch},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_KILL_PROCESS},
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0},
		{Code: unix.BPF_JMP | unix.BPF_JGE | unix.BPF_K, Jf: 1, K: 0x40000000},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)},
	}
	for _, nr := range []uint32{unix.SYS_SOCKET, unix.SYS_SOCKETPAIR, unix.SYS_CONNECT, unix.SYS_IO_URING_SETUP, unix.SYS_EXECVE, unix.SYS_EXECVEAT, unix.SYS_UNSHARE, unix.SYS_SETNS, unix.SYS_PTRACE, unix.SYS_PROCESS_VM_READV, unix.SYS_PROCESS_VM_WRITEV} {
		code = append(code,
			unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jf: 1, K: nr},
			unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)})
	}
	code = append(code, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW})
	prog := unix.SockFprog{Len: uint16(len(code)), Filter: &code[0]}
	ret, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&prog)))
	runtime.KeepAlive(code)
	if errno != 0 || ret != 0 {
		t.Fatal("Agent network isolation not established", errno, ret)
	}
	if fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM, 0); !errors.Is(err, unix.EPERM) {
		if err == nil {
			unix.Close(fd)
		}
		t.Fatal("Agent opened TCP socket", err)
	}
	if fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0); !errors.Is(err, unix.EPERM) {
		if err == nil {
			unix.Close(fd)
		}
		t.Fatal("Agent opened Unix socket", err)
	}
	for _, path := range []string{"/client-fs/registry/registry.sqlite", "/client-fs/client", "/etc/dot/authority.json",
		"/etc/dot/profiles/fixture.json", "/client-fs/work/r6/facts.md", "/proc/1/root", "/var/run/postgresql/.s.PGSQL.5432"} {
		if f, err := os.Open(path); err == nil {
			f.Close()
			t.Fatal("Agent reached protected path", path)
		}
		if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
			f.Close()
			t.Fatal("Agent could write protected path", path)
		}
	}
	before, err := os.Stat("/")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir("../../.."); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("Agent escaped root")
	}
	if err := os.Symlink("/client-fs/registry/registry.sqlite", "escape"); err != nil {
		t.Fatal(err)
	}
	if f, err := os.Open("escape"); err == nil {
		f.Close()
		t.Fatal("Agent followed escape")
	}
	if err := os.Remove("escape"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename("/", "/moved"); err == nil {
		t.Fatal("Agent moved workspace root")
	}
	text := "agent reviewed\n"
	if phase == "later" {
		text = "later agent edit\n"
	}
	if err := os.WriteFile("facts.md", []byte(text), 0660); err != nil {
		t.Fatal(err)
	}
	if phase == "first" {
		if err := os.WriteFile(".dot", []byte("fake registration"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Log("separate UID, chroot, no network, protected paths denied, live edit succeeded")
}
