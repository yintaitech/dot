#!/bin/bash
# Disposable external observer, independent from the Go CLI caller.
set -euo pipefail
test "${DOT_E3_SSH_FIXTURE:-}" = 1
test "$(id -u)" = 0
uid=$(id -u dotfixture)
gid=$(id -g dotfixture)
repo=$(psql -X -U postgres -Atc "SELECT repository_id FROM dot.repositories WHERE name='operator-bootstrap-fixture'")
test -n "$repo"
root=/client-fs/work/go-approval
evidence=/client-fs/go-approval-evidence
runuser -u dotfixture -- /opt/dot/bin/dot strand create --remote fixture --repository "$repo" --name go-approval --format json > /fixture/go-approval-strand.json
strand=$(psql -X -U postgres -Atc "SELECT strand_id FROM dot.strands WHERE repository_id='$repo' AND name='go-approval'")
test -n "$strand"
runuser -u dotfixture -- /opt/dot/bin/dot checkout --remote fixture --repository "$repo" --strand "$strand" --workspace "$root" --format json > /fixture/go-approval-checkout.json
editor() {
  (cd "$root"; runuser -u dotfixture -- /opt/dot/bin/dot "$@")
}
runuser -u dotfixture -- sh -c 'printf "scratch/\nother/\n" > "$1/.dotignore"; printf "baseline\n" > "$1/facts.md"; mkdir "$1/scratch"; printf "approved synthetic\n" > "$1/scratch/customer.csv"' sh "$root"
editor commit -m 'initial ignore' --format json > /fixture/go-approval-r1.json
test "$(psql -X -U postgres -Atc "SELECT head_seq FROM dot.strands WHERE repository_id='$repo' AND strand_id='$strand'")" = 1
runuser -u dotfixture -- sh -c 'printf "other/\n" > "$1/.dotignore"' sh "$root"
install -d -m 0700 -o "$uid" -g "$gid" "$evidence"
install -m 0755 /fixture/approvalcaller /opt/dot/bin/approvalcaller
runuser -u dotfixture -- /opt/dot/bin/approvalcaller "$root" "$evidence" | tee /fixture/go-approval.log
grep -Fx 'GO_CALLER_APPROVAL_SUBSET complete' /fixture/go-approval.log
grep -Fx 'GO_CALLER_REVIEW_BINDINGS complete' /fixture/go-approval.log
grep -Fx 'GO_CALLER_APPROVAL_CRASH complete' /fixture/go-approval.log
grep -Fx 'INVALID_DIRECT_PRESERVES_REVIEW complete' /fixture/go-approval.log
test "$(psql -X -U postgres -Atc "SELECT head_seq FROM dot.strands WHERE repository_id='$repo' AND strand_id='$strand'")" = 2
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.request_results WHERE repository_id='$repo' AND strand_id='$strand'")" = 2
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.contents WHERE repository_id='$repo' AND strand_id='$strand' AND bytes=convert_to(E'approved synthetic\\n','UTF8')")" = 1
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.contents WHERE repository_id='$repo' AND strand_id='$strand' AND bytes=convert_to(E'post-freeze edit\\n','UTF8')")" = 0
rev=$(cat "$evidence/accepted.json")
runuser -u dotfixture -- /opt/dot/bin/dot checkout --remote fixture --repository "$repo" --strand "$strand" --revision "$rev" --workspace /client-fs/work/go-approval-pin --format json > /fixture/go-approval-pin.json
printf 'approved synthetic\n' | cmp - /client-fs/work/go-approval-pin/scratch/customer.csv
printf 'post-freeze edit\n' | cmp - "$root/scratch/customer.csv"
echo 'GO_CALLER_SQL_ORACLE complete'

