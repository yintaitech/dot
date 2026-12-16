# E5.3C reference scenario comparison (candidate)

The independently implemented Python caller invokes the same public CLI, using
ordinary files, for all three synthetic scenarios. It imports no Dot package.
The privileged SQL observer is test-only and does not drive acceptance.
The added checks run in the existing short fixture, not in Longitudinal.

| Scenario | Caller-owned rule and declined candidate | Common Dot contract |
|---|---|---|
| S1 application state | Only the synthetic step 2 transition is permitted; step 99 is declined without calling Dot. | The explicitly approved identical bytes are accepted in an isolated positive control; exact pinned checkout reproduces them, and the sibling Strand's head remains unchanged. |
| S2 evolving memory | Seller responsibility remains open without completion evidence; a candidate that marks it closed is declined. | Existing exact historical references, unchanged asset identity, independent stale rejection and logical deletion still apply. No special memory object. |
| S3 knowledge collection | The dataset item must match its catalogue key; item 999 in dataset-001 is declined. | Existing 200 mixed ordinary assets, one-asset update, exact old/new views and exact bytes still apply. No special dataset storage. |

Repository and Strand bind scope; Asset and Asset Version identify content and
its evolution; Transaction accepts an approved change set and Revision fixes
the resulting view. These six concepts, SSH and normal CLI operations are the
same for all three applications. Transition rules, closure evidence and catalogue
keys only appear in caller code and ordinary candidate files. The denial oracle
checks no CLI invocation, unchanged local bytes, unchanged heads and exact
scoped rows including all request outcomes; it does not model external effects
or claim cross-Strand atomicity. The S1 positive control deliberately bypasses
the example caller policy only through the existing explicitly approved path,
not by weakening Dot checks.

This is a fixture-level architecture comparison, not consumer deployment or
complete S1–S3 approval. The original SUBSET markers remain unchanged. The
new CALLER_REJECT and OPAQUE_CONTROL markers require actual Foundation log
evidence; separate concurrency, authorization and recovery cases still require
their own attributable evidence.
