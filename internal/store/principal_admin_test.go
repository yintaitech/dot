package store

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPostgresPrincipalBootstrap(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c, err := pgx.Connect(ctx, fixtureDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	if _, err = c.Exec(ctx, "SET ROLE dot_bootstrap"); err != nil {
		t.Fatal(err)
	}
	p, err := BootstrapPrincipal(ctx, c, "principal fixture")
	if err != nil {
		t.Fatal(err)
	}
	p2, err := BootstrapPrincipal(ctx, c, "principal fixture")
	if err != nil || p.PrincipalID == p2.PrincipalID {
		t.Fatal(p, p2, err)
	}
	id, err := history.ParseUUID(p.PrincipalID)
	if err != nil {
		t.Fatal(err)
	}
	if err = BootstrapPrincipalExists(ctx, c, id); err != nil {
		t.Fatal(err)
	}
	page, err := BootstrapListPrincipals(ctx, c, PrincipalDefaultPage, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range page.Principals {
		if r == p {
			found = true
		}
	}
	if !found {
		t.Fatal("missing principal")
	}
	var count int
	if err = c.QueryRow(ctx, "SELECT count(*) FROM dot.repository_grants WHERE principal_id=$1", sqlID(id)).Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	runtime := fixtureRuntime(t, ctx)
	if _, err = BootstrapPrincipal(ctx, runtime, "runtime forbidden"); err == nil {
		t.Fatal("runtime created principal")
	}
}

func TestPostgresPrincipalPagination(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c, e := pgx.Connect(ctx, fixtureDSN)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close(ctx)
	if _, e = c.Exec(ctx, "SET ROLE dot_bootstrap"); e != nil {
		t.Fatal(e)
	}
	long := strings.Repeat("\x01", PrincipalNameMaxBytes)
	p, e := BootstrapPrincipal(ctx, c, long)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = BootstrapPrincipal(ctx, c, long+"x"); !errors.Is(e, ErrInvalidInput) {
		t.Fatal(e)
	}
	legacy, e := history.AllocateUUID()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = c.Exec(ctx, "INSERT INTO dot.principals(principal_id,display_label) VALUES($1,$2)", sqlID(legacy), strings.Repeat("x", 2048)); e != nil {
		t.Fatal(e)
	}
	var expected int
	if e = c.QueryRow(ctx, "SELECT count(*) FROM dot.principals").Scan(&expected); e != nil {
		t.Fatal(e)
	}
	var after *history.UUID
	count := 0
	last := ""
	foundLong, foundLegacy := false, false
	for {
		page, e := BootstrapListPrincipals(ctx, c, 2, after)
		if e != nil || len(page.Principals) > 2 {
			t.Fatal(page, e)
		}
		for _, r := range page.Principals {
			if r.PrincipalID <= last {
				t.Fatal("duplicate/out of order", r)
			}
			last = r.PrincipalID
			count++
			if r.PrincipalID == p.PrincipalID {
				foundLong = r.Name == long && !r.LabelOmitted
			}
			if r.PrincipalID == wireUUID(legacy) {
				foundLegacy = r.Name == "" && r.LabelOmitted && r.LabelBytes == 2048
			}
		}
		if page.NextAfter == "" {
			break
		}
		if len(page.Principals) != 2 || page.NextAfter != last {
			t.Fatal("bad cursor", page)
		}
		id, e := history.ParseUUID(last)
		if e != nil {
			t.Fatal(e)
		}
		after = &id
	}
	if count != expected || !foundLong || !foundLegacy {
		t.Fatal(count, expected, foundLong, foundLegacy)
	}
	if _, e = BootstrapListPrincipals(ctx, c, PrincipalMaxPage+1, nil); !errors.Is(e, ErrInvalidInput) {
		t.Fatal(e)
	}
}
