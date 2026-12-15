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
test "$(psql -X -U postgres -Atc "SELECT head_seq FROM dot.strands WHERE repository_id='$repo' AND strand_id='$strand'")" = 2
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.request_results WHERE repository_id='$repo' AND strand_id='$strand'")" = 2
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.contents WHERE repository_id='$repo' AND strand_id='$strand' AND bytes=convert_to(E'approved synthetic\\n','UTF8')")" = 1
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.contents WHERE repository_id='$repo' AND strand_id='$strand' AND bytes=convert_to(E'post-freeze edit\\n','UTF8')")" = 0
rev=$(cat "$evidence/accepted.json")
runuser -u dotfixture -- /opt/dot/bin/dot checkout --remote fixture --repository "$repo" --strand "$strand" --revision "$rev" --workspace /client-fs/work/go-approval-pin --format json > /fixture/go-approval-pin.json
printf 'approved synthetic\n' | cmp - /client-fs/work/go-approval-pin/scratch/customer.csv
printf 'post-freeze edit\n' | cmp - "$root/scratch/customer.csv"
echo 'GO_CALLER_SQL_ORACLE complete'
