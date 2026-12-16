package wire

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"sort"
	"strconv"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

// SnapshotRequest selects a complete immutable target. A base manifest
// digest opts into the interactive missing-content negotiation.
type SnapshotRequest struct {
	AuthorityID   string `json:"authority_id"`
	ActivationID  string `json:"activation_id"`
	RepositoryID  string `json:"repository_id"`
	StrandID      string `json:"strand_id"`
	RevisionID    string `json:"revision_id,omitempty"`
	Initialize    bool   `json:"-"`
	BaseManifest  string `json:"base_manifest_digest,omitempty"`
	CheckHead     bool   `json:"check_head,omitempty"`
	KnownRevision string `json:"known_revision,omitempty"`
	KnownSequence string `json:"known_sequence,omitempty"`
}

func (q SnapshotRequest) valid() bool {
	if q.KnownRevision != "" || q.KnownSequence != "" {
		if !q.CheckHead || !uuid(q.KnownRevision) {
			return false
		}
		if _, ok := detailDecimal(q.KnownSequence, history.MaxRevisions); !ok {
			return false
		}
	}
	return uuid(q.AuthorityID) && uuid(q.ActivationID) && uuid(q.RepositoryID) && uuid(q.StrandID) &&
		(q.RevisionID == "" || uuid(q.RevisionID)) && (!q.Initialize || q.RevisionID == "" && q.BaseManifest == "") &&
		(q.BaseManifest == "" || hexLower(q.BaseManifest, 64))
}

func (q SnapshotRequest) Operation() string {
	if q.Initialize {
		return "init_snapshot"
	}
	if q.BaseManifest != "" {
		return "incremental_snapshot"
	}
	return "snapshot"
}

func WriteSnapshotRequest(w io.Writer, q SnapshotRequest) error {
	if !q.valid() {
		return ErrProtocol
	}
	p, err := json.Marshal(struct {
		Operation string `json:"operation"`
		SnapshotRequest
	}{q.Operation(), q})
	if err != nil {
		return err
	}
	return WriteFrame(w, Frame{Type: Control, Payload: p})
}

func ReadSnapshotRequest(r io.Reader, trusted Identity) (SnapshotRequest, error) {
	var q SnapshotRequest
	f, err := ReadFrame(r)
	if err != nil || f.Type != Control || !trusted.valid() {
		return q, ErrProtocol
	}
	m, err := fields(f.Payload, []string{"operation", "authority_id", "activation_id", "repository_id", "strand_id"}, []string{"revision_id", "base_manifest_digest", "check_head", "known_revision", "known_sequence"})
	if err != nil {
		return q, err
	}
	op, _ := stringValue(m["operation"])
	q.AuthorityID, _ = stringValue(m["authority_id"])
	q.ActivationID, _ = stringValue(m["activation_id"])
	q.RepositoryID, _ = stringValue(m["repository_id"])
	q.StrandID, _ = stringValue(m["strand_id"])
	if raw, ok := m["revision_id"]; ok {
		q.RevisionID, _ = stringValue(raw)
		if !uuid(q.RevisionID) {
			return SnapshotRequest{}, ErrProtocol
		}
	}
	if raw, ok := m["base_manifest_digest"]; ok {
		q.BaseManifest, _ = stringValue(raw)
		if !hexLower(q.BaseManifest, 64) {
			return SnapshotRequest{}, ErrProtocol
		}
	}
	if raw, ok := m["check_head"]; ok {
		if string(raw) != "true" {
			return SnapshotRequest{}, ErrProtocol
		}
		q.CheckHead = true
	}
	if raw, ok := m["known_revision"]; ok {
		q.KnownRevision, _ = stringValue(raw)
		if !uuid(q.KnownRevision) {
			return SnapshotRequest{}, ErrProtocol
		}
	}
	if raw, ok := m["known_sequence"]; ok {
		q.KnownSequence, _ = stringValue(raw)
		if q.KnownSequence == "" {
			return SnapshotRequest{}, ErrProtocol
		}
	}
	q.Initialize = op == "init_snapshot"
	if op != q.Operation() || !q.valid() || q.AuthorityID != trusted.AuthorityID || q.ActivationID != trusted.ActivationID {
		return SnapshotRequest{}, ErrProtocol
	}
	return q, nil
}

func snapshotUUID(id history.UUID) string {
	s := hex.EncodeToString(id[:])
	return s[:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:]
}

func snapshotScope(q SnapshotRequest) history.Scope {
	repo, _ := history.ParseUUID(q.RepositoryID)
	strand, _ := history.ParseUUID(q.StrandID)
	return history.Scope{Repository: repo, Strand: strand}
}

