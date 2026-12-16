//go:build linux

package hostconfig

import (
	"bytes"
	"testing"
)

func TestARMBindingStrictWitness(t *testing.T) {
	raw := []byte(`{"version":"1","authority_id":"11111111-1111-4111-8111-111111111111","activation_id":"22222222-2222-4222-8222-222222222222","host":"pg","port":"5432","database":"test","system_identifier":"7654650123400000000","database_oid":"1234"}`)
	if b, e := parseARMBinding(raw); e != nil || b.Port != 5432 || b.OID != 1234 {
		t.Fatalf("%+v %v", b, e)
	}
	for _, mut := range [][]byte{
		bytes.ReplaceAll(raw, []byte(`"pg"`), []byte(`"pG"`)),
		bytes.ReplaceAll(raw, []byte(`"1234"`), []byte(`"01234"`)),
		bytes.ReplaceAll(raw, []byte(`"5432"`), []byte(`"5432","port":"5432"`)),
		bytes.ReplaceAll(raw, []byte(`"pg"`), []byte(`"pg,elsewhere"`)),
		append(append([]byte{}, raw...), raw...),
	} {
		if _, e := parseARMBinding(mut); e == nil {
			t.Fatal("invalid witness accepted")
		}
	}
}
