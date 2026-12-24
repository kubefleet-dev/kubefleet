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

package fulfiller

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	clusterv1beta1 "github.com/kubefleet-dev/kubefleet/apis/cluster/v1beta1"
	kfclusterv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/cluster/v1alpha1"
	kferrors "github.com/kubefleet-dev/kubefleet/pkg/utils/errors"
	"github.com/kubefleet-dev/kubefleet/pkg/utils/naming"
)

const (
	// defaultProvisioningTimeout applies when the class sets none, per the API doc.
	defaultProvisioningTimeout = time.Hour
	// MaxWithdrawalHold is how long a provider may hold a withdrawn claim before the contract
	// counts it as overrun; it is a reported bound, not an enforced one, since nothing but the
	// provider may remove its finalizer. The conformance suite asserts it.
	MaxWithdrawalHold = time.Hour
	// classRetryAfter is the wait before re-checking a claim whose class is missing; the class may
	// be on its way, and a missing class must never fail a claim.
	classRetryAfter = time.Minute
)

// Reconcile drives one claim through the contract: ignore what is not ours or not ready, accept,
// provision, report, and on withdrawal or expiry clean up what never joined.
//
// The claim is read from the API server rather than the cache. Claims are few (at most the fleet's
// concurrency limit), every transition here is a status write that re-enqueues the claim, and a
// round that starts on a cache lagging that write would repeat the provider call it just made and
// then conflict on its own status write. The uncached read keeps every provider call to one.
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	claim := &kfclusterv1alpha1.ClusterClaim{}
	if err := r.reader.Get(ctx, req.NamespacedName, claim); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, kferrors.NewAPIServerError(err, "failed to get the cluster claim", false, "clusterClaim", req.Name)
	}
	if claim.Spec.ClusterProviderClassName == "" {
		// Not stamped yet; the stamp is an update event.
		return ctrl.Result{}, nil
	}
	class := &kfclusterv1alpha1.ClusterProviderClass{}
	if err := r.Get(ctx, client.ObjectKey{Name: claim.Spec.ClusterProviderClassName}, class); err != nil {
		if apierrors.IsNotFound(err) {
			// Without the class there is no provisioner name to match and no parameters to hand
			// the provider, on withdrawal included; a missing class never fails a claim. KubeFleet
			// keeps a deleted class until every claim a provider accepted is released, so only an
			// unaccepted claim is expected here.
			klog.V(2).InfoS("The claim's class is missing; will check again", "clusterClaim", claim.Name, "class", claim.Spec.ClusterProviderClassName)
			return ctrl.Result{RequeueAfter: classRetryAfter}, nil
		}
		return ctrl.Result{}, kferrors.NewAPIServerError(err, "failed to get the cluster provider class", true, "clusterClaim", klog.KObj(claim))
	}
	if class.Spec.ProvisionerName != r.provisionerName {
		return ctrl.Result{}, nil
	}
	request := Request{
		ClaimName:                claim.Name,
		ClaimUID:                 claim.UID,
		ClusterName:              ClusterNameFor(claim),
		ClusterSelectorTerms:     claim.Spec.ClusterSelectorTerms,
		ClusterProviderClassName: class.Name,
		Parameters:               class.Spec.Parameters,
	}

	if !claim.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, r.withdrawn(ctx, claim, request)
	}
	if expired := meta.FindStatusCondition(claim.Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeExpired); expired != nil && expired.Status == metav1.ConditionTrue {
		return ctrl.Result{}, r.expired(ctx, claim, request, expired.Reason)
	}
	if isFailed(claim) {
		// The record of what happened; fail cleaned up already.
		return ctrl.Result{}, nil
	}
	if isDenied(claim) {
		return ctrl.Result{}, r.denied(ctx, claim, request)
	}
	if !meta.IsStatusConditionTrue(claim.Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeApproved) {
		// Not ours to act on yet; the approval is an update event.
		return ctrl.Result{}, nil
	}
	if meta.IsStatusConditionTrue(claim.Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeCompleted) {
		return ctrl.Result{}, nil
	}

	clusters := &clusterv1beta1.MemberClusterList{}
	if err := r.List(ctx, clusters); err != nil {
		return ctrl.Result{}, kferrors.NewAPIServerError(err, "failed to list member clusters", true, "clusterClaim", klog.KObj(claim))
	}
	if !accepted(claim) {
		if !class.DeletionTimestamp.IsZero() {
			// The class goes once the claims already accepted are released; a new one would hold it.
			klog.V(2).InfoS("The claim's class is being deleted; not accepting the claim", "clusterClaim", claim.Name, "class", class.Name)
			return ctrl.Result{RequeueAfter: classRetryAfter}, nil
		}
		if stale(claim, clusters.Items) {
			// KubeFleet re-evaluates a claim whenever a cluster joins and either withdraws it or
			// advances its marker; a stale claim is requeued, never failed, and staleness only
			// keeps a provision from starting, never from resuming.
			klog.V(2).InfoS("The claim is stale; waiting for KubeFleet to re-evaluate it", "clusterClaim", claim.Name)
			return ctrl.Result{RequeueAfter: r.pollInterval}, nil
		}
		if err := r.hold(ctx, claim, request.ClusterName); err != nil {
			return ctrl.Result{}, err
		}
	}
	if !meta.IsStatusConditionTrue(claim.Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeAccepted) {
		// The second half of acceptance, which a crash after the first half may have skipped. The
		// status write is resourceVersion-conditional, so an expiry stamped since the read makes
		// it conflict, and the retry sees the expiry before any provider call.
		if err := r.markAccepted(ctx, claim, request.ClusterName); err != nil {
			return ctrl.Result{}, err
		}
	}
	return r.provision(ctx, claim, class, request, clusters.Items)
}

