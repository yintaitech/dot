package wire

import (
	"bytes"
	"encoding/json"
	"io"
)

// Identity is supplied by the trusted host adapter, never by client input.
type Identity struct {
	PrincipalID  string
	AuthorityID  string
	ActivationID string
}

func (id Identity) valid() bool {
	return uuid(id.PrincipalID) && uuid(id.AuthorityID) && uuid(id.ActivationID)
}

func ReadHello(r io.Reader) error {
	f, err := ReadFrame(r)
	if err != nil {
		return err
	}
	m, err := object(f.Payload, "protocol_min", "protocol_max")
	if err != nil || f.Type != Hello || !bytes.Equal(m["protocol_min"], []byte("1")) || !bytes.Equal(m["protocol_max"], []byte("1")) {
		return ErrProtocol
	}
	return nil
}

func WriteHello(w io.Writer) error {
	return WriteFrame(w, Frame{Type: Hello, Payload: []byte(`{"protocol_min":1,"protocol_max":1}`)})
}

func WriteHelloAck(w io.Writer, id Identity) error {
	if !id.valid() {
		return ErrProtocol
	}
	p, err := json.Marshal(struct {
		Version      int    `json:"protocol"`
		PrincipalID  string `json:"principal_id"`
		AuthorityID  string `json:"authority_id"`
		ActivationID string `json:"activation_id"`
	}{1, id.PrincipalID, id.AuthorityID, id.ActivationID})
	if err != nil {
		return err
	}
	return WriteFrame(w, Frame{Type: HelloAck, Payload: p})
}

// ReadHelloAck checks the expected configured activation and authority.
// It does not authenticate SSH or establish continuity; the host adapter must
// verify those separately before sending any protected operation.
func ReadHelloAck(r io.Reader, authority, activation string) (Identity, error) {
	f, err := ReadFrame(r)
	if err != nil {
		return Identity{}, err
	}
	m, err := object(f.Payload, "protocol", "principal_id", "authority_id", "activation_id")
	if err != nil || f.Type != HelloAck || !bytes.Equal(m["protocol"], []byte("1")) {
		return Identity{}, ErrProtocol
	}
	p, pok := stringValue(m["principal_id"])
	a, aok := stringValue(m["authority_id"])
	x, xok := stringValue(m["activation_id"])
	id := Identity{PrincipalID: p, AuthorityID: a, ActivationID: x}
	if !pok || !aok || !xok || !id.valid() || a != authority || x != activation {
		return Identity{}, ErrProtocol
	}
	return id, nil
}
