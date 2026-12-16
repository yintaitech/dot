# E5.3D local durability source audit

Source baseline: `059bdbd`, current Repo-Local implementation. This is an
ordering audit, not a new executed recovery test or a formal Must verdict.

## Publication ordering

| Path | Source-verified ordering and recovery boundary |
|---|---|
| Selected workspace state | [ReplaceRecord](../../internal/workspace/record_linux.go#L135-L198) writes a complete exclusive temporary record, syncs its file, renames it over `state`, then fsyncs the containing directory. A post-rename error is an uncertain publication, not clean rollback. Read-back/reconciliation stays under the workspace lock. |
| Commit before send | [Coordinator](../../internal/workspace/commit_coordinator_linux.go#L105-L164) matches authenticated session identity then calls [prepareGuardedPending](../../internal/workspace/pending_linux.go#L215-L388) before returning upload bytes. Base and frozen candidate are revalidated; exact pending descriptor, optional metadata and record are written through the synced-file helper; request directory and pending parent are synced before durable PENDING selection. Reopen uses the original request for recovery, not a fresh Commit or implicit resend. |
| Commit result and cleanup | [Terminal binding/publication](../../internal/workspace/commit_finalization_linux.go#L159-L258) records the exact verified observation and selects TERMINAL_FINALIZING. [Finalization](../../internal/workspace/commit_finalization_linux.go#L365-L459) compares exact accepted snapshot to candidate, builds and syncs the new generation and parent, then publishes READY with cleanup disposition; rejected work keeps its frozen package and original base. [Cleanup](../../internal/workspace/commit_cleanup_linux.go#L82-L167) reclaims only validated retired objects, syncs affected directories, and only then clears the cleanup bit durably. The accepted snapshot is not copied over later live editor work. |
| Add and registry | [Reservation](../../internal/workspace/localrepo_ops_linux.go#L131-L190) atomically inserts workspace and exact Add intent in SQLite before any remote Add. [Receipt and publication](../../internal/workspace/localrepo_ops_linux.go#L262-L381) retains intent on diagnostic/uncertain send, stores the verified terminal under a new SQLite transaction, binds exact Genesis and publishes workspace READY before registration. Durable REJECTED receipt allows retiring only an empty validated intent slot; its parent is synced before SQL deletion. SQLite opens WAL with `synchronous=FULL` verified in [RepoDB](../../internal/registrydb/repo.go#L25-L95), and relies on its VFS and filesystem for actual WAL flush and namespace persistence. |
| Update | [Begin](../../internal/workspace/update_txn_linux.go#L246-L429) syncs complete target generation, staged verified intent and directories before selecting UPDATING. [Action/resume](../../internal/workspace/update_txn_linux.go#L508-L703) performs a checked transition, syncs stage and affected live parent before publishing the next cursor. Recovery admits exact pre-action or next post-action tree, not an arbitrary mixture. Full final tree and scan are verified before selecting READY with the cleanup record. [Cleanup](../../internal/workspace/update_cleanup_linux.go#L194-L258) syncs deletions/directories before clearing selection's cleanup record. |
| Clone/Init and READY | [Private finish](../../internal/workspace/localrepo_init_linux.go#L99-L160) verifies members, binds the same publish seal into files and SQLite, checkpoints/closes the DB, fsyncs registry SQLite and workspace/lock/.dot/root directories. [Publication](../../internal/workspace/localrepo_init_linux.go#L370-L438) syncs the parent, checks fresh authority admission, no-replace renames the private clone, and syncs target parent before READY. Init moves only .dot into the checked existing target and syncs both rename directories and the parent after pruning its private directory. [READY](../../internal/workspace/localrepo_linux.go#L204-L256) writes/syncs a seal-bound temp marker, no-replace renames it and syncs .dot after rechecking matching seal. [Confirmation](../../internal/workspace/localrepo_init_linux.go#L441-L515) checks exact instance and seal; incomplete publication requires matching inventory and new admission. Ambiguous publication does not remove a possibly published target. |

## Evidence and open limits

- `TestRecordBoundaryErrors` and `TestRecordBoundaryProcessCrash` exercise
  record-write/sync/rename boundaries; `TestCommitPublicationCrashSequence`
  targets Commit state and cleanup process-crash windows.
  `TestUpdateEveryActionCrashBeforeCursor` covers action/cursor separation.
  These are process failures or injected errors, not loss of the kernel
  page cache or storage controller cache.
- E5.3B actual same-PG restart, original receipt, Pending, barrier and
  Add replay are logical continuity evidence. Neither a clean PostgreSQL
  restart nor isolated lost SSH acknowledgment exercises host power loss.
- The prior [hosted calibration](Repo-Local-calibration.md) mounted ext4
  with `nobarrier,data=writeback,commit=30` among other options. Its
  measurements are not power-loss evidence. The application does not make
  a lying flush implementation durable by checking successful returns.
- Scope boundary to verify separately: an already existing live workspace
  is an input to Add. Reservation checks and records its device/inode but
  does not establish persistence of the caller's newly created workspace
  name in the repository parent, or promise persistence of unsynced editor
  changes. Use a durably created fixture root for testing Add-intent
  survival; a distinct fresh-root cut must distinguish a lost caller
  directory entry from a lost durable intent or duplicate remote Add.
- Source ordering does not prove across a real cache-loss reboot that (1)
  acknowledged SQLite WAL survives the specific filesystem/VFS stack,
  (2) selected markers never outlive their referenced files, or (3) all
  post-rename/directory-sync crash combinations preserve the old or new
  state. Record W04/I02 physical durability as **NOT_RUN / PARTIAL**.
  The actual 3,000-operation longitudinal gate remains separate and pending.

## Minimal proposed test (not authorized or run here)

Use a disposable isolated Linux VM and a traceable temporary ext4 disk with
barriers/flush enabled, normal journal ordering, and a disk/cache configuration
that propagates FLUSH/FUA. Preserve mount options, VM disk/cache settings, PG
`fsync`/`synchronous_commit` for the separate Authority, and the exact tested
source. Define persisted state using a flush-aware, isolated virtual block
fixture that discards only the unflushed suffix, or an independently approved
equivalent power-cut harness. A normal container stop or killing only the
guest process is not a substitute, and a virtual result qualifies only the
stated virtual stack, not hardware fleets or managed HA.

Use one small synthetic Strand and immutable remote oracle. Start with cuts
before and after each key durability acknowledgment: Add intent WAL commit
and terminal replay, Commit Pending selection before send and READY before
cleanup, one Update action before cursor sync, Clone rename before parent
sync and READY before/after .dot sync. Reopen without a new request identity.
Assert no acknowledged publication has missing bytes, original key is exact,
accepted remote receipt never duplicates, update never accepts a mixed tree,
and a lost/incomplete clone marker never appears as successful READY.
Repeat one cut during recovery to verify resumability. Keep the Authority
alive while exercising client crash cuts; any Authority/device test is a
separate scope. Never target production, a real user's disk, or the cancelled
capacity trial. Independent review must either accept this scoped evidence
or leave the physical boundary open explicitly.
