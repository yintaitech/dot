# Restore-01: guarded local Strand discard (design candidate)

`dot restore DIRECTORY --expect-base REVISION_ID` explicitly discards a
quiesced local Run's unsubmitted effective changes to one enrolled Strand.
Inside a Strand the directory may be omitted; at Repository root it is
required. There is no force, bulk, arbitrary target, remote call, mutation of
Authority state, or new Revision. Harness records `status --format json` → `data.base_revision_id` after
successful update and before opening the Run. It never substitutes a fresh
Base read during cleanup. It serializes Runs and quiesces
editors before restore. The expected Base is not a Run identity: two Runs may
share a Base. A caller must archive a candidate separately if it needs it.

## Admission and result

- Resolve exactly one Repo-local registered Strand without loading a network
  profile. Acquire its existing exclusive record lock and verify scope,
  registry anchor, workspace identity and current physical handles. Verify
  the expected UUID against the selected Base, and reconstruct the protected
  Base manifest and bytes using current validation.
- Reject wrong Base without workspace mutation; reject unknown/Pending,
  accepted-finalization work, incomplete add/checkout/update, unsafe paths,
  or unfinished unrelated cleanup. A genuinely unknown Commit needs original
  Result/Resolve; local restore is not a remote nonacceptance barrier.
- Clean, no Freeze returns success without rewriting state. An unsubmitted
  valid Freeze is retired atomically with restore selection/finalization,
  without promoting it or rewriting accepted outcome. Preserve Base
  generation, known head, latest accepted disposition, and ignore carry and
  deferred context. Complete success means the intended business tree is
  clean against the verified original Base.
- Machine result reports exact Base, Strand, status and READY only after
  durable cleanup. Malformed, duplicate, or missing expected UUID is invalid input;
  valid mismatched Base is a conflict; unsafe/interrupted restore requires
  local recovery. Retry uses the same command and expected Base, not a
  freshly read expectation.

## Why not call Update?

Normal update requires a clean current tree and derives an initial inventory
from the protected Base. Its recovery validates that exact assumption; its
READY transition replaces the selected Base generation and clears deferred
ignore state. A dirty restore cannot use that path unchanged. Reuse the
bounded verified inventory, no-follow paths, staging, action executor and
cursor discipline, but distinguish a restore intent and cleanup from Update.
An ordinary Update must not resume or supersede a restore.

## Destructive plan and interruption

Record exact source inventory including retained nodes; bind plan to workspace,
scope, original Base and Freeze reference. Restore changed tracked files from
verified Base, recreate deleted tracked files, and remove only untracked
regular files that are effective additions and not retained by current,
Base or deferred ignore/carry semantics. Do not delete unrelated empty
directories; do not adopt an ignored file or remove a directory obstruction
with unrelated children. Reject unsafe paths, special files, hard links,
invalid ignore rules or collisions. If restoring the saved ignore bytes
would expose preserved files as dirty, reject the plan without touching files
rather than implicitly deleting those files. Validate exact projected
cleanliness before publication. Empty added directory shells may remain.

Publish the bounded protected journal and cursor durably before any live
mutation. The plan captures exact prior file contents and persistent
directory identity and carries proof of each permissible after-image. Verify
the entire recorded tree on resume; only an exact prefix, or a verified one
action ahead of cursor, may proceed. Reject later unrelated edits; do not
rescan to make a new destructive plan. Reuse existing no-replace, per-action
checks and fsync boundaries. Atomically publish READY with original Base and
bounded, identity-selected protected-journal/Freeze cleanup. No arbitrary
live cleanup or unverified protected deletion. The private BUILDING stage uses a fsynced bounded draft followed by a
no-replace final intent rename. Under the exclusive Strand lock, a
selected READY state with no final intent can reclaim only the verified
private draft and empty staged directories. Cleanup is restartable; unknown
content blocks. A complete but unselected intent is verified against the
exact saved workspace/preimage and reselected; selected MATERIALIZING uses
the original cursor; selected READY cleanup never reapplies actions. Regular
Update, Freeze, Commit and local pending recovery refuse an outstanding
restore stage. Detached Authority result/resolve does not share local state.

## Gate

Use synthetic Linux/ext4 workspaces only. Cover modified, added, deleted,
tracked and ignored files, ignore-file change and retained-exposure refusal,
path collisions and replaced identities, clean/idempotent calls, wrong Base
and wrong Strand, Freeze retirement, Pending/unfinished Update rejection,
and restart cuts before selection, after live action/before cursor, and
after READY/before artifact cleanup. Check no remote session and unchanged
authoritative rows on integrated CLI. Test unexpected later edits do not
trigger blind retry. No user worktree is a test fixture.
