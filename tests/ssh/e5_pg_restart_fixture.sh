#!/bin/bash
# Ordinary restart of the SAME disposable PG17 cluster and Authority.
# Seed and verify run on separate SSH sessions; CI restarts this exact container
# between phases. No database restore, new lineage or external endpoint.
set -Eeuo pipefail
trap 'echo "E5B_FAILED phase=${1:-unknown} line=$LINENO" >&2' ERR
test "${DOT_E3_SSH_FIXTURE:-}" = 1
test "${DOT_E5_PG_RESTART_FIXTURE:-}" = 1
test "$(id -u)" = 0
test "$(findmnt -T /client-fs -no FSTYPE)" = ext4
test -s /fixture/sshd.pid
phase=${1:?}
uid=$(id -u dotfixture);gid=$(id -g dotfixture)
owner=00000000-0000-4000-8000-000000000003
repo=00000000-0000-4000-8000-000000000001
revoked=00000000-0000-4000-8000-0000000000e5
authority=11111111-1111-4111-8111-111111111111
activation=22222222-2222-4222-8222-222222222222
host_hash=$(awk '{print $2}' /fixture/host.pub | base64 -d | sha256sum | cut -d' ' -f1)
original="v1:$authority:$activation:$host_hash"
barrier=00000000-0000-4000-8000-0000000000e6
out=/fixture/pg-restart
root=/client-fs/work/restart-original
rejectroot=/client-fs/work/restart-reject
reader=/client-fs/work/restart-reader
revokedroot=/client-fs/work/restart-revoked
run() { runuser -u dotfixture -- /opt/dot/bin/dot "$@"; }
edit() { (cd "$root";run "$@"); }
q() { psql -X -U postgres -d postgres -v ON_ERROR_STOP=1 -At "$@"; }
field() { python3 -c 'import json,sys,functools;print(functools.reduce(lambda v,k:v[k],sys.argv[2:],json.load(open(sys.argv[1]))))' "$@"; }
capture() {
 local table
 for table in $(q -c "SELECT tablename FROM pg_tables WHERE schemaname='dot' ORDER BY tablename COLLATE \"C\"");do
   printf '%s\n' "$table"
   q -c "SELECT to_jsonb(t)::text FROM dot.$table AS t ORDER BY to_jsonb(t)::text COLLATE \"C\""
 done
}
cluster() { q -c "SELECT system_identifier FROM pg_control_system()";q -c "SELECT oid FROM pg_database WHERE datname=current_database()";q -c "SHOW server_version"; }
bindings() { sha256sum /etc/dot/client.json /etc/dot/authority.json /fixture/host.pub /etc/dot/profiles/fixture.json /etc/dot/authorized_keys /etc/dot/profiles/revoked.json; }
recover() { run "$1" --remote fixture --authority "$original" --repository "$repo" --strand "$2" --owner "$owner" --request "$3" --format json; }
expected_failure() { local want=$1;shift; local rc=0;"$@" || rc=$?; test "$rc" = "$want"; }
# cmp 1 means different; equal (0) and I/O failure (>1) both fail.
assert_different() { local rc=0;cmp -s "$1" "$2" || rc=$?;test "$rc" = 1; }
revoked_clone() (
 local config=/etc/dot/client.json
 cp -p "$config" "$out/client-before"
 trap 'cp -p "$out/client-before" "$config"' EXIT
 sed -i 's/"default_profile":"fixture"/"default_profile":"revoked"/' "$config"
 run clone dotfixture@127.0.0.1:fixture/synthetic.dot "$1" --format json
)
revoked_edit() { local tag=$1;shift;(cd "$revokedroot-$tag";run "$@"); }
revoked_recover() { run "$1" --remote revoked --authority "$original" --repository "$repo" --strand "$2" --owner "$revoked" --request "$3" --format json; }
fault() (
 local mode=$1 tag=$2;shift 2
 local profile=/etc/dot/profiles/fixture.json
 cp -p "$profile" "$out/$tag-profile";cp -p /etc/dot/authorized_keys "$out/$tag-keys"
 restore() { cp -p "$out/$tag-profile" "$profile";cp -p "$out/$tag-keys" /etc/dot/authorized_keys; }
 trap restore EXIT
 ssh-keygen -q -t ed25519 -N '' -f "$out/$tag-fault-key"
 install -m 0600 -o "$uid" -g "$gid" "$out/$tag-fault-key" "/client-fs/$tag-key"
 printf 'restrict,command="/opt/dot/bin/faultproxy %s %s" %s\n' "$mode" "$owner" "$(cat "$out/$tag-fault-key.pub")" >> /etc/dot/authorized_keys
 sed -i "s@/client-fs/client\"@/client-fs/$tag-key\"@" "$profile"
 expected_failure 5 "$@" > "$out/$tag-lost.json"
 grep -F '"authority_outcome":"UNKNOWN"' "$out/$tag-lost.json" || grep -F '"status":"UNKNOWN"' "$out/$tag-lost.json"
 test -s "/client-fs/fault-evidence/$mode"
 mv "/client-fs/fault-evidence/$mode" "$out/$tag-receipt.json"
)
lost_commit() {
 local name=$1 mode=$2 tag=$3 msg="restart-$3"
 printf 'reviewed %s\n' "$tag" > "$root/$name/facts.md";chown "$uid:$gid" "$root/$name/facts.md"
 edit freeze "$name" --format json > "$out/$tag-freeze.json"
 python3 - "$out/$tag-freeze.json" "$msg" "$out/$tag-input" <<'PY'
import json,hashlib,struct,sys
f=json.load(open(sys.argv[1]))['data'];m=sys.argv[2].encode()
h=lambda b:hashlib.sha256(b).digest()
u=lambda n:struct.pack('>Q',n)
meta=b'DOT-COMMIT-METADATA-V1\0'+u(len(m))+m+b'\0'
md=h(b'DOT-METADATA-BINDING-V1\0\1'+u(len(meta))+h(meta))
digest=h(b'DOT-INPUT-BINDING-V2\0'+bytes.fromhex(f['asset_digest'])+md).hex()
open(sys.argv[3],'w').write(digest+'\n')
PY
 printf 'later live %s\n' "$tag" > "$root/$name/facts.md"
 fault "$mode" "$tag" edit commit "$name" -m "$msg" --expect "$(cat "$out/$tag-input")" --format json
 edit status "$name" --format json > "$out/$tag-pending.json"
 grep -F '"local_state":"PENDING"' "$out/$tag-pending.json"
 grep -F "$(field "$out/$tag-freeze.json" data request_key request_id)" "$out/$tag-pending.json"
 grep -F "$(cat "$out/$tag-input")" "$out/$tag-pending.json"
 printf 'reviewed %s\n' "$tag"|cmp - "$(field "$out/$tag-freeze.json" data validation_view candidate_path)/facts.md"
 printf 'later live %s\n' "$tag"|cmp - "$root/$name/facts.md"
}
lost_add() {
 local localroot=$1 name=$2 mode=$3 tag=$4
 install -d -m 0700 -o "$uid" -g "$gid" "$localroot/$name"
 printf 'preserve %s\n' "$tag" > "$localroot/$name/facts.md";chown "$uid:$gid" "$localroot/$name/facts.md"
 (cd "$localroot";fault "$mode" "$tag" run add "$name" --format json)
 python3 - "$localroot" "$out/$tag-receipt.json" "$out/$tag-intent.json" <<'PY'
import json,sqlite3,sys
root,receipt,output=sys.argv[1:];r=json.load(open(receipt));q=r['query']
with sqlite3.connect(f'file:{root}/.dot/registry.sqlite?mode=ro',uri=True) as c:
 row=c.execute('SELECT body FROM add_intent WHERE request_id=?',(q['request_id'],)).fetchone()
 assert row is not None;intent=json.loads(row[0]);assert intent['request']==q and intent.get('terminal') is None
 open(output,'w').write(row[0].decode() if isinstance(row[0],bytes) else row[0])
PY
}
deny_revoked() {
 local tag=$1 strand req rev op pending_key
 strand=$(field "$out/revoked-original.json" request strand_id)
 req=$(field "$out/revoked-original.json" request request_id)
 rev=$(field "$out/revoked-original.json" accepted revision_id)
 capture > "$out/$tag-denial-before.rows"
 expected_failure 3 run strand list --remote revoked --repository "$repo" --format json > "$out/$tag-denied.json"
 grep -F '"status":"DENIED_OR_UNAVAILABLE"' "$out/$tag-denied.json"
 if grep -F "$strand" "$out/$tag-denied.json";then exit 1;fi
 expected_failure 3 run show --remote revoked --repository "$repo" --strand "$strand" --revision "$rev" --format json > "$out/$tag-history-denied.json"
 grep -F '"status":"DENIED_OR_UNAVAILABLE"' "$out/$tag-history-denied.json"
 expected_failure 3 run show --remote revoked --repository "$repo" --strand "$strand" --revision "$rev" --path facts.md --output - > "$out/$tag-bytes-denied.txt"
 test ! -s "$out/$tag-bytes-denied.txt"
 # The accepting client's durable Pending makes a failed send ambiguous;
 # verify no terminal and the same key, then require explicit server denials.
 printf 'denied edit %s\n' "$tag" > "$revokedroot-$tag/revocation/facts.md"
 expected_failure 5 revoked_edit "$tag" commit revocation -m "denied $tag" --format json > "$out/$tag-commit-denied.json"
 grep -F '"local_state":"PENDING"' "$out/$tag-commit-denied.json"
 grep -F '"authority_outcome":"UNKNOWN"' "$out/$tag-commit-denied.json"
 pending_key=$(field "$out/$tag-commit-denied.json" request request_id)
 for op in result resolve;do
  expected_failure 3 revoked_recover "$op" "$strand" "$req" > "$out/$tag-$op-original-denied.json"
  expected_failure 3 revoked_edit "$tag" "$op" revocation --pending --format json > "$out/$tag-$op-pending-denied.json"
  grep -F '"status":"DENIED_OR_UNAVAILABLE"' "$out/$tag-$op-original-denied.json"
  grep -F '"status":"DENIED_OR_UNAVAILABLE"' "$out/$tag-$op-pending-denied.json"
  grep -F "$pending_key" "$out/$tag-$op-pending-denied.json"
  grep -F '"local_state":"PENDING"' "$out/$tag-$op-pending-denied.json"
 done
 python3 - "$out" "$tag" <<'PYDENY'
import json,sys,pathlib
out,tag=pathlib.Path(sys.argv[1]),sys.argv[2]
for name in ['commit-denied','result-original-denied','resolve-original-denied','result-pending-denied','resolve-pending-denied']:
 d=json.loads((out/f'{tag}-{name}.json').read_text())
 assert d['authority_outcome']=='UNKNOWN' and d.get('accepted') is None and d.get('terminal') is None,d
PYDENY
 printf 'denied edit %s\n' "$tag"|cmp - "$revokedroot-$tag/revocation/facts.md"
 capture > "$out/$tag-denial-after.rows";cmp "$out/$tag-denial-before.rows" "$out/$tag-denial-after.rows"
}
if test "$phase" = seed;then
 mkdir -m 700 "$out"
 # Negative regression for the restart assertion itself, including read failure.
 printf 'time-one\n' > "$out/assert-one"
 printf 'time-two\n' > "$out/assert-two"
 assert_different "$out/assert-one" "$out/assert-two"
 if assert_different "$out/assert-one" "$out/assert-one";then exit 1;fi
 if assert_different "$out/assert-one" "$out/assert-missing";then exit 1;fi
 echo 'E5B_RESTART_ASSERTION distinct_only=true equal_rejected=true io_failure_rejected=true'
 bash /src/tests/scale/repo_local_client_setup.sh
 install -m 0755 /fixture/faultproxy /opt/dot/bin/faultproxy
 install -d -m 0700 -o "$uid" -g "$gid" /client-fs/fault-evidence
 # Provision only a synthetic second Principal; all history through real CLI.
 q -c "SET ROLE dot_bootstrap; INSERT INTO dot.principals VALUES ('$revoked','restart revocable'); RESET ROLE;"
 run admin grant --remote fixture --repository "$repo" --principal "$revoked" --role operator --format json > "$out/grant.json"
 ssh-keygen -q -t ed25519 -N '' -f "$out/revoked-key"
 install -m 0600 -o "$uid" -g "$gid" "$out/revoked-key" /client-fs/revoked-key
 printf 'restrict,command="/opt/dot/bin/dot serve --principal %s" %s\n' "$revoked" "$(cat "$out/revoked-key.pub")" >> /etc/dot/authorized_keys
 sed "s@/client-fs/client\"@/client-fs/revoked-key\"@;s@$owner@$revoked@" /etc/dot/profiles/fixture.json > /etc/dot/profiles/revoked.json
 chown root:"$gid" /etc/dot/profiles/revoked.json;chmod 0640 /etc/dot/profiles/revoked.json
 run clone dotfixture@127.0.0.1:fixture/synthetic.dot "$root" --format json > "$out/clone.json"
 run clone dotfixture@127.0.0.1:fixture/synthetic.dot "$rejectroot" --format json > "$out/reject-clone.json"
 for name in customer absent barrier revocation;do
  install -d -m 0700 -o "$uid" -g "$gid" "$root/$name"
  edit add "$name" --format json > "$out/$name-add.json"
 done
 run strand list --remote revoked --repository "$repo" --format json > "$out/revoked-prior.json"
 grep -F "$(field "$out/customer-add.json" scope strand_id)" "$out/revoked-prior.json"
 # Establish a real accepted request owned by the soon-to-be-revoked
 # Principal, then two independent current workspaces for before/after tests.
 revoked_clone "$revokedroot-pre" > "$out/revoked-clone-pre.json"
 printf 'original revocable work\n' > "$revokedroot-pre/revocation/facts.md"
 chown "$uid:$gid" "$revokedroot-pre/revocation/facts.md"
 revoked_edit pre commit revocation -m 'original revocable work' --format json > "$out/revoked-original.json"
 test "$(field "$out/revoked-original.json" request principal_id)" = "$revoked"
 test "$(field "$out/revoked-original.json" authority_outcome)" = ACCEPTED
 revoked_clone "$revokedroot-post" > "$out/revoked-clone-post.json"
 # Before revocation, the same historical read and exact own Result succeed.
 run show --remote revoked --repository "$repo" --strand "$(field "$out/revoked-original.json" request strand_id)" --revision "$(field "$out/revoked-original.json" accepted revision_id)" --path facts.md --output - | cmp - "$revokedroot-post/revocation/facts.md"
 revoked_recover result "$(field "$out/revoked-original.json" request strand_id)" "$(field "$out/revoked-original.json" request request_id)" > "$out/revoked-original-result.json"
 test "$(field "$out/revoked-original-result.json" authority_outcome)" = ACCEPTED
 run admin revoke --remote fixture --repository "$repo" --principal "$revoked" --format json > "$out/revocation.json"
 deny_revoked pre
 lost_commit customer lost-end accepted
 lost_commit absent before-control absent
 accepted_strand=$(field "$out/customer-add.json" scope strand_id)
 accepted_req=$(field "$out/accepted-freeze.json" data request_key request_id)
 absent_strand=$(field "$out/absent-add.json" scope strand_id)
 absent_req=$(field "$out/absent-freeze.json" data request_key request_id)
 barrier_strand=$(field "$out/barrier-add.json" scope strand_id)
 test "$(q -c "SELECT count(*) FROM dot.request_results WHERE request_id='$accepted_req' AND outcome=1 AND encode(input_digest,'hex')='$(cat "$out/accepted-input")'")" = 1
 test "$(q -c "SELECT count(*) FROM dot.request_results WHERE request_id='$absent_req'")" = 0
 recover result "$accepted_strand" "$accepted_req" > "$out/accepted-pre.json"
 expected_failure 5 recover result "$absent_strand" "$absent_req" > "$out/absent-pre.json"
 grep -F '"authority_outcome":"UNKNOWN"' "$out/absent-pre.json"
 # Save viable pre-restart exact request bytes before creating barrier.
 DOT_E5_PG_RESTART_PHASE=seed DOT_E5_RESTART_STRAND="$barrier_strand" DOT_E5_RESTART_BARRIER="$barrier" /fixture/ssh.test -test.run '^TestOpenSSHRestartBarrierReplay$' -test.v
 recover resolve "$barrier_strand" "$barrier" > "$out/barrier-resolved.json"
 recover result "$barrier_strand" "$barrier" > "$out/barrier-pre.json"
 grep -F '"reason":"RESOLVED"' "$out/barrier-pre.json"
 lost_add "$root" lost-created lost-add-end add-created
 lost_add "$rejectroot" customer lost-add-rejected-end add-rejected
 cluster >"$out/cluster";q -c 'SELECT pg_postmaster_start_time()' >"$out/start-time"
 bindings >"$out/bindings";capture >"$out/before.rows"
 sha256sum "$out/before.rows" "$out/cluster" "$out/bindings"
 sync -f "$out"
 echo 'E5B_RESTART_SEED complete accepted_pending=true absent_pending=true commit_barrier=true created_add=true rejected_add=true revoked=true'
 exit 0
