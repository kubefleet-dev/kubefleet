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

package placementpolicy

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	clusterv1beta1 "github.com/kubefleet-dev/kubefleet/apis/cluster/v1beta1"
	kfclusterv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/cluster/v1alpha1"
	kfplacementv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/placement/v1alpha1"
	kferrors "github.com/kubefleet-dev/kubefleet/pkg/utils/errors"
	"github.com/kubefleet-dev/kubefleet/pkg/utils/naming"
	"github.com/kubefleet-dev/kubefleet/pkg/v1/utils/fieldindexers"
)

const (
	// claimCleanupFinalizer marks policies with outstanding cluster claims; deleting such a
	// policy first withdraws its claims.
	claimCleanupFinalizer = "placement.kubefleet.dev/claim-cleanup"

	// claimNameBaseMaxLength bounds the policy-name prefix inside a generated claim name so
	// the full name stays well within the 253-character object name limit.
	claimNameBaseMaxLength = 200
)

// claimOwnershipLabels returns the labels that select the claims of a policy.
func claimOwnershipLabels(policy kfplacementv1alpha1.PlacementPolicyAccessor) client.MatchingLabels {
	return client.MatchingLabels{
		kfclusterv1alpha1.ClusterClaimPlacementPolicyNameLabel:      naming.LabelValue(policy.GetName()),
		kfclusterv1alpha1.ClusterClaimPlacementPolicyNamespaceLabel: policy.GetNamespace(),
	}
}

// claimName derives the deterministic name for the claim serving a policy's selector. The name
// embeds a hash of the policy's namespaced name because claims are cluster-scoped while
// PlacementPolicy names are only unique per namespace; two same-named policies in different
// namespaces must not collide. Determinism matters: creation is get-or-create, so a restarted
// reconciler converges on the same claim instead of issuing a duplicate.
func claimName(policy kfplacementv1alpha1.PlacementPolicyAccessor, selectorIndex int) string {
	base := naming.Truncate(policy.GetName(), claimNameBaseMaxLength)
	return fmt.Sprintf("%s-%d-%s", base, selectorIndex, naming.Hash(policy.GetNamespace()+"/"+policy.GetName()))
}

// desiredClaim describes a claim the policy currently wants outstanding.
type desiredClaim struct {
	name  string
	terms []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm
	// class is the ClusterProviderClass the claim is stamped with when issued; nil when the policy
	// resolves to none. A kept claim of another class no longer serves the selector and is replaced.
	class *kfclusterv1alpha1.ClusterProviderClass
	// blocked says why no claim can be issued for the selector right now -- the policy resolves to
	// no class -- and is "" when one can. It gates issuing only: a claim already outstanding for
	// the selector is kept, so a class that vanishes for a moment never withdraws provisioning
	// that is in flight.
	blocked string
	// outcome is the selector this claim serves. It is what lets the reconcile decide when a
	// completed claim has done its job and should be rotated to provision the next cluster.
	outcome *selectorOutcome
}

// desiredClaims returns the claims the policy should have outstanding given the selector
// outcomes: one claim per unfulfilled selector that opted into AddClusterClaim, in selector
// order. The concurrency limits apply when claims are issued, never to what is wanted: a claim
// that exists for a later selector stays wanted, and kept, even while an earlier selector waits
// for a slot, so a limit that tightens or a cluster that leaves never withdraws provisioning in
// flight. A selector short only of bound clusters that carry an untolerated taint wants no claim:
// they still run the policy's resources. A claim in flight for it is withdrawn.
//
// noClass is why the policy resolves to no class, or "" when class is set. The second value is
// that reason when a wanted claim cannot be issued for it, and empty when every wanted claim is
// issuable or nothing is wanted at all, so that a satisfied policy in a fleet without classes
// reports nothing.
func desiredClaims(policy kfplacementv1alpha1.PlacementPolicyAccessor, outcomes []selectorOutcome, class *kfclusterv1alpha1.ClusterProviderClass, noClass string) (wanted []desiredClaim, note string) {
	wanted = make([]desiredClaim, 0, len(outcomes))
	for i := range outcomes {
		o := &outcomes[i]
		if o.satisfiedInFull() || o.servedDespiteTaints() || o.whenUnfulfilled != kfplacementv1alpha1.WhenUnfulfilledOptionAddClusterClaim {
			continue
		}
		w := desiredClaim{name: claimName(policy, i), terms: o.terms, class: class, outcome: o}
		if class == nil {
			w.blocked = noClass
		}
		if w.blocked != "" && note == "" {
			note = w.blocked
		}
		wanted = append(wanted, w)
	}
	return wanted, note
}

// claimStillWanted reports whether an outstanding claim still serves the wanted claim of its
// name: it was issued for the same terms, and for the same class when one resolves now. A claim
// serves only its original terms and class; if either changed on the policy, the claim is
// withdrawn and a fresh one issued on a later pass. When no class resolves the stamp is not
// judged, since there is nothing to compare it with and the claim may be mid-provisioning.
func claimStillWanted(claim *kfclusterv1alpha1.ClusterClaim, w desiredClaim) bool {
	if !apiequality.Semantic.DeepEqual(claim.Spec.ClusterSelectorTerms, w.terms) {
		return false
	}
	return w.class == nil || claim.Spec.ClusterProviderClassName == w.class.Name
}

