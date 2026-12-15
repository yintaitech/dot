package wire

import (
	"bytes"
	"encoding/hex"
	"io"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

const MaxCommitDescriptor = 2 * 1024 * 1024
const MaxCommitMetadata = 36928

func SendCommitBytes(send func(Frame) error, kind string, data []byte) error {
	d := binding.Hash(data)
	return SendStream(send, bytes.NewReader(data), StreamSpec{Kind: kind, Length: uint64(len(data)), Digest: hex.EncodeToString(d[:])})
}

func ReadCommitBytes(r io.Reader, kind string, limit uint64) ([]byte, error) {
	var b bytes.Buffer
	if _, err := ReceiveStream(r, &b, kind, limit); err != nil {
		return nil, err
	}
	return bytes.Clone(b.Bytes()), nil
}

// Need is an ordered sequence of distinct raw SHA-256 digests. The
// caller must independently check every digest against its frozen input.
func SendCommitNeed(send func(Frame) error, need []binding.Digest) error {
	if len(need) > history.MaxChanges {
		return ErrProtocol
	}
	raw := make([]byte, 0, 32*len(need))
	for i, d := range need {
		if i > 0 && bytes.Compare(need[i-1][:], d[:]) >= 0 {
			return ErrProtocol
		}
		raw = append(raw, d[:]...)
	}
	return SendCommitBytes(send, "needed_content", raw)
}

func ReadCommitNeed(r io.Reader) ([]binding.Digest, error) {
	raw, err := ReadCommitBytes(r, "needed_content", 32*history.MaxChanges)
	if err != nil || len(raw)%32 != 0 {
		return nil, ErrProtocol
	}
	need := make([]binding.Digest, len(raw)/32)
	for i := range need {
		copy(need[i][:], raw[32*i:32*(i+1)])
		if i > 0 && bytes.Compare(need[i-1][:], need[i][:]) >= 0 {
			return nil, ErrProtocol
		}
	}
	return need, nil
}
