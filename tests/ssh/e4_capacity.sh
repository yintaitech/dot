#!/bin/bash
# Dedicated isolated full boundary fixture, not ordinary CI.
set -euo pipefail
test "${DOT_E3_SSH_FIXTURE:-}" = 1
test "${DOT_E4_PROFILE:-}" = capacity
mkdir -m 700 /fixture/e4-capacity
DOT_E4_CAPACITY=1 /fixture/store.test -test.v -test.run '^TestPostgresE4ManifestEntryBoundary$' | tee /fixture/e4-capacity/authority.log
line=$(grep 'E4_ENTRY_BOUNDARY exact=100000 assets=8334 excess=REJECT' /fixture/e4-capacity/authority.log)
scope=$(sed -n 's/.*scope=\([0-9a-f-]*\) pin=.*/\1/p' <<< "$line")
pin=$(sed -n 's/.*pin=\([0-9a-f-]*\).*/\1/p' <<< "$line")
[[ $scope =~ ^[0-9a-f-]{36}$ && $pin =~ ^[0-9a-f-]{36}$ ]]
# The final accepted state still has exactly 100,000 entries. Test current
# no-change commit against that legal head rather than the earlier pin.
final_pin=$(sed -n 's/.*final_pin=\([0-9a-f-]*\).*/\1/p' /fixture/e4-capacity/authority.log)
[[ $final_pin =~ ^[0-9a-f-]{36}$ ]]
root=/client-fs/work/e4-exact-entries
cli(){ runuser -u dotfixture -- /opt/dot/bin/dot --format json "$@"; }
cli checkout --remote fixture --repository 00000000-0000-4000-8000-000000000001 --strand "$scope" --revision "$final_pin" --workspace "$root" | tee /fixture/e4-capacity/checkout.json
test "$(find "$root" -mindepth 1 | wc -l)" = 100000
test "$(find "$root" -type f | wc -l)" = 8334
test -z "$(find "$root" -type f ! -empty -print -quit)"
for command in status diff freeze; do cli --workspace "$root" "$command" | tee "/fixture/e4-capacity/$command.json"; done
cli --workspace "$root" commit | tee /fixture/e4-capacity/noop.json
# Actual physical untracked extra entry must not disappear to satisfy scan.
runuser -u dotfixture -- sh -c 'printf sentinel > "$1/extra-physical"' sh "$root"
rc=0; cli --workspace "$root" status > /fixture/e4-capacity/physical-excess.json || rc=$?
test "$rc" = 8; grep -F 'LIMIT_EXCEEDED' /fixture/e4-capacity/physical-excess.json
printf sentinel | cmp - "$root/extra-physical"
test "$(find "$root" -mindepth 1 | wc -l)" = 100001
# Remove only the fixture-created extra path, never any user/ignored content.
runuser -u dotfixture -- rm "$root/extra-physical"
cli --workspace "$root" status > /fixture/e4-capacity/status-after-excess.json
printf 'E4_CAPACITY complete exact_entries=100000 assets=8334 physical_excess=REJECT\n'