fi
test "$phase" = verify
test -s "$out/before.rows"
cluster >"$out/cluster-after";cmp "$out/cluster" "$out/cluster-after"
q -c 'SELECT pg_postmaster_start_time()' >"$out/start-time-after"
test -s "$out/start-time";test -s "$out/start-time-after"
assert_different "$out/start-time" "$out/start-time-after"
bindings >"$out/bindings-after";cmp "$out/bindings" "$out/bindings-after"
capture >"$out/after-restart.rows";cmp "$out/before.rows" "$out/after-restart.rows"
echo 'E5B_SAME_CLUSTER_REAL_RESTART complete same_system_identifier=true postmaster_start_changed=true exact_rows=true authority_binding_unchanged=true'
accepted_strand=$(field "$out/customer-add.json" scope strand_id)
accepted_req=$(field "$out/accepted-freeze.json" data request_key request_id)
absent_strand=$(field "$out/absent-add.json" scope strand_id)
absent_req=$(field "$out/absent-freeze.json" data request_key request_id)
barrier_strand=$(field "$out/barrier-add.json" scope strand_id)
# Linux mount IDs are scoped to a mount namespace, not a durable v2
# Repository identity. Report the independent retained/live anchor;
# repeatable unit regression covers an exact changed ID even when Linux
# reuses the same ID after this container restart.
python3 - "$root" <<'PYTHON'
import json, os, sqlite3, subprocess, sys
root=sys.argv[1]
with sqlite3.connect(f"file:{root}/.dot/registry.sqlite?mode=ro",uri=True) as c:
    row=c.execute("SELECT root_anchor FROM workspace WHERE name='customer'").fetchone()
    assert row is not None
    retained=json.loads(row[0])
