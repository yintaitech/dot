package store

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// The independent Python encoder seeds either 220 or 99,999 revisions.
// Only the final advancing commit and resolve are real Authority mutations.
// The frame cut is deterministic; this is not a network timing benchmark.
// The caller separately verifies the same final prefix through real SSH/CLI.
func TestPostgresE6HistoryCombined(t *testing.T) {
	dir := os.Getenv("DOT_E6_HISTORY_FIXTURE")
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" || dir == "" {
		t.Skip("explicit disposable E6 history fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	var seed struct {
		Repository, Strand, Revision, Message, Context string
		Count                                          uint64
	}
	raw, err := os.ReadFile(filepath.Join(dir, "seed.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &seed); err != nil || (seed.Count != 220 && seed.Count != 99999) {
		t.Fatal("invalid seed", err)
	}
	parse := func(v string) history.UUID {
		t.Helper()
		u, e := history.ParseUUID(v)
		if e != nil {
			t.Fatal(e)
		}
		return u
	}
	s := history.Scope{Repository: parse(seed.Repository), Strand: parse(seed.Strand)}
	first := Pin{ID: parse(seed.Revision), Sequence: seed.Count}
	owner := Actor{Principal: fixtureID(3)}
	writer := fixtureRuntime(t, ctx)
	reader := fixtureRuntime(t, ctx)
	observer, err := pgx.Connect(ctx, fixtureDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close(context.Background())
	a := Authority{Conn: writer, Actor: owner}
	grantRows := func() string {
		t.Helper()
		var rows string
		e := observer.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(to_jsonb(g) ORDER BY principal_id),'[]'::jsonb)::text
FROM dot.repository_grants g WHERE repository_id=$1`, sqlID(s.Repository)).Scan(&rows)
		if e != nil {
			t.Fatal("grant oracle", e)
		}
		return rows
	}
	grantsBefore := grantRows()
	userID, err := history.AllocateUUID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = observer.Exec(ctx, "INSERT INTO dot.principals(principal_id,display_label) VALUES($1,'E6 combined history reader')", sqlID(userID)); err != nil {
		t.Fatal(err)
	}
	u := Authority{Conn: reader, Actor: Actor{Principal: userID}}
	if err = a.SetRepositoryGrant(ctx, s.Repository, userID, Operator); err != nil {
		t.Fatal(err)
	}
	grantsWithReader := grantRows()
	var role int16
	if err = observer.QueryRow(ctx, "SELECT role FROM dot.repository_grants WHERE repository_id=$1 AND principal_id=$2", sqlID(s.Repository), sqlID(userID)).Scan(&role); err != nil || role != int16(Operator) || grantsBefore == grantsWithReader {
		t.Fatal("reader grant setup", role, err)
	}
	// Exclude exactly the temporary grant and prove no other grant changed.
	var otherGrants string
	if err = observer.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(to_jsonb(g) ORDER BY principal_id),'[]'::jsonb)::text
FROM dot.repository_grants g WHERE repository_id=$1 AND principal_id<>$2`, sqlID(s.Repository), sqlID(userID)).Scan(&otherGrants); err != nil || otherGrants != grantsBefore {
		t.Fatal("unrelated grant changed", err)
	}
	trusted := wire.Identity{PrincipalID: wireUUID(userID), AuthorityID: wireUUID(fixtureID(90)), ActivationID: wireUUID(fixtureID(91))}
	q := wire.LogRequest{AuthorityID: trusted.AuthorityID, ActivationID: trusted.ActivationID, RepositoryID: seed.Repository, StrandID: seed.Strand}
	spool := t.TempDir()
	serve := func(dst io.Writer, q wire.LogRequest) error {
		t.Helper()
		var req bytes.Buffer
		if err := wire.WriteLogRequest(&req, q); err != nil {
			t.Fatal(err)
		}
		return u.ServeLog(ctx, &req, dst, trusted, spool)
	}
	manifest, err := (Reader{Conn: writer}).Snapshot(ctx, s, first)
	if err != nil || len(manifest) != 1 {
		t.Fatal("canonical seed snapshot", err)
	}
	old, ok := manifest["facts.bin"]
	wantOld := []byte("a")
	if seed.Count%2 == 0 {
		wantOld = []byte("b")
	}
	if !ok || old.Content.Length != 1 || old.Content.Digest != binding.Hash(wantOld) {
		t.Fatal("unexpected seeded asset")
	}
	request, err := history.AllocateUUID()
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("e6 real head advance")
	content := history.Content{Length: uint64(len(body)), Digest: binding.Hash(body)}
	contextBytes := []byte(seed.Context)
	meta := binding.Metadata([]byte(seed.Message), &contextBytes)
	desc, digest := commitFixture(s, owner.Principal, request, first, manifest, []InputChange{{Path: "facts.bin", Operation: 2, Old: &old, New: &content}}, meta)
	var advanced Outcome
	mid := &e5AdvanceWriter{targetKind: "log_items", advance: func() {
		var e error
		advanced, e = a.Commit(ctx, s, desc, meta, digest, map[binding.Digest][]byte{content.Digest: body})
		if e != nil || advanced.Status != "ACCEPTED" || advanced.Accepted == nil || advanced.Accepted.Sequence != seed.Count+1 || advanced.Transaction == nil || advanced.Digest == nil || *advanced.Digest != digest {
			t.Fatal("real head advance", advanced, e)
		}
	}}
	if err = serve(mid, q); err != nil || !mid.fired || mid.parsed != mid.Len() || mid.targetStarts != 1 || mid.targetBefore != 1 || mid.targetAfter == 0 || mid.ends != 1 {
		t.Fatalf("incomplete same-stream advance: %v before=%d after=%d ends=%d", err, mid.targetBefore, mid.targetAfter, mid.ends)
	}
	// Compare every old identity to the independent encoder, not a second
	// Dot query. The new row is bound to the real accepting receipt and
	// separately checked against actual SQL before using it as the new oracle.
	verify := func(raw []byte, q wire.LogRequest, pin Pin, newRow *wire.LogItem) {
		t.Helper()
		stream := bytes.NewReader(raw)
		var items bytes.Buffer
		spec, e := wire.ReceiveStream(stream, &items, "log_items", wire.MaxSpool)
		if e != nil {
			t.Fatal(e)
		}
		end, e := wire.DecodeLogItems(bytes.NewReader(items.Bytes()), q, spec)
		if e != nil || end.RevisionID != wireUUID(pin.ID) || end.ItemCount != pin.Sequence {
			t.Fatal("wrong pin or count", end, e)
		}
		if e = wire.ReadLogEnd(stream, q, end); e != nil || stream.Len() != 0 {
			t.Fatal("END/EOF", e)
		}
		expected, e := os.Open(filepath.Join(dir, "expected.jsonl"))
		if e != nil {
			t.Fatal(e)
		}
		defer expected.Close()
		want := bufio.NewScanner(expected)
		got := bufio.NewScanner(&items)
		if !got.Scan() {
			t.Fatal("missing stream pin")
		}
		var actualPin wire.LogPin
		if e = json.Unmarshal(got.Bytes(), &actualPin); e != nil || actualPin.RevisionID != wireUUID(pin.ID) || actualPin.Sequence != strconv.FormatUint(pin.Sequence, 10) {
			t.Fatal("wrong stream pin", actualPin, e)
		}
		if newRow != nil {
			var row wire.LogItem
			if !got.Scan() || json.Unmarshal(got.Bytes(), &row) != nil || row != *newRow {
				t.Fatal("new transaction row mismatch", row)
			}
		}
		var count uint64
		for want.Scan() {
			var actual, oracle wire.LogItem
			if !got.Scan() || json.Unmarshal(got.Bytes(), &actual) != nil || json.Unmarshal(want.Bytes(), &oracle) != nil || actual != oracle {
				t.Fatalf("independent historical row mismatch at %d: %+v != %+v", count, actual, oracle)
			}
			count++
		}
		if want.Err() != nil || got.Scan() || got.Err() != nil || count != seed.Count {
			t.Fatal("historical rows incomplete or extra", count, want.Err(), got.Err())
		}
	}
	verify(mid.Bytes(), q, first, nil)
	t.Logf("E6_H05_ADVANCE old=%d new=%d same_stream_before=%d same_stream_after=%d exact_old_rows=true end_eof=true", first.Sequence, advanced.Accepted.Sequence, mid.targetBefore, mid.targetAfter)

	second := *advanced.Accepted
	newRow := wire.LogItem{RevisionID: wireUUID(second.ID), Sequence: strconv.FormatUint(second.Sequence, 10), TransactionID: wireUUID(*advanced.Transaction), BaseRevisionID: seed.Revision, BaseSequence: strconv.FormatUint(seed.Count, 10), OwnerPrincipalID: wireUUID(owner.Principal), RequestID: wireUUID(request)}
	var actual wire.LogItem
	var input, storedMeta []byte
	err = observer.QueryRow(ctx, `SELECT r.revision_id::text,r.seq::text,r.transaction_id::text,b.revision_id::text,r.base_seq::text,r.owner_principal_id::text,r.request_id::text,rr.input_digest,r.metadata
FROM dot.revisions r JOIN dot.revisions b ON (b.repository_id,b.strand_id,b.seq)=(r.repository_id,r.strand_id,r.base_seq)
JOIN dot.request_results rr ON (rr.repository_id,rr.strand_id,rr.owner_principal_id,rr.request_id)=(r.repository_id,r.strand_id,r.owner_principal_id,r.request_id)
WHERE r.repository_id=$1 AND r.strand_id=$2 AND r.seq=$3 AND rr.outcome=1 AND rr.accepted_seq=r.seq`, sqlID(s.Repository), sqlID(s.Strand), int64(second.Sequence)).Scan(&actual.RevisionID, &actual.Sequence, &actual.TransactionID, &actual.BaseRevisionID, &actual.BaseSequence, &actual.OwnerPrincipalID, &actual.RequestID, &input, &storedMeta)
	if err != nil || actual != newRow || !bytes.Equal(input, digest[:]) || !bytes.Equal(storedMeta, meta) {
		t.Fatal("independent SQL receipt mismatch", actual, err)
	}
	rejected, err := history.AllocateUUID()
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := a.Resolve(ctx, s, owner.Principal, rejected)
	if err != nil || resolved.Status != "NOT_ACCEPTED" {
		t.Fatal("rejected terminal setup", resolved, err)
	}
	var acceptedCount, resultCount, headSeq int64
	err = observer.QueryRow(ctx, `SELECT
(SELECT count(*) FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2 AND seq>0),
(SELECT count(*) FROM dot.request_results WHERE repository_id=$1 AND strand_id=$2),
(SELECT head_seq FROM dot.strands WHERE repository_id=$1 AND strand_id=$2)`, scopeArgs(s)...).Scan(&acceptedCount, &resultCount, &headSeq)
	if err != nil || acceptedCount != int64(second.Sequence) || resultCount != acceptedCount+1 || headSeq != acceptedCount {
		t.Fatal("accepted/rejected history counts", acceptedCount, resultCount, headSeq, err)
	}
	var full bytes.Buffer
	if err = serve(&full, q); err != nil {
		t.Fatal(err)
	}
	verify(full.Bytes(), q, second, &newRow)
	t.Logf("E6_H05_FULL revisions=%d rejected_excluded=true exact_rows=true", second.Sequence)

	// R02: the large fixture is reused, but each phase has a separate
	// independent SQL state oracle. Hash every actual scoped row, not just
	// counts/head. Revision metadata is hashed from actual bytes before
	// aggregation to avoid expanding 3.7 GB into a giant JSON value.
	// Only seq=1 change_digest is masked, and is checked byte-for-byte
	// separately in every phase, including while deliberately corrupted.
	fingerprint := func() [6]string {
		t.Helper()
		var sums [6]string
		for i, table := range []string{"strands", "revisions", "assets", "asset_versions", "contents", "request_results"} {
			row := "to_jsonb(t)::text"
			if table == "revisions" {
				row = `jsonb_build_array(repository_id,strand_id,seq,revision_id,base_seq,transaction_id,owner_principal_id,request_id,
octet_length(metadata),encode(sha256(metadata),'hex'),change_count,
CASE WHEN seq=1 THEN NULL ELSE encode(change_digest,'hex') END)::text`
			}
			query := `SELECT encode(sha256(convert_to(COALESCE(string_agg(h,',' ORDER BY h),''),'UTF8')),'hex')
FROM (SELECT encode(sha256(convert_to(` + row + `,'UTF8')),'hex') h FROM dot.` + table + ` t WHERE repository_id=$1 AND strand_id=$2) scoped`
			if e := observer.QueryRow(ctx, query, scopeArgs(s)...).Scan(&sums[i]); e != nil {
				t.Fatal("phase fingerprint", table, e)
			}
		}
		return sums
	}
	readCommitment := func() []byte {
		t.Helper()
		var b []byte
		if e := observer.QueryRow(ctx, "SELECT change_digest FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2 AND seq=1", scopeArgs(s)...).Scan(&b); e != nil || len(b) != 32 {
			t.Fatal("missing corruption target", e)
		}
		return b
	}
	original := readCommitment()
	baseline := fingerprint()
	checkPhase := func(label, grants string, commitment []byte, readerExists bool) {
		t.Helper()
		var count int
		e := observer.QueryRow(ctx, "SELECT count(*) FROM dot.principals WHERE principal_id=$1 AND display_label='E6 combined history reader'", sqlID(userID)).Scan(&count)
		wantCount := 0
		if readerExists {
			wantCount = 1
		}
		entries, spoolErr := os.ReadDir(spool)
		if e != nil || count != wantCount || spoolErr != nil || len(entries) != 0 || grantRows() != grants || !bytes.Equal(readCommitment(), commitment) || fingerprint() != baseline {
			t.Fatalf("phase %s contaminated: reader=%d want=%d db=%v spool=%v entries=%d", label, count, wantCount, e, spoolErr, len(entries))
		}
		t.Logf("E6_H05_ISOLATION phase=%s exact_authority_rows=true exact_grants=true exact_commitment=true spool_empty=true", label)
	}
	checkPhase("healthy", grantsWithReader, original, true)

	// A real grant mutation occurs after one complete admitted BYTES frame.
	// Compare the exact prefix, including the bytes already in flight.
	cut := &logCutWriter{cut: 4, revoke: func() error {
		return a.SetRepositoryGrant(ctx, s.Repository, userID, NoRole)
	}}
	if err = serve(cut, q); !errors.Is(err, ErrUnavailable) || cut.writes != 4 {
		t.Fatal("revoke failed to stop stream", err, cut.writes)
	}
	prefix := bytes.NewReader(full.Bytes())
	f1, e1 := wire.ReadFrame(prefix)
	f2, e2 := wire.ReadFrame(prefix)
	prefixLen := full.Len() - prefix.Len()
	if e1 != nil || e2 != nil || f1.Type != wire.Control || f2.Type != wire.Bytes || !bytes.Equal(cut.Bytes(), full.Bytes()[:prefixLen]) {
		t.Fatal("revoked stream disclosed an unexpected prefix")
	}
	var denied bytes.Buffer
	if err = serve(&denied, q); !errors.Is(err, ErrUnavailable) || denied.Len() != 0 {
		t.Fatal("fresh revoked request leaked", err)
	}
	t.Logf("E6_H05_REVOKE revisions=%d admitted_wire_bytes=%d post_revoke_bytes=0 end=absent fresh_denied=true", second.Sequence, prefixLen)
	checkPhase("revoked", grantsBefore, original, true)
	if err = a.SetRepositoryGrant(ctx, s.Repository, userID, Operator); err != nil {
		t.Fatal(err)
	}
	checkPhase("regranted", grantsWithReader, original, true)

	// Disposable corruption of an early commitment outside --limit 1.
	// Restore exactly the original bytes, even if an assertion fails.
	mutated := bytes.Clone(original)
	mutated[0] ^= 1
	setCommitment := func(b []byte) error {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		tag, e := observer.Exec(cleanupCtx, "UPDATE dot.revisions SET change_digest=$3 WHERE repository_id=$1 AND strand_id=$2 AND seq=1", sqlID(s.Repository), sqlID(s.Strand), b)
		if e == nil && tag.RowsAffected() != 1 {
			return errors.New("wrong corruption target count")
		}
		return e
	}
	if err = setCommitment(mutated); err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if e := setCommitment(original); e != nil {
				t.Error("restore synthetic commitment", e)
			}
		}()
		var corrupt bytes.Buffer
		limited := q
		limited.Limit = 1
		if e := serve(&corrupt, limited); !errors.Is(e, history.ErrIntegrity) || corrupt.Len() != 0 {
			t.Fatal("old-prefix corruption escaped limited log", e, corrupt.Len())
		}
		checkPhase("corrupt", grantsWithReader, mutated, true)
		t.Logf("E6_H05_CORRUPT revisions=%d corrupt_seq=1 output_limit=1 protected_bytes=0 end=absent", second.Sequence)
	}()
	if t.Failed() {
		return
	}
	var restored bytes.Buffer
	limited := q
	limited.Limit = 1
	if err = serve(&restored, limited); err != nil {
		t.Fatal("restored prefix failed", err)
	}
	var stage bytes.Buffer
	spec, err := wire.ReceiveStream(&restored, &stage, "log_items", wire.MaxSpool)
	if err != nil {
		t.Fatal(err)
	}
	end, err := wire.DecodeLogItems(&stage, limited, spec)
	if err != nil || end.ItemCount != 1 || end.RevisionID != newRow.RevisionID || wire.ReadLogEnd(&restored, limited, end) != nil {
		t.Fatal("restored limited log mismatch", end, err)
	}
	checkPhase("restored", grantsWithReader, original, true)
	if err = a.SetRepositoryGrant(ctx, s.Repository, userID, NoRole); err != nil {
		t.Fatal(err)
	}
	// Test-only reader never owned a request or accepted asset. Delete it
	// only after revoking and assert actual principal/grant cleanup.
	tag, err := observer.Exec(ctx, "DELETE FROM dot.principals WHERE principal_id=$1", sqlID(userID))
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatal("temporary reader cleanup", err)
	}
	checkPhase("clean", grantsBefore, original, false)
	t.Logf("E6_H05_ISOLATION complete revisions=%d phases=6 independent_sql=true", second.Sequence)
	row, err := json.Marshal(newRow)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "advanced.json"), row, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("E6_H05_WIRE complete revisions=%d", second.Sequence)
}
