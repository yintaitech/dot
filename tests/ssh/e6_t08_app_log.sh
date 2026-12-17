#!/bin/bash
# Test-only R1: lose a genuine accepting END and fail the application's
# append, then recover the original result after newer history/revocation.
set -euo pipefail
source /src/tests/ssh/repo_fixture_helpers.sh
test "${DOT_E3_SSH_FIXTURE:-}" = 1
test "$(id -u)" = 0
uid=$(id -u dotfixture)
gid=$(id -g dotfixture)
out=/fixture/e6-t08
profile=/etc/dot/profiles/e6-t08.json
config=/etc/dot/client.json
keys=/etc/dot/authorized_keys
name=e6-t08-app-log
admin_clone=/client-fs/work/e6-t08-admin
operator_clone=/client-fs/work/e6-t08-operator
app_log=/client-fs/work/e6-t08-app.log
marker=/client-fs/fault-evidence/lost-end
owner=00000000-0000-4000-8000-000000000628
q() { psql -X -U postgres -At -v ON_ERROR_STOP=1 "$@"; }
field() { python3 -c 'import functools,json,sys; print(functools.reduce(lambda v,k:v[k],sys.argv[2:],json.load(open(sys.argv[1]))))' "$@"; }
expect() { local expected=$1 rc=0;shift; "$@" || rc=$?; test "$rc" = "$expected"; }
admin() { (cd "$admin_clone/$name"; fixture_run "$@"); }
operator() { (cd "$operator_clone/$name"; fixture_run "$@"); }
mkdir -m 0700 "$out"
cp -p "$keys" "$out/keys"
cp -p "$config" "$out/config"
restore() {
  cp -p "$out/config" "$config"
  cp -p "$out/keys" "$keys"
  rm -f "$profile" /client-fs/e6-t08-key /client-fs/e6-t08-fault-key "$out/operator" "$out/fault"
}
trap restore EXIT
test ! -e "$marker"
repo=$(q -c "SELECT repository_id FROM dot.repositories WHERE name='operator-bootstrap-fixture'")
test -n "$repo"
fixture_add "$admin_clone" "$name" > "$out/add.json"
strand=$(field "$out/add.json" scope strand_id)
q -c "SET ROLE dot_bootstrap; INSERT INTO dot.principals VALUES ('$owner','E6.2 app-log operator'); RESET ROLE;"
fixture_run admin grant --remote fixture --repository "$repo" --principal "$owner" --role operator --format json > "$out/grant.json"

ssh-keygen -q -t ed25519 -N '' -f "$out/operator"
ssh-keygen -q -t ed25519 -N '' -f "$out/fault"
install -m 0600 -o "$uid" -g "$gid" "$out/operator" /client-fs/e6-t08-key
install -m 0600 -o "$uid" -g "$gid" "$out/fault" /client-fs/e6-t08-fault-key
printf 'restrict,command="/opt/dot/bin/dot serve --principal %s" %s\n' "$owner" "$(cat "$out/operator.pub")" >> "$keys"
printf 'restrict,command="/opt/dot/bin/faultproxy lost-end %s" %s\n' "$owner" "$(cat "$out/fault.pub")" >> "$keys"
fixture_profile=/etc/dot/profiles/fixture.json
python3 - "$fixture_profile" "$owner" "$profile" "$config" <<'PY'
import json,pathlib,sys
src,owner,profile,config=sys.argv[1:]
p=json.loads(pathlib.Path(src).read_bytes())
p.update(identity_file="/client-fs/e6-t08-key",principal_id=owner)
pathlib.Path(profile).write_text(json.dumps(p))
c=pathlib.Path(config)
opts=json.loads(c.read_bytes())
opts["default_profile"]="e6-t08"
c.write_text(json.dumps(opts))
PY
chown root:"$gid" "$profile"
chmod 0640 "$profile"
fixture_clone "$operator_clone" > "$out/operator-clone.json"
cp -p "$out/config" "$config"
printf 'first accepted bytes\n' > "$operator_clone/$name/facts.md"
chown "$uid:$gid" "$operator_clone/$name/facts.md"
operator freeze --format json > "$out/freeze.json"
key=$(field "$out/freeze.json" data request_key request_id)
candidate=$(field "$out/freeze.json" data validation_view candidate_path)
base=$(q -c "SELECT revision_id FROM dot.revisions WHERE repository_id='$repo' AND strand_id='$strand' AND seq=0")
test -n "$base"
test "$(field "$out/freeze.json" data base_revision_id)" = "$base"
message='R1 application log must not become an acceptance authority'
full=$(python3 - "$out/freeze.json" "$message" <<'PY'
import hashlib,json,struct,sys
f=json.load(open(sys.argv[1]))["data"]
m=sys.argv[2].encode()
h=lambda payload: hashlib.sha256(payload).digest()
u=lambda n: struct.pack(">Q", n)
meta=b"DOT-COMMIT-METADATA-V1\0"+u(len(m))+m+b"\0"
md=h(b"DOT-METADATA-BINDING-V1\0\1"+u(len(meta))+h(meta))
print(h(b"DOT-INPUT-BINDING-V2\0"+bytes.fromhex(f["asset_digest"])+md).hex())
PY
)
printf 'later local bytes\n' > "$operator_clone/$name/facts.md"
host_hash=$(awk '{print $2}' /fixture/host.pub | base64 -d | sha256sum | cut -d' ' -f1)
authority=$(field "$profile" authority_id)
activation=$(field "$profile" activation_id)
original="v1:$authority:$activation:$host_hash"
# Retain the initiating association independently before allowing a send.
python3 - "$out/association.json" "$original" "$repo" "$strand" "$owner" "$key" "$base" "$full" <<'PY'
import json,os,sys
with open(sys.argv[1], "x") as f:
    json.dump(dict(zip(("authority_binding","repository_id","strand_id","principal_id",
                       "request_id","base_revision_id","input_digest"),sys.argv[2:],strict=True)),f)
    f.flush()
    os.fsync(f.fileno())
