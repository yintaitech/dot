package wire

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"io"
	"strconv"
	"strings"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

// DetailRequest is an exact scoped read. Raw is permitted only for one
// content-bearing endpoint. Empty selectors are explicit, never head aliases.
type DetailRequest struct {
	Operation    string `json:"operation"`
	AuthorityID  string `json:"authority_id"`
	ActivationID string `json:"activation_id"`
	RepositoryID string `json:"repository_id"`
	StrandID     string `json:"strand_id"`
	Mode         string `json:"mode"`
	First        string `json:"first"`
	Second       string `json:"second"`
	Path         string `json:"path"`
	Raw          bool   `json:"raw"`
}

func (q DetailRequest) valid() bool {
	return uuid(q.AuthorityID) && uuid(q.ActivationID) && uuid(q.RepositoryID) && uuid(q.StrandID) && q.ValidSelectors()
}

// ValidSelectors checks the CLI-visible selectors before workspace lookup.
// A wire request still requires an exact authority and scope.
func (q DetailRequest) ValidSelectors() bool {
	if !uuid(q.First) {
		return false
	}
	switch q.Operation {
	case "diff":
		return (q.Mode == "revision" || q.Mode == "version") && uuid(q.Second) && q.Path == "" && !q.Raw
	case "show":
		if q.Second != "" {
			return false
		}
		switch q.Mode {
		case "revision":
			return (q.Path == "" || history.ValidatePath(q.Path) == nil) && (!q.Raw || q.Path != "")
		case "version":
			return q.Path == ""
		case "asset", "transaction":
			return q.Path == "" && !q.Raw
		}
	}
	return false
}

func WriteDetailRequest(w io.Writer, q DetailRequest) error {
	if !q.valid() {
		return ErrProtocol
	}
	raw, err := json.Marshal(q)
	if err != nil {
		return err
	}
	return WriteFrame(w, Frame{Type: Control, Payload: raw})
}

func ReadDetailRequest(r io.Reader, trusted Identity) (DetailRequest, error) {
	var q DetailRequest
	f, err := ReadFrame(r)
	if err != nil || f.Type != Control || !trusted.valid() {
		return q, ErrProtocol
	}
	m, err := object(f.Payload, "operation", "authority_id", "activation_id", "repository_id", "strand_id", "mode", "first", "second", "path", "raw")
	if err != nil {
		return q, err
	}
	for k, v := range m {
		if k == "raw" {
			if string(v) != "true" && string(v) != "false" {
				return q, ErrProtocol
			}
		} else if _, ok := stringValue(v); !ok {
			return q, ErrProtocol
		}
	}
	if json.Unmarshal(f.Payload, &q) != nil || !q.valid() || q.AuthorityID != trusted.AuthorityID || q.ActivationID != trusted.ActivationID {
		return DetailRequest{}, ErrProtocol
	}
	return q, nil
}

type DetailContent struct {
	Digest string `json:"digest"`
	Length string `json:"length"`
}

type DetailEntry struct {
	Path    string        `json:"path"`
	Asset   string        `json:"asset_id"`
	Version string        `json:"version_id"`
	Content DetailContent `json:"content"`
}

type DetailVersion struct {
	Path     string         `json:"path"`
	Asset    string         `json:"asset_id"`
	Version  string         `json:"version_id"`
	Revision string         `json:"revision_id"`
	Sequence string         `json:"sequence"`
	Kind     string         `json:"kind"`
	Content  *DetailContent `json:"content"`
}

type DetailChange struct {
	Path      string       `json:"path"`
	Operation string       `json:"operation"`
	Before    *DetailEntry `json:"before"`
	After     *DetailEntry `json:"after"`
}

type DetailRevision struct {
	ID          string  `json:"revision_id"`
	Sequence    string  `json:"sequence"`
	ChangeCount string  `json:"change_count"`
	Commitment  string  `json:"change_digest"`
	Transaction *string `json:"transaction_id"`
	Owner       *string `json:"owner_principal_id"`
	Request     *string `json:"request_id"`
	Input       *string `json:"input_digest"`
	Message     *string `json:"message"`
	Context     *string `json:"context"`
	Metadata    []byte  `json:"raw_metadata"`
}

type DetailResult struct {
	Query       DetailRequest   `json:"query"`
	Pin         string          `json:"pinned_revision_id"`
	PinSequence string          `json:"pinned_sequence"`
	From        *LogPin         `json:"from"`
	To          *LogPin         `json:"to"`
	FromVersion *DetailVersion  `json:"from_version"`
	ToVersion   *DetailVersion  `json:"to_version"`
	Revision    *DetailRevision `json:"revision"`
	Manifest    []DetailEntry   `json:"manifest"`
	Versions    []DetailVersion `json:"versions"`
	Changes     []DetailChange  `json:"changes"`
	Comparison  string          `json:"content_comparison"`
	Operation   string          `json:"comparison_operation"`
	Selected    *DetailContent  `json:"selected_content"`
}