// accepted reports whether this provider holds the claim: the finalizer is the durable half of
// acceptance, and is what KubeFleet looks at too.
func accepted(claim *kfclusterv1alpha1.ClusterClaim) bool {
	return controllerutil.ContainsFinalizer(claim, kfclusterv1alpha1.FulfillerFinalizer)
}

// isFailed reports whether the claim has failed.
func isFailed(claim *kfclusterv1alpha1.ClusterClaim) bool {
	completed := meta.FindStatusCondition(claim.Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeCompleted)
	return completed != nil && completed.Status == metav1.ConditionFalse && completed.Reason == kfclusterv1alpha1.ClusterClaimCompletedCondReasonFailed
}

// isDenied reports whether an approver has denied the claim. Approved=False is a denial whatever
// its reason: an approver that writes a reason of its own must not leave a cluster standing.
func isDenied(claim *kfclusterv1alpha1.ClusterClaim) bool {
	return meta.IsStatusConditionFalse(claim.Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeApproved)
}

// stale reports whether a cluster joined the fleet after KubeFleet last evaluated the claim. An
// unset marker means KubeFleet has not stamped it yet or the fleet had no clusters when the claim
// was issued; either way there is nothing to be stale against, so the claim is fresh. A cluster
// created in the same second as the marker is not newer: the marker is the newest cluster's own
// creation time, to the second.
func stale(claim *kfclusterv1alpha1.ClusterClaim, clusters []clusterv1beta1.MemberCluster) bool {
	observed := claim.Status.LastObservedMostRecentClusterCreationTimestamp
	if observed == nil {
		return false
	}
	for i := range clusters {
		if clusters[i].CreationTimestamp.After(observed.Time) {
			return true
		}
	}
	return false
}

// hold takes the claim: the cluster name and the finalizer go in one resourceVersion-conditional
// update of the claim itself, so an expiry stamped after the read makes this write conflict and
// the retry sees it. The Accepted condition follows in markAccepted, so that a crash in between
// is repaired on the next round rather than leaving a held claim with no acceptance clock.
func (r *Reconciler) hold(ctx context.Context, claim *kfclusterv1alpha1.ClusterClaim, clusterName string) error {
	if claim.Annotations == nil {
		claim.Annotations = make(map[string]string, 1)
	}
	claim.Annotations[kfclusterv1alpha1.ProvisionedClusterNameAnnotation] = clusterName
	controllerutil.AddFinalizer(claim, kfclusterv1alpha1.FulfillerFinalizer)
	if err := r.Update(ctx, claim); err != nil {
		return kferrors.NewAPIServerError(err, "failed to hold the cluster claim", false, "clusterClaim", klog.KObj(claim))
	}
	return nil
}