// claimReadyToRotate reports whether a claim has done its job -- the provisioner marked it completed
// and the cluster it provisioned is now eligible for the selector -- while the selector still needs
// more clusters. One claim yields one cluster (the claim carries no count, and its status names a
// single provisioned cluster), so a selector wanting several is filled one claim at a time: such a
// claim is withdrawn and reissued so the provisioner provisions the next cluster.
//
// The eligibility check is what makes this safe. The next claim is issued only once the current
// claim's cluster is counted toward the selector, so a provisioner is never handed a second claim
// while the first cluster is still joining -- which would ask it to provision two clusters at once
// for one selector.
func claimReadyToRotate(claim *kfclusterv1alpha1.ClusterClaim, outcome *selectorOutcome) bool {
	if outcome == nil || outcome.satisfiedInFull() {
		return false
	}
	if !meta.IsStatusConditionTrue(claim.Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeCompleted) {
		return false
	}
	provisioned := claim.Status.ProvisionedClusterName
	return provisioned != nil && slices.Contains(outcome.matched, *provisioned)
}

// claimRound is what one reconcile of a policy's claims works from.
type claimRound struct {
	policy kfplacementv1alpha1.PlacementPolicyAccessor
	wanted []desiredClaim
	// clusters indexes the fleet by name, for judging a completed claim's cluster.
	clusters map[string]*clusterv1beta1.MemberCluster
	// limit is the policy's effective concurrency limit, min(policy, fleet).
	limit                     int32
	mostRecentClusterCreation metav1.Time
	now                       time.Time
}

// claimReport is what one reconcile of a policy's claims found.
type claimReport struct {
	// outstanding counts the policy's claims, in whatever state, including ones being withdrawn.
	outstanding int32
	// states counts the outstanding claims by claimState, for the metric; it always sums to
	// outstanding, since both are only ever bumped together, through count.
	states map[string]int
	// held says, for the Scheduled message, why terminal claims are kept and why a wanted claim
	// waits on the fleet-wide limit.
	held []string
	// nextDeadline is the earliest moment a kept claim's timer fires -- an expiry, or a retry --
	// and zero when none is pending; the reconcile requeues for it.
	nextDeadline time.Time
}

// count records one outstanding claim in the given state.
func (rep *claimReport) count(state string) {
	rep.outstanding++
	rep.states[state]++
}

func (rep *claimReport) note(deadline time.Time) {
	if !deadline.IsZero() && (rep.nextDeadline.IsZero() || deadline.Before(rep.nextDeadline)) {
		rep.nextDeadline = deadline
	}
}

// reconcileClaims drives the policy's cluster claims toward the desired set: it withdraws
// claims whose selector is fulfilled or gone, refreshes the freshness marker on claims that
// are still wanted, expires kept claims that ran out of time under their class, holds or retries
// terminal claims, and issues new claims within the concurrency budgets.
//
// A claim held in Terminating by a provisioner finalizer still counts toward the concurrency
// budget (its deterministic name also blocks re-creation), so a slow provisioner teardown can
// never cause double-provisioning for the same selector. A terminal claim counts the same way:
// it is the record of what happened, and the selector is not re-claimed while the record stands.
func (r *Reconciler) reconcileClaims(ctx context.Context, round claimRound) (claimReport, error) {
	policy := round.policy
	rep := claimReport{states: make(map[string]int, len(claimStates))}
	existing, err := r.listClaims(ctx, policy)
	if err != nil {
		return rep, err
	}
	if len(existing) > 0 {
		// Re-assert the cleanup finalizer while any claim exists, so an out-of-band finalizer
		// removal self-heals instead of leaving claims orphanable.
		if err := r.ensureFinalizer(ctx, policy); err != nil {
			return rep, err
		}
	}

	wantedByName := make(map[string]desiredClaim, len(round.wanted))
	for _, w := range round.wanted {
		wantedByName[w.name] = w
	}

	for i := range existing {
		claim := &existing[i]
		if !claim.DeletionTimestamp.IsZero() {
			// Already being withdrawn: the claim still occupies its name and budget slot
			// regardless of whether its terms happen to match the currently wanted set (a
			// fulfillment flap can re-want identical terms mid-teardown), and an object on
			// its way out receives no further status writes.
			rep.count(claimStateTerminating)
			delete(wantedByName, claim.Name)
			continue
		}
		w, stillWanted := wantedByName[claim.Name]
		keep := stillWanted && claimStillWanted(claim, w)
		if keep && claimReadyToRotate(claim, w.outcome) {
			// The provisioner has provisioned an eligible cluster for this claim, but the selector
			// still needs more. The completed claim is not kept: it falls through to the withdrawal
			// below and, its entry left in wantedByName, is reissued on a later pass so the provisioner
			// gets a fresh claim for the next cluster. Rotation is gated on the provisioned cluster
			// being eligible, so the next claim is never issued before this one's cluster is confirmed.
			// A selector that is blocked (its class gone) gets no reissue, but the completed
			// claim has already delivered its cluster, so withdrawing it loses nothing.
			// This also resumes a claim expired as JoinTimeout whose cluster joined late: the record
			// is withdrawn because it did its job after all.
			keep = false
		}
		if keep {
			if err := r.protectClassOf(ctx, claim, w.class); err != nil {
				return rep, err
			}
			delete(wantedByName, claim.Name)
			if err := r.syncKeptClaim(ctx, claim, &w, round, &rep); err != nil {
				return rep, err
			}
			rep.count(claimState(claim))
			continue
		}
		klog.V(2).InfoS("Withdrawing a cluster claim", "clusterClaim", claim.Name, "placementPolicy", klog.KObj(policy))
		gone, err := r.withdrawClaim(ctx, claim)
		if err != nil {
			return rep, err
		}
		if !gone {
			// A claim withdrawn this pass still occupies its budget slot: a provisioner finalizer
			// can hold it in Terminating past this reconcile, and a differently-named claim created
			// below would otherwise stand beside it, exceeding the concurrency budget. The claim
			// watch re-queues the policy once the object is truly gone, and the slot frees then.
			rep.count(claimStateTerminating)
		}
	}

	// A blocked entry exists only to keep a claim that is already outstanding; once the existing
	// claims are matched it has no further role, and must not count as something to create -- or
	// the cleanup finalizer would land on, and never leave, a claim-free policy in a fleet with no
	// resolvable class.
	maps.DeleteFunc(wantedByName, func(_ string, w desiredClaim) bool { return w.blocked != "" })

	if len(wantedByName) == 0 {
		// Nothing more to create. If nothing is outstanding either, the policy is claim-free, so the
		// cleanup finalizer -- whose only job is to withdraw claims before the policy is deleted --
		// has nothing left to guard and is released. Without this a policy that once had a claim would
		// carry the finalizer forever, and disabling the feature and then deleting such a claim-free
		// policy would hang its deletion with no controller left to clear it, outside the documented
		// outstanding-claims caveat.
		if rep.outstanding == 0 {
			if err := r.releaseFinalizerIfNoClaims(ctx, policy); err != nil {
				return rep, err
			}
		}
		return rep, nil
	}

	// The cleanup finalizer lands on the policy before any claim is created, so a crash
	// between the two writes cannot orphan a claim.
	if err := r.ensureFinalizer(ctx, policy); err != nil {
		return rep, err
	}
	// The budget so far was counted from the cache, which can lag a claim created moments ago:
	// one issued last round for a selector that has since been satisfied would be missing, and a
	// claim for the next selector, under another name, would stand beside it. Claims the cache
	// has yet to show are counted from the API server whenever the cached count would still let
	// one be issued. (A claim created after this read, by a replica that has just lost
	// leadership, can still slip past; leader election makes that window negligible.)
	//
	// ponytail: lists every claim in the fleet uncached, but only on rounds that could issue
	// one; the ownership labels cannot narrow it server-side, being mutable.
	if rep.outstanding < round.limit {
		unseen, err := r.countUnseenClaims(ctx, policy, existing)
		if err != nil {
			return rep, err
		}
		for range unseen {
			rep.count(claimStatePending)
		}
	}
	for _, w := range round.wanted {
		if _, still := wantedByName[w.name]; !still {
			continue
		}
		if rep.outstanding >= round.limit {
			// Every slot is taken, by kept claims or by ones withdrawn moments ago that may
			// still be terminating; the create is retried when a watch frees a slot.
			break
		}
		switch outcome, err := r.issueClaim(ctx, policy, &w, round); {
		case err != nil:
			return rep, err
		case outcome == issueLimited:
			rep.held = append(rep.held, fmt.Sprintf("cluster claim %q waits for the fleet-wide limit of %d concurrent cluster claims", w.name, r.maxConcurrentClaims))
			return rep, nil
		case outcome == issued:
			rep.count(claimStatePending)
		}
	}
	return rep, nil
}