func DetailEntryOf(path string, e history.Entry) DetailEntry {
	return DetailEntry{Path: path, Asset: snapshotUUID(e.Asset), Version: snapshotUUID(e.Version),
		Content: DetailContent{Digest: hex.EncodeToString(e.Content.Digest[:]), Length: strconv.FormatUint(e.Content.Length, 10)}}
}

func DetailVersionOf(v history.Version) DetailVersion {
	e := DetailVersion{Path: v.Path, Asset: snapshotUUID(v.Asset), Version: snapshotUUID(v.Version),
		Revision: snapshotUUID(v.Revision), Sequence: strconv.FormatUint(v.Sequence, 10), Kind: "deleted"}
	if v.Content != nil {
		c := DetailEntryOf(v.Path, history.Entry{Asset: v.Asset, Version: v.Version, Content: *v.Content}).Content
		e.Content, e.Kind = &c, "content"
	}
	return e
}

func DetailChangesOf(changes []history.Change) []DetailChange {
	out := make([]DetailChange, 0, len(changes))
	for _, c := range changes {
		row := DetailChange{Path: c.Path}
		switch c.Operation {
		case 1:
			row.Operation = "ADDED"
		case 2:
			row.Operation = "MODIFIED"
		case 3:
			row.Operation = "DELETED"
		}
		if c.Before != nil {
			v := DetailEntryOf(c.Path, *c.Before)
			row.Before = &v
		}
		if c.After != nil {
			v := DetailEntryOf(c.Path, *c.After)
			row.After = &v
		}
		out = append(out, row)
	}
	return out
}

func detailDecimal(s string, max uint64) (uint64, bool) {
	raw, _ := json.Marshal(s)
	n, ok := decimal(raw)
	return n, ok && n <= max
}

func (c DetailContent) content() (history.Content, bool) {
	var out history.Content
	n, ok := detailDecimal(c.Length, history.MaxAssetBytes)
	if !ok || !hexLower(c.Digest, 64) {
		return out, false
	}
	raw, _ := hex.DecodeString(c.Digest)
	copy(out.Digest[:], raw)
	out.Length = n
	return out, true
}

func (e DetailEntry) entry() (history.Entry, bool) {
	var out history.Entry
	if !uuid(e.Asset) || !uuid(e.Version) || history.ValidatePath(e.Path) != nil {
		return out, false
	}
	out.Asset, _ = history.ParseUUID(e.Asset)
	out.Version, _ = history.ParseUUID(e.Version)
	var ok bool
	out.Content, ok = e.Content.content()
	return out, ok
}

func (v DetailVersion) version(pin uint64) (history.Version, bool) {
	var out history.Version
	n, ok := detailDecimal(v.Sequence, pin)
	if !ok || n == 0 || !uuid(v.Asset) || !uuid(v.Version) || !uuid(v.Revision) || history.ValidatePath(v.Path) != nil {
		return out, false
	}
	out.Asset, _ = history.ParseUUID(v.Asset)
	out.Version, _ = history.ParseUUID(v.Version)
	out.Revision, _ = history.ParseUUID(v.Revision)
	out.Path, out.Sequence = v.Path, n
	if v.Kind == "deleted" && v.Content == nil {
		return out, true
	}
	if v.Kind != "content" || v.Content == nil {
		return out, false
	}
	c, ok := v.Content.content()
	out.Content = &c
	return out, ok
}

func sameDetail(a, b any) bool {
	x, e := json.Marshal(a)
	y, f := json.Marshal(b)
	return e == nil && f == nil && bytes.Equal(x, y)
}