// markAccepted writes the Accepted condition, which starts the provisioningTimeout clock.
func (r *Reconciler) markAccepted(ctx context.Context, claim *kfclusterv1alpha1.ClusterClaim, clusterName string) error {
	meta.SetStatusCondition(&claim.Status.Conditions, metav1.Condition{
		Type:               kfclusterv1alpha1.ClusterClaimCondTypeAccepted,
		Status:             metav1.ConditionTrue,
		Reason:             kfclusterv1alpha1.ClusterClaimAcceptedCondReasonAccepted,
		Message:            fmt.Sprintf("Accepted by provider %s; the cluster will be named %s", r.provisionerName, clusterName),
		ObservedGeneration: claim.Generation,
	})
	if err := r.Status().Update(ctx, claim); err != nil {
		return kferrors.NewAPIServerError(err, "failed to accept the cluster claim", false, "clusterClaim", klog.KObj(claim))
	}
	r.event(claim, corev1.EventTypeNormal, "Accepted", "Accepted by provider %s", r.provisionerName)
	klog.V(2).InfoS("Accepted a cluster claim", "clusterClaim", claim.Name, "cluster", clusterName, "provisioner", r.provisionerName)
	return nil
}

// provision applies the identity rule and drives the provider. The order matters: a cluster
// carrying this claim's UID is this claim's own and is resumed, never remediated; an owned cluster
// of another UID that is registered but not eligible is the dark-cluster case the claim was
// re-issued for; otherwise the selector needs one more cluster.
func (r *Reconciler) provision(ctx context.Context, claim *kfclusterv1alpha1.ClusterClaim, class *kfclusterv1alpha1.ClusterProviderClass, request Request, clusters []clusterv1beta1.MemberCluster) (ctrl.Result, error) {
	var own, dark *clusterv1beta1.MemberCluster
	nameLabel := naming.LabelValue(claim.Name)
	for i := range clusters {
		cluster := &clusters[i]
		switch {
		case cluster.Labels[kfclusterv1alpha1.FulfilledClaimUIDLabel] == string(claim.UID):
			own = cluster
		case cluster.Labels[kfclusterv1alpha1.FulfilledClaimNameLabel] != nameLabel, !cluster.DeletionTimestamp.IsZero():
			// Another claim's cluster, or one on its way out: not a candidate for remediation.
		default:
			// The lowest name wins, so the remediation target and the Failed message do not
			// wander between two dark clusters from one round to the next.
			if eligible, _ := r.eligibility.IsEligible(cluster); !eligible && (dark == nil || cluster.Name < dark.Name) {
				dark = cluster
			}
		}
	}

	switch {
	case own != nil && !own.DeletionTimestamp.IsZero():
		// This claim's own cluster is being removed; reporting it fulfilled would name a cluster
		// that is leaving. Wait for it to go, within the provision bound, then provision again.
		return r.retryOrFail(ctx, claim, class, request, fmt.Errorf("cluster %s is being deleted", own.Name))
	case own != nil:
		// Registered: fulfilled, whether this round or a previous process did the work.
		return ctrl.Result{}, r.complete(ctx, claim, own.Name)
	case dark != nil:
		remediator, canRemediate := r.provisioner.(Remediator)
		if !canRemediate {
			return ctrl.Result{}, r.fail(ctx, claim, request, fmt.Sprintf("cluster %s is registered for this claim but not eligible for scheduling, and provider %s cannot remediate it; delete the MemberCluster to have a replacement provisioned", dark.Name, r.provisionerName))
		}
		if err := remediator.Remediate(ctx, request, dark); err != nil {
			return r.retryOrFail(ctx, claim, class, request, err)
		}
		// Remediation is observed through eligibility on a later round, within the same time
		// bound as a provision.
		return r.retryOrFail(ctx, claim, class, request, fmt.Errorf("cluster %s is being remediated", dark.Name))
	}

	if err := r.provisioner.Provision(ctx, request); err != nil {
		return r.retryOrFail(ctx, claim, class, request, err)
	}
	return ctrl.Result{}, r.complete(ctx, claim, request.ClusterName)
}

