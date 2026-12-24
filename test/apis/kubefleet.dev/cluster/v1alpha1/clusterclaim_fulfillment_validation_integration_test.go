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

package v1alpha1

import (
	"fmt"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kfclusterv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/cluster/v1alpha1"
	placementv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/placement/v1alpha1"
)

// newClaim builds a minimal valid ClusterClaim; the caller registers cleanup.
func newClaim(name string) *kfclusterv1alpha1.ClusterClaim {
	return &kfclusterv1alpha1.ClusterClaim{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: kfclusterv1alpha1.ClusterClaimSpec{
			PlacementPolicyRef: &placementv1alpha1.ObjectReference{
				Name:       "app",
				Namespace:  "work",
				APIVersion: "v1alpha1",
				Kind:       placementv1alpha1.PlacementPolicyKind,
			},
		},
	}
}

func createClaim(claim *kfclusterv1alpha1.ClusterClaim) {
	Expect(hubClient.Create(ctx, claim)).Should(Succeed())
	DeferCleanup(func() {
		Expect(client.IgnoreNotFound(hubClient.Delete(ctx, claim))).Should(Succeed())
	})
}

// setCondition writes one condition onto the claim status and returns the update error.
func setCondition(claim *kfclusterv1alpha1.ClusterClaim, cond metav1.Condition) error {
	meta.SetStatusCondition(&claim.Status.Conditions, cond)
	return hubClient.Status().Update(ctx, claim)
}

func completed(status metav1.ConditionStatus, reason, message string) metav1.Condition {
	return metav1.Condition{Type: kfclusterv1alpha1.ClusterClaimCondTypeCompleted, Status: status, Reason: reason, Message: message}
}

func approved(status metav1.ConditionStatus, reason string) metav1.Condition {
	return metav1.Condition{Type: kfclusterv1alpha1.ClusterClaimCondTypeApproved, Status: status, Reason: reason}
}

