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

var errDelivered = errors.New("fixture delivered actual authority END")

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
	f, err := os.CreateTemp(evidenceDir, "unpublished-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := f.Write(payload); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	// Unique marker publication; a waiting supervisor cannot observe a
	// partial payload or confuse a pre-existing marker with this fault.
	if err := os.Link(f.Name(), filepath.Join(evidenceDir, mode)); err != nil {
		return err
	}
	dir, err := os.Open(evidenceDir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// These faults close the real authority input before it has received a
// complete accepting request. Each boundary is reached through the actual
// client and stream protocol, never by constructing a fake acceptance.
func ingressFault(mode string) bool {
	switch mode {
	case "before-control", "after-control", "partial-input", "after-descriptor", "partial-metadata", "partial-content":
		return true
	}
	return false
}

func dropCommitStream(mode string, source io.Reader, authority io.Writer) error {
	kind := ""
	for {
		raw, err := frame(source)
		if err != nil {
			return err
		}
		var control struct {
			Operation string `json:"operation"`
			Kind      string `json:"kind"`
		}
		if raw[4] == 3 {
			if err := json.Unmarshal(raw[5:], &control); err != nil {
				return err
			}
			if control.Operation == "stream_begin" {
				kind = control.Kind
			}
		}
		if raw[4] == 4 && ((mode == "partial-input" && kind == "input_digest") ||
			(mode == "partial-metadata" && kind == "metadata") ||
			(mode == "partial-content" && kind == "content")) {
			if len(raw) < 7 {
				return errors.New("fixture payload too short to truncate")
			}
			_, err := authority.Write(raw[:5+(len(raw)-5)/2])
			return err
		}
		if _, err := authority.Write(raw); err != nil {
			return err
		}
		if control.Operation == "stream_end" {
			if mode == "after-descriptor" && kind == "descriptor" {
				return nil
			}
			kind = ""
		}
	}
}

func run(mode, principal string) error {
	if os.Geteuid() == 0 || os.Getenv("SSH_ORIGINAL_COMMAND") != "/opt/dot/bin/dot serve" {
		return errors.New("fixture forced identity required")
	}
	if mode == "a06-add-hold" || mode == "a06-log-idle" || isE6ENOSPC(mode) {
		if _, err := os.Stat("/.dockerenv"); err != nil {
			return errors.New("disposable fixture container required")
		}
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
	type ingress struct {
		dropped  bool
		snapshot bool
		err      error
	}
	input := make(chan ingress, 1)
	go func() {
		defer in.Close()
		if ingressFault(mode) || mode == "finalize-read" || mode == "a06-add-hold" {
			hello, err := frame(os.Stdin)
			if err != nil || hello[4] != 1 {
				input <- ingress{err: errors.New("fixture HELLO missing")}
				return
			}
			if _, err := in.Write(hello); err != nil {
				input <- ingress{err: err}
				return
			}
			control, err := frame(os.Stdin)
			if err != nil || control[4] != 3 {
				input <- ingress{err: errors.New("fixture CONTROL missing")}
				return
			}
			var request struct {
				Operation string `json:"operation"`
			}
			if json.Unmarshal(control[5:], &request) != nil {
				input <- ingress{err: errors.New("fixture CONTROL malformed")}
				return
			}
			if mode == "before-control" && request.Operation == "commit" ||
				mode == "finalize-read" && request.Operation == "snapshot" {
				// Pending is already durable before commit CONTROL.
				// Snapshot CONTROL follows verified terminal publication.
				name := mode
				if mode == "finalize-read" {
					name += "-snapshot"
				}
				input <- ingress{dropped: true, err: evidence(name, control[5:])}
				return
			}
			if mode == "a06-add-hold" && (request.Operation == "strand_add_v1" || request.Operation == "snapshot") {
				if _, err := in.Write(control); err != nil {
					input <- ingress{err: err}
					return
				}
				_, err := io.Copy(in, os.Stdin)
				input <- ingress{snapshot: request.Operation == "snapshot", err: err}
				return
			}
			if request.Operation != "commit" {
				input <- ingress{err: errors.New("unexpected fixture operation")}
				return
			}
			if _, err := in.Write(control); err != nil {
				input <- ingress{err: err}
				return
			}
			if ingressFault(mode) {
				if mode != "after-control" {
					if err := dropCommitStream(mode, os.Stdin, in); err != nil {
						input <- ingress{err: err}
						return
					}
				}
				input <- ingress{dropped: true, err: evidence(mode, control[5:])}
				return
			}
		}
		_, err := io.Copy(in, os.Stdin)
		input <- ingress{err: err}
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
		if mode == "incompatible-hello" {
			if raw[4] != 2 {
				return errors.New("expected real HELLO_ACK")
			}
			var ack map[string]json.RawMessage
			if err := json.Unmarshal(raw[5:], &ack); err != nil {
				return err
			}
			if string(ack["protocol"]) != "1" {
				return errors.New("unexpected original protocol")
			}
			ack["protocol"] = json.RawMessage("2")
			payload, err := json.Marshal(ack)
			if err != nil {
				return err
			}
			if err := evidence(mode, payload); err != nil {
				return err
			}
			var header [5]byte
			binary.BigEndian.PutUint32(header[:4], uint32(len(payload)))
			header[4] = 2
			_, err = os.Stdout.Write(append(header[:], payload...))
			return err
		}
		if raw[4] == 5 {
			terminal = raw
			continue
		}
		if _, err := os.Stdout.Write(raw); err != nil {
			return err
		}
	}
	ingressResult := <-input
	if ingressResult.err != nil {
		return ingressResult.err
	}
	waitErr := cmd.Wait()
	if ingressResult.dropped {
		if terminal != nil || waitErr == nil {
			return errors.New("unexpected accepting completion")
		}
		return nil
	}
	if waitErr != nil || terminal == nil {
		return errors.New("real authority did not complete")
	}
	if isE6ENOSPC(mode) {
		return e6ENOSPCTerminal(mode, terminal)
	}
	if mode == "a06-add-hold" && ingressResult.snapshot {
		if _, err := os.Stdout.Write(terminal); err != nil {
			return err
		}
		return errDelivered
	}
	if mode == "a06-add-hold" {
		var receipt struct {
			Outcome string `json:"outcome"`
			Genesis string `json:"genesis_revision_id"`
		}
		if err := json.Unmarshal(terminal[5:], &receipt); err != nil || receipt.Outcome != "CREATED" || receipt.Genesis == "" {
			return errors.New("expected actual CREATED terminal")
		}
		if err := evidence(mode, terminal[5:]); err != nil {
			return err
		}
		for i := 0; i < 200; i++ {
			if _, err := os.Stat(filepath.Join(evidenceDir, mode+"-release")); err == nil {
				if _, err := os.Stdout.Write(terminal); err != nil {
					return err
				}
				return errDelivered
			}
			time.Sleep(100 * time.Millisecond)
		}
		return errors.New("fixture release timeout")
	}
	if mode == "a06-log-idle" {
		var end struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(terminal[5:], &end); err != nil || end.Status != "OK" {
			return errors.New("expected actual successful read terminal")
		}
		if err := evidence(mode, terminal[5:]); err != nil {
			return err
		}
		// Hold a real read-only END beyond the client's idle deadline.
		// The real authority has already exited; no database lock is held.
		time.Sleep(70 * time.Second)
		return errors.New("fixture read terminal withheld")
	}
	if mode == "lost-add-end" || mode == "lost-add-rejected-end" {
		var add struct {
			Query struct {
				Operation string `json:"operation"`
				Request   string `json:"request_id"`
			} `json:"query"`
			Outcome string `json:"outcome"`
			Genesis string `json:"genesis_revision_id"`
			Reason  string `json:"reason"`
		}
		if json.Unmarshal(terminal[5:], &add) != nil || add.Query.Operation != "strand_add_v1" || add.Query.Request == "" || (mode == "lost-add-end" && (add.Outcome != "CREATED" || add.Genesis == "" || add.Reason != "")) || (mode == "lost-add-rejected-end" && (add.Outcome != "REJECTED" || add.Genesis != "" || add.Reason != "NAME_CONFLICT")) {
			return errors.New("expected exact real Add receipt")
		}
		// Real server durably decided the structural request, but the client
		// sees no terminal bytes. Independent evidence stays outside it.
		return evidence(mode, terminal[5:])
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
	case "finalize-read":
		if _, err := os.Stdout.Write(terminal); err != nil {
			return err
		}
		return errDelivered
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
	if len(os.Args) == 5 && os.Args[1] == "read-gate" {
		os.Exit(runReadGate(os.Args[2], os.Args[3], os.Args[4]))
	}
	if len(os.Args) != 3 {
		os.Exit(2)
	}
	switch os.Args[1] {
	case "e6-enospc-blocks-seed", "e6-enospc-inodes-seed", "e6-enospc-blocks-result", "e6-enospc-inodes-result":
	case "before-control", "after-control", "partial-input", "after-descriptor", "partial-metadata", "partial-content", "lost-end", "truncated-end", "kill-client", "finalize-read", "lost-add-end", "lost-add-rejected-end", "incompatible-hello", "a06-add-hold", "a06-log-idle":
	default:
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2]); errors.Is(err, errDelivered) {
		return
	} else if err != nil {
		fmt.Fprintln(os.Stderr, "FAULT_FIXTURE_FAILED", err)
		os.Exit(2)
	}
	// A fault must never masquerade as a completed SSH command.
	os.Exit(5)
}
