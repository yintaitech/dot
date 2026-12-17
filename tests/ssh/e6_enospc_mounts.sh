#!/bin/bash
# Host-side setup ONLY for a disposable GitHub-hosted Linux worker.
# Build separate 128 MiB loop devices; never mount or fill the host filesystem.
set -euo pipefail
test "${GITHUB_ACTIONS:-}" = true
test "${RUNNER_ENVIRONMENT:-}" = github-hosted
test "$(uname -s)" = Linux
test "$#" = 2
action=$1
root=$(realpath -e -- "$2")
temp=$(realpath -e -- "${RUNNER_TEMP:?}")
test "$(dirname -- "$root")" = "$temp"
[[ "$(basename -- "$root")" =~ ^dot-e6-enospc\.[A-Za-z0-9]+$ ]]
test ! -L "$2"
test -d "$root"
test "$(stat -c '%u:%a' -- "$root")" = "$(id -u):700"

cleanup() {
  local case_name mount image
  for case_name in blocks inodes; do
    mount="$root/$case_name"
    image="$mount.ext4"
    test ! -L "$mount" && test ! -L "$image" || return 1
    if mountpoint -q -- "$mount"; then
      local src
      src=$(findmnt --mountpoint "$mount" -n -o SOURCE)
      [[ "$src" =~ ^/dev/loop[0-9]+$ ]] || return 1
      test "$(sudo -n losetup --noheadings --output BACK-FILE "$src")" = "$image" || return 1
      sudo -n umount -- "$mount" || return 1
    fi
    if [ -e "$image" ]; then
      test -f "$image" || return 1
      # Refuse removal if any loop mapping still references this file.
      local refs
      for _ in $(seq 1 30); do
        refs=$(sudo -n losetup -j "$image") || return 1
        test -n "$refs" || break
        sleep 0.1
      done
      test -z "$refs" || return 1
      rm -- "$image" || return 1
    fi
    if [ -d "$mount" ]; then rmdir -- "$mount" || return 1; fi
  done
  rmdir -- "$root"
}

case "$action" in
prepare)
  test -z "$(ls -A -- "$root")"
  trap 'if ! cleanup; then echo "E6_ENOSPC_CLEANUP_FAILED" >&2; fi' ERR
  for case_name in blocks inodes; do
    inode_limit=2048
    if [ "$case_name" = inodes ]; then inode_limit=512; fi
    (
      set -o noclobber
      : > "$root/$case_name.ext4"
    )
    truncate -s 134217728 -- "$root/$case_name.ext4"
    # Disable reserve allocation for this small artificial filesystem;
    # leave ordinary users, not the host root, to trigger ENOSPC.
    mkfs.ext4 -q -F -m 0 -N "$inode_limit" "$root/$case_name.ext4"
    mkdir -m 700 -- "$root/$case_name"
    sudo -n mount -o loop,nodev,nosuid,noexec,nodiscard -- "$root/$case_name.ext4" "$root/$case_name"
    test "$(findmnt --mountpoint "$root/$case_name" -n -o FSTYPE)" = ext4
  done
  trap - ERR
  ;;
cleanup)
  cleanup
  ;;
*)
  exit 2
  ;;
esac