// syncKeptClaim brings a kept claim up to date: a terminal one is held as the record, and
// withdrawn to retry when its class says so and the wait has passed; a live one has its labels,
// its freshness marker, and its automatic approval re-asserted, and its timers judged.
func (r *Reconciler) syncKeptClaim(ctx context.Context, claim *kfclusterv1alpha1.ClusterClaim, w *desiredClaim, round claimRound, rep *claimReport) error {
	if terminal := terminalCondition(claim); terminal != nil {
		// The record of a failure, an expiry, or a denial. It is held, counted, and never
		// written to; a class that retries withdraws it once retryAfter has passed, and the
		// name is re-issued on a later pass like any withdrawn claim.
		if w.class != nil && w.blocked == "" {
			if deadline, retry := retryDeadline(terminal, &w.class.Spec); retry {
				if !round.now.Before(deadline) {
					klog.V(2).InfoS("Withdrawing a terminal cluster claim to retry", "clusterClaim", claim.Name, "placementPolicy", klog.KObj(round.policy), "reason", terminal.Reason)
					_, err := r.withdrawClaim(ctx, claim)
					return err
				}
				rep.note(deadline)
			}
		}
		note := heldNote(claim, terminal)
		rep.held = append(rep.held, note)
		// Raised on every pass that holds the record; the events API folds the repeats into one
		// series with a count, which is the record's age in reconciles.
		if r.recorder != nil {
			r.recorder.Eventf(round.policy, claim, corev1.EventTypeWarning, EventReasonClaimHeld, "HoldClaim", "%s", eventNote(note))
		}
		return nil
	}

	if err := r.reconcileClaimLabels(ctx, claim, round.policy); err != nil {
		return err
	}
	if err := r.syncClaimStatusWithinFleetLimit(ctx, claim, w.class, round, rep); err != nil {
		return err
	}
	// The timers are those of the class the claim was issued for, whether or not the policy
	// resolves to a class right now: a second default class, or a class that was deleted, must
	// not leave an approved claim standing forever.
	class := w.class
	if class == nil {
		var err error
		if class, err = r.classOf(ctx, claim); err != nil {
			return err
		}
	}
	deadline, err := r.expireIfDue(ctx, claim, class, w, round)
	if err != nil {
		return err
	}
	rep.note(deadline)
	return nil
}

// syncClaimStatusWithinFleetLimit is syncClaimStatus for a kept claim. An approval that follows the
// create -- a class switched to Automatic with claims waiting, or a controller stopped between the
// create and the stamp -- is counted like the one issueClaim gives, in the same critical section,
// so that it cannot take the fleet past its limit; a claim held back says what it waits for.
//
// ponytail: one uncached list of the fleet's claims per unapproved Automatic-class claim per
// reconcile, under the lock; index the approved claims if fleets ever hold hundreds waiting.
func (r *Reconciler) syncClaimStatusWithinFleetLimit(ctx context.Context, claim *kfclusterv1alpha1.ClusterClaim, approver *kfclusterv1alpha1.ClusterProviderClass, round claimRound, rep *claimReport) error {
	if approver != nil && approver.Spec.ApprovalMode == kfclusterv1alpha1.ClusterClaimApprovalModeAutomatic &&
		meta.FindStatusCondition(claim.Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeApproved) == nil {
		r.claimMu.Lock()
		defer r.claimMu.Unlock()
		// The claim itself is left out: the cache can lag an approval this controller already
		// gave it, and it must not then wait on its own slot.
		_, approved, err := r.countFleetClaims(ctx, claim.UID)
		if err != nil {
			return err
		}
		if approved >= r.maxConcurrentClaims {
			approver = nil
			rep.held = append(rep.held, fmt.Sprintf("cluster claim %q waits for the fleet-wide limit of %d concurrent cluster claims", claim.Name, r.maxConcurrentClaims))
		}
	}
	return r.syncClaimStatus(ctx, claim, approver, round.mostRecentClusterCreation, round.now)
}

