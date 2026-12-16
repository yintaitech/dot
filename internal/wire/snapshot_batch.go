package wire

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"strconv"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

const MaxBatchMembers = 64
const MaxBatchBytes = 512 << 20
const MaxBatchMetadata = 64 << 20
const memberWireReserve = 320 << 20

// The scope is tied to the independently sealed local plan. The server
// authorizes exact immutable pins, not the client's claim about its plan.
type BatchHeader struct {
	Operation  string `json:"operation"`
	Authority  string `json:"authority_id"`
	Activation string `json:"activation_id"`
	Principal  string `json:"principal_id"`
	Repository string `json:"repository_id"`
	Plan       string `json:"plan_digest"`
}
type BatchMember struct {
	Operation string          `json:"operation"`
	Request   SnapshotRequest `json:"request"`
	Sequence  string          `json:"sequence"`
	BaseBytes uint64          `json:"base_bytes"`
}
type BatchFinish struct {
	Operation string `json:"operation"`
	Count     int    `json:"count"`
	Digest    string `json:"digest"`
}

func (h BatchHeader) valid() bool {
	return h.Operation == "snapshot_batch_v1" && uuid(h.Authority) && uuid(h.Activation) && uuid(h.Principal) && uuid(h.Repository) && hexLower(h.Plan, 64)
}
func (h BatchHeader) Matches(i Identity) bool {
	return h.valid() && h.Authority == i.AuthorityID && h.Activation == i.ActivationID && h.Principal == i.PrincipalID
}
func (m BatchMember) valid(h BatchHeader, last string) bool {
	q := m.Request
	_, ok := detailDecimal(m.Sequence, history.MaxRevisions)
	return m.Operation == "batch_member" && q.valid() && !q.Initialize && q.RevisionID != "" && q.RepositoryID == h.Repository && q.AuthorityID == h.Authority && q.ActivationID == h.Activation && q.StrandID > last && ok && m.BaseBytes <= history.MaxLiveBytes && (q.BaseManifest != "" || m.BaseBytes == 0)
}
func batchFrame(t Type, v any) (Frame, error) {
	raw, e := json.Marshal(v)
	if e != nil {
		return Frame{}, e
	}
	return Frame{Type: t, Payload: raw}, nil
}
func writeBatch(w io.Writer, t Type, v any) error {
	f, e := batchFrame(t, v)
	if e != nil {
		return e
	}
	return WriteFrame(w, f)
}
func readBatch(r io.Reader, t Type, v any) error {
	f, e := ReadFrame(r)
	if e != nil || f.Type != t || canonicalDetail(f.Payload, v) != nil {
		return ErrProtocol
	}
	return nil
}
func WriteBatchHeader(w io.Writer, h BatchHeader) error {
	if !h.valid() {
		return ErrProtocol
	}
	return writeBatch(w, Control, h)
}
func ReadBatchHeader(r io.Reader, id Identity) (BatchHeader, error) {
	var h BatchHeader
	if readBatch(r, Control, &h) != nil || !h.Matches(id) {
		return h, ErrProtocol
	}
	return h, nil
}
func BatchAccept(h BatchHeader) Frame {
	f, _ := batchFrame(Control, struct {
		Operation string      `json:"operation"`
		Header    BatchHeader `json:"header"`
	}{"batch_accept", h})
	return f
}
func ReadBatchAccept(r io.Reader, h BatchHeader) error {
	f, e := ReadFrame(r)
	if e == nil && f.Type == Error {
		return readDiagnostic(r, f, h.Operation)
	}
	want := BatchAccept(h)
	if e != nil || f.Type != want.Type || !bytes.Equal(f.Payload, want.Payload) {
		return ErrProtocol
	}
	return nil
}
func WriteBatchMember(w io.Writer, m BatchMember) error { return writeBatch(w, Control, m) }
func ReadBatchNext(r io.Reader) (BatchMember, *BatchFinish, error) {
	var m BatchMember
	var end BatchFinish
	f, e := ReadFrame(r)
	if e != nil || f.Type != Control {
		return m, nil, ErrProtocol
	}
	if canonicalDetail(f.Payload, &m) == nil && m.Operation == "batch_member" {
		return m, nil, nil
	}
	if canonicalDetail(f.Payload, &end) == nil && end.Operation == "batch_request_end" {
		return m, &end, nil
	}
	return m, nil, ErrProtocol
}

var memberRequestEnd = []byte(`{"operation":"member_request_end"}`)

func writeBatchRequestEnd(w io.Writer) error {
	return WriteFrame(w, Frame{Type: Control, Payload: memberRequestEnd})
}
func readBatchRequestEnd(r io.Reader) error {
	f, e := ReadFrame(r)
	if e != nil || f.Type != Control || !bytes.Equal(f.Payload, memberRequestEnd) {
		return ErrProtocol
	}
	return nil
}

// One shared byte counter for both directions including frame headers.
type BatchBudget struct {
	Wire, Target, Base, Metadata uint64
	Count                        int
	Last                         string
	transcript                   []byte
}
type batchReader struct {
	io.Reader
	b *BatchBudget
}

func (r batchReader) Read(p []byte) (int, error) {
	if uint64(len(p)) > MaxBatchBytes-r.b.Wire {
		p = p[:MaxBatchBytes-r.b.Wire]
	}
	if len(p) == 0 {
		return 0, history.ErrLimit
	}
	n, e := r.Reader.Read(p)
	r.b.Wire += uint64(n)
	return n, e
}

