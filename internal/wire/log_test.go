package wire

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

func logFixture() (Identity, LogRequest, LogCompletion) {
	id := Identity{"11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222", "33333333-3333-4333-8333-333333333333"}
	q := LogRequest{id.AuthorityID, id.ActivationID, "44444444-4444-4444-8444-444444444444", "55555555-5555-4555-8555-555555555555", "66666666-6666-4666-8666-666666666666", 2, false}
	h := sha256.Sum256([]byte("items"))
	c := LogCompletion{q.RepositoryID, q.StrandID, q.RevisionID, 2, StreamSpec{"log_items", 5, hex.EncodeToString(h[:])}}
	return id, q, c
}

func TestTypedLogRequest(t *testing.T) {
	id, q, _ := logFixture()
	for _, want := range []LogRequest{q, {AuthorityID: q.AuthorityID, ActivationID: q.ActivationID, RepositoryID: q.RepositoryID, StrandID: q.StrandID}} {
		var b bytes.Buffer
		if err := WriteLogRequest(&b, want); err != nil {
			t.Fatal(err)
		}
		got, err := ReadLogRequest(&b, id)
		if err != nil || got != want {
			t.Fatalf("%v %v", got, err)
		}
	}
	var b bytes.Buffer
	if err := WriteLogRequest(&b, q); err != nil {
		t.Fatal(err)
	}
	f, err := ReadFrame(&b)
	if err != nil {
		t.Fatal(err)
	}
	p := string(f.Payload)
	for _, bad := range []string{
		strings.Replace(p, q.AuthorityID, q.RepositoryID, 1),
		strings.Replace(p, q.ActivationID, q.StrandID, 1),
		strings.Replace(p, q.RevisionID, "", 1),
		strings.Replace(p, `"limit":"2"`, `"limit":"0"`, 1),
		strings.Replace(p, `"limit":"2"`, `"limit":"100001"`, 1),
		strings.Replace(p, `"limit":"2"`, `"limit":"18446744073709551616"`, 1),
		strings.Replace(p, `"limit":"2"`, `"limit":2`, 1),
		strings.Replace(p, `"limit":"2"`, `"limit":"2","limit":"2"`, 1),
		strings.TrimSuffix(p, "}") + `,"role":"admin"}`,
		strings.TrimSuffix(p, "}") + `,"owner_principal_id":"` + id.PrincipalID + `"}`,
	} {
		if _, err := ReadLogRequest(packet(t, Frame{Control, []byte(bad)}), id); !errors.Is(err, ErrProtocol) {
			t.Fatalf("accepted invalid request %s: %v", bad, err)
		}
	}
}

func TestLogEndRequiresExactVerifiedCompletion(t *testing.T) {
	_, q, c := logFixture()
	var b bytes.Buffer
	if err := WriteLogEnd(func(f Frame) error { return WriteFrame(&b, f) }, q, c); err != nil {
		t.Fatal(err)
	}
	good := bytes.Clone(b.Bytes())
	if err := ReadLogEnd(&b, q, c); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{nil, good[:len(good)-1], append(bytes.Clone(good), 0), append(bytes.Clone(good), good...)} {
		if err := ReadLogEnd(bytes.NewReader(bad), q, c); err == nil {
			t.Fatal("accepted incomplete or trailing response")
		}
	}
	f, err := ReadFrame(bytes.NewReader(good))
	if err != nil {
		t.Fatal(err)
	}
	p := string(f.Payload)
	for _, bad := range []string{
		strings.Replace(p, q.RepositoryID, q.StrandID, 1),
		strings.Replace(p, q.RevisionID, q.StrandID, 1),
		strings.Replace(p, `"item_count":"2"`, `"item_count":"1"`, 1),
		strings.Replace(p, `"length":"5"`, `"length":"4"`, 1),
		strings.Replace(p, c.Stream.Digest, strings.Repeat("0", 64), 1),
		strings.Replace(p, `"status":"OK"`, `"status":"UNKNOWN"`, 1),
	} {
		if err := ReadLogEnd(packet(t, Frame{End, []byte(bad)}), q, c); err == nil {
			t.Fatalf("accepted mismatched END: %s", bad)
		}
	}
	if err := ReadLogEnd(packet(t, Frame{Error, []byte("{}")}), q, c); err == nil {
		t.Fatal("ERROR became success")
	}
}

func TestProtectedSenderFreshAdmission(t *testing.T) {
	_, q, c := logFixture()
	for cut := 1; cut <= 4; cut++ {
		var b bytes.Buffer
		calls := 0
		denied := errors.New("revoked")
		s := NewProtectedSender(context.Background(), &b, func(context.Context) error {
			calls++
			if calls == cut {
				return denied
			}
			return nil
		})
		err := SendStream(s.Send, strings.NewReader("items"), c.Stream)
		if err == nil {
			err = WriteLogEnd(s.Send, q, c)
		}
		if !errors.Is(err, denied) || calls != cut {
			t.Fatalf("cut %d: %v %d", cut, err, calls)
		}
		if err = s.Send(Frame{End, []byte("{}")}); !errors.Is(err, ErrProtocol) || calls != cut {
			t.Fatal("sender reopened after denial")
		}
		for i := 1; i < cut; i++ {
			f, err := ReadFrame(&b)
			if err != nil || f.Type == End {
				t.Fatalf("cut %d frame %d: %v %v", cut, i, f, err)
			}
		}
		if _, err = ReadFrame(&b); err != io.EOF {
			t.Fatalf("cut %d emitted extra bytes: %v", cut, err)
		}
	}
	var b bytes.Buffer
	n := 0
	s := NewProtectedSender(context.Background(), &b, func(context.Context) error { n++; return nil })
	if err := SendStream(s.Send, strings.NewReader("items"), c.Stream); err != nil {
		t.Fatal(err)
	}
	if err := WriteLogEnd(s.Send, q, c); err != nil || n != 4 {
		t.Fatalf("%v %d", err, n)
	}
	if err := s.Send(Frame{End, []byte("{}")}); !errors.Is(err, ErrProtocol) || n != 4 {
		t.Fatal("sender reopened after END")
	}
}

func TestHumanLogMessageProjection(t *testing.T) {
	id, q, _ := logFixture()
	q.Message = true
	var b bytes.Buffer
	if err := WriteLogRequest(&b, q); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadLogRequest(&b, id); err != nil || got != q {
		t.Fatal(got, err)
	}
	q.Limit = 1
	pin, _ := EncodeLogPin(q.RevisionID, 2)
	item := LogItem{RevisionID: q.RevisionID, Sequence: "2", TransactionID: q.RepositoryID,
		BaseRevisionID: q.StrandID, BaseSequence: "1", OwnerPrincipalID: id.PrincipalID, RequestID: id.AuthorityID}
	msg := strings.Repeat("<", 4096)
	raw, _ := json.Marshal(HumanLogItem{LogItem: item, Message: msg})
	data := append(append(append([]byte{}, pin...), '\n'), raw...)
	data = append(data, '\n')
	h := sha256.Sum256(data)
	spec := StreamSpec{Kind: "log_items", Length: uint64(len(data)), Digest: hex.EncodeToString(h[:])}
	if _, err := DecodeLogItems(bytes.NewReader(data), q, spec); err != nil {
		t.Fatal(err)
	}
	q.Message = false
	if _, err := DecodeLogItems(bytes.NewReader(data), q, spec); err == nil {
		t.Fatal("machine log accepted message projection")
	}
}