// classOf returns the class a claim was issued for, for its timers. A class that is gone leaves
// the documented defaults, which is what an empty class carries.
func (r *Reconciler) classOf(ctx context.Context, claim *kfclusterv1alpha1.ClusterClaim) (*kfclusterv1alpha1.ClusterProviderClass, error) {
	class := &kfclusterv1alpha1.ClusterProviderClass{}
	if claim.Spec.ClusterProviderClassName == "" {
		return class, nil
	}
	if err := r.Get(ctx, client.ObjectKey{Name: claim.Spec.ClusterProviderClassName}, class); client.IgnoreNotFound(err) != nil {
		return nil, kferrors.NewAPIServerError(err, "failed to get the cluster provider class of the cluster claim", true, "clusterClaim", klog.KObj(claim))
	}
	return class, nil
}

// withdrawClaim deletes a claim pinned to the UID the cache showed: claim names are deterministic,
// so a cache that has yet to see an earlier withdrawal can still list the predecessor after its
// successor was created under the same name, and an unpinned delete would withdraw the successor.
// A UID mismatch fails with a conflict, and the requeue retries on a fresher view. It reports
// whether the claim was already fully gone, in which case it occupies nothing.
func (r *Reconciler) withdrawClaim(ctx context.Context, claim *kfclusterv1alpha1.ClusterClaim) (gone bool, err error) {
	if err := r.Delete(ctx, claim, client.Preconditions{UID: &claim.UID}); err != nil {
		if errors.IsNotFound(err) {
			return true, nil
		}
		return false, kferrors.NewAPIServerError(err, "failed to withdraw the cluster claim", false, "clusterClaim", klog.KObj(claim))
	}
	return false, nil
}

// issueOutcome is what issueClaim did.
type issueOutcome int

const (
	// issued means the claim was created and occupies a slot.
	issued issueOutcome = iota
	// issueSkipped means the name is still taken by this policy's own claim -- this round's
	// withdrawal held in Terminating, or one the cache has yet to show -- or was freed since the
	// create; nothing was created, and the claim watch re-queues the policy.
	issueSkipped
	// issueLimited means the fleet-wide limit is reached; nothing was created.
	issueLimited
)

// issueClaim creates a wanted claim and stamps its status, under the fleet-wide limit: the fleet's
// active claims are counted from the API server inside a critical section the two controllers of
// this Reconciler share, and the create and the automatic approval both happen inside it, so that
// in one leader-elected hub agent the limit is exact for Automatic classes (syncKeptClaim holds
// an approval that follows the create to the same count). For Manual classes it
// bounds issuance only -- an approver may approve several outstanding claims at once, and the
// provider's own concurrency limit is the backstop. It reports issueLimited when the limit is reached.
func (r *Reconciler) issueClaim(ctx context.Context, policy kfplacementv1alpha1.PlacementPolicyAccessor, w *desiredClaim, round claimRound) (issueOutcome, error) {
	r.claimMu.Lock()
	defer r.claimMu.Unlock()

	active, _, err := r.countFleetClaims(ctx, "")
	if err != nil {
		return issueLimited, err
	}
	if active >= r.maxConcurrentClaims {
		klog.V(2).InfoS("Holding a cluster claim at the fleet-wide limit", "clusterClaim", w.name, "placementPolicy", klog.KObj(policy), "active", active, "limit", r.maxConcurrentClaims)
		return issueLimited, nil
	}

	if err := r.protectClass(ctx, w.class); err != nil {
		return issueLimited, err
	}
	claim := &kfclusterv1alpha1.ClusterClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name: w.name,
			// The labels select a policy's claims; spec.placementPolicyRef below carries
			// the policy's authoritative identity, which a label value cannot always hold.
			Labels: claimOwnershipLabels(policy),
		},
		Spec: kfclusterv1alpha1.ClusterClaimSpec{
			PlacementPolicyRef:       policyReference(policy),
			ClusterSelectorTerms:     w.terms,
			ClusterProviderClassName: w.class.Name,
		},
	}
	klog.V(2).InfoS("Adding a cluster claim", "clusterClaim", claim.Name, "placementPolicy", klog.KObj(policy))
	if err := r.Create(ctx, claim); err != nil {
		if !errors.IsAlreadyExists(err) {
			return issueLimited, kferrors.NewAPIServerError(err, "failed to add the cluster claim", false, "clusterClaim", klog.KObj(claim))
		}
		// A claim of another policy under the name is reported rather than waited on forever;
		// the watch maps that claim to its own policy, so this one retries on the error backoff.
		return issueSkipped, r.checkClaimNameOwner(ctx, claim.Name, policy)
	}
	// Stamp the freshness marker and the automatic approval right after creation, per the
	// FEP: the claim carries the latest observed cluster creation timestamp from the moment
	// provisioners can see it.
	return issued, r.syncClaimStatus(ctx, claim, w.class, round.mostRecentClusterCreation, round.now)
}