// retryOrFail turns a provider error into a retry, or into a failed claim when it is permanent
// or the class's provisioningTimeout has elapsed since provisioningStart.
func (r *Reconciler) retryOrFail(ctx context.Context, claim *kfclusterv1alpha1.ClusterClaim, class *kfclusterv1alpha1.ClusterProviderClass, request Request, err error) (ctrl.Result, error) {
	if IsPermanent(err) {
		return ctrl.Result{}, r.fail(ctx, claim, request, err.Error())
	}
	bound := defaultProvisioningTimeout
	if class.Spec.ProvisioningTimeout != nil {
		bound = class.Spec.ProvisioningTimeout.Duration
	}
	if start := provisioningStart(claim); !start.IsZero() && time.Since(start) > bound {
		return ctrl.Result{}, r.fail(ctx, claim, request, fmt.Sprintf("provisioning did not complete within %s; last error: %v", bound, err))
	}
	r.event(claim, corev1.EventTypeNormal, "Provisioning", "Still provisioning cluster %s: %v", request.ClusterName, err)
	klog.V(2).InfoS("Provisioning is still in progress", "clusterClaim", claim.Name, "cluster", request.ClusterName, "error", err)
	return ctrl.Result{RequeueAfter: r.pollInterval}, nil
}

// provisioningStart returns when the provisioningTimeout clock started: at acceptance, or at the
// approval if that is later, since a claim denied and then approved again starts over. It is zero
// for a claim not accepted yet.
func provisioningStart(claim *kfclusterv1alpha1.ClusterClaim) time.Time {
	accepted := meta.FindStatusCondition(claim.Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeAccepted)
	if accepted == nil {
		return time.Time{}
	}
	approved := meta.FindStatusCondition(claim.Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeApproved)
	if approved != nil && approved.LastTransitionTime.After(accepted.LastTransitionTime.Time) {
		return approved.LastTransitionTime.Time
	}
	return accepted.LastTransitionTime.Time
}

// complete reports the registered cluster on the claim.
func (r *Reconciler) complete(ctx context.Context, claim *kfclusterv1alpha1.ClusterClaim, clusterName string) error {
	claim.Status.ProvisionedClusterName = &clusterName
	meta.SetStatusCondition(&claim.Status.Conditions, metav1.Condition{
		Type:               kfclusterv1alpha1.ClusterClaimCondTypeCompleted,
		Status:             metav1.ConditionTrue,
		Reason:             kfclusterv1alpha1.ClusterClaimCompletedCondReasonFulfilled,
		Message:            fmt.Sprintf("Cluster %s is registered with the fleet", clusterName),
		ObservedGeneration: claim.Generation,
	})
	if err := r.Status().Update(ctx, claim); err != nil {
		return kferrors.NewAPIServerError(err, "failed to complete the cluster claim", false, "clusterClaim", klog.KObj(claim))
	}
	claimOutcomes.WithLabelValues(r.provisionerName, "fulfilled").Inc()
	r.event(claim, corev1.EventTypeNormal, "Fulfilled", "Cluster %s is registered", clusterName)
	klog.V(2).InfoS("Fulfilled a cluster claim", "clusterClaim", claim.Name, "cluster", clusterName)
	return nil
}

