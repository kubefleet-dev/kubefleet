# Restrict stable Work writes to the hub agent

## Approved generator refactor

Register placement write protection in the normal policy manager lifecycle. The built-in defaults allow the existing admin groups but do not allowlist any usernames. Deployments using a non-admin hub identity must configure its exact username in the policy file. Preserve the existing cleanup exceptions and cover configuration wiring in envtest and the Kind fixture.

Implemented as `protectPlacementInternals` with `WhitelistedUsernames`; removed the standalone installer and its special labels and ownership. Envtest verified default denial of the hub service account, authorization after loading its username from YAML, and cleanup when the generator is omitted. Race tests, `make reviewable`, and Helm lint/render passed. The full Kind E2E suite was not run locally.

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

## Approved permission scope

- Opt in through the existing admission policy manager flag and reuse its existing policy and binding permissions. Leave the flag off by default upstream and retain the original guardrail when it is off.
- Restore leader-only delete-and-recreate of webhook configurations without granting new RBAC permissions. On first install, enable the cleanup exception only after the Work webhook is registered. A temporary gap in finalizer identity verification during replacement is accepted; the installed policy still protects spec writes.
- Managed Fleet deployment wiring is a separate rollout step.

## Permission-scope verification

- Focused race tests and envtest verify webhook selection in both flag modes, the legacy guardrail, and admission behavior after webhook replacement.
- `make reviewable` and both Helm lint modes passed. The hub-agent RBAC template matches the PR base exactly.

## Dropped the Work finalizer webhook

- Member RBAC already limits each member agent to its own `fleet-member-*` namespace, so the webhook's
  assigned-member check only guarded against other callers with update access to Work in that namespace.
  Those callers can only toggle the cleanup finalizer, so the residual risk is orphaned member resources or a
  stalled deletion, not changed manifests.
- Removed `pkg/webhook/work` and reverted `pkg/webhook/webhook.go`, `SetupWebhook`, and the `uservalidation.go` export.
- The policy now always allows updates in member namespaces that only add or remove `WorkFinalizer`.
  Other finalizers, spec, labels, annotations, and owner references must stay unchanged.
- Moved the envtest regression to `pkg/admissionpolicymanager/placementwrites_integration_test.go`.
