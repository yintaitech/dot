package sshtransport

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// CommitUpload is supplied once, from an already locked durable pending
// record, after HELLO_ACK on this exact SSH session.
type CommitUpload struct {
	Query      wire.RecoveryRequest
	Input      binding.Digest
	Descriptor []byte
	Metadata   []byte
	Contents   map[binding.Digest][]byte
}

// RunCommit never retransmits. The callback must durably publish Pending
// and emit required warning before returning bytes to this transport.
func RunCommit(ctx context.Context, p Profile, original, stage string, prepare func(wire.Identity, string) (CommitUpload, error)) (wire.RecoveryEnd, error) {
	var zero wire.RecoveryEnd
	active, err := p.Binding()
	if err != nil || !p.AllowsOriginal(original) || !safePath(stage) || prepare == nil {
		return zero, ErrAuthority
	}
	dir, release, err := newTransferScratch(stage)
	if err != nil {
		return zero, err
	}
	defer release()
	known := filepath.Join(dir, "known_hosts")
	if err := os.WriteFile(known, []byte("dot-pinned-authority ssh-ed25519 "+p.HostKey+"\n"), 0600); err != nil {
		return zero, err
	}
	args, err := p.sshArgs(known)
	if err != nil {
		return zero, err
	}
	ctx, cancel := context.WithTimeout(ctx, 900*time.Second)
	defer cancel()
	idle := wire.NewIdleGuard(ctx, wire.IdleTimeout)
	defer idle.Stop()
	cmd := exec.CommandContext(idle.Context(), "/usr/bin/ssh", args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	cmd.Stderr = io.Discard
	in, err := cmd.StdinPipe()
	if err != nil {
		return zero, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return zero, err
	}
	in, out = idle.Writer(in), idle.Reader(out)
	if err := cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return zero, err
	}
	read := func() (wire.RecoveryEnd, error) {
		if err := wire.WriteHello(in); err != nil {
			return zero, err
		}
		id, err := wire.ReadHelloAck(out, p.AuthorityID, p.ActivationID)
		if err != nil || id.PrincipalID != p.PrincipalID {
			return zero, ErrAuthority
		}
		u, err := prepare(id, original)
		if err != nil {
			return zero, err
		}
		q := u.Query
		if q.Operation != "commit" || q.Original != original || q.AuthorityID != id.AuthorityID ||
			q.Owner != id.PrincipalID {
			return zero, ErrAuthority
		}
		q.AuthorityID, q.ActivationID = id.AuthorityID, id.ActivationID
		if err := wire.WriteRecoveryRequest(in, q); err != nil {
			return zero, err
		}
		send := func(f wire.Frame) error { return wire.WriteFrame(in, f) }
		for _, stream := range []struct {
			kind string
			data []byte
		}{{"input_digest", u.Input[:]}, {"descriptor", u.Descriptor}, {"metadata", u.Metadata}} {
			if err := wire.SendCommitBytes(send, stream.kind, stream.data); err != nil {
				return zero, err
			}
		}
		need, err := wire.ReadCommitNeed(out)
		if err != nil {
			return zero, err
		}
		var total uint64
		for _, d := range need {
			data, ok := u.Contents[d]
			if !ok || binding.Hash(data) != d || uint64(len(data)) > history.MaxAssetBytes ||
				uint64(len(data)) > history.MaxChangeBytes-total {
				return zero, wire.ErrProtocol
			}
			total += uint64(len(data))
			if err := wire.SendCommitBytes(send, "content", data); err != nil {
				return zero, err
			}
		}
		if err := in.Close(); err != nil {
			return zero, err
		}
		e, err := wire.ReadRecoveryEnd(out, q, active)
		if err != nil {
			return zero, err
		}
		if e.Input != nil && *e.Input != hex.EncodeToString(u.Input[:]) {
			return zero, errors.New("terminal input binding mismatch")
		}
		return e, nil
	}
	s, exchangeErr := read()
	definiteMismatch := errors.Is(exchangeErr, wire.ErrCommitBindingMismatch)
	if exchangeErr != nil {
		if !definiteMismatch {
			cancel()
		}
		in.Close()
		out.Close()
	}
	waitErr := cmd.Wait()
	if err := idle.Finish(); errors.Is(err, wire.ErrInactivity) {
		return zero, err
	}
	if definiteMismatch {
		// An exact typed Error and EOF are insufficient if the SSH command
		// itself did not finish with the authority's incomplete status.
		// A transport disconnect (255), timeout or false success is UNKNOWN.
		var exit *exec.ExitError
		if ctx.Err() == nil && errors.As(waitErr, &exit) && exit.ExitCode() == 5 {
			return zero, wire.ErrCommitBindingMismatch
		}
		return zero, wire.ErrProtocol
	}
	if exchangeErr != nil {
		return zero, exchangeErr
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if waitErr != nil {
		return zero, waitErr
	}
	return s, nil
}