func (r DetailResult) valid(q DetailRequest) bool {
	pin, ok := detailDecimal(r.PinSequence, history.MaxRevisions)
	if !q.valid() || q != r.Query || !ok || !uuid(r.Pin) ||
		r.Manifest == nil || r.Versions == nil || r.Changes == nil ||
		len(r.Manifest) > history.MaxLiveAssets || len(r.Versions) > history.MaxRevisions || len(r.Changes) > 2*history.MaxLiveAssets {
		return false
	}
	if q.Operation == "diff" {
		if r.Revision != nil || r.Selected != nil || len(r.Manifest)+len(r.Versions) != 0 || r.Comparison != "not_supported" {
			return false
		}
		if q.Mode == "version" {
			if r.FromVersion == nil || r.ToVersion == nil || r.From != nil || r.To != nil ||
				r.FromVersion.Version != q.First || r.ToVersion.Version != q.Second {
				return false
			}
			a, aok := r.FromVersion.version(pin)
			b, bok := r.ToVersion.version(pin)
			if !aok || !bok {
				return false
			}
			c := history.CompareVersions(a, b)
			return r.Operation == c.Operation && sameDetail(r.Changes, DetailChangesOf(c.Changes))
		}
		if r.From == nil || r.To == nil || r.FromVersion != nil || r.ToVersion != nil || r.From.RevisionID != q.First || r.To.RevisionID != q.Second || r.Operation != "" {
			return false
		}
		a, aok := detailDecimal(r.From.Sequence, pin)
		b, bok := detailDecimal(r.To.Sequence, pin)
		if !aok || !bok || max(a, b) != pin || (a == pin && r.Pin != q.First) || (b == pin && r.Pin != q.Second) {
			return false
		}
		before, after := map[string]history.Entry{}, map[string]history.Entry{}
		for _, row := range r.Changes {
			if row.Before != nil {
				e, ok := row.Before.entry()
				if !ok || row.Before.Path != row.Path {
					return false
				}
				if _, exists := before[row.Path]; exists {
					return false
				}
				before[row.Path] = e
			}
			if row.After != nil {
				e, ok := row.After.entry()
				if !ok || row.After.Path != row.Path {
					return false
				}
				if _, exists := after[row.Path]; exists {
					return false
				}
				after[row.Path] = e
			}
		}
		return sameDetail(r.Changes, DetailChangesOf(history.Diff(before, after)))
	}
	if r.From != nil || r.To != nil || r.FromVersion != nil || r.ToVersion != nil || len(r.Changes) != 0 || r.Comparison != "" || r.Operation != "" {
		return false
	}
	if r.Revision != nil {
		v := r.Revision
		n, ok := detailDecimal(v.Sequence, pin)
		count, cok := detailDecimal(v.ChangeCount, history.MaxChanges)
		if !ok || !cok || !uuid(v.ID) || !hexLower(v.Commitment, 64) {
			return false
		}
		if n == 0 {
			if count != 0 || v.Transaction != nil || v.Owner != nil || v.Request != nil || v.Input != nil || v.Message != nil || v.Context != nil || v.Metadata != nil {
				return false
			}
		} else {
			if count == 0 || v.Transaction == nil || v.Owner == nil || v.Request == nil || v.Input == nil || v.Message == nil ||
				!uuid(*v.Transaction) || !uuid(*v.Owner) || !uuid(*v.Request) || !hexLower(*v.Input, 64) ||
				len(*v.Message) == 0 || len(*v.Message) > 4096 || strings.ContainsRune(*v.Message, 0) {
				return false
			}
			var ctx *[]byte
			if v.Context != nil {
				if len(*v.Context) > 32768 || strings.ContainsRune(*v.Context, 0) {
					return false
				}
				b := []byte(*v.Context)
				ctx = &b
			}
			if !bytes.Equal(v.Metadata, binding.Metadata([]byte(*v.Message), ctx)) {
				return false
			}
		}
	}
	switch q.Mode {
	case "revision":
		if r.Revision == nil || r.Revision.ID != q.First || r.Pin != q.First || r.Revision.Sequence != r.PinSequence || len(r.Versions) != 0 {
			return false
		}
		m := map[string]history.Entry{}
		prev := ""
		assets, versions := map[string]bool{}, map[string]bool{}
		for _, v := range r.Manifest {
			e, ok := v.entry()
			if !ok || v.Path <= prev || assets[v.Asset] || versions[v.Version] {
				return false
			}
			prev, assets[v.Asset], versions[v.Version] = v.Path, true, true
			m[v.Path] = e
		}
		if history.ValidateManifest(m) != nil || pin == 0 && len(m) != 0 {
			return false
		}
		if q.Path != "" {
			return len(r.Manifest) == 1 && r.Manifest[0].Path == q.Path && sameDetail(r.Selected, &r.Manifest[0].Content)
		}
		return r.Selected == nil
	case "transaction":
		if r.Revision == nil || r.Revision.Transaction == nil || *r.Revision.Transaction != q.First || len(r.Manifest) != 0 || r.Selected != nil ||
			r.Revision.ChangeCount != strconv.Itoa(len(r.Versions)) {
			return false
		}
	case "version":
		if r.Revision != nil || len(r.Manifest) != 0 || len(r.Versions) != 1 || r.Versions[0].Version != q.First ||
			!sameDetail(r.Selected, r.Versions[0].Content) || q.Raw && r.Selected == nil {
			return false
		}
	case "asset":
		if r.Revision != nil || len(r.Manifest) != 0 || len(r.Versions) == 0 || r.Selected != nil {
			return false
		}
	}
	var previous uint64
	seen := map[string]bool{}
	lastAsset := ""
	for _, v := range r.Versions {
		e, ok := v.version(pin)
		if !ok || seen[v.Version] {
			return false
		}
		seen[v.Version] = true
		switch q.Mode {
		case "asset":
			if v.Asset != q.First || e.Sequence <= previous || v.Path != r.Versions[0].Path {
				return false
			}
		case "transaction":
			if v.Revision != r.Revision.ID || v.Sequence != r.Revision.Sequence || v.Asset <= lastAsset {
				return false
			}
		}
		previous, lastAsset = e.Sequence, v.Asset
	}
	return true
}

