//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// Component evidence for the production writer on authenticated-result
// input shape. No PostgreSQL rows, SSH, or 100k history fixture are needed
// to reach the exact machine aggregate limit.
func TestE5CatalogMachineAggregateBoundary(t *testing.T) {
	const capBytes = 33554432 // Includes final newline.
	// The 255-byte Strand name cap requires enough legal rows to fill
	// the 32 MiB aggregate; 80k remains below the 100k catalog limit.
	const count = 80000
	if maxLogJSON != capBytes {
		t.Fatal("32 MiB test contract changed", maxLogJSON)
	}
	repo := "00000000-0000-4000-8000-000000000001"
	original := "v1:11111111-1111-4111-8111-111111111111:22222222-2222-4222-8222-222222222222:" + strings.Repeat("0", 64)
	q := wire.CatalogRequest{Operation: "strand_list", AuthorityID: "11111111-1111-4111-8111-111111111111",
		ActivationID: "22222222-2222-4222-8222-222222222222", RepositoryID: repo}
	r := wire.CatalogResult{Query: q, Strands: []wire.CatalogStrand{}, Grants: []wire.CatalogGrant{}}
	o := catalogOptions{Command: "strand list", Format: "json"}
	var envelope bytes.Buffer
	if err := writeCatalogOutput(&envelope, o, original, r); err != nil {
		t.Fatal(err)
	}
	r.Strands = make([]wire.CatalogStrand, count)
	for i := range r.Strands {
		r.Strands[i] = wire.CatalogStrand{
			RepositoryID: repo, RepositoryName: "fixture/machine-output",
			StrandID:   fmt.Sprintf("00000000-0000-4000-8000-%012x", i+2),
			RevisionID: fmt.Sprintf("10000000-0000-4000-8000-%012x", i+2),
			Name:       fmt.Sprintf("asset-%05d-", i), Sequence: "0", Role: "admin",
		}
	}
	// All IDs and initial names have fixed widths. Only member names
	// contribute adjustable bytes (no escapes, legal name lengths).
	one, err := json.Marshal(r.Strands[0])
	if err != nil {
		t.Fatal(err)
	}
	padding := capBytes - envelope.Len() - count*len(one) - (count - 1) - (len(strconv.Itoa(count)) - 1)
	if padding < 0 {
		t.Fatal("base fixture unexpectedly oversized", padding)
	}
	add, extra := padding/count, padding%count
	for i := range r.Strands {
		n := add
		if i < extra {
			n++
		}
		r.Strands[i].Name += strings.Repeat("a", n)
		if !history.ValidStrandName(r.Strands[i].Name) || len(r.Strands[i].Name) >= history.MaxStrandNameBytes {
			t.Fatal("fixture cannot adjust name inside supported width")
		}
	}
	var aggregate e5CatalogByteSink
	if err := writeCatalogOutput(&aggregate, o, original, r); err != nil || int(aggregate) != capBytes {
		t.Fatal("exact aggregate did not finish", aggregate, err)
	}
	r.Strands[len(r.Strands)-1].Name += "a"
	aggregate = 0
	if err := writeCatalogOutput(&aggregate, o, original, r); !errors.Is(err, history.ErrLimit) || aggregate != 0 {
		t.Fatal("+1 aggregate published partial output", aggregate, err)
	}
	o.Format = "jsonl"
	sink := e5CatalogJSONLOracle{t: t, repo: repo, binding: original, rows: r.Strands}
	if err := writeCatalogOutput(&sink, o, original, r); err != nil || sink.i != count+2 {
		t.Fatal("JSONL alternative did not complete the same rows", sink.i, err)
	}
	// A sink failure after a valid begin may leave a prefix, but not a
	// complete record. Reuse the actual same data, do not pad the output.
	sink = e5CatalogJSONLOracle{t: t, repo: repo, binding: original, rows: r.Strands, failAfterBegin: true}
	if err := writeCatalogOutput(&sink, o, original, r); !errors.Is(err, io.ErrClosedPipe) || sink.i != 1 {
		t.Fatal("write failure reported false completion", sink.i, err)
	}
}

type e5CatalogByteSink int

func (s *e5CatalogByteSink) Write(p []byte) (int, error) {
	*s += e5CatalogByteSink(len(p))
	return len(p), nil
}

type e5CatalogJSONLOracle struct {
	t              *testing.T
	i              int
	repo, binding  string
	rows           []wire.CatalogStrand
	failAfterBegin bool
}

func (s *e5CatalogJSONLOracle) Write(p []byte) (int, error) {
	if s.i == 1 && s.failAfterBegin {
		return 0, io.ErrClosedPipe
	}
	var rec struct {
		Type    string             `json:"type"`
		Kind    string             `json:"kind"`
		Count   string             `json:"item_count"`
		Binding string             `json:"authority_binding"`
		Status  string             `json:"status"`
		Scope   map[string]string  `json:"scope"`
		Data    wire.CatalogStrand `json:"data"`
	}
	if err := json.Unmarshal(p, &rec); err != nil || !bytes.HasSuffix(p, []byte{'\n'}) {
		s.t.Fatal("invalid JSONL record", s.i, err)
	}
	switch s.i {
	case 0, len(s.rows) + 1:
		kind := "begin"
		if s.i != 0 {
			kind = "complete"
		}
		if rec.Type != kind || rec.Count != strconv.Itoa(len(s.rows)) || rec.Scope["repository_id"] != s.repo ||
			rec.Binding != s.binding || kind == "complete" && rec.Status != "OK" {
			s.t.Fatal("scope, completion or count changed", s.i, rec)
		}
	default:
		if s.i > len(s.rows)+1 || rec.Type != "item" || rec.Kind != "strand" || rec.Data != s.rows[s.i-1] {
			s.t.Fatal("catalog row omitted, reordered, or changed", s.i, rec)
		}
	}
	s.i++
	return len(p), nil
}
