# Override snapshot rotation gap

## Approved scope

Detect gaps per matching live override in the shared snapshot lookup. Retry
rollout and staged update initialization for this gap, while allowing intentional
override removal. Reuse existing placement and resource matching.

## Progress

- Confirmed the rollout regression fails on `cncf/main` and committed it as
  `4a968bfe`. The user approved the per-override detection plan.
- Added per-owner snapshot gap detection and made staged update initialization
  retry the same error. Deleting overrides do not block reconciliation.
- The new regression and existing override rollout integration tests passed.
  Unit tests in the three affected packages passed. The added cached reads were
  not benchmarked.
