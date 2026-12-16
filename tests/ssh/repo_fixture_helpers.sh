#!/bin/bash
# Test-only helpers. Real public CLI, never write Authority history directly.
fixture_run() { runuser -u dotfixture -- /opt/dot/bin/dot "$@"; }
fixture_clone() {
  fixture_run clone dotfixture@127.0.0.1:fixture/operator-bootstrap-fixture.dot "$1" --format json
}
fixture_add() {
  local instance=$1 name=$2
  fixture_clone "$instance" >/dev/null
  install -d -m 0700 -o "$(id -u dotfixture)" -g "$(id -g dotfixture)" "$instance/$name"
  (cd "$instance"; fixture_run add "$name" --format json)
}
fixture_checkout() {
  local instance=$1 name=$2
  shift 2
  if ! test -d "$instance/.dot";then fixture_clone "$instance" >/dev/null;fi
  (cd "$instance"; fixture_run checkout "$name" "$@" --format json)
}
