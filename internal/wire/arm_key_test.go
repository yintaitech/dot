package wire

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"testing"
)

func TestARMKeyResultBindsPrincipalAndFingerprintWithoutEchoingBlob(t *testing.T) {
	const p = "11111111-1111-4111-8111-111111111111"
	key := make([]byte, 51)
	binary.BigEndian.PutUint32(key, 11)
	copy(key[4:], []byte("ssh-ed25519"))
	binary.BigEndian.PutUint32(key[15:], 32)
	key[19] = 5
	blob := base64.StdEncoding.EncodeToString(key)
	q := ARMRequest{Operation: "arm_key_add", AuthorityID: p, ActivationID: p, TargetPrincipal: p, PublicKey: blob}
	if !q.Valid() || !q.Mutation() || q.ResultQuery().PublicKey != "" {
		t.Fatal(q)
	}
	id := Identity{AuthorityID: p, ActivationID: p, PrincipalID: p}
	rows := []ARMKey{{PrincipalID: p, Fingerprint: ARMKeyFingerprint(blob), Algorithm: "ssh-ed25519"}}
	r := ARMResult{Query: q.ResultQuery(), Status: "OK", Items: []ARMItem{}, Keys: &rows}
	var b bytes.Buffer
	send := func(f Frame) error { return WriteFrame(&b, f) }
	if e := SendARMResult(send, r, q, id); e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(b.Bytes(), []byte(blob)) {
		t.Fatal("public key blob escaped response")
	}
	if out, e := ReceiveARMResult(&b, q, id); e != nil || out.Keys == nil || len(*out.Keys) != 1 {
		t.Fatal(out, e)
	}
	rows[0].PrincipalID = "22222222-2222-4222-8222-222222222222"
	if e := SendARMResult(send, r, q, id); e == nil {
		t.Fatal("foreign result accepted")
	}
	q.Operation = "arm_status"
	if q.Valid() {
		t.Fatal("accepted key fields on B operation")
	}
}
