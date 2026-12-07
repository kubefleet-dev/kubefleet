# Update run validation refactor

## Approved scope

Behavior-preserving bottom layer: separate initialization recording from resume
checks, isolate binding enumeration and stage membership checks from progression.
Keep live member-cluster stage recomputation, eligibility, error text and retry
classification unchanged. No late-join, skip, identity, or departure behavior.

## Plan

1. Start from verified upstream revision c211c871f5267a412fa071bf5a281edb3e413aa2.
2. Refactor the shared v1beta1 updaterun helpers without changing validation order.
3. Characterize policy/count invalidation, binding states, and stage progression.
4. Run focused Go tests and repository quality checks where available.
5. Commit only this layer; create a PR only when its configured base excludes
   unrelated upstream synchronization changes.

The coordinating session relayed approval before implementation.

## Progress

- Fast-forwarded the clean worktree to the approved upstream revision.
- Fast-forwarded the fork's remote main non-force from 99653bd6 to c211c871
  after verifying ancestry and the live reference; verified the result afterward.
  The main checkout was not touched.
- Moved apply-strategy recording into initialization. Resume compares the current
  placement directly without rewriting recorded status.
- Isolated policy snapshot/count comparisons, binding enumeration, and ordered
  stage membership checks. Kept validation order and live stage recomputation.
- Added resume characterization for both cluster- and namespace-scoped runs,
  including policy/count invalidation, binding states, stage progression,
  membership errors, live labels, and run-status immutability.
- Passed `go test ./pkg/controllers/updaterun -run 'TestValidate' -count=1 -timeout=10m`
  and `go vet ./pkg/controllers/updaterun` on Windows.
- Passed `go test -race ./pkg/controllers/updaterun -run "^Test[^A]" -count=1 -timeout=15m`
  in WSL.
- Installed missing envtest assets using the repository's setup-envtest version
  and Kubernetes 1.33.0. Passed
  `go test -race ./pkg/controllers/updaterun -run TestAPIs -ginkgo.focus="validation|initialization" -timeout=20m`
  in WSL with `KUBEBUILDER_ASSETS` set to those assets.
- Native Windows `make reviewable` was unavailable. The initial WSL attempt
  encountered CRLF in the installer shebang. Passed the full quality gate in WSL
  using `make reviewable SHELL=bash GO_INSTALL='bash <(tr -d "\r" < hack/go-install.sh)'`
  without modifying repository scripts. Restored incidental formatter changes
  to generated import aliases; no API or dependency changes remain.
- PR creation is explicitly on hold at the user's request.