func detailCount(r DetailResult) string {
	return strconv.Itoa(len(r.Manifest) + len(r.Versions) + len(r.Changes))
}

type detailEnd struct {
	Query    DetailRequest `json:"query"`
	Pin      string        `json:"pinned_revision_id"`
	Sequence string        `json:"sequence"`
	Count    string        `json:"item_count"`
	Length   string        `json:"length"`
	Digest   string        `json:"sha256"`
	Status   string        `json:"status"`
}

func canonicalDetail(raw []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil {
		return ErrProtocol
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return ErrProtocol
	}
	canonical, err := json.Marshal(out)
	if err != nil || !bytes.Equal(canonical, raw) {
		return ErrProtocol
	}
	return nil
}

func SendDetail(send func(Frame) error, q DetailRequest, r DetailResult, data []byte) error {
	if !r.valid(q) {
		return ErrProtocol
	}
	if q.Raw {
		if r.Selected == nil {
			return ErrProtocol
		}
		c, ok := r.Selected.content()
		if !ok || history.CheckContent(c, data) != nil {
			return ErrProtocol
		}
	} else if data != nil {
		return ErrProtocol
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if uint64(len(raw))+uint64(len(data)) > MaxSpool {
		return history.ErrLimit
	}
	spec := SnapshotSpec("history_detail", raw)
	if err := SendStream(send, bytes.NewReader(raw), spec); err != nil {
		return err
	}
	if q.Raw {
		if err := SendCommitBytes(send, "detail_content", data); err != nil {
			return err
		}
	}
	end, err := json.Marshal(detailEnd{q, r.Pin, r.PinSequence, detailCount(r), strconv.FormatUint(spec.Length, 10), spec.Digest, "OK"})
	if err != nil {
		return err
	}
	return send(Frame{Type: End, Payload: end})
}

func ReceiveDetail(input io.Reader, q DetailRequest) (DetailResult, []byte, error) {
	var zero DetailResult
	var raw bytes.Buffer
	spec, err := ReceiveStream(input, &raw, "history_detail", MaxSpool)
	if err != nil {
		return zero, nil, err
	}
	var r DetailResult
	if canonicalDetail(raw.Bytes(), &r) != nil || !r.valid(q) {
		return zero, nil, ErrProtocol
	}
	var data []byte
	if q.Raw {
		if r.Selected == nil {
			return zero, nil, ErrProtocol
		}
		c, ok := r.Selected.content()
		if !ok || c.Length > MaxSpool-spec.Length {
			return zero, nil, ErrProtocol
		}
		data, err = ReadCommitBytes(input, "detail_content", c.Length)
		if err != nil || history.CheckContent(c, data) != nil {
			return zero, nil, ErrProtocol
		}
	}
	f, err := ReadFrame(input)
	var end detailEnd
	if err != nil || f.Type != End || canonicalDetail(f.Payload, &end) != nil ||
		end != (detailEnd{q, r.Pin, r.PinSequence, detailCount(r), strconv.FormatUint(spec.Length, 10), spec.Digest, "OK"}) || RequireEOF(input) != nil {
		return zero, nil, ErrProtocol
	}
	return r, data, nil
}

func WriteDetailError(w io.Writer, operation, status string) error {
	if operation != "show" && operation != "diff" || status != ErrLogDenied.Error() && status != ErrLogIntegrity.Error() && status != ErrLogLimit.Error() {
		return ErrProtocol
	}
	raw, err := json.Marshal(map[string]string{"operation": operation, "status": status})
	if err != nil {
		return err
	}
	return WriteFrame(w, Frame{Type: Error, Payload: raw})
}

func ReadDetailError(f Frame, operation string) error {
	if f.Type != Error {
		return ErrProtocol
	}
	m, err := object(f.Payload, "operation", "status")
	if err != nil {
		return err
	}
	op, _ := stringValue(m["operation"])
	status, _ := stringValue(m["status"])
	if op != operation {
		return ErrProtocol
	}
	switch status {
	case "DENIED_OR_UNAVAILABLE":
		return ErrLogDenied
	case "INTEGRITY_ERROR":
		return ErrLogIntegrity
	case "LIMIT_EXCEEDED":
		return ErrLogLimit
	default:
		return ErrProtocol
	}
}