// countFleetClaims counts, from the API server, the claims across the fleet that hold a
// provider's attention or are about to (active): approved, or of an Automatic class whether or not
// the approval stamp has landed yet; terminal claims and claims being withdrawn are records, not
// work. An unapproved claim counts only while its policy exists: one that names no policy is never
// approved or withdrawn by anything, and would hold its slot forever. The approved ones are also
// counted on their own, leaving out the claim with the given UID, for an approval that follows
// the create.
func (r *Reconciler) countFleetClaims(ctx context.Context, except types.UID) (active, approved int32, err error) {
	claims := &kfclusterv1alpha1.ClusterClaimList{}
	if err := r.uncachedReader.List(ctx, claims); err != nil {
		return 0, 0, kferrors.NewAPIServerError(err, "failed to list the cluster claims of the fleet", false)
	}
	classes := &kfclusterv1alpha1.ClusterProviderClassList{}
	if err := r.List(ctx, classes); err != nil {
		return 0, 0, kferrors.NewAPIServerError(err, "failed to list the cluster provider classes", true)
	}
	automatic := make(map[string]bool, len(classes.Items))
	for i := range classes.Items {
		// A class being deleted approves nothing more, so its unapproved claims must not hold slots.
		automatic[classes.Items[i].Name] = classes.Items[i].DeletionTimestamp.IsZero() &&
			classes.Items[i].Spec.ApprovalMode == kfclusterv1alpha1.ClusterClaimApprovalModeAutomatic
	}
	for i := range claims.Items {
		claim := &claims.Items[i]
		if !claim.DeletionTimestamp.IsZero() || terminalCondition(claim) != nil {
			continue
		}
		if meta.IsStatusConditionTrue(claim.Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeApproved) {
			active++
			if except == "" || claim.UID != except {
				approved++
			}
		} else if automatic[claim.Spec.ClusterProviderClassName] {
			owned, err := r.policyExists(ctx, claim.Spec.PlacementPolicyRef)
			if err != nil {
				return 0, 0, err
			}
			if owned {
				active++
			}
		}
	}
	return active, approved, nil
}

// policyExists reports whether the policy a claim refers to exists.
func (r *Reconciler) policyExists(ctx context.Context, ref *kfplacementv1alpha1.ObjectReference) (bool, error) {
	if ref == nil {
		return false, nil
	}
	var policy client.Object = &kfplacementv1alpha1.PlacementPolicy{}
	if ref.Namespace == "" {
		policy = &kfplacementv1alpha1.ClusterPlacementPolicy{}
	}
	if err := r.Get(ctx, client.ObjectKey{Namespace: ref.Namespace, Name: ref.Name}, policy); err != nil {
		if errors.IsNotFound(err) {
			return false, nil
		}
		return false, kferrors.NewAPIServerError(err, "failed to get the placement policy of a cluster claim", true, "placementPolicy", klog.KRef(ref.Namespace, ref.Name))
	}
	return true, nil
}

// expireIfDue stamps Expired on a kept claim that has run out of time under its class, and returns
// the deadline of the timer that is still running otherwise. The write is a resourceVersion-conditional
// update: a provider's acceptance landing first makes it conflict, and the requeue re-judges on the
// fresher object, so a claim is never expired as pending out from under the provider that took it.
func (r *Reconciler) expireIfDue(ctx context.Context, claim *kfclusterv1alpha1.ClusterClaim, class *kfclusterv1alpha1.ClusterProviderClass, w *desiredClaim, round claimRound) (time.Time, error) {
	cluster := round.clusters[ptr.Deref(claim.Status.ProvisionedClusterName, "")]
	eligible := func(mc *clusterv1beta1.MemberCluster) bool {
		ok, _ := r.eligibility.IsEligible(mc)
		return ok
	}
	unmatched := func(mc *clusterv1beta1.MemberCluster) string {
		return whyUnmatched(mc, w.terms, round.policy.GetSpec().Tolerations)
	}
	verdict, deadline := judgeExpiry(claim, &class.Spec, round.now, cluster, eligible, unmatched)
	if verdict == nil {
		return deadline, nil
	}
	// The write goes through a copy, so a lost write does not report the claim as expired.
	expired := claim.DeepCopy()
	meta.SetStatusCondition(&expired.Status.Conditions, metav1.Condition{
		Type:               kfclusterv1alpha1.ClusterClaimCondTypeExpired,
		Status:             metav1.ConditionTrue,
		Reason:             verdict.reason,
		Message:            verdict.message,
		ObservedGeneration: claim.Generation,
		LastTransitionTime: metav1.NewTime(round.now),
	})
	klog.V(2).InfoS("Expiring a cluster claim", "clusterClaim", claim.Name, "placementPolicy", klog.KObj(round.policy), "reason", verdict.reason)
	if err := r.Status().Update(ctx, expired); err != nil {
		if errors.IsNotFound(err) || errors.IsConflict(err) {
			return time.Time{}, nil
		}
		return time.Time{}, err
	}
	*claim = *expired
	reportClaimExpiry(round.policy, verdict.reason)
	if r.recorder != nil {
		r.recorder.Eventf(round.policy, claim, corev1.EventTypeWarning, EventReasonClaimExpired, "ExpireClaim", "%s", eventNote(fmt.Sprintf("cluster claim %s expired as %s: %s", claim.Name, verdict.reason, verdict.message)))
	}
	return time.Time{}, nil
}

