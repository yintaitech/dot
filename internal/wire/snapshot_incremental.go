package wire

import (
	"bytes"
	"io"
	"sort"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

// The manifest is always sent in full. The receiver checks each local
// byte candidate against the target before requesting the exact missing
// set. A hint never authorizes a scope or suppresses a required byte.
func SendIncrementalSnapshot(send func(Frame) error, input io.Reader, q SnapshotRequest, m SnapshotManifest, contents map[binding.Digest][]byte) error {
	if input == nil || q.BaseManifest == "" {
		return ErrProtocol
	}
	return sendSnapshot(send, input, q, m, contents)
}

func ReceiveIncrementalSnapshot(output io.Reader, input io.WriteCloser, q SnapshotRequest, reuse map[binding.Digest][]byte) (SnapshotData, error) {
	if input == nil || q.BaseManifest == "" {
		return SnapshotData{}, ErrProtocol
	}
	return receiveSnapshot(output, input, q, reuse)
}

func readSnapshotNeed(r io.Reader, wanted map[binding.Digest]uint64) (map[binding.Digest]bool, error) {
	raw, err := ReadCommitBytes(r, "snapshot_needed", 32*history.MaxLiveAssets)
	if err != nil || len(raw)%32 != 0 || len(raw)/32 > len(wanted) {
		return nil, ErrProtocol
	}
	out := map[binding.Digest]bool{}
	for i := 0; i < len(raw); i += 32 {
		var d binding.Digest
		copy(d[:], raw[i:i+32])
		if _, ok := wanted[d]; !ok || i > 0 && bytes.Compare(raw[i-32:i], d[:]) >= 0 {
			return nil, ErrProtocol
		}
		out[d] = true
	}
	return out, nil
}

func requestSnapshotNeed(input io.WriteCloser, m SnapshotManifest, reuse, selected map[binding.Digest][]byte) error {
	return requestSnapshotNeedMode(input, m, reuse, selected, true)
}
func requestSnapshotNeedMode(input io.WriteCloser, m SnapshotManifest, reuse, selected map[binding.Digest][]byte, closeInput bool) error {
	seen := map[binding.Digest]history.Content{}
	missing := []binding.Digest{}
	for _, p := range SnapshotPaths(m) {
		c := m.Entries[p].Content
		if old, ok := seen[c.Digest]; ok {
			if old != c {
				return ErrProtocol
			}
			continue
		}
		seen[c.Digest] = c
		if data, ok := reuse[c.Digest]; ok && history.CheckContent(c, data) == nil {
			selected[c.Digest] = bytes.Clone(data)
		} else {
			missing = append(missing, c.Digest)
		}
	}
	sort.Slice(missing, func(i, j int) bool { return bytes.Compare(missing[i][:], missing[j][:]) < 0 })
	raw := make([]byte, 0, 32*len(missing))
	for _, d := range missing {
		raw = append(raw, d[:]...)
	}
	if err := SendCommitBytes(func(f Frame) error { return WriteFrame(input, f) }, "snapshot_needed", raw); err != nil {
		return err
	}
	if closeInput {
		return input.Close()
	}
	return nil
}
