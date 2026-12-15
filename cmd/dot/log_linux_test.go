//go:build linux

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
)

func TestLogGrammar(t *testing.T) {
	for _, value := range []string{"", "0", "-1", "1.0", "+1", "1e2"} {
		if _, err := parseLogArgs([]string{"log", "--limit", value}); !errors.Is(err, store.ErrInvalidInput) {
			t.Fatal(value, err)
		}
	}
	for _, value := range []string{"100001", "18446744073709551616", strings.Repeat("9", 100)} {
		if _, err := parseLogArgs([]string{"log", "--limit", value}); !errors.Is(err, history.ErrLimit) {
			t.Fatal(value, err)
		}
	}
	for _, args := range [][]string{{"log", "--limit", "1", "--limit", "2"}, {"log", "--repository", "00000000-0000-4000-8000-000000000001"}, {"log", "--revision", "7"}, {"log", "--from-seq", "1"}} {
		if _, err := parseLogArgs(args); !errors.Is(err, store.ErrInvalidInput) {
			t.Fatal(args, err)
		}
	}
	if o, err := parseLogArgs([]string{"log", "--limit", "100000", "--format", "jsonl"}); err != nil || o.Query.Limit != 100000 || o.Query.Message {
		t.Fatal(o, err)
	}
}

func TestLogCompleteAndIncompleteOutput(t *testing.T) {
	q := wire.LogRequest{AuthorityID: "11111111-1111-4111-8111-111111111111",
		ActivationID: "22222222-2222-4222-8222-222222222222",
		RepositoryID: "00000000-0000-4000-8000-000000000001", StrandID: "00000000-0000-4000-8000-000000000002",
		RevisionID: "00000000-0000-4000-8000-00000000003c", Limit: 1}
	pin, _ := wire.EncodeLogPin(q.RevisionID, 6)
	item := wire.LogItem{RevisionID: q.RevisionID, Sequence: "6", BaseRevisionID: "00000000-0000-4000-8000-000000000032",
		BaseSequence: "5", TransactionID: "00000000-0000-4000-8000-00000000003d",
		OwnerPrincipalID: "00000000-0000-4000-8000-000000000003", RequestID: "00000000-0000-4000-8000-00000000003e"}
	line, _ := wire.EncodeLogItem(item)
	raw := append(append(append([]byte{}, pin...), '\n'), line...)
	raw = append(raw, '\n')
	h := sha256.Sum256(raw)
	spec := wire.StreamSpec{Kind: "log_items", Length: uint64(len(raw)), Digest: hex.EncodeToString(h[:])}
	c, err := wire.DecodeLogItems(bytes.NewReader(raw), q, spec)
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"json", "jsonl"} {
		var out bytes.Buffer
		o := logOptions{Format: format, Query: q}
		if err := writeLogOutput(&out, o, "fixture", c, bytes.NewReader(raw)); err != nil {
			t.Fatal(err)
		}
		if format == "json" {
			var obj struct {
				Data []wire.LogItem
			}
			if err := json.Unmarshal(out.Bytes(), &obj); err != nil || len(obj.Data) != 1 || obj.Data[0] != item {
				t.Fatal(obj, err)
			}
		} else if !strings.Contains(out.String(), `"type":"complete"`) {
			t.Fatal(out.String())
		}
		out.Reset()
		if err := writeLogOutput(&out, o, "fixture", c, bytes.NewReader(raw[:len(raw)-1])); err == nil || out.Len() != 0 {
			t.Fatal("incomplete log published", err, out.String())
		}
	}
}
