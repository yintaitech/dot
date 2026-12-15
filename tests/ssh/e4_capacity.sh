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
root=/client-fs/work/e4-exact-entries
cli(){ runuser -u dotfixture -- /opt/dot/bin/dot --format json "$@"; }
cli checkout --remote fixture --repository 00000000-0000-4000-8000-000000000001 --strand "$scope" --revision "$pin" --workspace "$root" | tee /fixture/e4-capacity/checkout.json
test "$(find "$root" -mindepth 1 | wc -l)" = 100000
test "$(find "$root" -type f | wc -l)" = 8334
test -z "$(find "$root" -type f ! -empty -print -quit)"
for command in status diff freeze; do cli --workspace "$root" "$command" | tee "/fixture/e4-capacity/$command.json"; done
# Original pin isn't current after shrink/regrow. Validate status/diff/freeze
# there; no-op commit must exercise current legal state, not an old base.
cli --workspace "$root" update | tee /fixture/e4-capacity/update.json
# Extra local preserved empty dirs may legitimately cause an explicit limit
# on update; failure is recorded, never deleted to make the case pass.
cli --workspace "$root" commit | tee /fixture/e4-capacity/noop.json
printf 'E4_CAPACITY complete exact_entries=100000 assets=8334\n'
