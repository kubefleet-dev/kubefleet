/*
Copyright 2026 The KubeFleet Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Package placementpolicy implements the FEP-0001 placement policy controller, which reconciles
// the PlacementPolicy and ClusterPlacementPolicy API objects (placement.kubefleet.dev API group):
// it resolves cluster selectors against the current member cluster inventory and reports
// scheduling status on the policy objects.
package placementpolicy

import (
	"context"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/events"
	"k8s.io/client-go/util/workqueue"
	"k8s.io/klog/v2"
	"k8s.io/utils/clock"
	runtime "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	clusterv1beta1 "github.com/kubefleet-dev/kubefleet/apis/cluster/v1beta1"
	kfclusterv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/cluster/v1alpha1"
	kfplacementv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/placement/v1alpha1"
	"github.com/kubefleet-dev/kubefleet/pkg/scheduler/clustereligibilitychecker"
	"github.com/kubefleet-dev/kubefleet/pkg/utils"
	kferrors "github.com/kubefleet-dev/kubefleet/pkg/utils/errors"
	"github.com/kubefleet-dev/kubefleet/pkg/v1/utils/bindingmanager"
	"github.com/kubefleet-dev/kubefleet/pkg/v1/utils/sourcequeue"
)

const (
	// unfulfilledRequeueAfter is the wait before re-evaluating a policy that has not reached
	// all of its desired cluster counts; it backstops cluster eligibility transitions that do
	// not surface as watch events (e.g., a member agent heartbeat going stale).
	unfulfilledRequeueAfter = 2 * time.Minute
	// fulfilledRequeueAfter is the wait before re-evaluating a fulfilled policy, for the same
	// backstop reason: a cluster that silently stops heartbeating emits no event, yet it must
	// eventually stop counting toward fulfillment. Set to half the eligibility checker's
	// 5-minute heartbeat timeout so the worst-case detection latency stays near the timeout
	// itself (timeout + one requeue period, ~7.5 minutes) instead of doubling it.
	fulfilledRequeueAfter = 150 * time.Second
	// bindingManagerRetryBase and bindingManagerRetryMax bound the exponential backoff before
	// retrying a binding change that found the policy's binding manager role held by another
	// process (e.g., a rollout in progress). The FEP has contenders back off and retry rather
	// than wait on the role; the backoff keeps a long rollout from being polled at a fixed pace.
	bindingManagerRetryBase = 5 * time.Second
	bindingManagerRetryMax  = 5 * time.Minute

	// EventReasonClaimNotIssued is recorded, as a warning, when a selector wants a cluster claim
	// that cannot be issued because the policy resolves to no cluster provider class. The note
	// says why.
	EventReasonClaimNotIssued = "ClusterClaimNotIssued"
	// EventReasonClaimExpired is recorded, as a warning, when the controller expires one of the
	// policy's cluster claims; the note names the claim and the reason.
	EventReasonClaimExpired = "ClusterClaimExpired"
	// EventReasonClaimHeld is recorded, as a warning, on every reconcile that finds one of the
	// policy's cluster claims terminal -- failed, expired, or denied -- and held as the record;
	// the note names the claim and why.
	EventReasonClaimHeld = "ClusterClaimHeld"

	// defaultMaxConcurrentClaims is the fleet-wide number of cluster claims that may hold a
	// provider's attention at once, per the FEP's default of one; WithMaxConcurrentClusterClaims
	// raises it.
	defaultMaxConcurrentClaims = 1
	// defaultMaxConcurrentClaimsPerPolicy applies to a policy that sets no limit of its own.
	defaultMaxConcurrentClaimsPerPolicy = 1

	// maxEventNoteLength is the API server's limit on an event's note; a longer one is rejected.
	maxEventNoteLength = 1024
)

// eventNote fits a status message into an event note. The Scheduled message carries the full
// text; the event only needs to point at it.
func eventNote(message string) string {
	if len(message) <= maxEventNoteLength {
		return message
	}
	// The cut can land inside a multi-byte character; drop the partial one.
	return strings.ToValidUTF8(message[:maxEventNoteLength-3], "") + "..."
}

// Reconciler reconciles PlacementPolicy and ClusterPlacementPolicy objects.
//
// One Reconciler instance serves both APIs: requests for cluster-scoped ClusterPlacementPolicy
// objects carry no namespace, which is how the two are told apart.
type Reconciler struct {
	client.Client

	// uncachedReader reads directly from the API server; it gates the claim cleanup
	// finalizer release, where a stale cache read could orphan a just-created claim.
	uncachedReader client.Reader

	eligibility eligibilityChecker

	// snapshots provides the resource snapshot a new binding rolls out.
	snapshots snapshotter

	// namespaces says which namespaces are eligible for placement; nil excludes only the
	// reserved ones.
	namespaces interface{ AllowsNamespace(string) bool }

	// roleBackoff paces the retries of a policy whose binding manager role another process
	// holds; a round that completes resets the policy's backoff.
	roleBackoff workqueue.TypedRateLimiter[runtime.Request]

	// policySource and clusterPolicySource carry the re-queues EnqueuePoliciesSelecting makes when
	// a selected resource changes, one per controller, since each controller has its own queue.
	policySource        sourcequeue.Queue[runtime.Request]
	clusterPolicySource sourcequeue.Queue[runtime.Request]

	// recorder reports, on the policy, why a selector gets no cluster claim.
	recorder events.EventRecorder

	// clock is the time source for judging claim expiry and retry deadlines. The transition
	// times those deadlines count from are stamped with the wall clock by whoever writes the
	// condition, so a test that swaps this clock must keep it near wall-clock time.
	clock clock.Clock

	// maxConcurrentClaims is the fleet-wide limit on active cluster claims; claimMu serializes
	// the count-then-create under it across the two controllers this Reconciler serves.
	maxConcurrentClaims int32
	claimMu             sync.Mutex
}

// Option configures a Reconciler.
type Option func(*Reconciler)

// WithMaxConcurrentClusterClaims sets the fleet-wide number of cluster claims that may be active
// at once: approved, or of an Automatic class. The limit is exact for Automatic classes; for
// Manual classes it bounds issuance only, since an approver may approve several outstanding
// claims at once, and the provider's own concurrency limit is the backstop. A policy's own
// spec.maxConcurrentClusterClaims never exceeds it. Values below one are ignored.
func WithMaxConcurrentClusterClaims(n int32) Option {
	return func(r *Reconciler) {
		if n >= 1 {
			r.maxConcurrentClaims = n
		}
	}
}

// WithNamespaceEligibility sets what decides whether a namespace is eligible for placement: the
// checker the resource snapshot manager uses, so that a policy in a namespace the operator has
// excluded, whose resources are never placed, has no cluster provisioned for it either. Without
// it only the namespaces KubeFleet and Kubernetes reserve are excluded.
func WithNamespaceEligibility(checker interface{ AllowsNamespace(string) bool }) Option {
	return func(r *Reconciler) {
		r.namespaces = checker
	}
}

// NewReconciler returns a Reconciler that judges cluster fulfillment with the scheduler's
// standard cluster eligibility gate, takes resource snapshots through the given manager, and records
// events through the given recorder, which may be nil.
func NewReconciler(c client.Client, uncachedReader client.Reader, snapshots snapshotter, recorder events.EventRecorder, opts ...Option) *Reconciler {
	r := &Reconciler{
		Client:              c,
		uncachedReader:      uncachedReader,
		eligibility:         clustereligibilitychecker.New(),
		snapshots:           snapshots,
		roleBackoff:         workqueue.NewTypedItemExponentialFailureRateLimiter[runtime.Request](bindingManagerRetryBase, bindingManagerRetryMax),
		recorder:            recorder,
		clock:               clock.RealClock{},
		maxConcurrentClaims: defaultMaxConcurrentClaims,
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// claimLimit returns the policy's effective concurrency limit: its own, else the default of one,
// never above the fleet-wide limit.
func (r *Reconciler) claimLimit(policy kfplacementv1alpha1.PlacementPolicyAccessor) int32 {
	limit := int32(defaultMaxConcurrentClaimsPerPolicy)
	if own := policy.GetSpec().MaxConcurrentClusterClaims; own != nil {
		limit = *own
	}
	return min(limit, r.maxConcurrentClaims)
}

// Reconcile runs a single reconciliation round for a PlacementPolicy or ClusterPlacementPolicy object.
func (r *Reconciler) Reconcile(ctx context.Context, req runtime.Request) (runtime.Result, error) {
	startTime := time.Now()
	klog.V(2).InfoS("Placement policy reconciliation starts", "placementPolicy", req.NamespacedName)
	defer func() {
		latency := time.Since(startTime).Milliseconds()
		klog.V(2).InfoS("Placement policy reconciliation ends", "placementPolicy", req.NamespacedName, "latency", latency)
	}()

	policy, err := r.fetchPolicy(ctx, req)
	if err != nil {
		if errors.IsNotFound(err) {
			klog.V(4).InfoS("Ignoring not-found placement policy", "placementPolicy", req.NamespacedName)
			// The policy is gone for good; stop reporting metrics for it, and drop its role
			// backoff so that a policy recreated under the name starts afresh.
			forgetPolicyMetrics(req.Namespace, req.Name)
			r.roleBackoff.Forget(req)
			return runtime.Result{}, nil
		}
		klog.ErrorS(err, "Failed to get the placement policy object", append(kferrors.Args(err), "placementPolicy", req.NamespacedName)...)
		return runtime.Result{}, err
	}
	if !policy.GetDeletionTimestamp().IsZero() {
		// Cluster claims cannot be owner-referenced by the policy (cross-scope), so cleanup
		// is finalizer-driven.
		if err := r.cleanupClaims(ctx, policy); err != nil {
			return runtime.Result{}, err
		}
		return runtime.Result{}, r.reportCleanupWait(ctx, policy)
	}

	memberClusters := &clusterv1beta1.MemberClusterList{}
	if err := r.List(ctx, memberClusters); err != nil {
		wrappedErr := kferrors.NewAPIServerError(err, "failed to list member clusters", true, "placementPolicy", req.NamespacedName)
		klog.ErrorS(wrappedErr, "Failed to list member clusters", kferrors.Args(wrappedErr)...)
		return runtime.Result{}, wrappedErr
	}
	var mostRecentClusterCreation metav1.Time
	clustersByName := make(map[string]*clusterv1beta1.MemberCluster, len(memberClusters.Items))
	for i := range memberClusters.Items {
		cluster := &memberClusters.Items[i]
		clustersByName[cluster.Name] = cluster
		if ts := cluster.CreationTimestamp; ts.After(mostRecentClusterCreation.Time) {
			mostRecentClusterCreation = ts
		}
	}

	existingBindings, err := r.listBindings(ctx, policy)
	if err != nil {
		klog.ErrorS(err, "Failed to list the placement bindings", append(kferrors.Args(err), "placementPolicy", req.NamespacedName)...)
		return runtime.Result{}, err
	}
	bound := make(map[string]metav1.Time, len(existingBindings))
	recorded := make(map[string][]kfplacementv1alpha1.ClusterSelectorWithTermsOnly, len(existingBindings))
	for _, binding := range existingBindings {
		bound[binding.GetSpec().ClusterName] = binding.GetCreationTimestamp()
		recorded[binding.GetSpec().ClusterName] = binding.GetSpec().ClusterSelectors
	}

	outcomes, err := evaluateSelectors(policy.GetSpec(), memberClusters.Items, r.eligibility, recorded)
	if err != nil {
		// Selector evaluation fails only on invalid selector contents (e.g., an operator
		// applied to a key it does not support); retrying cannot help until the spec changes,
		// so the error surfaces on the status instead of the reconcile loop. Outstanding
		// claims are deliberately left untouched: their specs reflect the last valid
		// selectors.
		klog.ErrorS(err, "Failed to evaluate the cluster selectors", "placementPolicy", req.NamespacedName)
		// A role a failed binding write left held is kept for the retry to resume under; with the
		// selectors invalid no binding change can follow until the spec is fixed, so the role is
		// released rather than left blocking the policy's rollouts in the meantime.
		if holdsBindingManagerRole(policy) {
			if err := bindingmanager.RelinquishRoleFor(ctx, r.Client, policy, controllerName, *policyReference(policy)); err != nil {
				return runtime.Result{}, err
			}
		}
		return runtime.Result{}, r.updateStatus(ctx, policy, nil, nil, invalidSelectorsCondition(policy.GetGeneration(), err), nil, nil)
	}

	desiredBindings := chooseClusters(outcomes, bound, clustersByName)

	// The latest resource snapshot is what new bindings roll out and what the status reports the
	// target clusters against. Per the FEP the first one is taken when the policy is created;
	// afterwards a resource change alone takes none, it only shows as the snapshot going stale.
	//
	// ponytail: every round re-hashes the selected resources from the informer cache and, when
	// they still match, confirms with one uncached metadata read; cheap per policy, but it runs on
	// every member cluster event fanned out to every policy. Cache the verdict per resource
	// version if that shows up in profiles.
	//
	// Scheduling changes apply independently of resource changes, per the FEP, so a round that
	// cannot get the snapshot still unbinds, updates, and refreshes claims and the Scheduled
	// status; it only holds back new bindings. A transient failure leaves the resource status as it
	// was, but one that the retries cannot fix on their own, a selected resource that is gone or a
	// selection the user got wrong, reports the target clusters as not synchronized: the last
	// round's verdict no longer describes the selected resources. Their availability depends only
	// on the bindings, so it is still reported.
	var latestRevision string
	var resources *resourceStatus
	snapshots, current, snapshotErr := r.snapshots.SnapshotResourcesIfNoSnapshotExists(ctx, policy)
	if snapshotErr == nil && len(snapshots) == 0 {
		snapshotErr = kferrors.NewUnexpectedError(nil, "the snapshot manager returned no placement resource snapshot", "placementPolicy", klog.KObj(policy))
	}
	var selectionErr error
	if kferrors.Category(snapshotErr) == kferrors.ErrCategoryUser || errors.IsNotFound(snapshotErr) {
		selectionErr = snapshotErr
	}
	if snapshotErr == nil {
		latestRevision = snapshots[0].GetName()
		// The summary reads the bindings as listed, before reconcileBindings updates them, which is why
		// it skips a binding whose sync strategy is still the old one: its conditions hold for its
		// current generation but describe the old strategy.
		summary := summarizeResourceStatus(latestRevision, current, policy.GetSpec().SyncStrategy, desiredBindings, existingBindings)
		resources = &summary
	} else if selectionErr != nil {
		summary := summarizeAvailability(policy.GetSpec().SyncStrategy, desiredBindings, existingBindings)
		resources = &summary
	}
	roleHeld, bindingErr := r.reconcileBindings(ctx, policy, outcomes, desiredBindings, existingBindings, latestRevision)

	// A class that cannot be looked up leaves the claims untouched this round -- reconciling them
	// against no class would withdraw them -- but the rest of the round, the status included, goes
	// ahead, and the error is retried like a claim error.
	now := r.clock.Now()
	var report claimReport
	wanted, claimNote, claimErr := r.wantedClaims(ctx, policy, outcomes)
	if claimErr == nil {
		report, claimErr = r.reconcileClaims(ctx, claimRound{
			policy:                    policy,
			wanted:                    wanted,
			clusters:                  clustersByName,
			limit:                     r.claimLimit(policy),
			mostRecentClusterCreation: mostRecentClusterCreation,
			now:                       now,
		})
	}
	// The scheduling status is written even when claim reconciliation failed partway, but the
	// claim count is published only from a completed round: a failed round returns whatever it
	// had counted when it stopped, which would misreport the claims that the rest of the round
	// never reached. A nil report leaves the last completed round's value standing; the retry
	// corrects it.
	reported := &report
	if claimErr != nil {
		reported = nil
	}
	notes := report.held
	if claimNote != "" {
		notes = append([]string{claimNote}, notes...)
	}
	if err := r.updateStatus(ctx, policy, outcomes, reported, scheduledCondition(policy.GetGeneration(), outcomes, strings.Join(notes, "; ")), resources, selectionErr); err != nil {
		return runtime.Result{}, err
	}
	if bindingErr != nil {
		klog.ErrorS(bindingErr, "Failed to reconcile the placement bindings", append(kferrors.Args(bindingErr), "placementPolicy", req.NamespacedName)...)
	}
	if snapshotErr != nil {
		klog.ErrorS(snapshotErr, "Failed to take the latest resource snapshot", append(kferrors.Args(snapshotErr), "placementPolicy", req.NamespacedName)...)
		return runtime.Result{}, snapshotErr
	}
	if bindingErr != nil {
		return runtime.Result{}, bindingErr
	}
	if claimErr != nil {
		klog.ErrorS(claimErr, "Failed to reconcile the cluster claims", append(kferrors.Args(claimErr), "placementPolicy", req.NamespacedName)...)
		return runtime.Result{}, claimErr
	}
	return runtime.Result{RequeueAfter: r.requeueAfter(req, roleHeld, outcomes, report.nextDeadline)}, nil
}

// requeueAfter returns when to reconcile the policy again: after the backoff on another process's
// binding manager role, if it held the role this round, else after the periodic re-evaluation,
// which comes sooner while a selector is unfulfilled. A claim timer that fires sooner, at deadline
// (zero for none), is waited for exactly. The wait is measured from the clock as it stands now, not
// from the start of the round: a deadline that passed while the round ran is reconciled at once.
func (r *Reconciler) requeueAfter(req runtime.Request, roleHeld bool, outcomes []selectorOutcome, deadline time.Time) time.Duration {
	var after time.Duration
	if roleHeld {
		klog.V(2).InfoS("The binding manager role is held by another process; will retry the binding changes", "placementPolicy", req.NamespacedName)
		after = r.roleBackoff.When(req)
	} else {
		r.roleBackoff.Forget(req)
		after = fulfilledRequeueAfter
		for i := range outcomes {
			if !outcomes[i].satisfiedInFull() {
				after = unfulfilledRequeueAfter
				break
			}
		}
	}
	if !deadline.IsZero() {
		// A zero RequeueAfter means no requeue, hence the floor.
		after = min(after, max(deadline.Sub(r.clock.Now()), time.Nanosecond))
	}
	return after
}

// wantedClaims returns the cluster claims the policy wants for the selector outcomes, under the
// cluster provider class it resolves to, and why a wanted claim cannot be issued, if one cannot; the
// reason is also recorded as a warning event on the policy.
//
// A policy in a namespace that is ineligible for placement wants none: nothing it selects is placed,
// so no cluster is provisioned for it, and the reason says so where a claim would otherwise be
// issued. A claim it already has is withdrawn like any claim that is no longer wanted.
func (r *Reconciler) wantedClaims(ctx context.Context, policy kfplacementv1alpha1.PlacementPolicyAccessor, outcomes []selectorOutcome) ([]desiredClaim, string, error) {
	var class *kfclusterv1alpha1.ClusterProviderClass
	noClass := r.whyNoClaimsIn(policy.GetNamespace())
	ineligible := noClass != ""
	if !ineligible {
		var err error
		if class, noClass, err = r.resolveClass(ctx, policy); err != nil {
			return nil, "", err
		}
	}
	wanted, note := desiredClaims(policy, outcomes, class, noClass)
	if ineligible {
		// Not even kept: desiredClaims keeps the outstanding claim of a selector whose class is
		// missing, which is right for a class and wrong for a namespace.
		wanted = nil
	}
	// Raised on every reconcile that cannot issue a wanted claim; the events API folds the repeats
	// into one series with a count.
	if note != "" && r.recorder != nil {
		r.recorder.Eventf(policy, nil, corev1.EventTypeWarning, EventReasonClaimNotIssued, "IssueClaim", "%s", eventNote(note))
	}
	return wanted, note, nil
}

// updateStatus writes the scheduling outcome onto the policy status, skipping the API call when
// nothing has changed. A nil outcome list clears the cluster counts (used when the selectors
// cannot be evaluated at all); a nil claims leaves the current claim count untouched, and a nil
// resources leaves the resource revision, the synchronization and availability counts, and their
// conditions untouched. A non-nil selectionErr reports the ResourceCollected and Synchronized
// conditions false and leaves the resource revision as it was, while the counts and the Available
// condition still come from resources.
func (r *Reconciler) updateStatus(ctx context.Context, policy kfplacementv1alpha1.PlacementPolicyAccessor, outcomes []selectorOutcome, claims *claimReport, scheduledCond metav1.Condition, resources *resourceStatus, selectionErr error) error {
	status := policy.GetStatus()
	observedStatus := status.DeepCopy()

	if outcomes == nil {
		status.DesiredClusters = nil
		status.ScheduledClusters = nil
	} else {
		desired, scheduled := aggregateCounts(outcomes)
		status.DesiredClusters = &desired
		status.ScheduledClusters = &scheduled
	}
	if claims != nil {
		status.ActiveClusterClaims = &claims.outstanding
	}
	meta.SetStatusCondition(&status.Conditions, scheduledCond)
	if resources != nil {
		if selectionErr == nil {
			status.LatestResourceRevisionName = &resources.latestRevision
			meta.SetStatusCondition(&status.Conditions, resourceCollectedCondition(policy.GetGeneration(), nil))
			meta.SetStatusCondition(&status.Conditions, resources.synchronizedCondition(policy.GetGeneration()))
		}
		status.SynchronizedClusters = &resources.synchronized
		status.ResourcesAvailableClusters = &resources.available
		meta.SetStatusCondition(&status.Conditions, resources.availableCondition(policy.GetGeneration()))
	}
	if selectionErr != nil {
		meta.SetStatusCondition(&status.Conditions, resourceCollectedCondition(policy.GetGeneration(), selectionErr))
		meta.SetStatusCondition(&status.Conditions, selectionFailedCondition(policy.GetGeneration(), selectionErr))
	}

	reportPolicyMetrics(policy, claims, scheduledCond)

	if apiequality.Semantic.DeepEqual(observedStatus, status) {
		return nil
	}
	if err := r.Status().Update(ctx, policy); err != nil {
		wrappedErr := kferrors.NewAPIServerError(err, "failed to update the placement policy status", false, "placementPolicy", client.ObjectKeyFromObject(policy))
		klog.ErrorS(wrappedErr, "Failed to update the placement policy status", kferrors.Args(wrappedErr)...)
		return wrappedErr
	}
	return nil
}

// whyNoClaimsIn returns why policies in the namespace get no cluster claims, or "" when they do.
func (r *Reconciler) whyNoClaimsIn(namespace string) string {
	if utils.IsReservedNamespace(namespace) || (r.namespaces != nil && !r.namespaces.AllowsNamespace(namespace)) {
		return "no cluster claims are issued: the policy is in a namespace that is ineligible for placement"
	}
	return ""
}

// fetchPolicy retrieves the policy object for the given request; requests without a namespace
// concern the cluster-scoped ClusterPlacementPolicy API.
//
// The read is categorized as an API server error, which stays recognizable to errors.IsNotFound:
// it resolves through the wrap, so the caller can still tell a deleted policy from a failed read.
func (r *Reconciler) fetchPolicy(ctx context.Context, req runtime.Request) (kfplacementv1alpha1.PlacementPolicyAccessor, error) {
	var policy kfplacementv1alpha1.PlacementPolicyAccessor = &kfplacementv1alpha1.PlacementPolicy{}
	if req.Namespace == "" {
		policy = &kfplacementv1alpha1.ClusterPlacementPolicy{}
	}
	if err := r.Get(ctx, req.NamespacedName, policy); err != nil {
		return nil, kferrors.NewAPIServerError(err, "failed to get the placement policy", true, "placementPolicy", req.NamespacedName)
	}
	return policy, nil
}

// SetupWithManagerForPlacementPolicy registers the reconciler with the manager for the
// namespaced PlacementPolicy API. The reconciler lists cluster claims through a cache field index,
// so fieldindexers.SetupWithHubAgentControllerManager must have run before the manager starts.
func (r *Reconciler) SetupWithManagerForPlacementPolicy(mgr runtime.Manager) error {
	return runtime.NewControllerManagedBy(mgr).
		Named(controllerName).
		For(&kfplacementv1alpha1.PlacementPolicy{}).
		Owns(&kfplacementv1alpha1.PlacementBinding{}, builder.WithPredicates(bindingRelevantChanges())).
		Watches(
			&clusterv1beta1.MemberCluster{},
			handler.EnqueueRequestsFromMapFunc(r.mapToAllPlacementPolicies),
			builder.WithPredicates(memberClusterSchedulingRelevantChanges()),
		).
		Watches(
			&kfclusterv1alpha1.ClusterClaim{},
			handler.EnqueueRequestsFromMapFunc(r.mapClaimToPlacementPolicy),
		).
		WatchesRawSource(&r.policySource).
		Watches(
			&kfclusterv1alpha1.ClusterClaim{},
			handler.EnqueueRequestsFromMapFunc(r.mapToAllPlacementPolicies),
			builder.WithPredicates(claimFreesFleetSlot()),
		).
		Watches(
			&kfclusterv1alpha1.ClusterProviderClass{},
			handler.EnqueueRequestsFromMapFunc(r.mapToAllPlacementPolicies),
			// Only the spec and the default-class annotation change which claims a policy can issue.
			builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.AnnotationChangedPredicate{})),
		).
		Complete(r)
}

// SetupWithManagerForClusterPlacementPolicy registers the reconciler with the manager for the
// cluster-scoped ClusterPlacementPolicy API. Like SetupWithManagerForPlacementPolicy, it relies on
// the cache field indexes of fieldindexers.SetupWithHubAgentControllerManager.
func (r *Reconciler) SetupWithManagerForClusterPlacementPolicy(mgr runtime.Manager) error {
	return runtime.NewControllerManagedBy(mgr).
		Named("cluster-placement-policy-controller").
		For(&kfplacementv1alpha1.ClusterPlacementPolicy{}).
		Owns(&kfplacementv1alpha1.ClusterPlacementBinding{}, builder.WithPredicates(bindingRelevantChanges())).
		Watches(
			&clusterv1beta1.MemberCluster{},
			handler.EnqueueRequestsFromMapFunc(r.mapToAllClusterPlacementPolicies),
			builder.WithPredicates(memberClusterSchedulingRelevantChanges()),
		).
		Watches(
			&kfclusterv1alpha1.ClusterClaim{},
			handler.EnqueueRequestsFromMapFunc(r.mapClaimToClusterPlacementPolicy),
		).
		WatchesRawSource(&r.clusterPolicySource).
		Watches(
			&kfclusterv1alpha1.ClusterClaim{},
			handler.EnqueueRequestsFromMapFunc(r.mapToAllClusterPlacementPolicies),
			builder.WithPredicates(claimFreesFleetSlot()),
		).
		Watches(
			&kfclusterv1alpha1.ClusterProviderClass{},
			handler.EnqueueRequestsFromMapFunc(r.mapToAllClusterPlacementPolicies),
			// Only the spec and the default-class annotation change which claims a policy can issue.
			builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.AnnotationChangedPredicate{})),
		).
		Complete(r)
}
