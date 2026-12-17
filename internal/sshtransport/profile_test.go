package sshtransport

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/yintaitech/dot/internal/wire"
)

func profileFixture() Profile {
	b := make([]byte, 51)
	binary.BigEndian.PutUint32(b[:4], 11)
	copy(b[4:15], "ssh-ed25519")
	binary.BigEndian.PutUint32(b[15:19], 32)
	for i := 19; i < len(b); i++ {
		b[i] = byte(i)
	}
	return Profile{
		Host:         "example.invalid",
		Port:         22,
		User:         "dot",
		IdentityFile: "/protected/id_ed25519",
		HostKey:      base64.StdEncoding.EncodeToString(b),
		AuthorityID:  "11111111-1111-4111-8111-111111111111",
		ActivationID: "22222222-2222-4222-8222-222222222222",
		PrincipalID:  "33333333-3333-4333-8333-333333333333",
	}
}

func TestPinnedProfile(t *testing.T) {
	p := profileFixture()
	raw, _ := base64.StdEncoding.DecodeString(p.HostKey)
	h := sha256.Sum256(raw)
	want := "v1:" + p.AuthorityID + ":" + p.ActivationID + ":" + hex.EncodeToString(h[:])
	if b, err := p.Binding(); err != nil || b != want {
		t.Fatalf("%s %v", b, err)
	}
	args, err := p.sshArgs("/private/known_hosts")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(args, " ")
	for _, opt := range []string{"-F /dev/null", "StrictHostKeyChecking=yes", "HostKeyAlgorithms=ssh-ed25519", "IdentityAgent=none", "ControlPath=none", "ProxyCommand=none", "GlobalKnownHostsFile=/dev/null", "ForwardAgent=no", "-- example.invalid /opt/dot/bin/dot serve"} {
		if !strings.Contains(got, opt) {
			t.Fatal("missing option", opt)
		}
	}
	for _, change := range []func(*Profile){
		func(p *Profile) { p.Host = "-oProxyCommand=bad" },
		func(p *Profile) { p.User = "user;command" },
		func(p *Profile) { p.IdentityFile = "/protected/%h" },
		func(p *Profile) { p.HostKey += "\n" },
		func(p *Profile) { p.ActivationID = "invalid" },
		func(p *Profile) { p.Port = 0 },
	} {
		bad := p
		change(&bad)
		if _, err := bad.Binding(); !errors.Is(err, ErrAuthority) {
			t.Fatal("invalid profile accepted", err)
		}
	}
}

type closeBuffer struct {
	bytes.Buffer
	closed bool
}

func (b *closeBuffer) Close() error {
	b.closed = true
	return nil
}

func TestExchangeLog(t *testing.T) {
	p := profileFixture()
	q := wire.LogRequest{
		AuthorityID:  p.AuthorityID,
		ActivationID: p.ActivationID,
		RepositoryID: "44444444-4444-4444-8444-444444444444",
		StrandID:     "55555555-5555-4555-8555-555555555555",
		RevisionID:   "66666666-6666-4666-8666-666666666666",
	}
	id := wire.Identity{AuthorityID: p.AuthorityID, ActivationID: p.ActivationID, PrincipalID: p.PrincipalID}
	pin, err := wire.EncodeLogPin(q.RevisionID, 0)
	if err != nil {
		t.Fatal(err)
	}
	data := append(pin, '\n')
	h := sha256.Sum256(data)
	spec := wire.StreamSpec{Kind: "log_items", Length: uint64(len(data)), Digest: hex.EncodeToString(h[:])}
	end := wire.LogCompletion{RepositoryID: q.RepositoryID, StrandID: q.StrandID, RevisionID: q.RevisionID, Stream: spec}
	for _, tc := range []struct {
		name string
		ack  wire.Identity
		end  bool
	}{
		{"good", id, true},
		{"no_end", id, false},
		{"wrong_principal", wire.Identity{AuthorityID: p.AuthorityID, ActivationID: p.ActivationID, PrincipalID: q.RepositoryID}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			if err := wire.WriteHelloAck(&output, tc.ack); err != nil {
				t.Fatal(err)
			}
			send := func(f wire.Frame) error { return wire.WriteFrame(&output, f) }
			if err := wire.SendStream(send, bytes.NewReader(data), spec); err != nil {
				t.Fatal(err)
			}
			if tc.end {
				if err := wire.WriteLogEnd(send, q, end); err != nil {
					t.Fatal(err)
				}
			}
			stage, err := os.CreateTemp(t.TempDir(), "stage")
			if err != nil {
				t.Fatal(err)
			}
			defer stage.Close()
			var input closeBuffer
			got, err := exchangeLog(&input, &output, stage, p, q)
			if tc.name == "good" {
				if err != nil || got != end || !input.closed {
					t.Fatal(got, err)
				}
			} else if err == nil {
				t.Fatal("incomplete or wrong identity accepted")
			}
			if err := wire.ReadHello(&input.Buffer); err != nil {
				t.Fatal(err)
			}
			if tc.name == "wrong_principal" {
				if input.Len() != 0 {
					t.Fatal("operation sent to wrong principal")
				}
			} else if got, err := wire.ReadLogRequest(&input.Buffer, id); err != nil || got != q || !input.closed {
				t.Fatal(got, err)
			}
		})
	}
}

