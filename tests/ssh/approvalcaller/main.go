// Independent disposable caller. No Dot packages, database access or
// private state manipulation. Use only documented CLI output and frozen
// validation views, and derive the binding with Go's standard library.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"syscall"
	"time"
)

type frozen struct {
	AssetDigest string   `json:"asset_digest"`
	Expansion   []string `json:"ignore_expansion"`
	Complete    bool     `json:"candidate_complete"`
	Count       string   `json:"candidate_count"`
	Key         struct {
		Request string `json:"request_id"`
	} `json:"request_key"`
	View struct {
		Candidate string `json:"candidate_path"`
	} `json:"validation_view"`
}

func require(ok bool, label string) {
	if !ok {
		panic(label)
	}
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func fullDigest(asset, message, context string) string {
	var meta bytes.Buffer
	meta.WriteString("DOT-COMMIT-METADATA-V1\x00")
	put := func(s string) {
		must(binary.Write(&meta, binary.BigEndian, uint64(len(s))))
		meta.WriteString(s)
	}
	put(message)
	meta.WriteByte(1)
	put(context)
	mh := sha256.Sum256(meta.Bytes())
	var binding bytes.Buffer
	binding.WriteString("DOT-METADATA-BINDING-V1\x00\x01")
	must(binary.Write(&binding, binary.BigEndian, uint64(meta.Len())))
	binding.Write(mh[:])
	md := sha256.Sum256(binding.Bytes())
	a, err := hex.DecodeString(asset)
	must(err)
	require(len(a) == 32 && hex.EncodeToString(a) == asset, "asset digest")
	all := append([]byte("DOT-INPUT-BINDING-V2\x00"), a...)
	all = append(all, md[:]...)
	h := sha256.Sum256(all)
	return hex.EncodeToString(h[:])
}

func persist(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func main() {
	// Run approval persistence in a distinct disposable process; die after
	// file and directory fsync, before any accepting CLI is invoked.
	if len(os.Args) == 3 && os.Args[1] == "persist-crash" {
		require(os.Geteuid() != 0, "nonroot approval process")
		data, err := io.ReadAll(io.LimitReader(os.Stdin, 65537))
		must(err)
		require(len(data) > 0 && len(data) <= 65536, "bounded approval")
		must(persist(os.Args[2], data))
		must(syscall.Kill(os.Getpid(), syscall.SIGKILL))
		panic("SIGKILL did not terminate approval process")
	}
	require(len(os.Args) == 3 && os.Geteuid() != 0, "disposable nonroot caller arguments")
	root, evidence := os.Args[1], os.Args[2]
	n := 0
	run := func(code int, args ...string) ([]byte, []byte) {
		n++
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()
		args = append(args, "--format", "json")
		cmd := exec.CommandContext(ctx, "/opt/dot/bin/dot", args...)
		cmd.Dir = root
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		prefix := filepath.Join(evidence, fmt.Sprintf("%02d-%s", n, args[0]))
		must(os.WriteFile(prefix+".stdout", out, 0600))
		must(os.WriteFile(prefix+".stderr", stderr.Bytes(), 0600))
		got := 0
		if err != nil {
			e, ok := err.(*exec.ExitError)
			require(ok, fmt.Sprint(err))
			got = e.ExitCode()
		}
		require(got == code, fmt.Sprintf("%v exit=%d want=%d: %s %s", args, got, code, out, stderr.Bytes()))
		return out, stderr.Bytes()
	}
	read := func(path string, want []byte) {
		data, err := os.ReadFile(path)
		must(err)
		require(bytes.Equal(data, want), "bytes mismatch: "+path)
	}
	freeze := func() frozen {
		out, _ := run(0, "freeze")
		var env struct {
			Status string `json:"status"`
			Data   frozen `json:"data"`
		}
		must(json.Unmarshal(out, &env))
		require(env.Status == "OK" && env.Data.Complete && env.Data.Count == "3", "incomplete candidate")
		require(reflect.DeepEqual(env.Data.Expansion, []string{"scratch/customer.csv"}), "incorrect expansion")
		return env.Data
	}
	message, provenance := "  修订事实  ", "{\"evidence\":\"E1\"}"
	old := freeze()
	oldDigest := fullDigest(old.AssetDigest, message, provenance)
	f := freeze()
	require(old.Key.Request != f.Key.Request && oldDigest != fullDigest(f.AssetDigest, message, provenance), "replacement reused approval binding")
	out, _ := run(2, "commit", "-m", message, "--context", provenance, "--expect", oldDigest)
	require(bytes.Contains(out, []byte("\"status\":\"REVIEW_MISMATCH\"")), "superseded approval accepted")
	read(filepath.Join(f.View.Candidate, "scratch/customer.csv"), []byte("approved synthetic\n"))
	read(filepath.Join(f.View.Candidate, ".dotignore"), []byte("other/\n"))
	read(filepath.Join(f.View.Candidate, "facts.md"), []byte("baseline\n"))
	digest := fullDigest(f.AssetDigest, message, provenance)
	approval, err := json.Marshal(map[string]any{
		"request_id": f.Key.Request, "asset_digest": f.AssetDigest,
		"input_digest": digest, "message": message, "context": provenance,
	})
	must(err)
	// Persist failure must not invoke any accepting CLI. Deliberately
	// collide with a preexisting directory; never overwrite evidence.
	blocked := filepath.Join(evidence, "blocked-approval")
	must(os.Mkdir(blocked, 0700))
	require(persist(blocked, approval) != nil, "approval failure not detected")
	out, _ = run(0, "status")
	require(bytes.Contains(out, []byte("\"dirty\":true")), "unexpected clean state")
	require(bytes.Contains(out, []byte("\"ignore_expansion\":[\"scratch/customer.csv\"]")), "warning lost")
	approvalPath := filepath.Join(evidence, f.Key.Request+".approval")
	child := exec.Command(os.Args[0], "persist-crash", approvalPath)
	child.Stdin = bytes.NewReader(approval)
	_, err = child.CombinedOutput()
	exit, ok := err.(*exec.ExitError)
	require(ok, "approval process was not killed")
	status, ok := exit.Sys().(syscall.WaitStatus)
	require(ok && status.Signaled() && status.Signal() == syscall.SIGKILL, "wrong approval process termination")
	read(approvalPath, approval)
	out, _ = run(0, "status")
	require(bytes.Contains(out, []byte("\"ignore_expansion\":[\"scratch/customer.csv\"]")), "warning lost across durable approval crash")
	fmt.Println("GO_CALLER_APPROVAL_CRASH complete")
	// A malformed or missing ordinary commit message must not replace a
	// valid, already reviewed immutable package, even when work is dirty.
	run(2, "commit", "-m", " ")
	run(2, "commit")
	read(filepath.Join(f.View.Candidate, "scratch/customer.csv"), []byte("approved synthetic\n"))
	fmt.Println("INVALID_DIRECT_PRESERVES_REVIEW complete")
	out, _ = run(2, "commit", "-m", message+"changed", "--context", provenance, "--expect", digest)
	require(bytes.Contains(out, []byte("\"status\":\"REVIEW_MISMATCH\"")), "changed metadata accepted")
	out, _ = run(2, "commit", "-m", message, "--context", provenance+"changed", "--expect", digest)
	require(bytes.Contains(out, []byte("\"status\":\"REVIEW_MISMATCH\"")), "changed Context accepted")
	out, _ = run(2, "commit", "-m", message, "--context", provenance, "--expect", f.AssetDigest)
	require(bytes.Contains(out, []byte("\"status\":\"REVIEW_MISMATCH\"")), "asset-only approval accepted")
	run(0, "diff")
	fmt.Println("GO_CALLER_REVIEW_BINDINGS complete")
	// Edits after approval must remain live and never replace frozen bytes.
	must(os.WriteFile(filepath.Join(root, "scratch/customer.csv"), []byte("post-freeze edit\n"), 0600))
	out, stderr := run(0, "commit", "-m", message, "--context", provenance, "--expect", digest)
	var result struct {
		Outcome string `json:"authority_outcome"`
		Local   string `json:"local_state"`
		Request struct {
			ID string `json:"request_id"`
		} `json:"request"`
		Accepted struct {
			Input    string `json:"input_digest"`
			Revision string `json:"revision_id"`
			Sequence string `json:"sequence"`
		} `json:"accepted"`
	}
	must(json.Unmarshal(out, &result))
	require(result.Outcome == "ACCEPTED" && result.Local == "READY" &&
		result.Request.ID == f.Key.Request && result.Accepted.Input == digest &&
		result.Accepted.Sequence == "2" && result.Accepted.Revision != "", "receipt association")
	var warning struct {
		Schema  string   `json:"schema"`
		Command string   `json:"command"`
		Event   string   `json:"event"`
		Reason  string   `json:"reason"`
		Input   string   `json:"input_digest"`
		Paths   []string `json:"paths"`
	}
	must(json.Unmarshal(stderr, &warning))
	require(warning.Schema == "dot-cli/1" && warning.Command == "commit" && warning.Event == "warning" && warning.Reason == "IGNORE_EXPANSION" && warning.Input == digest &&
		reflect.DeepEqual(warning.Paths, []string{"scratch/customer.csv"}), "pre-send warning binding")
	read(filepath.Join(root, "scratch/customer.csv"), []byte("post-freeze edit\n"))
	out, _ = run(0, "status")
	require(bytes.Contains(out, []byte("\"dirty\":true")), "post-freeze edit not dirty")
	must(persist(filepath.Join(evidence, "accepted.json"), []byte(result.Accepted.Revision+"\n")))
	fmt.Println("GO_CALLER_APPROVAL_SUBSET complete")
}
