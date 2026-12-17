package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

func TestPostgresE6RequestIdentity(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	db, err := pgx.Connect(ctx, fixtureDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(context.Background())
	id := func() history.UUID {
		t.Helper()
		v, e := history.AllocateUUID()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	owner, other := fixtureID(3), id()
	if _, err = db.Exec(ctx, "INSERT INTO dot.principals(principal_id,display_label) VALUES($1,'E6 request identity')", sqlID(other)); err != nil {
		t.Fatal(err)
	}
	a := Authority{Conn: fixtureRuntime(t, ctx), Actor: Actor{Principal: owner}}
	b := Authority{Conn: fixtureRuntime(t, ctx), Actor: Actor{Principal: other}}
	ok := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	s, genesis, err := a.CreateStrand(ctx, fixtureID(1), "e6-request-identity")
	ok(err)
	ok(a.SetRepositoryGrant(ctx, s.Repository, other, Operator))
	state := func() [6]string {
		t.Helper()
		var v [6]string
		ok(db.QueryRow(ctx, `SELECT
(SELECT to_jsonb(t)::text FROM dot.strands t WHERE repository_id=$1 AND strand_id=$2),
(SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY seq),'[]')::text FROM dot.revisions t WHERE repository_id=$1 AND strand_id=$2),
(SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY asset_id),'[]')::text FROM dot.assets t WHERE repository_id=$1 AND strand_id=$2),
(SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY seq,asset_id),'[]')::text FROM dot.asset_versions t WHERE repository_id=$1 AND strand_id=$2),
(SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY digest),'[]')::text FROM dot.contents t WHERE repository_id=$1 AND strand_id=$2),
(SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY owner_principal_id,request_id),'[]')::text FROM dot.request_results t WHERE repository_id=$1 AND strand_id=$2)`, scopeArgs(s)...).Scan(&v[0], &v[1], &v[2], &v[3], &v[4], &v[5]))
		return v
	}
	key := id()
	meta := binding.Metadata([]byte("E6 identity"), nil)
	type proposal struct {
		desc []byte
		hash binding.Digest
		body map[binding.Digest][]byte
	}
	build := func(actor history.UUID, pin Pin, base map[string]history.Entry, path string, body []byte, m []byte) proposal {
		c := history.Content{Digest: binding.Hash(body), Length: uint64(len(body))}
		d, h := commitFixture(s, actor, key, pin, base, []InputChange{{Path: path, Operation: 1, New: &c}}, m)
		return proposal{d, h, map[binding.Digest][]byte{c.Digest: body}}
	}
	commit := func(x Authority, p proposal, m []byte) (Outcome, error) {
		return x.Commit(ctx, s, p.desc, m, p.hash, p.body)
	}
	first := build(owner, genesis, nil, "owner.txt", []byte("first owner"), meta)
	x, err := commit(a, first, meta)
	if err != nil || x.Status != "ACCEPTED" || x.Accepted == nil || x.Accepted.Sequence != 1 {
		t.Fatal(x, err)
	}
	before := state()
	unknown, err := b.Result(ctx, s, other, key)
	if err != nil || unknown.Status != "UNKNOWN" || state() != before {
		t.Fatal("same UUID must not alias another owner", unknown, err)
	}
	base, err := (Reader{Conn: a.Conn}).Snapshot(ctx, s, *x.Accepted)
	ok(err)
	second := build(other, *x.Accepted, base, "other.txt", []byte("second owner"), meta)
	y, err := commit(b, second, meta)
	if err != nil || y.Status != "ACCEPTED" || y.Accepted == nil || y.Accepted.Sequence != 2 {
		t.Fatal(y, err)
	}
	after := state()
	for i := 1; i < len(after); i++ {
		var old, current []json.RawMessage
		ok(json.Unmarshal([]byte(before[i]), &old))
		ok(json.Unmarshal([]byte(after[i]), &current))
		if len(current) != len(old)+1 {
			t.Fatal("unexpected row count delta", i)
		}
		for _, row := range old {
			found := false
			for _, actual := range current {
				found = found || bytes.Equal(row, actual)
			}
			if !found {
				t.Fatal("original row rewritten", i, string(row))
			}
		}
	}
	for _, v := range []struct {
		actor history.UUID
		p     proposal
		out   Outcome
	}{{owner, first, x}, {other, second, y}} {
		var digest []byte
		var seq int64
		ok(db.QueryRow(ctx, "SELECT input_digest,accepted_seq FROM dot.request_results WHERE repository_id=$1 AND strand_id=$2 AND owner_principal_id=$3 AND request_id=$4", append(scopeArgs(s), sqlID(v.actor), sqlID(key))...).Scan(&digest, &seq))
		if !bytes.Equal(digest, v.p.hash[:]) || seq != int64(v.out.Accepted.Sequence) {
			t.Fatal("wrong scoped receipt")
		}
	}
	same := func(got Outcome, err error, want Outcome) {
		t.Helper()
		if err != nil || !reflect.DeepEqual(got, want) || state() != after {
			t.Fatal("original outcome changed", got, err, want)
		}
	}
	// Re-encode each changed proposal with a valid new binding. This must
	// reach terminal lookup, rather than merely fail malformed-input checks.
	contextBytes := []byte("different evidence")
	messageMeta := binding.Metadata([]byte("different message"), nil)
	contextMeta := binding.Metadata([]byte("E6 identity"), &contextBytes)
	for _, v := range []struct {
		name string
		p    proposal
		m    []byte
	}{
		{"path", build(owner, genesis, nil, "changed.txt", []byte("first owner"), meta), meta},
		{"content", build(owner, genesis, nil, "owner.txt", []byte("other bytes"), meta), meta},
		{"base", build(owner, *x.Accepted, base, "owner.txt", []byte("first owner"), meta), meta},
		{"message", build(owner, genesis, nil, "owner.txt", []byte("first owner"), messageMeta), messageMeta},
		{"context", build(owner, genesis, nil, "owner.txt", []byte("first owner"), contextMeta), contextMeta},
	} {
		if v.p.hash == first.hash {
			t.Fatal("changed dimension did not change binding", v.name)
		}
		out, e := commit(a, v.p, v.m)
		if !errors.Is(e, ErrBindingMismatch) || out.Status != "" || state() != after {
			t.Fatal("changed bound dimension", v.name, out, e)
		}
		t.Logf("E6_T07_BINDING dimension=%s immutable_rows=true", v.name)
	}
	// Exact descriptor from a different authenticated principal is not
	// a new valid proposal for that principal.
	out, e := commit(b, first, meta)
	if !errors.Is(e, ErrUnavailable) || out.Status != "" || state() != after {
		t.Fatal("spoofed owner accepted", out, e)
	}
	out, e = commit(a, first, contextMeta)
	if !errors.Is(e, ErrInvalidInput) || out.Status != "" || state() != after {
		t.Fatal("metadata changed without rebinding", out, e)
	}
	t.Log("E6_T07_BINDING spoofed_owner_denied=true unbound_metadata_denied=true")
	got, err := commit(a, first, meta)
	same(got, err, x)
	got, err = a.Result(ctx, s, other, key)
	same(got, err, y)
	got, err = b.Result(ctx, s, other, key)
	same(got, err, y)
	got, err = a.Resolve(ctx, s, other, key)
	same(got, err, y)
	deny := func(got Outcome, e error) {
		t.Helper()
		if !errors.Is(e, ErrUnavailable) || got.Status != "" || state() != after {
			t.Fatal("denied operation disclosed or mutated", got, e)
		}
	}
	got, err = b.Result(ctx, s, owner, key)
	deny(got, err)
	got, err = b.Resolve(ctx, s, owner, key)
	deny(got, err)
	ok(a.SetRepositoryGrant(ctx, s.Repository, other, Admin))
	got, err = b.Result(ctx, s, owner, key)
	same(got, err, x)
	ok(a.SetRepositoryGrant(ctx, s.Repository, other, Operator))
	got, err = b.Result(ctx, s, owner, key)
	deny(got, err)
	ok(a.SetRepositoryGrant(ctx, s.Repository, other, NoRole))
	got, err = b.Result(ctx, s, other, key)
	deny(got, err)
	got, err = b.Resolve(ctx, s, other, key)
	deny(got, err)
	got, err = commit(b, second, meta)
	deny(got, err)
	got, err = a.Result(ctx, s, other, key)
	same(got, err, y)
	ok(a.SetRepositoryGrant(ctx, s.Repository, other, Operator))
	got, err = commit(b, second, meta)
	same(got, err, y)
	// An absent key is read-only until an authorized Resolve creates the
	// permanent barrier. A delayed original candidate cannot resurrect it.
	key = id()
	currentBase, err := (Reader{Conn: a.Conn}).Snapshot(ctx, s, *y.Accepted)
	ok(err)
	delayed := build(other, *y.Accepted, currentBase, "delayed.txt", []byte("delayed candidate"), meta)
	got, err = b.Result(ctx, s, other, key)
	if err != nil || got.Status != "UNKNOWN" || state() != after {
		t.Fatal("unknown result mutated state", got, err)
	}
	got, err = a.Resolve(ctx, s, other, key)
	if err != nil || got.Status != "NOT_ACCEPTED" || got.Reason != "RESOLVED" {
		t.Fatal("admin resolution failed", got, err)
	}
	barrier := got
	resolved := state()
	for i := 0; i < 5; i++ {
		if resolved[i] != after[i] {
			t.Fatal("resolve changed history", i)
		}
	}
	var prior, current []json.RawMessage
	ok(json.Unmarshal([]byte(after[5]), &prior))
	ok(json.Unmarshal([]byte(resolved[5]), &current))
	if len(current) != len(prior)+1 {
		t.Fatal("resolve did not add exactly one receipt")
	}
	for _, row := range prior {
		found := false
		for _, actual := range current {
			found = found || bytes.Equal(row, actual)
		}
		if !found {
			t.Fatal("resolve rewrote prior receipt")
		}
	}
	after = resolved
	got, err = commit(b, delayed, meta)
	same(got, err, barrier)
	got, err = b.Result(ctx, s, other, key)
	same(got, err, barrier)
	got, err = b.Resolve(ctx, s, other, key)
	same(got, err, barrier)
	t.Log("E6_T08_RESOLVE unknown_read_only=true admin_barrier=true delayed_replay_blocked=true exact_prior_rows=true")
	// Actual management operations, not just permission predicates.
	// Compare complete catalog/grant rows as well as scoped history.
	catalog := func() [3]string {
		t.Helper()
		var v [3]string
		ok(db.QueryRow(ctx, `SELECT
(SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY principal_id),'[]')::text FROM dot.repository_grants t WHERE repository_id=$1),
(SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY strand_id),'[]')::text FROM dot.strands t WHERE repository_id=$1),
(SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)::text),'[]')::text FROM dot.strand_creation_receipt t WHERE repository_id=$1)`, sqlID(s.Repository)).Scan(&v[0], &v[1], &v[2]))
		return v
	}
	acl := catalog()
	if e := b.SetRepositoryGrant(ctx, s.Repository, other, Admin); !errors.Is(e, ErrUnavailable) || catalog() != acl || state() != after {
		t.Fatal("operator promoted itself", e)
	}
	if e := b.SetRepositoryGrant(ctx, s.Repository, owner, NoRole); !errors.Is(e, ErrUnavailable) || catalog() != acl || state() != after {
		t.Fatal("operator removed administrator", e)
	}
	ok(a.SetRepositoryGrant(ctx, s.Repository, other, NoRole))
	acl = catalog()
	if _, _, e := b.CreateStrand(ctx, s.Repository, "e6-denied-create"); !errors.Is(e, ErrUnavailable) || catalog() != acl || state() != after {
		t.Fatal("revoked actor created Strand", e)
	}
	if e := b.AdmitRead(ctx, s); !errors.Is(e, ErrUnavailable) || catalog() != acl || state() != after {
		t.Fatal("revoked actor read admission", e)
	}
	if e := b.SetRepositoryGrant(ctx, s.Repository, other, Operator); !errors.Is(e, ErrUnavailable) || catalog() != acl || state() != after {
		t.Fatal("revoked actor restored grant", e)
	}
	ok(a.SetRepositoryGrant(ctx, s.Repository, other, Operator))
	ok(b.AdmitRead(ctx, s))
	if state() != after {
		t.Fatal("restored admission changed history")
	}
	t.Log("E6_A03_MANAGEMENT operator_escalation_denied=true revoked_create_denied=true exact_catalog_and_history=true fresh_read_admission=true")
	// Bind an actual update and rule addition. Rebind exactly one raw
	// descriptor field per negative case using the canonical wire layout,
	// not the production decoder's reconstructed values.
	key = id()
	old := currentBase["owner.txt"]
	newBytes, ruleBytes := []byte("updated owner"), []byte("*.tmp\n")
	newContent := history.Content{Digest: binding.Hash(newBytes), Length: uint64(len(newBytes))}
	ruleContent := history.Content{Digest: binding.Hash(ruleBytes), Length: uint64(len(ruleBytes))}
	d, h := commitFixture(s, owner, key, *y.Accepted, currentBase, []InputChange{
		{Path: ".dotignore", Operation: 1, New: &ruleContent},
		{Path: "owner.txt", Operation: 2, Old: &old, New: &newContent},
	}, meta)
	update := proposal{d, h, map[binding.Digest][]byte{newContent.Digest: newBytes, ruleContent.Digest: ruleBytes}}
	accepted, err := commit(a, update, meta)
	if err != nil || accepted.Status != "ACCEPTED" || accepted.Accepted == nil || accepted.Accepted.Sequence != 3 {
		t.Fatal("update control", accepted, err)
	}
	after = state()
	start := len(binding.Tag("DOT-INPUT-DESCRIPTOR-V2")) + 8
	end := len(d) - len(binding.MetadataBinding(meta))
	raw := d[start:end]
	baselineOffset := len(binding.Tag("DOT-ASSET-INPUT-V1")) + 5*16 + 8
	oldRuleOffset := baselineOffset + 32
	newRuleOffset := oldRuleOffset + 1
	changesOffset := newRuleOffset + 1 + 8 + 32 + 8
	oldAssetOffset := changesOffset + 8 + len(".dotignore") + 1 + 32 + 8 + 8 + len("owner.txt") + 1
	if raw[oldRuleOffset] != 0 || raw[newRuleOffset] != 1 ||
		!bytes.Equal(raw[oldAssetOffset:oldAssetOffset+16], old.Asset[:]) ||
		!bytes.Equal(raw[oldAssetOffset+16:oldAssetOffset+32], old.Version[:]) {
		t.Fatal("independent descriptor layout disagrees with control")
	}
	checkBinding := func(name string, modified []byte) {
		t.Helper()
		p := proposal{binding.Descriptor(modified, meta), binding.InputDigest(binding.Hash(modified), meta), nil}
		if p.hash == h {
			t.Fatal("unchanged binding", name)
		}
		out, e := commit(a, p, meta)
		if !errors.Is(e, ErrBindingMismatch) || out.Status != "" || state() != after {
			t.Fatal("changed update binding", name, out, e)
		}
		t.Logf("E6_T07_BINDING dimension=%s immutable_rows=true", name)
	}
	for _, v := range []struct {
		name   string
		offset int
	}{
		{"baseline_digest", baselineOffset},
		{"new_rule_digest", newRuleOffset + 1 + 8},
		{"old_asset_id", oldAssetOffset},
		{"old_version_id", oldAssetOffset + 16},
		{"old_content_digest", oldAssetOffset + 32},
		{"old_content_length", oldAssetOffset + 32 + 32 + 7},
		{"new_content_digest", oldAssetOffset + 32 + 32 + 8},
		{"new_content_length", oldAssetOffset + 32 + 32 + 8 + 32 + 7},
	} {
		modified := bytes.Clone(raw)
		modified[v.offset] ^= 1
		checkBinding(v.name, modified)
	}
	withOldRule := binding.Join(raw[:oldRuleOffset], raw[newRuleOffset:changesOffset-8], raw[newRuleOffset:])
	checkBinding("old_rule_presence", withOldRule)
	got, err = commit(a, update, meta)
	same(got, err, accepted)
	// A stale but internally valid proposal records a bound rejection.
	// Replaying it must return that receipt; rebinding the same request must
	// not change the receipt, even though no revision was accepted.
	key = id()
	stale := build(owner, genesis, nil, "stale.txt", []byte("stale input"), meta)
	rejected, err := commit(a, stale, meta)
	if err != nil || rejected.Status != "NOT_ACCEPTED" || rejected.Reason != "CONFLICT" ||
		rejected.Digest == nil || *rejected.Digest != stale.hash || rejected.Accepted != nil {
		t.Fatal("missing bound conflict", rejected, err)
	}
	rejectedRows := state()
	for i := range after[:5] {
		if rejectedRows[i] != after[i] {
			t.Fatal("stale input changed history", i)
		}
	}
	// Verify the rejected request added one row without rewriting an earlier row.
	var past, now []json.RawMessage
	ok(json.Unmarshal([]byte(after[5]), &past))
	ok(json.Unmarshal([]byte(rejectedRows[5]), &now))
	if len(now) != len(past)+1 {
		t.Fatal("wrong bound rejection row count")
	}
	for _, expected := range past {
		present := false
		for _, actual := range now {
			present = present || bytes.Equal(expected, actual)
		}
		if !present {
			t.Fatal("bound rejection rewrote an earlier receipt")
		}
	}
	after = rejectedRows
	got, err = commit(a, stale, meta)
	same(got, err, rejected)
	got, err = a.Result(ctx, s, owner, key)
	same(got, err, rejected)
	changed := build(owner, genesis, nil, "different-stale.txt", []byte("stale input"), meta)
	got, err = commit(a, changed, meta)
	if !errors.Is(err, ErrBindingMismatch) || got.Status != "" || state() != after {
		t.Fatal("modified rejected request did not fail binding", got, err)
	}
	t.Log("E6_T07_BOUND_REJECTION exact_replay=true changed_input_denied=true history_and_previous_receipts_unchanged=true")
	t.Log("E6_T07_T08_SAME_KEY distinct_principals=true exact_receipts=true immutable_rows=true replay_after_head=true admin_operator_revoke=true")
}