path=f"{root}/customer"
live=os.stat(path)
mount=subprocess.check_output(["findmnt","-T",path,"-no","ID"],text=True).strip()
assert retained["device"]==str(live.st_dev) and retained["inode"]==str(live.st_ino)
assert mount.isdigit()
print(f"E5B_REPO_LOCAL_MOUNT retained={retained['mount']} live={mount} identity_preserved=true mount_changed={str(retained['mount']!=mount).lower()}")
PYTHON
# Verify identical original result and local input before clearing accepted pending.
recover result "$accepted_strand" "$accepted_req" >"$out/accepted-post.json";cmp "$out/accepted-pre.json" "$out/accepted-post.json"
if edit status customer --format json > "$out/accepted-still-pending.json"; then
  :
else
  rc=$?; cat "$out/accepted-still-pending.json" >&2
  echo "E5B post-restart pending status failed rc=$rc" >&2; exit "$rc"
fi
grep -F '"local_state":"PENDING"' "$out/accepted-still-pending.json"
grep -F "$(cat "$out/accepted-input")" "$out/accepted-still-pending.json"
printf 'reviewed accepted\n'|cmp - "$(field "$out/accepted-freeze.json" data validation_view candidate_path)/facts.md"
expected_failure 7 edit commit customer -m forbidden --format json > "$out/accepted-blocked.json"
edit result customer --pending --format json > "$out/accepted-local-recovered.json"
grep -F '"authority_outcome":"ACCEPTED"' "$out/accepted-local-recovered.json"
grep -F "$accepted_req" "$out/accepted-local-recovered.json"
grep -F "$(cat "$out/accepted-input")" "$out/accepted-local-recovered.json"
grep -F '"local_state":"READY"' "$out/accepted-local-recovered.json"
edit status customer --format json > "$out/accepted-ready.json";grep -F '"dirty":true' "$out/accepted-ready.json"
printf 'later live accepted\n'|cmp - "$root/customer/facts.md"
# Re-check historical bytes independently through actual exact revision checkout.
revision=$(field "$out/accepted-post.json" accepted revision_id)
run clone dotfixture@127.0.0.1:fixture/synthetic.dot "$reader" --format json > "$out/reader.json"
printf 'reviewed accepted\n'|cmp - "$reader/customer/facts.md"
(cd "$reader/customer";run checkout --revision "$revision" --format json)> "$out/exact-old.json"
printf 'reviewed accepted\n'|cmp - "$reader/customer/facts.md"
echo 'E5B_ACCEPTED_PENDING exact_original_receipt=true approved_bytes=true later_live_bytes_retained=true'
# UNKNOWN and original local pending persist; no new key or fabricated terminal.
expected_failure 5 recover result "$absent_strand" "$absent_req" >"$out/absent-post.json";cmp "$out/absent-pre.json" "$out/absent-post.json"
expected_failure 5 edit result absent --pending --format json > "$out/absent-local.json"
grep -F '"authority_outcome":"UNKNOWN"' "$out/absent-local.json"
edit status absent --format json > "$out/absent-still-pending.json"
grep -F '"local_state":"PENDING"' "$out/absent-still-pending.json"
grep -F "$absent_req" "$out/absent-still-pending.json"
grep -F "$(cat "$out/absent-input")" "$out/absent-still-pending.json"
printf 'reviewed absent\n'|cmp - "$(field "$out/absent-freeze.json" data validation_view candidate_path)/facts.md"
expected_failure 7 edit commit absent -m forbidden --format json > "$out/absent-blocked.json"
printf 'later live absent\n'|cmp - "$root/absent/facts.md"
test "$(q -c "SELECT count(*) FROM dot.request_results WHERE request_id='$absent_req'")" = 0
echo 'E5B_ABSENT_PENDING unknown_unchanged=true no_new_key=true'
recover result "$barrier_strand" "$barrier" >"$out/barrier-post.json"
# Verified detached result exits zero; compare exact result bytes.
grep -F '"reason":"RESOLVED"' "$out/barrier-post.json"
cmp "$out/barrier-pre.json" "$out/barrier-post.json"
DOT_E5_PG_RESTART_PHASE=verify DOT_E5_RESTART_STRAND="$barrier_strand" DOT_E5_RESTART_BARRIER="$barrier" /fixture/ssh.test -test.run '^TestOpenSSHRestartBarrierReplay$' -test.v
echo 'E5B_COMMIT_BARRIER delayed_exact_and_changed_input_rejected=true'
# Original Add intents survive restart. Replays must not allocate new authority rows.
for tag in add-created add-rejected;do
 localroot="$root";test "$tag" != add-rejected || localroot="$rejectroot"
 python3 - "$localroot" "$out/$tag-receipt.json" "$out/$tag-intent.json" <<'PY'