fd=os.open(os.path.dirname(sys.argv[1]),os.O_RDONLY|os.O_DIRECTORY)
try:
    os.fsync(fd)
finally:
    os.close(fd)
PY
# The original request uses an authenticated ephemeral fixture credential;
# it sends once. Only the transport's final acknowledgement is withheld.
sed -i 's@/client-fs/e6-t08-key@/client-fs/e6-t08-fault-key@' "$profile"
expect 5 operator commit -m "$message" --expect "$full" --format json > "$out/commit.json"
test -s "$marker"
mv "$marker" "$out/original-end.json"
sed -i 's@/client-fs/e6-t08-fault-key@/client-fs/e6-t08-key@' "$profile"

# Actual unprivileged append fails in the kernel. Make only this synthetic
# application log read-only; the Authority and Dot Pending are untouched.
runuser -u dotfixture -- python3 - "$app_log" > "$out/app-log-failure.json" <<'PY'
import errno,json,os,pathlib,sys
path=pathlib.Path(sys.argv[1])
prior=b"prior application entry\n"
with path.open("xb") as f:
    assert f.write(prior)==len(prior)
    f.flush()
    os.fsync(f.fileno())
path.chmod(0o400)
try:
    with path.open("ab",buffering=0) as f:
        f.write(b"append after lost acknowledgement\n")
except OSError as e:
    assert e.errno==errno.EACCES,e
else:
    raise AssertionError("application log append did not fail")
assert path.read_bytes()==prior
print(json.dumps({"errno":errno.EACCES,"previous_bytes_intact":True}))
PY
operator status --format json > "$out/pending-before.json"
expect 7 operator commit -m 'fresh key is blocked' --format json > "$out/fresh-denied.json"

capture() {
  local table
  for table in strands revisions assets contents asset_versions request_results; do
    printf '%s\n' "$table"
    q -c "SELECT to_jsonb(t)::text FROM dot.$table t WHERE repository_id='$repo' AND strand_id='$strand' ORDER BY to_jsonb(t)::text COLLATE \"C\""
  done
}
# Independently compare the original END's identity against PG, not a
# second CLI output. Then advance under Admin after revoking the Operator.
test "$(q -c "SELECT head_seq FROM dot.strands WHERE repository_id='$repo' AND strand_id='$strand'")" = 1
receipt_query="SELECT json_build_object('transaction_id',v.transaction_id,'revision_id',v.revision_id,'base_revision_id',b.revision_id,'sequence',v.seq::text,'base_sequence',b.seq::text,'input_digest',encode(r.input_digest,'hex')) FROM dot.request_results r JOIN dot.revisions v ON (v.repository_id,v.strand_id,v.seq)=(r.repository_id,r.strand_id,r.accepted_seq) JOIN dot.revisions b ON (b.repository_id,b.strand_id,b.seq)=(r.repository_id,r.strand_id,r.base_seq) WHERE r.repository_id='$repo' AND r.strand_id='$strand' AND r.owner_principal_id='$owner' AND r.request_id='$key' AND r.outcome=1 AND r.reason='ACCEPTED'"
q -c "$receipt_query" > "$out/pg-original.json"
# A second failure is real local I/O, not an invented authority outcome:
# the workspace remains readable, but the authenticated CLI cannot select
# its recovered terminal state in the protected record directory.
slot=$(python3 - "$operator_clone" "$name" <<'PY2'
from pathlib import Path
import sqlite3,sys
meta=Path(sys.argv[1])/".dot"
with sqlite3.connect(f"file:{meta}/registry.sqlite?mode=ro",uri=True) as db:
    [(slot,)]=db.execute("SELECT workspace_id FROM workspace WHERE name=?",(sys.argv[2],))
print(meta/"workspaces"/slot)
PY2
)
test "$(stat -c '%a' "$slot")" = 700
capture > "$out/rows-before-local-fault"
cp "$slot/state" "$out/state-before-local-fault"
(
  chmod 0500 "$slot"
  trap 'chmod 0700 "$slot"' EXIT
  expect 7 operator result --pending --format json > "$out/local-fault.json"
)
cmp "$slot/state" "$out/state-before-local-fault"
capture > "$out/rows-after-local-fault"
cmp "$out/rows-before-local-fault" "$out/rows-after-local-fault"

