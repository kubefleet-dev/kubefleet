# Restrict stable Work writes to the hub agent

## Approved scope

Protect `works.placement.kubernetes-fleet.io` in both served versions without depending on kubefleet-dev/kubefleet#1107. Leave scope records, migration, experimental Work, and member-side manifest validation out of this change.

## Plan

- Register a fail-closed validating webhook for Work create and update, independent of the optional guardrail. Match the configured hub writer by exact authenticated username.
- Keep `works/status` separate. Allow only the assigned member to add or remove its existing cleanup finalizer without changing other stored fields. Limit its Work RBAC to the verbs the agent uses.
- Keep webhook configuration reconciliation in place so it cannot temporarily remove admission protection. Verify both API versions, distinct writers, finalizer and status updates, and failure when the webhook is unavailable.

## Verification

- Envtest verified hub writes, non-hub denial, cleanup-only updates, missing-member denial, status isolation, certificate bundle preservation, and fail-closed admission.
- Focused RBAC and configuration tests, `make reviewable`, and Helm lint passed. Hub and E2E test code compiled; the full Kind suite was not run.
- Helm renders the hub Deployment's service account as the writer, and E2E setup provisions separate member service accounts and credentials.

## Approved revision

- Install fail-closed admission policy and binding at hub startup regardless of the optional policy-manager setting. Cover stable Work and both scopes of resource bindings and snapshots; keep experimental APIs out of scope.
- Restrict the Work webhook to cleanup-finalizer changes. Install the baseline policy first, then the webhook configuration, then enable the exception. Keep the exception disabled when webhooks are off.
- Verify admission denials using identities with sufficient RBAC, including writes during a Work webhook outage.

## Revision verification

- Envtest covers both Work versions and all served versions of the four binding and snapshot APIs, including binding and snapshot status, collection deletion, and the narrow garbage collection exception.
- `make reviewable` and Helm lint passed. The full Kind E2E suite was not run.