import json,sqlite3,sys
root,receipt,intent=sys.argv[1:];r=json.load(open(receipt));q=r['query']
with sqlite3.connect(f'file:{root}/.dot/registry.sqlite?mode=ro',uri=True) as c:
 row=c.execute('SELECT body FROM add_intent WHERE request_id=?',(q['request_id'],)).fetchone()
 assert row is not None;assert json.loads(row[0])==json.load(open(intent))
PY
done
edit add lost-created --format json > "$out/add-created-post.json"
test "$(field "$out/add-created-post.json" scope strand_id)" = "$(field "$out/add-created-receipt.json" query strand_id)"
test "$(field "$out/add-created-post.json" data revision_id)" = "$(field "$out/add-created-receipt.json" genesis_revision_id)"
printf 'preserve add-created\n'|cmp - "$root/lost-created/facts.md"
expected_failure 4 bash -c 'cd "$1"; runuser -u dotfixture -- /opt/dot/bin/dot add customer --format json' sh "$rejectroot" > "$out/add-rejected-post.json"
grep -F NAME_CONFLICT "$out/add-rejected-post.json";printf 'preserve add-rejected\n'|cmp - "$rejectroot/customer/facts.md"
python3 - "$rejectroot" "$out/add-rejected-receipt.json" <<'PY'
import json,sqlite3,sys
root,receipt=sys.argv[1:];key=json.load(open(receipt))['query']['request_id']
with sqlite3.connect(f'file:{root}/.dot/registry.sqlite?mode=ro',uri=True) as c:
 assert c.execute('SELECT count(*) FROM add_intent WHERE request_id=?',(key,)).fetchone()[0]==0