// approveAutomatically stamps Approved on a claim whose class approves automatically, reporting
// whether it changed the claim. It runs at creation and again on every reconcile of a kept claim
// that has no Approved entry: approval is a second write after the create, so a controller stopped
// between the two would otherwise leave a claim no provider may act on and that, being unapproved,
// never expires. A claim that already carries an Approved entry -- an approver's, a denial, or this
// controller's own -- is left alone, as is a claim whose policy resolves to no class right now.
func approveAutomatically(claim *kfclusterv1alpha1.ClusterClaim, class *kfclusterv1alpha1.ClusterProviderClass, now time.Time) bool {
	if class == nil || class.Spec.ApprovalMode != kfclusterv1alpha1.ClusterClaimApprovalModeAutomatic ||
		meta.FindStatusCondition(claim.Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeApproved) != nil {
		return false
	}
	meta.SetStatusCondition(&claim.Status.Conditions, metav1.Condition{
		Type:               kfclusterv1alpha1.ClusterClaimCondTypeApproved,
		Status:             metav1.ConditionTrue,
		Reason:             kfclusterv1alpha1.ClusterClaimApprovedCondReasonAutomaticallyApproved,
		Message:            fmt.Sprintf("Approved automatically per the cluster provider class %s", class.Name),
		ObservedGeneration: claim.Generation,
		LastTransitionTime: metav1.NewTime(now),
	})
	return true
}

// countUnseenClaims counts, from the API server, the claims of the policy that the given cached list
// does not show.
func (r *Reconciler) countUnseenClaims(ctx context.Context, policy kfplacementv1alpha1.PlacementPolicyAccessor, seen []kfclusterv1alpha1.ClusterClaim) (int32, error) {
	owned, err := r.listClaimsUncached(ctx, policy)
	if err != nil {
		return 0, err
	}
	var unseen int32
	for _, claim := range owned {
		if !slices.ContainsFunc(seen, func(c kfclusterv1alpha1.ClusterClaim) bool { return c.UID == claim.UID }) {
			unseen++
		}
	}
	return unseen, nil
}

// checkClaimNameOwner checks that the claim holding a name this policy failed to create, if it is
// still there, belongs to the policy. The read is uncached, since the cache is what failed to show the occupant.
// A claim of another policy under the name is a user error, logged with the occupant's reference:
// the policy cannot issue the claim until the occupant is gone, and without the error its selector
// would stay unfulfilled with nothing saying why. The error ends the round, leaving any later
// selector's claim to the retry, which meets the same error until the occupant is gone.
func (r *Reconciler) checkClaimNameOwner(ctx context.Context, name string, policy kfplacementv1alpha1.PlacementPolicyAccessor) error {
	occupant := &kfclusterv1alpha1.ClusterClaim{}
	if err := r.uncachedReader.Get(ctx, client.ObjectKey{Name: name}, occupant); err != nil {
		if errors.IsNotFound(err) {
			// Gone since the create; its deletion event re-queues the policy, and that pass
			// issues the claim.
			return nil
		}
		return kferrors.NewAPIServerError(err, "failed to get the cluster claim occupying the name", false, "clusterClaim", name)
	}
	if !claimBelongsTo(occupant, policyReference(policy)) {
		return kferrors.NewUserError(nil, "the cluster claim name is taken by a claim that does not belong to the policy",
			"clusterClaim", name, "placementPolicy", klog.KObj(policy), "occupantPlacementPolicyRef", occupant.Spec.PlacementPolicyRef)
	}
	return nil
}

// reconcileClaimLabels restores the ownership labels on a kept claim. The controller itself finds
// a policy's claims through the immutable spec.placementPolicyRef, so a stripped or rewritten label
// never confuses the reconcile; the labels exist for external consumers -- a provisioner watching a
// policy's claims by label -- and a provisioner or user that mutated one would hide the claim from
// them. The labels are re-asserted here for the same reason the cleanup finalizer is re-asserted
// while claims exist: out-of-band drift on an object the controller owns should self-heal.
func (r *Reconciler) reconcileClaimLabels(ctx context.Context, claim *kfclusterv1alpha1.ClusterClaim, policy kfplacementv1alpha1.PlacementPolicyAccessor) error {
	want := claimOwnershipLabels(policy)
	drifted := false
	for k, v := range want {
		if claim.Labels[k] != v {
			drifted = true
			break
		}
	}
	if !drifted {
		return nil
	}
	if claim.Labels == nil {
		claim.Labels = make(map[string]string, len(want))
	}
	maps.Copy(claim.Labels, want)
	klog.V(2).InfoS("Restoring ownership labels on a cluster claim", "clusterClaim", claim.Name, "placementPolicy", klog.KObj(policy))
	// A conflict means another writer touched the claim; the claim watch re-queues the policy and
	// the repair retries then. A NotFound means the claim was withdrawn out from under us, which a
	// later pass reconciles.
	if err := r.Update(ctx, claim); err != nil && !errors.IsNotFound(err) && !errors.IsConflict(err) {
		return kferrors.NewAPIServerError(err, "failed to restore the ownership labels of the cluster claim", false, "clusterClaim", klog.KObj(claim))
	}
	return nil
}

// refreshClaimFreshness advances the claim's freshness marker when clusters joined after the
// last observation, reporting whether it did; provisioners use the marker to tell that the claim
// has been re-evaluated and is still wanted.
func refreshClaimFreshness(claim *kfclusterv1alpha1.ClusterClaim, mostRecent metav1.Time) bool {
	if mostRecent.IsZero() {
		return false
	}
	observed := claim.Status.LastObservedMostRecentClusterCreationTimestamp
	if observed != nil && !mostRecent.After(observed.Time) {
		return false
	}
	claim.Status.LastObservedMostRecentClusterCreationTimestamp = &mostRecent
	return true
}