fixture_run admin revoke --remote fixture --repository "$repo" --principal "$owner" --format json > "$out/revoke.json"
admin update --format json > "$out/admin-update.json"
printf 'newer accepted bytes\n' > "$admin_clone/$name/facts.md"
chown "$uid:$gid" "$admin_clone/$name/facts.md"
admin commit -m 'advance after original acceptance' --format json > "$out/head-advance.json"
test "$(q -c "SELECT head_seq FROM dot.strands WHERE repository_id='$repo' AND strand_id='$strand'")" = 2
test "$(q -c "SELECT count(*) FROM dot.request_results WHERE repository_id='$repo' AND strand_id='$strand' AND outcome=1")" = 2
test "$(q -c "SELECT count(*) FROM dot.repository_grants WHERE repository_id='$repo' AND principal_id='$owner'")" = 0
q -c "$receipt_query" > "$out/pg-after-advance.json"
cmp "$out/pg-original.json" "$out/pg-after-advance.json"
capture > "$out/rows-before"
recover() {
  local op=$1 remote=$2
  fixture_run "$op" --remote "$remote" --authority "$original" --repository "$repo" \
    --strand "$strand" --owner "$owner" --request "$key" --format json
}
expect 3 recover result e6-t08 > "$out/result-revoked.json"
expect 3 recover resolve e6-t08 > "$out/resolve-revoked.json"
recover result fixture > "$out/result-admin.json"
recover result fixture > "$out/result-repeat.json"
cmp "$out/result-admin.json" "$out/result-repeat.json"
old_revision=$(field "$out/pg-original.json" revision_id)
fixture_run show --remote fixture --repository "$repo" --strand "$strand" --revision "$old_revision" --path facts.md --output - > "$out/history-old"
printf 'first accepted bytes\n' | cmp - "$out/history-old"
capture > "$out/rows-after"
cmp "$out/rows-before" "$out/rows-after"
operator status --format json > "$out/pending-after.json"
printf 'first accepted bytes\n' | cmp - "$candidate/facts.md"
printf 'later local bytes\n' | cmp - "$operator_clone/$name/facts.md"
printf 'prior application entry\n' | cmp - "$app_log"
python3 - "$out" <<'PY'
import json,pathlib,sys
root=pathlib.Path(sys.argv[1])
def read(stem):
    return json.loads((root/(stem+".json")).read_bytes())
a,end,sql=(read(n) for n in ("association","original-end","pg-original"))
commit=read("commit")
key={k:a[k] for k in ("repository_id","strand_id","principal_id","request_id")}
assert commit["request"]==key and commit["authority_outcome"]=="UNKNOWN"
assert commit["local_state"]=="PENDING" and commit.get("accepted") is None
assert end["status"]==end["reason"]=="ACCEPTED"
assert end["authority_binding"]==end["serving_authority_binding"]==a["authority_binding"]
assert {k:end["owner_principal_id" if k=="principal_id" else k] for k in key}==key
assert {k:end[k] for k in sql}==sql
assert sql["base_revision_id"]==a["base_revision_id"] and sql["input_digest"]==a["input_digest"]
assert (sql["base_sequence"],sql["sequence"])==("0","1")
local_fault=read("local-fault")
assert local_fault["status"]=="LOCAL_RECOVERY_REQUIRED" and local_fault["local_state"]=="FINALIZATION_REQUIRED"
assert local_fault["authority_outcome"]=="ACCEPTED" and local_fault["accepted"]==sql and local_fault["request"]==key

for n in ("result-revoked","resolve-revoked"):
    denied=read(n)
    assert denied["status"]=="DENIED_OR_UNAVAILABLE" and denied["authority_outcome"]=="UNKNOWN"
    assert denied["request"]==key and denied.get("accepted") is None and denied.get("terminal") is None
recovered=read("result-admin")
assert recovered["schema"]=="dot-cli/1" and recovered["command"]=="result"
assert recovered["request"]==key and recovered["status"]==recovered["authority_outcome"]=="ACCEPTED"
assert recovered["authority_binding"]==recovered["serving_authority_binding"]==a["authority_binding"]
assert recovered["local_state"] is None and recovered["accepted"]==sql
for n in ("pending-before","pending-after"):
    snapshot=read(n)
    p=snapshot["data"]
    assert snapshot["local_state"]=="PENDING" and p["pending_input_digest"]==a["input_digest"]
    old=p["pending_key"]
    assert {k:old["owner_principal_id" if k=="principal_id" else k] for k in key}==key
    assert old["authority_binding"]==a["authority_binding"]
assert read("head-advance")["accepted"]["sequence"]=="2"
assert read("head-advance")["accepted"]["revision_id"]!=sql["revision_id"]
PY
test -z "$(ls -A /client-fs/stage)"
echo 'E6_T08_LOST_ACK_APP_LOG complete genuine_lost_end=true app_append_failed=true local_terminal_write_failed=true head_advanced=true revoked_denied=true admin_original_exact=true result_rows_unchanged=true pending_preserved=true'
