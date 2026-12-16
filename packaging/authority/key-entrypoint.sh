#!/bin/sh
# Only the optional key variant uses this root-local startup preflight.
# It never initializes storage, changes permissions, or prevents a valid
# B/Principal lane from starting when ordinary-key eligibility fails.
set -eu
ready=/run/dot-key-helper-ready
audit=/var/log/dot
[ "$#" -eq 0 ] && [ "$(id -u)" -eq 0 ] || exit 3
rm -f "$ready"
if [ -d "$audit" ] && [ ! -L "$audit" ] &&
   [ -f "$audit/arm-key-audit.jsonl" ] && [ ! -L "$audit/arm-key-audit.jsonl" ] &&
   [ "$(stat -c '%u:%g:%a' "$audit")" = 0:0:700 ] &&
   [ "$(stat -c '%u:%g:%a:%h' "$audit/arm-key-audit.jsonl")" = 0:0:600:1 ] &&
   visudo -cq; then
  # Read mount metadata only. Mount point is fixed and contains no escapes.
  # A regular container layer or tmpfs, or an independently bound file,
  # cannot produce this single persistent directory selection.
  if mount=$(awk '
    $5=="/var/log/dot/arm-key-audit.jsonl" { nested=1 }
    $5=="/var/log/dot" {
      for(i=7;i<NF;i++) if($i=="-") {
        if($(i+1)=="ext4" && $6 ~ /(^|,)rw(,|$)/) { count++; id=$1 }
        break
      }
    }
    END {if(count==1 && !nested) print id; else exit 1}
  ' /proc/self/mountinfo); then
    pending=$(mktemp /run/.dot-key-helper-ready.XXXXXX)
    printf '%s %s\n' "$mount" "$(stat -c '%d %i' "$audit")" >"$pending"
    chmod 0644 "$pending"
    mv "$pending" "$ready"
  fi
fi
exec /opt/dot/bin/authority-entrypoint
