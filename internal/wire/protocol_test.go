package wire

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"
)

func packet(t *testing.T, frames ...Frame) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	for _, f := range frames {
		if err := WriteFrame(&b, f); err != nil {
			t.Fatal(err)
		}
	}
	return &b
}

func TestStrictHello(t *testing.T) {
	var b bytes.Buffer
	if err := WriteHello(&b); err != nil {
		t.Fatal(err)
	}
	if err := ReadHello(&b); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		`{"protocol_min":1,"protocol_min":1,"protocol_max":1}`,
		`{"protocol_min":1,"protocol_\u006din":1,"protocol_max":1}`,
		`{"protocol_min":"1","protocol_max":1}`,
		`{"protocol_min":1.0,"protocol_max":1}`,
		`{"protocol_min":1,"protocol_max":2}`,
		`{"protocol_min":18446744073709551616,"protocol_max":1}`,
		`{"protocol_min":1,"protocol_max":null}`,
		`{"protocol_min":1,"protocol_max":1,"role":"Admin"}`,
		`{"protocol_min":1}`, `[]`, `{}{}`,
		"{\"protocol_min\":1,\"protocol_max\":1,\xFF}",
	} {
		if err := ReadHello(packet(t, Frame{Type: Hello, Payload: []byte(p)})); !errors.Is(err, ErrProtocol) {
			t.Fatalf("accepted invalid hello %q: %v", p, err)
		}
	}
	if err := ReadHello(packet(t, Frame{Type: Control, Payload: []byte(`{"protocol_min":1,"protocol_max":1}`)})); !errors.Is(err, ErrProtocol) {
		t.Fatal(err)
	}
}

func TestHelloAckBinding(t *testing.T) {
	id := Identity{
		PrincipalID:  "11111111-1111-4111-8111-111111111111",
		AuthorityID:  "22222222-2222-4222-8222-222222222222",
		ActivationID: "33333333-3333-4333-8333-333333333333",
	}
	var b bytes.Buffer
	if err := WriteHelloAck(&b, id); err != nil {
		t.Fatal(err)
	}
	data := bytes.Clone(b.Bytes())
	got, err := ReadHelloAck(&b, id.AuthorityID, id.ActivationID)
	if err != nil || got != id {
		t.Fatalf("%v %v", got, err)
	}
	if _, err = ReadHelloAck(bytes.NewReader(data), id.AuthorityID, id.PrincipalID); !errors.Is(err, ErrProtocol) {
		t.Fatal(err)
	}
	if _, err = ReadHelloAck(bytes.NewReader(data), id.PrincipalID, id.ActivationID); !errors.Is(err, ErrProtocol) {
		t.Fatal(err)
	}
	for _, p := range []string{
		`{"protocol":1,"principal_id":null,"authority_id":"` + id.AuthorityID + `","activation_id":"` + id.ActivationID + `"}`,
		`{"protocol":1,"principal_id":"ABC","authority_id":"` + id.AuthorityID + `","activation_id":"` + id.ActivationID + `"}`,
		`{"protocol":1,"principal_id":"` + id.PrincipalID + `","authority_id":"` + id.AuthorityID + `","activation_id":"` + id.ActivationID + `","repository_id":"secret"}`,
	} {
		if _, err := ReadHelloAck(packet(t, Frame{Type: HelloAck, Payload: []byte(p)}), id.AuthorityID, id.ActivationID); !errors.Is(err, ErrProtocol) {
			t.Fatalf("bad ACK %s: %v", p, err)
		}
	}
}

func TestStreamRoundTripAndCompletion(t *testing.T) {
	for _, data := range [][]byte{nil, bytes.Repeat([]byte{0, 255}, MaxPayload+1)} {
		sum := sha256.Sum256(data)
		spec := StreamSpec{"content", uint64(len(data)), hex.EncodeToString(sum[:])}
		var wire, stage bytes.Buffer
		err := SendStream(func(f Frame) error { return WriteFrame(&wire, f) }, bytes.NewReader(data), spec)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ReceiveStream(&wire, &stage, "content", MaxSpool)
		if err != nil || got != spec || !bytes.Equal(stage.Bytes(), data) {
			t.Fatalf("%v %v", got, err)
		}
		// EOF is not an END; operation-specific validation must still run.
		if _, err := ReadFrame(&wire); err != io.EOF {
			t.Fatal(err)
		}
	}
	if err := RequireEOF(strings.NewReader("x")); !errors.Is(err, ErrProtocol) {
		t.Fatal(err)
	}
	if err := RequireEOF(strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
}

func TestStreamInvalidCases(t *testing.T) {
	sum := sha256.Sum256([]byte("ab"))
	d := hex.EncodeToString(sum[:])
	begin := Frame{Type: Control, Payload: []byte(`{"operation":"stream_begin","kind":"content","length":"2","sha256":"` + d + `"}`)}
	end := Frame{Type: Control, Payload: []byte(`{"operation":"stream_end"}`)}
	data := Frame{Type: Bytes, Payload: []byte("ab")}
	for _, frames := range [][]Frame{
		{begin, end},
		{begin, begin, data, end},
		{begin, {Type: Bytes, Payload: []byte("abc")}, end},
		{begin, {Type: Bytes, Payload: []byte("ac")}, end},
		{begin, data},
		{begin, data, data, end},
		{begin, data, {Type: End, Payload: []byte("{}")}},
		{{Type: Control, Payload: []byte(`{"operation":"stream_begin","kind":"content","length":"18446744073709551616","sha256":"` + d + `"}`)}},
		{{Type: Control, Payload: []byte(`{"operation":"stream_begin","kind":"content","length":2,"sha256":"` + d + `"}`)}},
	} {
		if _, err := ReceiveStream(packet(t, frames...), io.Discard, "content", 2); err == nil {
			t.Fatalf("accepted invalid stream: %v", frames)
		}
	}
	if _, err := ReceiveStream(packet(t, begin, data, end), io.Discard, "content", 1); !errors.Is(err, ErrProtocol) {
		t.Fatal(err)
	}
	if _, err := ReceiveStream(packet(t, begin, data, end), shortWriter{}, "content", 2); !errors.Is(err, io.ErrShortWrite) {
		t.Fatal(err)
	}
}

func TestSendStreamAbortsBeforeEnd(t *testing.T) {
	sum := sha256.Sum256([]byte("ab"))
	spec := StreamSpec{"content", 2, hex.EncodeToString(sum[:])}
	for _, input := range []string{"a", "abc", "ac"} {
		var frames []Frame
		err := SendStream(func(f Frame) error { frames = append(frames, f); return nil }, strings.NewReader(input), spec)
		if err == nil || len(frames) == 0 || string(frames[len(frames)-1].Payload) == `{"operation":"stream_end"}` {
			t.Fatalf("did not abort %q: %v", input, err)
		}
	}
	cut := errors.New("admission denied")
	n := 0
	err := SendStream(func(f Frame) error {
		n++
		if n == 2 {
			return cut
		}
		return nil
	}, strings.NewReader("ab"), spec)
	if !errors.Is(err, cut) || n != 2 {
		t.Fatalf("send continued after denied frame: %v %d", err, n)
	}
}