type batchWriter struct {
	io.Writer
	b *BatchBudget
}

func (w batchWriter) Write(p []byte) (int, error) {
	if uint64(len(p)) > MaxBatchBytes-w.b.Wire {
		return 0, history.ErrLimit
	}
	n, e := w.Writer.Write(p)
	w.b.Wire += uint64(n)
	return n, e
}

type batchCloser struct {
	io.Writer
	io.Closer
}

func (b *BatchBudget) Reader(r io.Reader) io.Reader { return batchReader{r, b} }
func (b *BatchBudget) Writer(w io.Writer) io.Writer { return batchWriter{w, b} }
func (b *BatchBudget) WriteCloser(w io.WriteCloser) io.WriteCloser {
	return batchCloser{b.Writer(w), w}
}
func (b *BatchBudget) CanNext() bool {
	return b.Count < MaxBatchMembers && b.Wire <= MaxBatchBytes-memberWireReserve && b.Target <= MaxBatchBytes-history.MaxLiveBytes && b.Base <= MaxBatchBytes-history.MaxLiveBytes && b.Metadata <= MaxBatchMetadata-maxSnapshotManifest-32*history.MaxLiveAssets
}
func (b *BatchBudget) Admit(h BatchHeader, m BatchMember) error {
	if b.Count >= MaxBatchMembers || b.Target > MaxBatchBytes-history.MaxLiveBytes || b.Base > MaxBatchBytes-history.MaxLiveBytes || b.Metadata > MaxBatchMetadata-maxSnapshotManifest-32*history.MaxLiveAssets || !m.valid(h, b.Last) {
		return ErrProtocol
	}
	b.Base += m.BaseBytes
	return nil
}
func (b *BatchBudget) Manifest(m BatchMember, v SnapshotManifest, size uint64) error {
	if v.Sequence != mustSequence(m.Sequence) || size > maxSnapshotManifest {
		return ErrProtocol
	}
	var target uint64
	for _, e := range v.Entries {
		if e.Content.Length > history.MaxLiveBytes-target {
			return history.ErrLimit
		}
		target += e.Content.Length
	}
	metadata := size + 32*uint64(len(v.Entries))
	if target > MaxBatchBytes-b.Target || metadata > MaxBatchMetadata-b.Metadata {
		return history.ErrLimit
	}
	b.Target += target
	b.Metadata += metadata
	return nil
}
func mustSequence(s string) uint64 { n, _ := strconv.ParseUint(s, 10, 64); return n }
func (b *BatchBudget) Complete(m BatchMember, v SnapshotManifest, end []byte) {
	p, _ := json.Marshal(m)
	b.transcript = append(b.transcript, binding.LengthBytes(p)...)
	b.transcript = append(b.transcript, v.Digest[:]...)
	b.transcript = append(b.transcript, binding.LengthBytes(end)...)
	b.Last = m.Request.StrandID
	b.Count++
}
func (b *BatchBudget) Finish(h BatchHeader, op string) BatchFinish {
	p, _ := json.Marshal(h)
	hash := sha256.New()
	hash.Write(binding.LengthBytes(p))
	hash.Write(b.transcript)
	return BatchFinish{op, b.Count, hex.EncodeToString(hash.Sum(nil))}
}
func WriteBatchFinish(w io.Writer, h BatchHeader, b *BatchBudget) error {
	return writeBatch(w, Control, b.Finish(h, "batch_request_end"))
}
func BatchEnd(h BatchHeader, b *BatchBudget) Frame {
	f, _ := batchFrame(End, b.Finish(h, "batch_end"))
	return f
}
func ReadBatchEnd(r io.Reader, h BatchHeader, b *BatchBudget) error {
	f, e := ReadFrame(r)
	if e == nil && f.Type == Error {
		return readDiagnostic(r, f, h.Operation)
	}
	want := BatchEnd(h, b)
	if e != nil || f.Type != End || !bytes.Equal(f.Payload, want.Payload) || RequireEOF(r) != nil {
		return ErrProtocol
	}
	return nil
}
func SendBatchSnapshot(send func(Frame) error, input io.Reader, m BatchMember, v SnapshotManifest, content map[binding.Digest][]byte, b *BatchBudget) error {
	raw, e := EncodeSnapshotManifest(m.Request, v)
	if e != nil {
		return e
	}
	if e = b.Manifest(m, v, uint64(len(raw))); e != nil {
		return e
	}
	var end []byte
	if e = sendSnapshotMode(func(f Frame) error {
		if f.Type == End {
			end = bytes.Clone(f.Payload)
		}
		return send(f)
	}, input, m.Request, v, content, true); e != nil {
		return e
	}
	b.Complete(m, v, end)
	return nil
}
func ReceiveBatchSnapshot(output io.Reader, input io.WriteCloser, m BatchMember, reuse map[binding.Digest][]byte, b *BatchBudget) (SnapshotData, error) {
	v, e := receiveSnapshotMode(output, input, m.Request, reuse, true, func(v SnapshotManifest, n uint64) error { return b.Manifest(m, v, n) })
	if e == nil {
		end, err := snapshotEnd(m.Request, v.Manifest, v.DownloadedStreams, v.DownloadedBytes)
		if err != nil {
			return SnapshotData{}, err
		}
		b.Complete(m, v.Manifest, end)
	}
	return v, e
}