// fail ends the claim with a permanent failure. Partial infrastructure for this claim's own
// cluster is removed first, so that a held claim does not keep it around; the withdrawal-time
// deprovision remains the idempotent backstop. A cleanup that keeps erroring keeps the round
// erroring (with the controller's backoff) and the claim not yet failed, which the event reports.
func (r *Reconciler) fail(ctx context.Context, claim *kfclusterv1alpha1.ClusterClaim, request Request, message string) error {
	if err := r.deprovision(ctx, request); err != nil {
		r.event(claim, corev1.EventTypeWarning, "CleanupFailed", "Cannot clean up cluster %s before failing the claim: %v", request.ClusterName, err)
		return err
	}
	meta.SetStatusCondition(&claim.Status.Conditions, metav1.Condition{
		Type:               kfclusterv1alpha1.ClusterClaimCondTypeCompleted,
		Status:             metav1.ConditionFalse,
		Reason:             kfclusterv1alpha1.ClusterClaimCompletedCondReasonFailed,
		Message:            message,
		ObservedGeneration: claim.Generation,
	})
	if err := r.Status().Update(ctx, claim); err != nil {
		return kferrors.NewAPIServerError(err, "failed to mark the cluster claim as failed", false, "clusterClaim", klog.KObj(claim))
	}
	claimOutcomes.WithLabelValues(r.provisionerName, "failed").Inc()
	r.event(claim, corev1.EventTypeWarning, "Failed", "%s", message)
	klog.V(2).InfoS("Failed a cluster claim", "clusterClaim", claim.Name, "reason", message)
	return nil
}

// withdrawn handles a claim with a deletion timestamp. The claim's conditions are still readable,
// and they decide: a fulfilled claim's cluster belongs to its MemberCluster now, so only one that
// never joined and is not eligible now is deprovisioned (a withdrawal inside the join window);
// an in-flight or failed claim's cluster is removed; nothing else is ours.
func (r *Reconciler) withdrawn(ctx context.Context, claim *kfclusterv1alpha1.ClusterClaim, request Request) error {
	if !accepted(claim) {
		return nil
	}
	if time.Since(claim.DeletionTimestamp.Time) > MaxWithdrawalHold {
		klog.Warningf("Cluster claim %s has been withdrawn for longer than %s and is still held by provider %s", claim.Name, MaxWithdrawalHold, r.provisionerName)
	}
	if err := r.deprovision(ctx, request); err != nil {
		r.event(claim, corev1.EventTypeWarning, "CleanupFailed", "Cannot clean up cluster %s for the withdrawn claim: %v", request.ClusterName, err)
		return err
	}
	return r.release(ctx, claim)
}

// expired handles a claim KubeFleet marked expired while it still exists: a join timeout means
// the cluster is removed if it never joined, a not-matching cluster is left alone, and a pending
// timeout means nothing should have been started, so whatever the provider holds for the claim is
// removed (see deprovision), as it is on a provisioning timeout, which KubeFleet stamps on a claim
// this provider accepted and then neither fulfilled nor failed in time. In every case the claim is released; KubeFleet keeps it as the record.
func (r *Reconciler) expired(ctx context.Context, claim *kfclusterv1alpha1.ClusterClaim, request Request, reason string) error {
	if !accepted(claim) {
		return nil
	}
	if reason != kfclusterv1alpha1.ClusterClaimExpiredCondReasonNotMatching {
		if err := r.deprovision(ctx, request); err != nil {
			r.event(claim, corev1.EventTypeWarning, "CleanupFailed", "Cannot clean up cluster %s for the expired claim: %v", request.ClusterName, err)
			return err
		}
	}
	return r.release(ctx, claim)
}

// denied handles a claim an approver denied after this provider took it: its cluster is removed if
// it never joined. The claim stays held, like a failed one, since an approver may still approve it:
// that resumes a provision cut short, while a claim already fulfilled stays so, its cluster gone,
// until KubeFleet expires it at the joinTimeout.
func (r *Reconciler) denied(ctx context.Context, claim *kfclusterv1alpha1.ClusterClaim, request Request) error {
	if !accepted(claim) {
		return nil
	}
	if err := r.deprovision(ctx, request); err != nil {
		r.event(claim, corev1.EventTypeWarning, "CleanupFailed", "Cannot clean up cluster %s for the denied claim: %v", request.ClusterName, err)
		return err
	}
	return nil
}

