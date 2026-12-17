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

package admissionpolicymanager

import (
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kfclusterv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/cluster/v1alpha1"
	kfplacementv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/placement/v1alpha1"
	"github.com/kubefleet-dev/kubefleet/pkg/utils"
)

const (
	hubAgentUsername  = "system:serviceaccount:fleet-system:hub-agent-sa"
	approverUsername  = "approver"
	approverUserGroup = "claim-approvers"
	tenantUsername    = "tenant"
	fulfillerUsername = "system:serviceaccount:fleet-system:reference-fulfiller"

	claimWriterRole     = "clusterclaim-status-writer"
	claimApproverRole   = "clusterclaim-approver"
	claimProviderRole   = "clusterclaim-provider"
	claimWithdrawerRole = "clusterclaim-withdrawer"
)

// The policy gives each part of a ClusterClaim's status its writer; who may write it is the whole
// point, so every request here comes from an impersonated identity. Only system:masters may
// impersonate, which the envtest admin credentials are. Every identity may write claim status,
// so RBAC alone never denies a request here; the approve verb is what separates approvers, the
// update verb on the claim providers, and the delete verb the hub agent.
var _ = Describe("ClusterClaim approval policy effects", Ordered, func() {
	var (
		asApprover, asGroupApprover, asHubAgent, asTenant, asFulfiller client.Client
		claim                                                          *kfclusterv1alpha1.ClusterClaim
	)

	approved := func(status metav1.ConditionStatus, reason string) *metav1.Condition {
		return &metav1.Condition{Type: kfclusterv1alpha1.ClusterClaimCondTypeApproved, Status: status, Reason: reason, Message: "by test"}
	}
	// latestClaim re-reads the claim as the admin, so that each attempt is judged on the condition
	// change alone and not on a stale resourceVersion.
	latestClaim := func() *kfclusterv1alpha1.ClusterClaim {
		latest := &kfclusterv1alpha1.ClusterClaim{}
		Expect(hubUncachedClient.Get(ctx, client.ObjectKeyFromObject(claim), latest)).To(Succeed())
		return latest
	}
	// setCondition writes the claim status as the given identity, setting one condition and/or
	// removing one.
	setCondition := func(as client.Client, cond *metav1.Condition, remove string, opts ...client.SubResourceUpdateOption) error {
		latest := latestClaim()
		if cond != nil {
			meta.SetStatusCondition(&latest.Status.Conditions, *cond)
		}
		if remove != "" {
			meta.RemoveStatusCondition(&latest.Status.Conditions, remove)
		}
		return as.Status().Update(ctx, latest, opts...)
	}
	expectPolicyDenied := func(err error, what string) {
		GinkgoHelper()
		Expect(wantDeniedByPolicy(err, clusterClaimApprovalVAPPolicyName, wantClaimApprovalDenialMsg)).To(Succeed(), what)
	}
	approvedReasonIs := func(reason string) {
		GinkgoHelper()
		cond := meta.FindStatusCondition(latestClaim().Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeApproved)
		if reason == "" {
			Expect(cond).To(BeNil())
			return
		}
		Expect(cond).ToNot(BeNil())
		Expect(cond.Reason).To(Equal(reason))
	}

	BeforeAll(func() {
		By("Granting every identity the RBAC to write claim status, and each role its own verb")
		rules := func(resource string, verbs ...string) []rbacv1.PolicyRule {
			return []rbacv1.PolicyRule{{APIGroups: []string{kfclusterv1alpha1.GroupVersion.Group}, Resources: []string{resource}, Verbs: verbs}}
		}
		approvers := []rbacv1.Subject{userSubject(approverUsername), groupSubject(approverUserGroup), userSubject(hubAgentUsername)}
		grantClusterWidePermissions(claimWriterRole, append(rules("clusterclaims", "get"), rules("clusterclaims/status", "update", "patch")...), append(approvers, userSubject(tenantUsername), userSubject(fulfillerUsername))...)
		DeferCleanup(revokeClusterWidePermissions, claimWriterRole)
		grantClusterWidePermissions(claimApproverRole, rules("clusterclaims", approveVerb), approvers...)
		DeferCleanup(revokeClusterWidePermissions, claimApproverRole)
		grantClusterWidePermissions(claimProviderRole, rules("clusterclaims", "update"), userSubject(fulfillerUsername), userSubject(hubAgentUsername))
		DeferCleanup(revokeClusterWidePermissions, claimProviderRole)
		grantClusterWidePermissions(claimWithdrawerRole, rules("clusterclaims", "delete"), userSubject(hubAgentUsername))
		DeferCleanup(revokeClusterWidePermissions, claimWithdrawerRole)

		asApprover = impersonatedClient(approverUsername)
		asGroupApprover = impersonatedClient("someone-else", approverUserGroup)
		asHubAgent = impersonatedClient(hubAgentUsername)
		asTenant = impersonatedClient(tenantUsername)
		asFulfiller = impersonatedClient(fulfillerUsername)

		claim = &kfclusterv1alpha1.ClusterClaim{
			ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("claim-%s", utils.RandStr())},
			Spec: kfclusterv1alpha1.ClusterClaimSpec{
				PlacementPolicyRef: &kfplacementv1alpha1.ObjectReference{APIVersion: kfplacementv1alpha1.GroupVersion.String(), Kind: "PlacementPolicy", Name: "app", Namespace: "work"},
			},
		}
		Expect(hubUncachedClient.Create(ctx, claim)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(hubUncachedClient.Delete(ctx, claim))).To(Succeed()) })

		By("Waiting for the policy to take effect, without persisting anything")
		waitUntilPolicyIsEnforced(func() error {
			return setCondition(asTenant, approved(metav1.ConditionTrue, "Probe"), "", client.DryRunAll)
		}, clusterClaimApprovalVAPPolicyName, wantClaimApprovalDenialMsg)
		approvedReasonIs("")
	})

	It("lets a provider accept the claim without touching Approved", func() {
		Expect(setCondition(asFulfiller, &metav1.Condition{Type: kfclusterv1alpha1.ClusterClaimCondTypeAccepted, Status: metav1.ConditionTrue, Reason: kfclusterv1alpha1.ClusterClaimAcceptedCondReasonAccepted}, "")).To(Succeed())
		approvedReasonIs("")
	})

	It("denies a tenant setting Approved, by update and by patch", func() {
		expectPolicyDenied(setCondition(asTenant, approved(metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimApprovedCondReasonApproved), ""), "update")

		latest := latestClaim()
		patched := latest.DeepCopy()
		meta.SetStatusCondition(&patched.Status.Conditions, *approved(metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimApprovedCondReasonApproved))
		expectPolicyDenied(asTenant.Status().Patch(ctx, patched, client.MergeFrom(latest)), "patch")
		approvedReasonIs("")
	})

	It("ignores Approved on a write to the main resource, which cannot reach the status", func() {
		latest := latestClaim()
		meta.SetStatusCondition(&latest.Status.Conditions, *approved(metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimApprovedCondReasonApproved))
		Expect(asFulfiller.Update(ctx, latest)).To(Succeed(), "the policy matches the status subresource only; the main resource drops the status")
		approvedReasonIs("")
	})

	It("lets the hub agent stamp an automatic approval", func() {
		Expect(setCondition(asHubAgent, approved(metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimApprovedCondReasonAutomaticallyApproved), "")).To(Succeed())
		approvedReasonIs(kfclusterv1alpha1.ClusterClaimApprovedCondReasonAutomaticallyApproved)
	})

	It("denies a tenant changing or removing an existing Approved entry, but not other writes", func() {
		expectPolicyDenied(setCondition(asTenant, approved(metav1.ConditionFalse, kfclusterv1alpha1.ClusterClaimApprovedCondReasonDenied), ""), "changing")
		expectPolicyDenied(setCondition(asTenant, nil, kfclusterv1alpha1.ClusterClaimCondTypeApproved), "removing")
		approvedReasonIs(kfclusterv1alpha1.ClusterClaimApprovedCondReasonAutomaticallyApproved)

		latest := latestClaim()
		latest.Status.LastObservedMostRecentClusterCreationTimestamp = ptr.To(metav1.Now())
		Expect(asTenant.Status().Update(ctx, latest)).To(Succeed(), "a write that leaves every guarded part as it found it passes")
	})

	It("reserves the provider's conditions and the cluster name to identities that may update the claim", func() {
		completed := &metav1.Condition{Type: kfclusterv1alpha1.ClusterClaimCondTypeCompleted, Status: metav1.ConditionTrue, Reason: kfclusterv1alpha1.ClusterClaimCompletedCondReasonFulfilled}
		complete := func(as client.Client) error {
			latest := latestClaim()
			meta.SetStatusCondition(&latest.Status.Conditions, *completed)
			latest.Status.ProvisionedClusterName = ptr.To("cluster-1")
			return as.Status().Update(ctx, latest)
		}
		for _, as := range []client.Client{asTenant, asApprover} {
			Expect(wantDeniedByPolicy(complete(as), clusterClaimApprovalVAPPolicyName, wantClaimProviderDenialMsg)).To(Succeed(), "completing")
			Expect(wantDeniedByPolicy(setCondition(as, nil, kfclusterv1alpha1.ClusterClaimCondTypeAccepted), clusterClaimApprovalVAPPolicyName, wantClaimProviderDenialMsg)).To(Succeed(), "removing Accepted")
		}
		Expect(complete(asFulfiller)).To(Succeed())
	})

	It("reserves the Expired condition to identities that may delete the claim", func() {
		expired := &metav1.Condition{Type: kfclusterv1alpha1.ClusterClaimCondTypeExpired, Status: metav1.ConditionTrue, Reason: kfclusterv1alpha1.ClusterClaimExpiredCondReasonJoinTimeout}
		for _, as := range []client.Client{asTenant, asApprover, asFulfiller} {
			Expect(wantDeniedByPolicy(setCondition(as, expired, ""), clusterClaimApprovalVAPPolicyName, wantClaimExpiryDenialMsg)).To(Succeed())
		}
		Expect(setCondition(asHubAgent, expired, "")).To(Succeed())
	})

	It("lets an approver, by name or by group, overrule the approval", func() {
		Expect(setCondition(asApprover, approved(metav1.ConditionFalse, kfclusterv1alpha1.ClusterClaimApprovedCondReasonDenied), "")).To(Succeed())
		approvedReasonIs(kfclusterv1alpha1.ClusterClaimApprovedCondReasonDenied)
		Expect(setCondition(asGroupApprover, approved(metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimApprovedCondReasonApproved), "")).To(Succeed())
		approvedReasonIs(kfclusterv1alpha1.ClusterClaimApprovedCondReasonApproved)
		Expect(setCondition(asApprover, nil, kfclusterv1alpha1.ClusterClaimCondTypeApproved)).To(Succeed())
		approvedReasonIs("")
	})

	It("garbage-collects the policy when the generator is no longer configured", func() {
		// The manager is started once per hub agent run; a later run without the generator must
		// take the policy down with it, since nothing else owns it. The suite's own manager is
		// restarted afterwards so that the other container finds the policy it expects, whichever
		// order the containers run in.
		DeferCleanup(func() {
			manager, err := New(hubUncachedClient, suitePolicyGeneratorConfigs())
			Expect(err).ToNot(HaveOccurred())
			Expect(manager.Start(ctx)).To(Succeed())
		})
		// Only this generator is dropped: the other policies are rewritten unchanged, so specs that
		// run next never meet a policy the API server has not caught up on.
		withoutApproval := suitePolicyGeneratorConfigs()
		withoutApproval.ClusterClaimApprovalVAPGeneratorConfig = nil
		manager, err := New(hubUncachedClient, withoutApproval)
		Expect(err).ToNot(HaveOccurred())
		Expect(manager.Start(ctx)).To(Succeed())
		Eventually(func() bool {
			policyErr := hubUncachedClient.Get(ctx, client.ObjectKey{Name: clusterClaimApprovalVAPPolicyName}, &admissionregistrationv1.ValidatingAdmissionPolicy{})
			bindingErr := hubUncachedClient.Get(ctx, client.ObjectKey{Name: clusterClaimApprovalVAPPolicyBindingName}, &admissionregistrationv1.ValidatingAdmissionPolicyBinding{})
			return apierrors.IsNotFound(policyErr) && apierrors.IsNotFound(bindingErr)
		}, eventuallyDuration, eventuallyInterval).Should(BeTrue())
		Eventually(func() error {
			return setCondition(asTenant, approved(metav1.ConditionTrue, "Unguarded"), "", client.DryRunAll)
		}, eventuallyDuration, eventuallyInterval).Should(Succeed(), "with the policy gone, RBAC alone decides")
	})
})
