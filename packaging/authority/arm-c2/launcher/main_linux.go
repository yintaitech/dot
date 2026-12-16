// Disposable SSH forced-command launcher for the inert helper boundary proof.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// The same disposable launcher can also observe the real C3 helper.
var helper = "/opt/dot/c2/inert-helper"

const probe = "\x00\x00\x00\x0cARM-C2-PROOF"

func run(mode string) error {
	if (mode != "wrong-peer" || os.Getuid() != 0) && (os.Getuid() != 10002 || os.Getgid() != 10002) {
		return errors.New("unexpected dispatcher identity")
	}
	args := []string{"-n", "--", helper}
	var expected bool
	switch mode {
	case "probe", "cancel", "parent-death", "timeout":
		expected = true
	case "args":
		args = append(args, "unexpected")
	case "other":
		args[len(args)-1] = "/opt/dot/c2/other-helper"
	case "cwd":
		args = []string{"-n", "-D", "/tmp", "--", helper}
	case "runas":
		args = []string{"-n", "-u", "nobody", "--", helper}
	case "group":
		args = []string{"-n", "-g", "nogroup", "--", helper}
	case "environment":
		args = []string{"-n", "ARM_C2_UNTRUSTED=1", "--", helper}
	case "preserve":
		args = []string{"-n", "-C", "4", "--", helper}
	case "socket", "ancillary", "stale", "wrong-digest", "wrong-peer":
	default:
		return errors.New("unknown fixture case")
	}
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	parent := os.NewFile(uintptr(fds[0]), "parent")
	defer parent.Close()
	child := os.NewFile(uintptr(fds[1]), "child")
	defer child.Close()
	cmd := exec.Command("/usr/bin/sudo", args...)
	if mode == "wrong-peer" {
		cmd = exec.Command(helper) // Root-owned test harness only; expect kernel peer rejection.
	}
	cmd.Dir = "/var/empty"
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	if mode != "wrong-peer" {
		cmd.Env = append(cmd.Env, "ARM_C2_UNTRUSTED=ignored")
	}
	cmd.Stdin = child
	if mode == "socket" {
		cmd.Stdin = strings.NewReader(probe)
	}
	extra, err := os.Open("/fixture/extra-fd")
	if err != nil {
		return err
	}
	defer extra.Close()
	if mode != "wrong-peer" {
		cmd.ExtraFiles = []*os.File{extra}
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	child.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	if mode == "cancel" || mode == "parent-death" || mode == "timeout" {
		// Suspending the request keeps the real root helper blocked in recvmsg.
		// The SSH client cancels the remote operation via EOF on stdin.
		if mode == "cancel" || mode == "parent-death" {
			fmt.Printf("C2_CANCEL_WAIT sudo_pid=%d dispatcher_pid=%d\n", cmd.Process.Pid, os.Getpid())
			if _, err = io.Copy(io.Discard, os.Stdin); err != nil {
				return err
			}
		} else {
			time.Sleep(time.Second)
		}
		if err = cmd.Process.Signal(unix.SIGTERM); err != nil {
			return err
		}
		select {
		case err = <-done:
			if err == nil {
				return errors.New("canceled execution returned successful")
			}
			fmt.Printf("C2_REAPED sudo_pid=%d\n", cmd.Process.Pid)
			return nil
		case <-time.After(3 * time.Second):
			return errors.New("failed to reap sudo promptly")
		}
	}
	if mode == "ancillary" {
		err = unix.Sendmsg(int(parent.Fd()), []byte(probe), unix.UnixRights(int(extra.Fd())), nil, 0)
	} else {
		payload := probe
		if mode == "stale" {
			payload = "\x00\x00\x00\x0cARM-C2-STALE"
		}
		_, err = io.WriteString(parent, payload)
	}
	if err != nil && expected {
		return err
	}
	_ = unix.Shutdown(int(parent.Fd()), unix.SHUT_WR)
	response, readErr := io.ReadAll(io.LimitReader(parent, 128))
	select {
	case err = <-done:
	case <-time.After(3 * time.Second):
		return errors.New("sudo wait expired")
	}
	if !expected {
		if err == nil || len(response) != 0 {
			return fmt.Errorf("unexpected success for %s", mode)
		}
		fmt.Println("C2_DENIED", mode)
		return nil
	}
	prefix := []byte("C2_OK uid=10002 gid=10002 root=0 pid=")
	if err != nil || readErr != nil || !bytes.HasPrefix(response, prefix) {
		return fmt.Errorf("inert privilege proof failed: sudo=%v socket=%v", err, readErr)
	}
	if _, err = strconv.Atoi(strings.TrimSpace(string(response[len(prefix):]))); err != nil {
		return err
	}
	fmt.Print(string(response))
	return nil
}

func main() {
	if len(os.Args) != 1 {
		os.Exit(1)
	}
	if err := run(os.Getenv("SSH_ORIGINAL_COMMAND")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
