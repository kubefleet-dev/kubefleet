# Wire selected-resource authorization

**Date**: December 16, 2026
**Task**: Enforce the selected-resource authorizers added for placements and overrides.

## Plan

- [x] Construct and inject the placement and override authorizers into all four validating webhooks.
- [x] Grant the hub-agent permission to create SubjectAccessReviews.
- [x] Add end-to-end coverage for allowed and denied selected-resource access.
- [x] Document the authorization behavior change.
- [x] Run focused tests, chart validation, and repository quality checks.

## Decisions

- Enforcement is always on; do not add a temporary disable flag.
- Ship authorizer wiring, SAR RBAC, tests, and documentation together.

## Status

Plan approved by the user. `make reviewable`, targeted Go tests, E2E package
compilation, `helm lint`, and rendered-chart inspection passed. The E2E scenario
was added but not run against a live test cluster.