type SnapshotManifest struct {
	Revision        history.UUID
	Sequence        uint64
	Entries         map[string]history.Entry
	Digest          binding.Digest
	CheckedHead     string
	CheckedSequence string
}

const maxSnapshotManifest = 16 * 1024 * 1024

// EncodeSnapshotManifest uses the frozen BASE-MANIFEST-V1 byte encoding.
// The stream hash and the recomputed logical baseline commitment coincide,
// but both the transport and the independent parser must verify it.
func EncodeSnapshotManifest(q SnapshotRequest, m SnapshotManifest) ([]byte, error) {
	if !q.valid() || m.Entries == nil || !uuid(snapshotUUID(m.Revision)) ||
		(q.RevisionID != "" && q.RevisionID != snapshotUUID(m.Revision)) ||
		(m.Sequence == 0 && len(m.Entries) != 0) || (q.Initialize && m.Sequence != 0) {
		return nil, ErrProtocol
	}
	scope := snapshotScope(q)
	d, err := history.BaseDigest(scope, m.Revision, m.Sequence, m.Entries)
	if err != nil || d != m.Digest {
		return nil, ErrProtocol
	}
	paths := make([]string, 0, len(m.Entries))
	for p := range m.Entries {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	buf := binding.Join(binding.Tag("DOT-BASE-MANIFEST-V1"), scope.Repository[:], scope.Strand[:],
		m.Revision[:], binding.U64(m.Sequence), binding.U64(uint64(len(paths))))
	assets := map[history.UUID]bool{}
	versions := map[history.UUID]bool{}
	for _, p := range paths {
		e := m.Entries[p]
		if !uuid(snapshotUUID(e.Asset)) || !uuid(snapshotUUID(e.Version)) || assets[e.Asset] || versions[e.Version] {
			return nil, ErrProtocol
		}
		assets[e.Asset], versions[e.Version] = true, true
		buf = append(buf, binding.Join(binding.LengthBytes([]byte(p)), e.Asset[:], e.Version[:],
			e.Content.Digest[:], binding.U64(e.Content.Length))...)
	}
	if len(buf) > maxSnapshotManifest || binding.Hash(buf) != d {
		return nil, ErrProtocol
	}
	return buf, nil
}

// DecodeSnapshotManifest is independently bounded and checks exact scope,
// pin, ordering, identities, limits, completeness and no trailing bytes.
func DecodeSnapshotManifest(q SnapshotRequest, raw []byte) (SnapshotManifest, error) {
	var m SnapshotManifest
	if !q.valid() || len(raw) > maxSnapshotManifest {
		return m, ErrProtocol
	}
	r := bytes.NewReader(raw)
	take := func(n int) ([]byte, error) {
		b := make([]byte, n)
		_, err := io.ReadFull(r, b)
		return b, err
	}
	tag := binding.Tag("DOT-BASE-MANIFEST-V1")
	got, err := take(len(tag))
	if err != nil || !bytes.Equal(got, tag) {
		return m, ErrProtocol
	}
	scope := snapshotScope(q)
	header, err := take(64)
	if err != nil || !bytes.Equal(header[:16], scope.Repository[:]) || !bytes.Equal(header[16:32], scope.Strand[:]) {
		return m, ErrProtocol
	}
	copy(m.Revision[:], header[32:48])
	m.Sequence = binary.BigEndian.Uint64(header[48:56])
	count := binary.BigEndian.Uint64(header[56:64])
	if count > history.MaxLiveAssets || m.Sequence > history.MaxRevisions || (m.Sequence == 0 && count != 0) {
		return SnapshotManifest{}, ErrProtocol
	}
	m.Entries = make(map[string]history.Entry, int(count))
	prev := ""
	for i := uint64(0); i < count; i++ {
		b, err := take(8)
		if err != nil {
			return SnapshotManifest{}, ErrProtocol
		}
		n := binary.BigEndian.Uint64(b)
		if n == 0 || n > 1024 {
			return SnapshotManifest{}, ErrProtocol
		}
		path, err := take(int(n))
		if err != nil || history.ValidatePath(string(path)) != nil || string(path) <= prev {
			return SnapshotManifest{}, ErrProtocol
		}
		prev = string(path)
		fixed, err := take(72)
		if err != nil {
			return SnapshotManifest{}, ErrProtocol
		}
		var e history.Entry
		copy(e.Asset[:], fixed[:16])
		copy(e.Version[:], fixed[16:32])
		copy(e.Content.Digest[:], fixed[32:64])
		e.Content.Length = binary.BigEndian.Uint64(fixed[64:72])
		m.Entries[prev] = e
	}
	m.Digest = binding.Hash(raw)
	// Exact round-trip rejects duplicate identities and invalid scope/pin
	// rather than relying on transport hash or count alone.
	canonical, err := EncodeSnapshotManifest(q, m)
	if err != nil || r.Len() != 0 || !bytes.Equal(raw, canonical) {
		return SnapshotManifest{}, ErrProtocol
	}
	return m, nil
}

func SnapshotSpec(kind string, b []byte) StreamSpec {
	d := binding.Hash(b)
	return StreamSpec{Kind: kind, Length: uint64(len(b)), Digest: hex.EncodeToString(d[:])}
}

func SnapshotPaths(m SnapshotManifest) []string {
	paths := make([]string, 0, len(m.Entries))
	for p := range m.Entries {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths
}

type SnapshotData struct {
	Manifest          SnapshotManifest
	Contents          map[binding.Digest][]byte
	DownloadedStreams uint64
	DownloadedBytes   uint64
}

// SendSnapshot transfers one immutable verified full manifest then one
// stream per distinct required digest, in first canonical path order.
// The caller supplies fresh admission for EVERY frame including END.
func SendSnapshot(send func(Frame) error, q SnapshotRequest, m SnapshotManifest, content map[binding.Digest][]byte) error {
	return sendSnapshot(send, nil, q, m, content)
}

func sendSnapshot(send func(Frame) error, input io.Reader, q SnapshotRequest, m SnapshotManifest, content map[binding.Digest][]byte) error {
	return sendSnapshotMode(send, input, q, m, content, false)
}
func sendSnapshotMode(send func(Frame) error, input io.Reader, q SnapshotRequest, m SnapshotManifest, content map[binding.Digest][]byte, member bool) error {
	if (!member && (q.BaseManifest != "") != (input != nil)) || member && input == nil {
		return ErrProtocol
	}
	raw, err := EncodeSnapshotManifest(q, m)
	if err != nil {
		return err
	}
	wanted := map[binding.Digest]uint64{}
	for _, e := range m.Entries {
		if n, exists := wanted[e.Content.Digest]; exists && n != e.Content.Length {
			return ErrProtocol
		}
		wanted[e.Content.Digest] = e.Content.Length
		b, ok := content[e.Content.Digest]
		if !ok || history.CheckContent(e.Content, b) != nil {
			return ErrProtocol
		}
	}
	if len(content) != len(wanted) {
		return ErrProtocol
	}
	if err := SendStream(send, bytes.NewReader(raw), SnapshotSpec("snapshot_manifest", raw)); err != nil {
		return err
	}
	var needed map[binding.Digest]bool
	if q.BaseManifest != "" {
		needed, err = readSnapshotNeed(input, wanted)
		if err != nil {
			return ErrProtocol
		}
	}
	if member {
		if readBatchRequestEnd(input) != nil {
			return ErrProtocol
		}
	} else if input != nil && RequireEOF(input) != nil {
		return ErrProtocol
	}
	sent := map[binding.Digest]bool{}
	var size uint64
	for _, p := range SnapshotPaths(m) {
		c := m.Entries[p].Content
		if sent[c.Digest] || needed != nil && !needed[c.Digest] {
			continue
		}
		b := content[c.Digest]
		if c.Length > MaxSpool-size {
			return ErrProtocol
		}
		size += c.Length
		if err := SendStream(send, bytes.NewReader(b), SnapshotSpec("asset_bytes", b)); err != nil {
			return err
		}
		sent[c.Digest] = true
	}
	end, err := snapshotEnd(q, m, uint64(len(sent)), size)
	if err != nil {
		return err
	}
	return send(Frame{Type: End, Payload: end})
}

func snapshotEnd(q SnapshotRequest, m SnapshotManifest, streams, size uint64) ([]byte, error) {
	if q.CheckHead {
		seq, ok := detailDecimal(m.CheckedSequence, history.MaxRevisions)
		if !ok || !uuid(m.CheckedHead) || seq < m.Sequence || seq == m.Sequence && m.CheckedHead != snapshotUUID(m.Revision) {
			return nil, ErrProtocol
		}
		if q.KnownRevision != "" {
			old, _ := detailDecimal(q.KnownSequence, history.MaxRevisions)
			if seq < old || seq == old && m.CheckedHead != q.KnownRevision {
				return nil, ErrProtocol
			}
		}
	} else if m.CheckedHead != "" || m.CheckedSequence != "" {
		return nil, ErrProtocol
	}
	return json.Marshal(struct {
		Operation       string `json:"operation"`
		Status          string `json:"status"`
		RepositoryID    string `json:"repository_id"`
		StrandID        string `json:"strand_id"`
		RevisionID      string `json:"revision_id"`
		Sequence        string `json:"sequence"`
		Count           string `json:"count"`
		Manifest        string `json:"manifest_digest"`
		Streams         string `json:"streams"`
		Length          string `json:"length"`
		CheckedHead     string `json:"checked_head,omitempty"`
		CheckedSequence string `json:"checked_head_sequence,omitempty"`
		KnownRevision   string `json:"checked_known_revision,omitempty"`
		KnownSequence   string `json:"checked_known_sequence,omitempty"`
	}{
		q.Operation(), "OK", q.RepositoryID, q.StrandID, snapshotUUID(m.Revision),
		strconv.FormatUint(m.Sequence, 10), strconv.Itoa(len(m.Entries)), hex.EncodeToString(m.Digest[:]),
		strconv.FormatUint(streams, 10), strconv.FormatUint(size, 10), m.CheckedHead, m.CheckedSequence, q.KnownRevision, q.KnownSequence,
	})
}

// ReceiveSnapshot exposes nothing until every required byte stream, exact
// completion and actual EOF have been independently checked. Memory is
// bounded by manifest and live-byte limits; transport exit is checked above.
func ReceiveSnapshot(r io.Reader, q SnapshotRequest) (SnapshotData, error) {
	return receiveSnapshot(r, nil, q, nil)
}

func receiveSnapshot(r io.Reader, input io.WriteCloser, q SnapshotRequest, reuse map[binding.Digest][]byte) (SnapshotData, error) {
	return receiveSnapshotMode(r, input, q, reuse, false, nil)
}
func receiveSnapshotMode(r io.Reader, input io.WriteCloser, q SnapshotRequest, reuse map[binding.Digest][]byte, member bool, admit func(SnapshotManifest, uint64) error) (SnapshotData, error) {
	if (!member && (q.BaseManifest != "") != (input != nil)) || member && input == nil {
		return SnapshotData{}, ErrProtocol
	}
	var zero SnapshotData
	var raw bytes.Buffer
	first, err := ReadFrame(r)
	if err != nil {
		return zero, err
	}
	if first.Type == Error {
		return zero, readDiagnostic(r, first, q.Operation())
	}
	spec, err := receiveStreamBody(r, &raw, "snapshot_manifest", maxSnapshotManifest, first)
	if err != nil {
		return zero, err
	}
	m, err := DecodeSnapshotManifest(q, raw.Bytes())
	if err != nil || spec.Digest != hex.EncodeToString(m.Digest[:]) {
		return zero, ErrProtocol
	}
	out := SnapshotData{Manifest: m, Contents: map[binding.Digest][]byte{}}
	if admit != nil {
		if e := admit(m, spec.Length); e != nil {
			return zero, e
		}
	}
	if q.BaseManifest != "" {
		if e := requestSnapshotNeedMode(input, m, reuse, out.Contents, !member); e != nil {
			return zero, e
		}
	}
	if member {
		if e := writeBatchRequestEnd(input); e != nil {
			return zero, e
		}
	}
	var size, streams uint64
	for _, p := range SnapshotPaths(m) {
		c := m.Entries[p].Content
		if b, ok := out.Contents[c.Digest]; ok {
			if history.CheckContent(c, b) != nil {
				return zero, ErrProtocol
			}
			continue
		}
		if c.Length > history.MaxLiveBytes-size {
			return zero, ErrProtocol
		}
		var stage bytes.Buffer
		spec, err := ReceiveStream(r, &stage, "asset_bytes", c.Length)
		if err != nil || spec.Length != c.Length || history.CheckContent(c, stage.Bytes()) != nil {
			return zero, ErrProtocol
		}
		out.Contents[c.Digest] = append([]byte{}, stage.Bytes()...)
		size += c.Length
		streams++
	}
	end, err := ReadFrame(r)
	if err != nil || end.Type != End {
		return zero, ErrProtocol
	}
	if q.CheckHead {
		var proof struct {
			Head string `json:"checked_head"`
			Seq  string `json:"checked_head_sequence"`
		}
		if json.Unmarshal(end.Payload, &proof) != nil {
			return zero, ErrProtocol
		}
		m.CheckedHead, m.CheckedSequence = proof.Head, proof.Seq
		out.Manifest = m
	}
	expected, err := snapshotEnd(q, m, streams, size)
	if err != nil || !bytes.Equal(expected, end.Payload) || (!member && RequireEOF(r) != nil) {
		return zero, ErrProtocol
	}
	out.DownloadedStreams, out.DownloadedBytes = streams, size
	return out, nil
}