# A trusted fixture observer deliberately corrupts protected frozen bytes.
# Never use this in a real workspace: each variant has a disposable Strand
# and independently computed full expectation with no Context.
for kind in candidate descriptor manifest; do
  name="go-review-tamper-$kind"
  root="/client-fs/work/$name"
  runuser -u dotfixture -- /opt/dot/bin/dot strand create --remote fixture --repository "$repo" --name "$name" --format json > "/fixture/$name-create.json"
  strand=$(psql -X -U postgres -Atc "SELECT strand_id FROM dot.strands WHERE repository_id='$repo' AND name='$name'")
  test -n "$strand"
  runuser -u dotfixture -- /opt/dot/bin/dot checkout --remote fixture --repository "$repo" --strand "$strand" --workspace "$root" --format json > "/fixture/$name-checkout.json"
  runuser -u dotfixture -- sh -c 'printf "approved synthetic\n" > "$1/facts.md"' sh "$root"
  editor freeze --format json > "/fixture/$name-freeze.json"
  readarray -t fields < <(python3 - "/fixture/$name-freeze.json" <<'PYTHON'
import hashlib, json, struct, sys
with open(sys.argv[1], 'rb') as f:
    d = json.load(f)['data']
asset = bytes.fromhex(d['asset_digest'])
message = b'tamper fixture'
meta = b'DOT-COMMIT-METADATA-V1\0' + struct.pack('>Q', len(message)) + message + b'\0'
binding = b'DOT-METADATA-BINDING-V1\0\1' + struct.pack('>Q', len(meta)) + hashlib.sha256(meta).digest()
print(hashlib.sha256(b'DOT-INPUT-BINDING-V2\0' + asset + hashlib.sha256(binding).digest()).hexdigest())
print(d['validation_view']['candidate_path'])
print(d['request_key']['request_id'])
PYTHON
  )
  test "${#fields[@]}" = 3
  full=${fields[0]}
  candidate=${fields[1]}
  key=${fields[2]}
  test "${#full}" = 64
  test -n "$key"
  case "$candidate" in /client-fs/*/packages/"$key"/candidate) ;; *) echo 'unexpected fixture package path' >&2; exit 1;; esac
  case "$kind" in
    candidate) path="$candidate/facts.md" ;;
    *) path="$(dirname "$candidate")/$kind" ;;
  esac
  test -f "$path"
  test ! -L "$path"
  # Preserve the type and file mode; mutate only the bytes. No restoration
  # or deletion: each corrupted fixture must stay blocked and retained.
  printf 'corrupt protected bytes\n' > "$path"
  rc=0
  editor commit -m 'tamper fixture' --expect "$full" --format json > "/fixture/$name-commit.json" || rc=$?
  test "$rc" = 6
  grep -F '"status":"INTEGRITY_ERROR"' "/fixture/$name-commit.json"
  grep -F '"authority_outcome":null' "/fixture/$name-commit.json"
  test "$(psql -X -U postgres -Atc "SELECT head_seq FROM dot.strands WHERE repository_id='$repo' AND strand_id='$strand'")" = 0
  test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.request_results WHERE repository_id='$repo' AND strand_id='$strand'")" = 0
  printf 'approved synthetic\n' | cmp - "$root/facts.md"
  printf 'corrupt protected bytes\n' | cmp - "$path"
  printf 'REVIEW_TAMPER %s blocked before acceptance\n' "$kind"
done

# Direct commit without any preceding status/diff/freeze. The rule relaxation
# must emit the exact warning before the accepting request, bind the receipt
# and transfer the previously ignored bytes exactly once.
name=go-approval-direct-ignore
root="/client-fs/work/$name"
runuser -u dotfixture -- /opt/dot/bin/dot strand create --remote fixture --repository "$repo" --name "$name" --format json > "/fixture/$name-create.json"
strand=$(psql -X -U postgres -Atc "SELECT strand_id FROM dot.strands WHERE repository_id='$repo' AND name='$name'")
test -n "$strand"
runuser -u dotfixture -- /opt/dot/bin/dot checkout --remote fixture --repository "$repo" --strand "$strand" --workspace "$root" --format json > "/fixture/$name-checkout.json"
runuser -u dotfixture -- sh -c 'printf "scratch/\n" > "$1/.dotignore"; mkdir "$1/scratch"; printf "previously ignored\n" > "$1/scratch/customer.csv"' sh "$root"
editor commit -m 'ignore baseline' --format json > "/fixture/$name-r1.json"
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.contents WHERE repository_id='$repo' AND strand_id='$strand' AND bytes=convert_to(E'previously ignored\\n','UTF8')")" = 0
runuser -u dotfixture -- sh -c 'printf "other/\n" > "$1/.dotignore"' sh "$root"
editor commit -m 'direct relaxation' --format json > "/fixture/$name-r2.json" 2> "/fixture/$name-warning.json"
python3 - "/fixture/$name-r2.json" "/fixture/$name-warning.json" <<'PYTHON'
import json, sys
with open(sys.argv[1]) as f:
    receipt = json.load(f)
with open(sys.argv[2]) as f:
    warning = json.load(f)
assert receipt['authority_outcome'] == 'ACCEPTED' and receipt['local_state'] == 'READY'
assert receipt['accepted']['sequence'] == '2'
assert (warning['schema'], warning['command'], warning['event']) == ('dot-cli/1', 'commit', 'warning')
assert warning['reason'] == 'IGNORE_EXPANSION' and warning['paths'] == ['scratch/customer.csv']
assert warning['input_digest'] == receipt['accepted']['input_digest']
PYTHON
test "$(psql -X -U postgres -Atc "SELECT head_seq FROM dot.strands WHERE repository_id='$repo' AND strand_id='$strand'")" = 2
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.request_results WHERE repository_id='$repo' AND strand_id='$strand'")" = 2
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.contents WHERE repository_id='$repo' AND strand_id='$strand' AND bytes=convert_to(E'previously ignored\\n','UTF8')")" = 1
echo 'DIRECT_IGNORE_APPROVAL_WARNING complete'

# Before-command workspace option value can itself be a command name.
for alias in status diff log; do
  name="go-route-$alias"
  root="/client-fs/work/$alias"
  runuser -u dotfixture -- /opt/dot/bin/dot strand create --remote fixture --repository "$repo" --name "$name" --format json > "/fixture/$name-create.json"
  strand=$(psql -X -U postgres -Atc "SELECT strand_id FROM dot.strands WHERE repository_id='$repo' AND name='$name'")
  test -n "$strand"
  runuser -u dotfixture -- /opt/dot/bin/dot checkout --remote fixture --repository "$repo" --strand "$strand" --workspace "$root" --format json > "/fixture/$name-checkout.json"
  runuser -u dotfixture -- sh -c 'printf "real candidate\n" > "$1/facts.md"' sh "$root"
  (cd /client-fs/work; runuser -u dotfixture -- /opt/dot/bin/dot --workspace "$alias" freeze --format json) > "/fixture/$name-before.json"
  (cd /client-fs/work; runuser -u dotfixture -- /opt/dot/bin/dot freeze --workspace "$alias" --format json) > "/fixture/$name-after.json"
  python3 - "/fixture/$name-before.json" "/fixture/$name-after.json" <<'PYTHON'
import json, pathlib, sys
with open(sys.argv[1]) as f: a = json.load(f)
with open(sys.argv[2]) as f: b = json.load(f)
assert a['command'] == b['command'] == 'freeze' and a['status'] == b['status'] == 'OK'
assert a['data']['request_key'] != b['data']['request_key']
assert len(a['data']['asset_digest']) == len(b['data']['asset_digest']) == 64
assert (pathlib.Path(b['data']['validation_view']['candidate_path']) / 'facts.md').read_bytes() == b'real candidate\n'
PYTHON
  printf 'CLI_ROUTE_VALUE %s complete\n' "$alias"
done

# Complete path semantics reserve .dot only at the asset root, not below it.
name=go-nested-dot
root="/client-fs/work/$name"
runuser -u dotfixture -- /opt/dot/bin/dot strand create --remote fixture --repository "$repo" --name "$name" --format json > "/fixture/$name-create.json"
strand=$(psql -X -U postgres -Atc "SELECT strand_id FROM dot.strands WHERE repository_id='$repo' AND name='$name'")
test -n "$strand"
runuser -u dotfixture -- /opt/dot/bin/dot checkout --remote fixture --repository "$repo" --strand "$strand" --workspace "$root" --format json > "/fixture/$name-checkout.json"
runuser -u dotfixture -- sh -c 'mkdir -p "$1/sub" "$1/deep/.dot"; printf "nested file\n" > "$1/sub/.dot"; printf "nested directory\n" > "$1/deep/.dot/file"; printf "ordinary nested rule\n" > "$1/sub/.dotignore"; printf "invalid root\n" > "$1/.dot"' sh "$root"
rc=0
editor freeze --format json > "/fixture/$name-invalid.json" || rc=$?
test "$rc" = 7
runuser -u dotfixture -- rm "$root/.dot"
editor freeze --format json > "/fixture/$name-freeze.json"
python3 - "/fixture/$name-freeze.json" <<'PYTHON'
import json, pathlib, sys
with open(sys.argv[1]) as f: d = json.load(f)['data']
root = pathlib.Path(d['validation_view']['candidate_path'])
assert (root / 'sub/.dot').read_bytes() == b'nested file\n'
assert (root / 'deep/.dot/file').read_bytes() == b'nested directory\n'
assert (root / 'sub/.dotignore').read_bytes() == b'ordinary nested rule\n'
PYTHON
editor commit -m 'nested names' --format json > "/fixture/$name-r1.json"
grep -F '"sequence":"1"' "/fixture/$name-r1.json"
other="/client-fs/work/$name-other"
runuser -u dotfixture -- /opt/dot/bin/dot checkout --remote fixture --repository "$repo" --strand "$strand" --workspace "$other" --format json > "/fixture/$name-other.json"
printf 'nested file\n' | cmp - "$other/sub/.dot"
printf 'nested directory\n' | cmp - "$other/deep/.dot/file"
printf 'ordinary nested rule\n' | cmp - "$other/sub/.dotignore"
runuser -u dotfixture -- sh -c 'printf "updated\n" > "$1/deep/.dot/file"' sh "$root"
editor commit -m 'update nested' --format json > "/fixture/$name-r2.json"
(cd "$other"; runuser -u dotfixture -- /opt/dot/bin/dot update --format json) > "/fixture/$name-update.json"
grep -F '"sequence":"2"' "/fixture/$name-update.json"
printf 'updated\n' | cmp - "$other/deep/.dot/file"
test "$(psql -X -U postgres -Atc "SELECT head_seq FROM dot.strands WHERE repository_id='$repo' AND strand_id='$strand'")" = 2
echo 'NESTED_DOT_PATHS complete'
