package wire

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"

	"github.com/yintaitech/dot/internal/history"
)

// CatalogEncoding returns a fresh canonical reader without allocating the
// entire serialized repository catalogue. Existing field order is retained.
func CatalogEncoding(r CatalogResult) io.Reader { return &catalogReader{r: r} }

type catalogReader struct {
	r            CatalogResult
	phase, index int
	pending      []byte
}

func (c *catalogReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(c.pending) == 0 {
		var b []byte
		var err error
		switch c.phase {
		case 0:
			b, err = json.Marshal(c.r.Query)
			b = append(append([]byte(`{"query":`), b...), []byte(`,"strands":[`)...)
			c.phase = 1
		case 1:
			if c.index == len(c.r.Strands) {
				c.phase = 2
				continue
			}
			b, err = json.Marshal(c.r.Strands[c.index])
			if c.index > 0 {
				b = append([]byte{','}, b...)
			}
			c.index++
		case 2:
			var tail []byte
			tail, err = json.Marshal(c.r.Repository)
			b = append([]byte(`],"grants":[],"verified_pin":null,"repository":`), tail...)
			b = append(b, '}')
			c.phase = 3
		default:
			return 0, io.EOF
		}
		if err != nil {
			return 0, err
		}
		c.pending = b
	}
	n := copy(p, c.pending)
	c.pending = c.pending[n:]
	return n, nil
}
func RepositoryCatalogSpec(r CatalogResult) (StreamSpec, error) {
	if r.Query.Operation != "repository_catalog" || !r.valid(r.Query) {
		return StreamSpec{}, ErrProtocol
	}
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(CatalogEncoding(r), MaxSpool+1))
	if e != nil {
		return StreamSpec{}, e
	}
	if n > MaxSpool {
		return StreamSpec{}, history.ErrLimit
	}
	return StreamSpec{"catalog_result", uint64(n), hex.EncodeToString(h.Sum(nil))}, nil
}

// DecodeRepositoryCatalog reads one row at a time and compares the canonical
// encoding's digest to the expected stream. No aggregate JSON decoder buffer.
func DecodeRepositoryCatalog(source io.Reader, q CatalogRequest, spec StreamSpec) (CatalogResult, error) {
	var z CatalogResult
	if q.Operation != "repository_catalog" || spec.Kind != "catalog_result" || spec.Length > MaxSpool {
		return z, ErrProtocol
	}
	h := sha256.New()
	l := &io.LimitedReader{R: source, N: int64(spec.Length) + 1}
	d := json.NewDecoder(io.TeeReader(l, h))
	d.DisallowUnknownFields()
	token := func(w any) bool { v, e := d.Token(); return e == nil && v == w }
	var r CatalogResult
	r.Strands = []CatalogStrand{}
	r.Grants = []CatalogGrant{}
	if !token(json.Delim('{')) || !token("query") || d.Decode(&r.Query) != nil || !token("strands") || !token(json.Delim('[')) {
		return z, ErrProtocol
	}
	for d.More() {
		if len(r.Strands) >= MaxRepositoryCatalogRows {
			return z, ErrProtocol
		}
		var row CatalogStrand
		if d.Decode(&row) != nil {
			return z, ErrProtocol
		}
		r.Strands = append(r.Strands, row)
	}
	if !token(json.Delim(']')) || !token("grants") || !token(json.Delim('[')) || !token(json.Delim(']')) || !token("verified_pin") || !token(nil) || !token("repository") || d.Decode(&r.Repository) != nil || !token(json.Delim('}')) {
		return z, ErrProtocol
	}
	if _, e := d.Token(); e != io.EOF || l.N != 1 || hex.EncodeToString(h.Sum(nil)) != spec.Digest || !r.valid(q) {
		return z, ErrProtocol
	}
	canonical, e := RepositoryCatalogSpec(r)
	if e != nil || canonical != spec {
		return z, ErrProtocol
	}
	return r, nil
}

// ReceiveCatalogStaged uses caller-owned private storage for large repository
// catalogue bytes and verifies exact END/EOF before exposing decoded rows.
func ReceiveCatalogStaged(r io.Reader, q CatalogRequest, stage io.ReadWriteSeeker) (CatalogResult, error) {
	var z CatalogResult
	if q.Operation != "repository_catalog" || stage == nil {
		return z, ErrProtocol
	}
	spec, e := ReceiveStream(r, stage, "catalog_result", MaxSpool)
	if e != nil {
		return z, e
	}
	if _, e = stage.Seek(0, io.SeekStart); e != nil {
		return z, e
	}
	out, e := DecodeRepositoryCatalog(stage, q, spec)
	if e != nil {
		return z, e
	}
	f, e := ReadFrame(r)
	var end catalogEnd
	if e != nil || f.Type != End || canonicalDetail(f.Payload, &end) != nil || end != catalogCompletion(q, out, spec) || RequireEOF(r) != nil {
		return z, ErrProtocol
	}
	return out, nil
}
