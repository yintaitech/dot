package registrydb

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Metadata-only hard boundary, deliberately excluded from ordinary CI.
func TestRegistryMetadataScaleAcceptance(t *testing.T) {
	if os.Getenv("DOT_REGISTRY_SCALE_METADATA") != "200000" {
		t.Skip("formal metadata acceptance separately authorized")
	}
	base := os.Getenv("DOT_E0_FS_ROOT")
	if base == "" {
		t.Fatal("explicit disposable fixture filesystem required")
	}
	dir, e := os.MkdirTemp(base, "dot-registry-metadata-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(dir)
	p := filepath.Join(dir, "registry.sqlite")
	if e = os.WriteFile(p, nil, 0600); e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	d, e := Initialize(ctx, p, id(99), "metadata-only")
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	start := time.Now()
	for i := 0; i < MaxClaims; i += 1000 {
		batch := make([]Claim, 0, 1000)
		for j := i; j < min(i+1000, MaxClaims); j++ {
			wid := make([]byte, 16)
			binary.BigEndian.PutUint64(wid[8:], uint64(j+1))
			batch = append(batch, Claim{Path: fmt.Sprintf("/synthetic/%06d", j), Workspace: wid, Phase: "RESERVED", Body: []byte("metadata-only")})
		}
		if e = d.Write(ctx, func(tx *sql.Tx) error { return ReserveClaims(ctx, tx, batch) }); e != nil {
			t.Fatal(i, e)
		}
	}
	before, e := d.Claim(ctx, "/synthetic/000000")
	if e != nil {
		t.Fatal(e)
	}
	extra := Claim{Path: "/synthetic/overflow", Workspace: id(0), Phase: "RESERVED", Body: []byte("overflow")}
	if e = d.Write(ctx, func(tx *sql.Tx) error { return ReserveClaims(ctx, tx, []Claim{extra}) }); !errors.Is(e, ErrLimit) {
		t.Fatal("overflow not rejected", e)
	}
	if _, e = d.Claim(ctx, extra.Path); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("overflow changed registry", e)
	}
	after, e := d.Claim(ctx, before.Path)
	if e != nil || string(after.Body) != string(before.Body) || string(after.Workspace) != string(before.Workspace) {
		t.Fatal("prior row changed", e)
	}
	if e = d.Verify(ctx); e != nil {
		t.Fatal(e)
	}
	var occupied int
	if e = d.QueryRow(ctx, "SELECT occupied FROM registry_meta WHERE singleton=1").Scan(&occupied); e != nil || occupied != MaxClaims {
		t.Fatal(occupied, e)
	}
	t.Logf("REGISTRY_METADATA_SCALE count=%d overflow=DENIED elapsed=%s physical=false", occupied, time.Since(start))
}