PY
deny_revoked post
capture >"$out/after-replay.rows";cmp "$out/before.rows" "$out/after-replay.rows"
echo 'E5B_ADD_REPLAY created_original_genesis=true rejected_terminal_released=true local_bytes_preserved=true no_new_rows=true'
echo 'E5B_REVOKED_SCOPE unchanged_denial=true list=true historical_bytes=true commit_no_terminal=true own_result_resolve_denied=true pending_preserved=true exact_rows=true'
# The recovered customer has R1 approved bytes and later local edits. Continue
# the same Strand to R2, then check the R1 bytes and original receipt after
# HEAD advanced. An independent stale R1 clone cannot accept a competing R2.
edit commit customer -m 'continue original customer after restart' --format json > "$out/customer-continued.json"
new_revision=$(field "$out/customer-continued.json" accepted revision_id)
test "$(field "$out/customer-continued.json" authority_outcome)" = ACCEPTED
test "$(field "$out/customer-continued.json" accepted base_revision_id)" = "$revision"
test "$new_revision" != "$revision"
printf 'later live accepted\n' | cmp - "$root/customer/facts.md"
run show --remote fixture --repository "$repo" --strand "$accepted_strand" --revision "$revision" --path facts.md --output - | cmp - "$reader/customer/facts.md"
run show --remote fixture --repository "$repo" --strand "$accepted_strand" --revision "$new_revision" --path facts.md --output - | cmp - "$root/customer/facts.md"
recover result "$accepted_strand" "$accepted_req" > "$out/accepted-after-advance.json";cmp "$out/accepted-pre.json" "$out/accepted-after-advance.json"
printf 'stale competing edit\n' > "$reader/customer/facts.md"
(cd "$reader";expected_failure 4 run commit customer -m 'stale competing edit' --format json) > "$out/customer-conflict.json"
grep -F '"authority_outcome":"NOT_ACCEPTED"' "$out/customer-conflict.json"
grep -F '"reason":"CONFLICT"' "$out/customer-conflict.json"
grep -F '"local_state":"READY"' "$out/customer-conflict.json"
printf 'stale competing edit\n'|cmp - "$reader/customer/facts.md"
capture > "$out/after-customer.rows"
python3 - "$out" "$accepted_strand" <<'PYDELTA'
import collections,hashlib,json,pathlib,sys
p=pathlib.Path(sys.argv[1]);strand=sys.argv[2]
def load(name):
 tables=collections.defaultdict(collections.Counter)
 for line in (p/name).read_text().splitlines():
  if not line.startswith('{'): table=line;tables[table];continue
  tables[table][line]+=1
 return tables
