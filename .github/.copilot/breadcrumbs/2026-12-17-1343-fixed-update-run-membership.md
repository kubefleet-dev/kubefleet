# Fixed staged update run membership

## Approved scope

Second of four sequential changes, based on upstream `main` at
`91b1d22b65aca9e6da4f7e3285c9b42461a4c709` after #1111. Apply to both
placement v1beta1 run scopes. Use the captured names and order, keep stage
gates and concurrency, and record a terminal skip only before dispatch.
Keep the deletion target set fixed; defer deletion fencing and active
update draining to their own changes.

## Plan

1. Separate policy freshness and captured-stage validation from initialization
   scheduling requirements. Resolve only bindings relevant to the saved plan.
2. Check authoritative membership before dispatch, without moving targets
   between stages or interfering with a recorded in-flight update.
3. Update both-scope tests and cover the #1111 review follow-up with competing
   stage errors, separately from tolerated live membership drift.
4. Run focused tests and repository quality checks before opening the PR.

## Progress

- Verified and fast-forwarded the clean worktree to upstream `main`. The main
  checkout was not touched.
- Resume validates the captured stages in order and reads current placement and
  binding state without requiring a fully scheduled policy. It does not add
  targets or recompute stage membership.
- A fresh membership read before dispatch can record `Skipped` with
  `MemberClusterDeparted` or `StageSelectorMismatch`. An observed skip is
  terminal; a same-name recreation before an observed departure may still be
  eligible. In-flight updates and captured deletions retain their existing
  execution behavior.
- Added the two-stage validation precedence case from #1111 and separate
  coverage for tolerated membership drift. Both E2E scopes use the same
  departure, late-join, approval, and stop/resume scenario.
- Passed the updaterun unit tests and all 137 integration specs with race
  detection using Kubernetes 1.34.1 envtest assets.
- Passed `make reviewable` in WSL with the installer run through a CRLF
  filter. The E2E package compiled and the two new specs were discovered
  in a dry run; they were not executed against live Kind clusters.
