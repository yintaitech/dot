package store

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/yintaitech/dot/internal/wire"
)

func TestARMContentionHasNoAcceptingClosure(t *testing.T) {
	id := wire.Identity{
		AuthorityID:  "11111111-1111-4111-8111-111111111111",
		ActivationID: "22222222-2222-4222-8222-222222222222",
		PrincipalID:  "33333333-3333-4333-8333-333333333333",
	}
	q := wire.ARMRequest{Operation: "arm_namespace_create", AuthorityID: id.AuthorityID, ActivationID: id.ActivationID, Name: "retryable"}
	for _, revoked := range []bool{false, true} {
		var request, output bytes.Buffer
		if err := wire.WriteARMRequest(&request, q); err != nil {
			t.Fatal(err)
		}
		calls := 0
		admit := func(_ context.Context, f func() error) error {
			calls++
			if calls == 1 {
				return ErrARMContention
			}
			if revoked {
				return ErrUnavailable
			}
			return f()
		}
		// No DB connection: calling the accepting closure would panic.
		err := serveARM(context.Background(), &request, &output, id, nil, "management", admit, nil)
		if revoked {
			if !errors.Is(err, ErrUnavailable) || output.Len() != 0 {
				t.Fatalf("revoked diagnostic: %v %d", err, output.Len())
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		r, err := wire.ReceiveARMResult(&output, q, id)
		if err != nil || r.Status != "RETRYABLE" || len(r.Items) != 0 {
			t.Fatalf("unverified refusal: %+v %v", r, err)
		}
	}
}

func TestARMPrincipalDisabledBeforeSQL(t *testing.T) {
	id := wire.Identity{AuthorityID: "11111111-1111-4111-8111-111111111111",
		ActivationID: "22222222-2222-4222-8222-222222222222", PrincipalID: "33333333-3333-4333-8333-333333333333"}
	q := wire.ARMRequest{Operation: "arm_principal_create", AuthorityID: id.AuthorityID, ActivationID: id.ActivationID, Name: "No acceptance"}
	var request, result bytes.Buffer
	if e := wire.WriteARMRequest(&request, q); e != nil {
		t.Fatal(e)
	}
	admit := func(_ context.Context, f func() error) error { return f() }
	if e := serveARM(context.Background(), &request, &result, id, nil, "management", admit, func() bool { return false }); e != nil {
		t.Fatal(e)
	}
	r, e := wire.ReceiveARMResult(&result, q, id)
	if e != nil || r.Status != "DENIED_OR_UNAVAILABLE" || r.PrincipalPage != nil {
		t.Fatalf("disabled gate did not refuse without SQL: %+v %v", r, e)
	}
}