b,a=load('before.rows'),load('after-customer.rows')
assert set(b)==set(a)
removed={t:list((b[t]-a[t]).elements()) for t in b if b[t]-a[t]}
added={t:list((a[t]-b[t]).elements()) for t in b if a[t]-b[t]}
assert {t:len(r) for t,r in removed.items()}=={'strands':1},removed
assert {t:len(r) for t,r in added.items()}=={'strands':1,'revisions':1,'asset_versions':1,'contents':1,'request_results':2},added
old,new=map(json.loads,[removed['strands'][0],added['strands'][0]])
assert old['strand_id']==strand and new==dict(old,head_seq=old['head_seq']+1)
for t,rows in added.items():
 for row in rows:
  d=json.loads(row);assert d['strand_id']==strand and d['repository_id']==old['repository_id'],(t,d)
commit,conflict=(json.loads((p/f).read_text()) for f in ('customer-continued.json','customer-conflict.json'))
rev=json.loads(added['revisions'][0]);v=json.loads(added['asset_versions'][0]);c=json.loads(added['contents'][0]);seq=new['head_seq']
assert rev['seq']==seq and rev['base_seq']==old['head_seq'] and rev['revision_id']==commit['accepted']['revision_id'] and rev['transaction_id']==commit['accepted']['transaction_id'] and rev['request_id']==commit['request']['request_id'] and rev['change_count']==1
assert v['seq']==seq and v['kind']==1 and v['digest']==c['digest']
assert any(json.loads(row)['asset_id']==v['asset_id'] and json.loads(row)['path']=='facts.md' and json.loads(row)['strand_id']==strand for row in b['assets'])
raw=b'later live accepted\n';assert c['byte_length']==len(raw) and c['bytes']=='\\x'+raw.hex() and c['digest']=='\\x'+hashlib.sha256(raw).hexdigest()
results={d['request_id']:d for d in map(json.loads,added['request_results'])}
accepted=results[commit['request']['request_id']];rejected=results[conflict['request']['request_id']]
assert accepted['outcome']==1 and accepted['accepted_seq']==seq and accepted['base_seq']==old['head_seq'] and accepted['input_digest']=='\\x'+commit['accepted']['input_digest']
assert rejected['outcome']==2 and rejected['reason']=='CONFLICT' and rejected['accepted_seq'] is None and rejected['base_seq'] is None and rejected['input_digest']=='\\x'+conflict['original_input_digest']
PYDELTA
echo 'E5B_ORIGINAL_CONTINUATION advance=true historical_reference=true old_receipt=true stale_conflict=true exact_delta=true'

install -d -m 0700 -o "$uid" -g "$gid" "$root/fresh"
printf 'new legal work\n' > "$root/fresh/facts.md";chown "$uid:$gid" "$root/fresh/facts.md"
edit add fresh --format json > "$out/fresh-add.json";edit commit fresh -m 'new work after restart' --format json > "$out/fresh-commit.json"
grep -F '"authority_outcome":"ACCEPTED"' "$out/fresh-commit.json"
fresh=$(field "$out/fresh-add.json" scope strand_id)
test "$(q -c "SELECT count(*) FROM dot.request_results WHERE strand_id='$fresh' AND outcome=1")" = 1
capture >"$out/final.rows"
python3 - "$out/after-customer.rows" "$out/final.rows" <<'PY'
import sys,collections
def load(path):
 return collections.Counter(open(path).read().splitlines())
before,final=map(load,sys.argv[1:]);assert not (before-final),'old authoritative row changed'
PY
sha256sum "$out/before.rows" "$out/after-restart.rows" "$out/after-replay.rows" "$out/after-customer.rows" "$out/final.rows"
echo 'E5B_FRESH_WORK complete prior_rows_retained=true fresh_add_commit_accepted=true'
echo 'E5B_PG_RESTART_FIXTURE complete'