// deprovision removes what the provider created for the claim. A cluster that joined the fleet
// belongs to its MemberCluster, whatever its eligibility is at this instant, and a cluster that is
// eligible now is one the policy controller is about to withdraw by rotation; while either stands
// for the claim nothing is removed, since a provider may tear down all of a claim's
// infrastructure at once. The registered clusters are found by the claim's UID label, which the
// provider sets when it registers one, and read from the API server, since the cache can lag the
// member agent's join by the very moment this decides. With none registered, Deprovision is still
// called with the derived name, as the provider may hold infrastructure for the claim; a cluster
// registered under that name for another claim is the provider's to leave in place, by the
// Provisioner contract.
func (r *Reconciler) deprovision(ctx context.Context, request Request) error {
	registered := &clusterv1beta1.MemberClusterList{}
	if err := r.reader.List(ctx, registered, client.MatchingLabels{kfclusterv1alpha1.FulfilledClaimUIDLabel: string(request.ClaimUID)}); err != nil {
		return kferrors.NewAPIServerError(err, "failed to list the member clusters of the claim", false, "clusterClaim", request.ClaimName)
	}
	if len(registered.Items) == 0 {
		cluster := &clusterv1beta1.MemberCluster{}
		switch err := r.reader.Get(ctx, client.ObjectKey{Name: request.ClusterName}, cluster); {
		case apierrors.IsNotFound(err), err == nil && cluster.Labels[kfclusterv1alpha1.FulfilledClaimUIDLabel] != string(request.ClaimUID):
			// Nothing registered for this claim under the derived name, but the provider may still
			// hold infrastructure for it; a cluster of another claim's is the provider's to leave.
			return r.deprovisionCluster(ctx, request)
		case err != nil:
			return kferrors.NewAPIServerError(err, "failed to get the member cluster", false, "memberCluster", request.ClusterName)
		}
		// Registered for this claim between the list and the get: it passes the same gate.
		registered.Items = append(registered.Items, *cluster)
	}
	for i := range registered.Items {
		cluster := &registered.Items[i]
		if joined(cluster) {
			klog.V(2).InfoS("Leaving a cluster that joined the fleet in place", "clusterClaim", request.ClaimName, "cluster", cluster.Name)
			return nil
		}
		if eligible, _ := r.eligibility.IsEligible(cluster); eligible {
			klog.V(2).InfoS("Leaving an eligible cluster in place", "clusterClaim", request.ClaimName, "cluster", cluster.Name)
			return nil
		}
	}
	for i := range registered.Items {
		named := request
		named.ClusterName = registered.Items[i].Name
		if err := r.deprovisionCluster(ctx, named); err != nil {
			return err
		}
	}
	return nil
}

// deprovisionCluster calls the provider's Deprovision for one cluster.
func (r *Reconciler) deprovisionCluster(ctx context.Context, request Request) error {
	if err := r.provisioner.Deprovision(ctx, request); err != nil {
		return err
	}
	klog.V(2).InfoS("Deprovisioned what the provider held for the claim", "clusterClaim", request.ClaimName, "cluster", request.ClusterName)
	return nil
}

// release drops the provider's finalizer.
func (r *Reconciler) release(ctx context.Context, claim *kfclusterv1alpha1.ClusterClaim) error {
	controllerutil.RemoveFinalizer(claim, kfclusterv1alpha1.FulfillerFinalizer)
	if err := r.Update(ctx, claim); err != nil && !apierrors.IsNotFound(err) {
		return kferrors.NewAPIServerError(err, "failed to release the cluster claim", false, "clusterClaim", klog.KObj(claim))
	}
	return nil
}

func (r *Reconciler) event(claim *kfclusterv1alpha1.ClusterClaim, eventType, reason, format string, args ...any) {
	if r.recorder != nil {
		r.recorder.Eventf(claim, nil, eventType, reason, "Fulfill", format, args...)
	}
}