var _ = Describe("Test ClusterClaim fulfillment API validation", func() {
	Context("the provider class name", func() {
		It("may be left unset, set once, and then never changed", func() {
			claim := newClaim("class-once")
			createClaim(claim)

			claim.Spec.ClusterProviderClassName = "standard"
			Expect(hubClient.Update(ctx, claim)).Should(Succeed(), "setting the class on a claim without one is the policy controller's own write")

			claim.Spec.ClusterProviderClassName = "other"
			Expect(hubClient.Update(ctx, claim)).Should(MatchError(ContainSubstring("the clusterProviderClassName field is immutable once set")))

			claim.Spec.ClusterProviderClassName = ""
			Expect(hubClient.Update(ctx, claim)).Should(MatchError(ContainSubstring("the clusterProviderClassName field is immutable once set")))
		})

		It("rejects an explicit empty string", func() {
			// An unstructured object, since the typed client would drop the empty string on the wire.
			raw := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{
				"placementPolicyRef":       map[string]any{"name": "app", "namespace": "work", "apiVersion": "v1alpha1", "kind": "PlacementPolicy"},
				"clusterProviderClassName": "",
			}}}
			raw.SetGroupVersionKind(kfclusterv1alpha1.GroupVersion.WithKind(kfclusterv1alpha1.ClusterClaimKind))
			raw.SetName("class-empty")
			Expect(hubClient.Create(ctx, raw)).Should(MatchError(ContainSubstring("should be at least 1 chars")))
		})
	})

	Context("the Completed condition", func() {
		It("requires a non-empty provisioned cluster name when True", func() {
			claim := newClaim("fulfilled-without-name")
			createClaim(claim)

			Expect(setCondition(claim, completed(metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimCompletedCondReasonFulfilled, ""))).
				Should(MatchError(ContainSubstring("provisionedClusterName must be set when the Completed condition is True")))

			claim.Status.ProvisionedClusterName = ptr.To("")
			Expect(hubClient.Status().Update(ctx, claim)).Should(MatchError(ContainSubstring("provisionedClusterName must be set when the Completed condition is True")))

			claim.Status.ProvisionedClusterName = ptr.To("c1")
			Expect(hubClient.Status().Update(ctx, claim)).Should(Succeed())
		})

		It("bounds the provisioned cluster name and keeps it once set", func() {
			claim := newClaim("cluster-name-pinned")
			createClaim(claim)

			claim.Status.ProvisionedClusterName = ptr.To(strings.Repeat("a", 64))
			Expect(hubClient.Status().Update(ctx, claim)).Should(MatchError(ContainSubstring("Too long")))

			claim.Status.ProvisionedClusterName = ptr.To(strings.Repeat("a", 63))
			Expect(hubClient.Status().Update(ctx, claim)).Should(Succeed())

			claim.Status.ProvisionedClusterName = ptr.To("c2")
			Expect(hubClient.Status().Update(ctx, claim)).Should(MatchError(ContainSubstring("provisionedClusterName cannot be changed once set")))

			claim.Status.ProvisionedClusterName = nil
			Expect(hubClient.Status().Update(ctx, claim)).Should(MatchError(ContainSubstring("provisionedClusterName cannot be changed once set")))
		})

		It("keeps a fulfilled claim fulfilled", func() {
			claim := newClaim("fulfilled-stays")
			createClaim(claim)
			claim.Status.ProvisionedClusterName = ptr.To("c1")
			Expect(setCondition(claim, approved(metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimApprovedCondReasonApproved))).Should(Succeed())
			Expect(setCondition(claim, completed(metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimCompletedCondReasonFulfilled, ""))).Should(Succeed())

			Expect(setCondition(claim, completed(metav1.ConditionFalse, kfclusterv1alpha1.ClusterClaimCompletedCondReasonFailed, "oops"))).
				Should(MatchError(ContainSubstring("a fulfilled cluster claim cannot be marked as not completed")))

			// Removing the Completed entry while the Approved entry stays is the same downgrade.
			meta.RemoveStatusCondition(&claim.Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeCompleted)
			Expect(hubClient.Status().Update(ctx, claim)).Should(MatchError(ContainSubstring("a fulfilled cluster claim cannot be marked as not completed")))

			claim.Status.Conditions = nil
			Expect(hubClient.Status().Update(ctx, claim)).Should(MatchError(ContainSubstring("a fulfilled cluster claim cannot be marked as not completed")))
		})

		It("keeps a failed claim failed, but lets its message change", func() {
			claim := newClaim("failed-stays")
			createClaim(claim)
			Expect(setCondition(claim, completed(metav1.ConditionFalse, kfclusterv1alpha1.ClusterClaimCompletedCondReasonFailed, "quota"))).Should(Succeed())

			Expect(setCondition(claim, completed(metav1.ConditionFalse, kfclusterv1alpha1.ClusterClaimCompletedCondReasonFailed, "quota, still"))).Should(Succeed())

			Expect(setCondition(claim, completed(metav1.ConditionFalse, "Retrying", "trying again"))).
				Should(MatchError(ContainSubstring("a failed cluster claim cannot be marked as anything else")))

			claim.Status.ProvisionedClusterName = ptr.To("c1")
			Expect(setCondition(claim, completed(metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimCompletedCondReasonFulfilled, ""))).
				Should(MatchError(ContainSubstring("a failed cluster claim cannot be marked as anything else")))

			meta.RemoveStatusCondition(&claim.Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeCompleted)
			Expect(hubClient.Status().Update(ctx, claim)).Should(MatchError(ContainSubstring("a failed cluster claim cannot be marked as anything else")))
		})
	})

	Context("the Expired condition", func() {
		It("stays expired", func() {
			claim := newClaim("expired-stays")
			createClaim(claim)
			Expect(setCondition(claim, approved(metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimApprovedCondReasonApproved))).Should(Succeed())
			expired := metav1.Condition{Type: kfclusterv1alpha1.ClusterClaimCondTypeExpired, Status: metav1.ConditionTrue, Reason: kfclusterv1alpha1.ClusterClaimExpiredCondReasonPendingTimeout}
			Expect(setCondition(claim, expired)).Should(Succeed())

			expired.Status = metav1.ConditionFalse
			Expect(setCondition(claim, expired)).Should(MatchError(ContainSubstring("an expired cluster claim cannot be marked as not expired")))

			meta.RemoveStatusCondition(&claim.Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeExpired)
			Expect(hubClient.Status().Update(ctx, claim)).Should(MatchError(ContainSubstring("an expired cluster claim cannot be marked as not expired")))

			claim.Status.Conditions = nil
			Expect(hubClient.Status().Update(ctx, claim)).Should(MatchError(ContainSubstring("an expired cluster claim cannot be marked as not expired")))
		})
	})

	Context("the Approved condition", func() {
		It("may be denied and then approved after all", func() {
			claim := newClaim("denied-then-approved")
			createClaim(claim)
			Expect(setCondition(claim, approved(metav1.ConditionFalse, kfclusterv1alpha1.ClusterClaimApprovedCondReasonDenied))).Should(Succeed())
			Expect(setCondition(claim, approved(metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimApprovedCondReasonApproved))).Should(Succeed())
		})

		It("accepts every reason the contract defines", func() {
			claim := newClaim("all-reasons")
			createClaim(claim)
			claim.Status.ProvisionedClusterName = ptr.To("c1")
			for _, cond := range []metav1.Condition{
				approved(metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimApprovedCondReasonAutomaticallyApproved),
				{Type: kfclusterv1alpha1.ClusterClaimCondTypeAccepted, Status: metav1.ConditionTrue, Reason: kfclusterv1alpha1.ClusterClaimAcceptedCondReasonAccepted},
				completed(metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimCompletedCondReasonFulfilled, ""),
				{Type: kfclusterv1alpha1.ClusterClaimCondTypeExpired, Status: metav1.ConditionTrue, Reason: kfclusterv1alpha1.ClusterClaimExpiredCondReasonJoinTimeout},
			} {
				Expect(setCondition(claim, cond)).Should(Succeed(), "condition %s/%s", cond.Type, cond.Reason)
			}
		})
	})

	Context("the terminal tuples", func() {
		It("requires the Fulfilled reason on a True Completed condition", func() {
			claim := newClaim("completed-reason")
			createClaim(claim)
			claim.Status.ProvisionedClusterName = ptr.To("c1")
			Expect(setCondition(claim, completed(metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimCompletedCondReasonFailed, ""))).
				Should(MatchError(ContainSubstring("the Completed condition must carry the Fulfilled reason when True")))
		})

		It("requires a contract reason on a True Expired condition", func() {
			claim := newClaim("expired-reason")
			createClaim(claim)
			Expect(setCondition(claim, metav1.Condition{Type: kfclusterv1alpha1.ClusterClaimCondTypeExpired, Status: metav1.ConditionTrue, Reason: "Bogus"})).
				Should(MatchError(ContainSubstring("the Expired condition must carry the PendingTimeout, ProvisioningTimeout, JoinTimeout, or NotMatching reason when True")))
		})

		It("refuses to drop the status object, which would bypass the terminal pins", func() {
			claim := newClaim("status-null")
			createClaim(claim)
			claim.Status.ProvisionedClusterName = ptr.To("c1")
			Expect(setCondition(claim, completed(metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimCompletedCondReasonFulfilled, ""))).Should(Succeed())
			Expect(hubClient.Status().Patch(ctx, claim, client.RawPatch(types.MergePatchType, []byte(`{"status":null}`)))).
				Should(MatchError(ContainSubstring("the status of a cluster claim cannot be removed")))
		})
	})

	Context("the conditions list", func() {
		It("holds up to sixteen conditions", func() {
			claim := newClaim("sixteen")
			createClaim(claim)
			for i := range 16 {
				claim.Status.Conditions = append(claim.Status.Conditions, metav1.Condition{
					Type: fmt.Sprintf("Provider%d", i), Status: metav1.ConditionTrue, Reason: "Set", LastTransitionTime: metav1.Now(),
				})
			}
			Expect(hubClient.Status().Update(ctx, claim)).Should(Succeed())

			claim.Status.Conditions = append(claim.Status.Conditions, metav1.Condition{
				Type: "Provider16", Status: metav1.ConditionTrue, Reason: "Set", LastTransitionTime: metav1.Now(),
			})
			Expect(hubClient.Status().Update(ctx, claim)).Should(MatchError(ContainSubstring("must have at most 16 items")))
		})
	})
})