// syncClaimStatus writes the freshness marker and the automatic approval in one status update,
// so that a conflict on one can never strand the other: the two are the only status fields this
// controller owns on a claim, and both are no-ops once in place, which is what terminates the
// claim-watch self-loop -- a write fires one echo reconcile, which then changes nothing here.
//
// Conflicts are expected steady-state once a provisioner co-writes the claim status; the
// provisioner's own write re-enqueues the policy through the claim watch, so the sync simply
// retries then. A NotFound means the claim was withdrawn out from under us, which a later pass
// reconciles.
func (r *Reconciler) syncClaimStatus(ctx context.Context, claim *kfclusterv1alpha1.ClusterClaim, class *kfclusterv1alpha1.ClusterProviderClass, mostRecent metav1.Time, now time.Time) error {
	refreshed := refreshClaimFreshness(claim, mostRecent)
	approved := approveAutomatically(claim, class, now)
	if !refreshed && !approved {
		return nil
	}
	if err := r.Status().Update(ctx, claim); err != nil && !errors.IsNotFound(err) && !errors.IsConflict(err) {
		return kferrors.NewAPIServerError(err, "failed to sync the status of the cluster claim", false, "clusterClaim", klog.KObj(claim))
	}
	return nil
}

// cleanupClaims withdraws every claim belonging to a policy that is being deleted, releasing
// the cleanup finalizer once none remain. The claim count that gates the finalizer release is
// read from the API server directly, not the informer cache: a claim created moments before
// the policy deletion might not have reached the cache yet, and releasing the finalizer on a
// stale zero would orphan it permanently (nothing else ever looks at claims of a gone policy).
func (r *Reconciler) cleanupClaims(ctx context.Context, policy kfplacementv1alpha1.PlacementPolicyAccessor) error {
	if !controllerutil.ContainsFinalizer(policy, claimCleanupFinalizer) {
		return nil
	}

	// The release decision cannot rest on the ownership labels: labels are mutable, and a claim
	// whose labels were stripped would vanish from a label-selected list, releasing the
	// finalizer over a claim that still exists -- permanently orphaned, since nothing else ever
	// looks at claims of a gone policy. The claim's spec.placementPolicyRef is immutable, so
	// every claim is listed and ownership is decided by the reference.
	owned, err := r.listClaimsUncached(ctx, policy)
	if err != nil {
		return err
	}
	remaining := 0
	for i := range owned {
		claim := &owned[i]
		if !claim.DeletionTimestamp.IsZero() {
			remaining++
			continue
		}
		klog.V(2).InfoS("Withdrawing a cluster claim of a deleted policy", "clusterClaim", claim.Name, "placementPolicy", klog.KObj(policy))
		// A claim fully removed between the list and the delete leaves nothing behind.
		gone, err := r.withdrawClaim(ctx, claim)
		if err != nil {
			return err
		}
		if !gone {
			remaining++
		}
	}
	if remaining > 0 {
		// Claims may be held in Terminating by provisioner finalizers; the watch on claims
		// re-queues the policy as they go away.
		return nil
	}

	controllerutil.RemoveFinalizer(policy, claimCleanupFinalizer)
	// Once the finalizer is gone the policy is deleted, and the reconcile that observes its
	// absence drops the metric series.
	return r.updatePolicy(ctx, policy, "failed to release the claim cleanup finalizer")
}

// reportCleanupWait says, on a policy whose deletion waits for its cluster claims, which claims it
// waits for: a provider that is not running holds its claim, and with it the policy and the
// namespace around it, and nothing else names the claim. The status is the place for it: no event
// can be created in a namespace that is being deleted. The Scheduled condition keeps its status
// and reason, which describe the last scheduling round; only its message changes.
func (r *Reconciler) reportCleanupWait(ctx context.Context, policy kfplacementv1alpha1.PlacementPolicyAccessor) error {
	if !controllerutil.ContainsFinalizer(policy, claimCleanupFinalizer) {
		// Released: the policy is gone, or about to be.
		return nil
	}
	claims, err := r.listClaims(ctx, policy)
	if err != nil {
		return err
	}
	scheduled := meta.FindStatusCondition(policy.GetStatus().Conditions, kfplacementv1alpha1.PlacementPolicyCondTypeScheduled)
	// Only a claim somebody holds is waited for: one without a finalizer is already gone, whatever
	// the cache still shows.
	names := make([]string, 0, len(claims))
	for i := range claims {
		if len(claims[i].Finalizers) > 0 {
			names = append(names, claims[i].Name)
		}
	}
	if len(names) == 0 || scheduled == nil {
		return nil
	}
	slices.Sort(names)
	message := fmt.Sprintf("The policy is being deleted, and its deletion waits for cluster claims %s to be released by their cluster providers", truncatedNameList(names))
	if scheduled.Message == message {
		return nil
	}
	scheduled.Message = message
	if err := r.Status().Update(ctx, policy); err != nil {
		return kferrors.NewAPIServerError(err, "failed to report the cluster claims a deleted placement policy waits for", false, "placementPolicy", klog.KObj(policy))
	}
	return nil
}

// ensureFinalizer adds the claim cleanup finalizer to the policy if not present yet.
func (r *Reconciler) ensureFinalizer(ctx context.Context, policy kfplacementv1alpha1.PlacementPolicyAccessor) error {
	if controllerutil.ContainsFinalizer(policy, claimCleanupFinalizer) {
		return nil
	}
	controllerutil.AddFinalizer(policy, claimCleanupFinalizer)
	return r.updatePolicy(ctx, policy, "failed to add the claim cleanup finalizer")
}

// claimBelongsTo reports whether a claim's immutable back-reference names the given policy.
// The API enforces the reference's immutability, which is what makes it, unlike the ownership
// labels, fit to gate the cleanup finalizer's release.
//
// The comparison deliberately ignores the reference's version: an API promotion keeps the group,
// kind, namespace, and name, and a version-strict comparison would orphan every outstanding claim
// the moment the policy API moved to a new version. The group is part of the identity: a claim
// naming another group's PlacementPolicy is not this policy's.
func claimBelongsTo(claim *kfclusterv1alpha1.ClusterClaim, ref *kfplacementv1alpha1.ObjectReference) bool {
	got := claim.Spec.PlacementPolicyRef
	if got == nil || ref == nil {
		return false
	}
	return got.APIGroup == ref.APIGroup && got.Kind == ref.Kind && got.Name == ref.Name && got.Namespace == ref.Namespace
}