func TestProfileSuccessionEndpointAndRollback(t *testing.T) {
	p := profileFixture()
	old, err := p.Binding()
	if err != nil {
		t.Fatal(err)
	}
	original := p
	raw, _ := base64.StdEncoding.DecodeString(p.HostKey)
	raw[len(raw)-1] ^= 1
	p.HostKey = base64.StdEncoding.EncodeToString(raw)
	p.ActivationID = "44444444-4444-4444-8444-444444444444"
	active, err := p.Binding()
	if err != nil || p.AllowsOriginal(old) {
		t.Fatal("unapproved change", err)
	}
	p.Succession = &wire.Succession{Authority: p.AuthorityID, Records: []wire.SuccessionEdge{{
		Predecessor: old, Successor: active, Host: p.Host, Port: "22", User: p.User,
		Evidence: "operator", Approved: true, Verified: true, Fenced: true,
	}}}
	if !p.AllowsOriginal(old) || !p.AllowsOriginal(active) {
		t.Fatal("approved chain refused")
	}
	bad := p
	bad.Host = "different.invalid"
	if bad.AllowsOriginal(old) {
		t.Fatal("wrong endpoint accepted")
	}
	original.Succession = p.Succession
	if original.AllowsOriginal(old) {
		t.Fatal("retired activation accepted")
	}
}

// Exercise the same receiver RunLog uses, independently of the Authority's
// outgoing spool limit. Send only the over-cap declaration and a sentinel;
// rejection must occur before the first byte of the body is consumed.
func TestE63LogClientStageRejectsPlusOne(t *testing.T) {
	p := profileFixture()
	q := wire.LogRequest{
		AuthorityID: p.AuthorityID, ActivationID: p.ActivationID,
		RepositoryID: "44444444-4444-4444-8444-444444444444",
		StrandID:     "55555555-5555-4555-8555-555555555555",
		RevisionID:   "66666666-6666-4666-8666-666666666666",
	}
	const limit = 536870912
	if wire.MaxSpool != limit {
		t.Fatal("L17 cap changed", wire.MaxSpool)
	}
	var output bytes.Buffer
	id := wire.Identity{AuthorityID: p.AuthorityID, ActivationID: p.ActivationID, PrincipalID: p.PrincipalID}
	if err := wire.WriteHelloAck(&output, id); err != nil {
		t.Fatal(err)
	}
	begin := []byte(`{"operation":"stream_begin","kind":"log_items","length":"536870913","sha256":"` + strings.Repeat("0", 64) + `"}`)
	if err := wire.WriteFrame(&output, wire.Frame{Type: wire.Control, Payload: begin}); err != nil {
		t.Fatal(err)
	}
	output.WriteByte(0xa5)
	stage, err := os.CreateTemp(t.TempDir(), "log-")
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	var input closeBuffer
	end, err := exchangeLog(&input, &output, stage, p, q)
	stat, statErr := stage.Stat()
	if !errors.Is(err, wire.ErrProtocol) || end != (wire.LogCompletion{}) || !input.closed ||
		!bytes.Equal(output.Bytes(), []byte{0xa5}) || statErr != nil || stat.Size() != 0 {
		t.Fatal("client consumed an over-cap body or published completion", end, err, output.Len(), statErr)
	}
	if err := wire.ReadHello(&input.Buffer); err != nil {
		t.Fatal(err)
	}
	if got, err := wire.ReadLogRequest(&input.Buffer, id); err != nil || got != q {
		t.Fatal("request did not reach Log exchange", got, err)
	}
	t.Log("E6_L17_CLIENT_LIMIT exact_cap=536870912 declared=536870913 body_read=false stage_bytes=0 no_completion=true")
}
