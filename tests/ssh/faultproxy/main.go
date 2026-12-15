// Command faultproxy is a disposable CI-only SSH forced-command adapter.
// It is never compiled into or installed with Dot. It runs the real serve
// executable and introduces transport loss without a production failpoint.
package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const evidenceDir = "/client-fs/fault-evidence"

func frame(r io.Reader) ([]byte, error) {
	var h [5]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(h[:4])
	if n == 0 || n > 65536 || h[4] < 1 || h[4] > 6 {
		return nil, errors.New("invalid fixture frame")
	}
	raw := make([]byte, int(n)+5)
	copy(raw, h[:])
	_, err := io.ReadFull(r, raw[5:])
	return raw, err
}

func evidence(mode string, payload []byte) error {
	f, err := os.OpenFile(filepath.Join(evidenceDir, mode), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(payload); err != nil {
		return err
	}
	return f.Sync()
}

func run(mode, principal string) error {
	if os.Geteuid() == 0 || os.Getenv("SSH_ORIGINAL_COMMAND") != "/opt/dot/bin/dot serve" {
		return errors.New("fixture forced identity required")
	}
	cmd := exec.Command("/opt/dot/bin/dot", "serve", "--principal", principal)
	cmd.Stderr = io.Discard
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return err
	}
	defer func() {
		in.Close()
		out.Close()
		cmd.Process.Kill()
		cmd.Wait()
	}()
	input := make(chan error, 1)
	go func() {
		defer in.Close()
		if mode == "before-control" {
			hello, err := frame(os.Stdin)
			if err != nil || hello[4] != 1 {
				input <- errors.New("fixture HELLO missing")
				return
			}
			if _, err := in.Write(hello); err != nil {
				input <- err
				return
			}
			control, err := frame(os.Stdin)
			if err != nil || control[4] != 3 {
				input <- errors.New("fixture CONTROL missing")
				return
			}
			// A real client has already durably published Pending before
			// emitting this CONTROL. Do not forward it to the authority.
			input <- evidence(mode, control[5:])
			return
		}
		_, err := io.Copy(in, os.Stdin)
		input <- err
	}()
	var terminal []byte
	for {
		raw, err := frame(out)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if terminal != nil {
			return errors.New("frame after terminal")
		}
		if raw[4] == 5 {
			terminal = raw
			continue
		}
		if _, err := os.Stdout.Write(raw); err != nil {
			return err
		}
	}
	if err := <-input; err != nil {
		return err
	}
	waitErr := cmd.Wait()
	if mode == "before-control" {
		if terminal != nil || waitErr == nil {
			return errors.New("unexpected accepting completion")
		}
		return nil
	}
	if waitErr != nil || terminal == nil {
		return errors.New("real authority did not complete")
	}
	var end struct {
		Operation string `json:"operation"`
		Status    string `json:"status"`
		Request   string `json:"request_id"`
	}
	if json.Unmarshal(terminal[5:], &end) != nil || end.Operation != "commit" || end.Status != "ACCEPTED" || end.Request == "" {
		return errors.New("expected real accepted END")
	}
	// Persist the exact real END for independent test assertions only.
	// It never enters the client workspace or its authoritative state.
	if err := evidence(mode, terminal[5:]); err != nil {
		return err
	}
	switch mode {
	case "lost-end":
		return nil
	case "truncated-end":
		_, err := os.Stdout.Write(terminal[:5+(len(terminal)-5)/2])
		return err
	case "kill-client":
		// Harness observes the real accepted END, kills the waiting
		// client process and releases this controlled fault adapter.
		for i := 0; i < 200; i++ {
			if _, err := os.Stat(filepath.Join(evidenceDir, "release")); err == nil {
				return nil
			}
			time.Sleep(100 * time.Millisecond)
		}
		return errors.New("fixture release timeout")
	default:
		return errors.New("unknown fixture fault")
	}
}

func main() {
	if len(os.Args) != 3 {
		os.Exit(2)
	}
	switch os.Args[1] {
	case "before-control", "lost-end", "truncated-end", "kill-client":
	default:
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "FAULT_FIXTURE_FAILED", err)
		os.Exit(2)
	}
	// A fault must never masquerade as a completed SSH command.
	os.Exit(5)
}