// listClaims returns the cluster claims belonging to a policy, matched on the immutable
// spec.placementPolicyRef rather than the ownership labels.
//
// The labels are mutable: a provisioner or a user that removes or rewrites one would make the claim
// vanish from a label-selected list while spec.placementPolicyRef still names the policy. The live
// reconcile would then stop tracking a claim it still owns -- never withdrawing it once the selector
// is fulfilled, changed, or switched to KeepSearching -- and a provisioner could keep acting on it.
// Matching on the immutable reference, as the cleanup path already does, keeps that from happening.
//
// The list is served from the informer cache through the index on that reference (registered by
// fieldindexers.SetupWithHubAgentControllerManager), so a reconcile reads only its own policy's
// claims rather than every claim in the fleet. A claim the cache has yet to observe is picked up
// on the re-queue the claim watch fires, which is why the cache is acceptable here while the
// finalizer release, whose mistake would be permanent, reads through the uncached reader instead.
func (r *Reconciler) listClaims(ctx context.Context, policy kfplacementv1alpha1.PlacementPolicyAccessor) ([]kfclusterv1alpha1.ClusterClaim, error) {
	claims := &kfclusterv1alpha1.ClusterClaimList{}
	if err := r.List(ctx, claims, client.MatchingFields{
		fieldindexers.ClusterClaimOwnedByPlacementPolicyCustomFieldName: fieldindexers.ClusterClaimOwnedByPlacementPolicyCustomFieldVal(policyReference(policy)),
	}); err != nil {
		wrappedErr := kferrors.NewAPIServerError(err, "failed to list the cluster claims of the policy", true, "placementPolicy", klog.KObj(policy))
		klog.ErrorS(wrappedErr, "Failed to list cluster claims for the policy", kferrors.Args(wrappedErr)...)
		return nil, wrappedErr
	}
	return claims.Items, nil
}

// listClaimsUncached lists the policy's claims from the API server, matched on the immutable
// spec.placementPolicyRef rather than on the mutable labels.
func (r *Reconciler) listClaimsUncached(ctx context.Context, policy kfplacementv1alpha1.PlacementPolicyAccessor) ([]kfclusterv1alpha1.ClusterClaim, error) {
	claims := &kfclusterv1alpha1.ClusterClaimList{}
	if err := r.uncachedReader.List(ctx, claims); err != nil {
		wrappedErr := kferrors.NewAPIServerError(err, "failed to list the cluster claims of the policy", false, "placementPolicy", klog.KObj(policy))
		klog.ErrorS(wrappedErr, "Failed to list cluster claims for the policy", kferrors.Args(wrappedErr)...)
		return nil, wrappedErr
	}
	return claimsForPolicy(claims.Items, policy), nil
}

// claimsForPolicy returns the claims whose immutable reference names the policy.
func claimsForPolicy(all []kfclusterv1alpha1.ClusterClaim, policy kfplacementv1alpha1.PlacementPolicyAccessor) []kfclusterv1alpha1.ClusterClaim {
	ref := policyReference(policy)
	owned := make([]kfclusterv1alpha1.ClusterClaim, 0, len(all))
	for i := range all {
		if claimBelongsTo(&all[i], ref) {
			owned = append(owned, all[i])
		}
	}
	return owned
}

// releaseFinalizerIfNoClaims removes the cleanup finalizer from a live policy once no claim of it
// remains, confirmed against the API server. It mirrors the release in cleanupClaims: the finalizer
// exists only to withdraw claims before the policy is deleted, so once none remain it is safe to
// drop -- and dropping it is what keeps a claim-free policy deletable even after the feature is
// turned off. The count is read uncached because releasing the finalizer over a claim a stale cache
// has yet to show would orphan it, nothing ever looking at the claims of a gone policy.
func (r *Reconciler) releaseFinalizerIfNoClaims(ctx context.Context, policy kfplacementv1alpha1.PlacementPolicyAccessor) error {
	if !controllerutil.ContainsFinalizer(policy, claimCleanupFinalizer) {
		return nil
	}
	owned, err := r.listClaimsUncached(ctx, policy)
	if err != nil || len(owned) > 0 {
		return err
	}
	controllerutil.RemoveFinalizer(policy, claimCleanupFinalizer)
	return r.updatePolicy(ctx, policy, "failed to release the claim cleanup finalizer")
}

// updatePolicy writes the policy object, categorizing a failure as an API server error.
func (r *Reconciler) updatePolicy(ctx context.Context, policy kfplacementv1alpha1.PlacementPolicyAccessor, desc string) error {
	if err := r.Update(ctx, policy); err != nil {
		return kferrors.NewAPIServerError(err, desc, false, "placementPolicy", klog.KObj(policy))
	}
	return nil
}

// policyReference builds the claim's back-reference to its policy.
func policyReference(policy kfplacementv1alpha1.PlacementPolicyAccessor) *kfplacementv1alpha1.ObjectReference {
	kind := kfplacementv1alpha1.PlacementPolicyKind
	if policy.GetNamespace() == "" {
		kind = kfplacementv1alpha1.ClusterPlacementPolicyKind
	}
	return &kfplacementv1alpha1.ObjectReference{
		APIGroup:   kfplacementv1alpha1.GroupVersion.Group,
		APIVersion: kfplacementv1alpha1.GroupVersion.Version,
		Kind:       kind,
		Name:       policy.GetName(),
		Namespace:  policy.GetNamespace(),
	}
}
