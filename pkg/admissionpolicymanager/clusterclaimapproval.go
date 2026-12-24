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
	"strings"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	kfclusterv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/cluster/v1alpha1"
	"github.com/kubefleet-dev/kubefleet/pkg/utils/errors"
)

const (
	ClusterClaimApprovalVAPGeneratorName = "RestrictClusterClaimApproval"
)

const (
	clusterClaimApprovalVAPPolicyName        = "restrict-clusterclaim-approval"
	clusterClaimApprovalVAPPolicyBindingName = "restrict-clusterclaim-approval-binding"

	// approveVerb is the RBAC verb on clusterclaims that admits a requester to the Approved
	// condition; it is a virtual verb, the way "approve" on certificatesigningrequests is.
	approveVerb = "approve"
)

// Verify that ClusterClaimApprovalValidatingAdmissionPolicyGenerator implements the
// ValidatingAdmissionPolicyGenerator interface.
var _ ValidatingAdmissionPolicyGenerator = &ClusterClaimApprovalValidatingAdmissionPolicyGenerator{}

// ClusterClaimApprovalValidatingAdmissionPolicyGenerator generates a ValidatingAdmissionPolicy
// and its binding that give each part of a ClusterClaim's status its one writer.
//
// The Approved condition is reserved to approvers: a status update that adds, removes, or changes
// it is denied unless the requester is authorized for the "approve" verb on that ClusterClaim, the
// way CertificateSigningRequest approval is gated. Approvers are therefore managed in RBAC --
// granted and revoked live, and scoped per claim name if wanted -- and the hub agent, which stamps
// automatic approvals, needs the same verb in its ClusterRole; cluster admins hold every verb
// already.
//
// The rest is tied to permissions its writer already needs, so that being able to write claim
// status -- which an approver must -- is not enough to act as a provider or as KubeFleet. The
// Accepted and Completed conditions and the provisioned cluster name are a provider's: changing
// them takes the update verb on the ClusterClaim itself, which a provider holds for its finalizer.
// The Expired condition is KubeFleet's: changing it takes the delete verb on the ClusterClaim,
// which the hub agent holds to withdraw claims.
//
// The generator is not part of the default configuration: enabling it before the hub agent's
// ClusterRole carries the approve verb would deny the hub agent's own automatic approvals.
type ClusterClaimApprovalValidatingAdmissionPolicyGenerator struct{}

// Name returns the name of the generator, which is used to determine if a specific generator
// has been enabled or not.
func (g *ClusterClaimApprovalValidatingAdmissionPolicyGenerator) Name() string {
	return ClusterClaimApprovalVAPGeneratorName
}

// Validate validates the configuration of the generator, which has nothing to configure.
func (g *ClusterClaimApprovalValidatingAdmissionPolicyGenerator) Validate() error {
	return nil
}

// claimConditions returns a CEL expression that evaluates to the entries of the given types among the
// given object's status conditions, or an empty list when it has none.
func claimConditions(obj string, types ...string) string {
	return fmt.Sprintf(`(has(%[1]s.status) && has(%[1]s.status.conditions) ? %[1]s.status.conditions : []).filter(c, c.type in ["%[2]s"])`, obj, strings.Join(types, `", "`))
}

// provisionedClusterNameOf returns a CEL expression that evaluates to the cluster name the given
// object's status records, or "" when it records none.
func provisionedClusterNameOf(obj string) string {
	return fmt.Sprintf(`(has(%[1]s.status) && has(%[1]s.status.provisionedClusterName) ? %[1]s.status.provisionedClusterName : "")`, obj)
}

// mayOnClaim returns a CEL expression that checks the requester for a verb on the claim.
func mayOnClaim(verb string) CELExprTreeNode {
	return RawCELExpr(fmt.Sprintf(`authorizer.group("%s").resource("clusterclaims").name(object.metadata.name).check("%s").allowed()`, kfclusterv1alpha1.GroupVersion.Group, verb))
}

// PoliciesWithBindings generates a ValidatingAdmissionPolicy and its policy binding that denies a
// ClusterClaim status update changing a part of the status the requester may not write.
func (g *ClusterClaimApprovalValidatingAdmissionPolicyGenerator) PoliciesWithBindings() ([]PolicyWithBindings, error) {
	// Each rule allows the request if it leaves its part of the status as it found it. Conditions
	// are compared whole, byte for byte as serialized: a change to a status, reason, message,
	// observed generation, or transition time counts, and so would a differently spelled
	// timestamp, which no client library produces. Otherwise the request is allowed only from a
	// requester holding the verb; the check runs only on a change, since the OR short-circuits.
	unchanged := func(types ...string) CELExprTreeNode {
		return RawCELExpr(fmt.Sprintf("%s == %s", claimConditions("object", types...), claimConditions("oldObject", types...)))
	}
	providerTypes := []string{kfclusterv1alpha1.ClusterClaimCondTypeAccepted, kfclusterv1alpha1.ClusterClaimCondTypeCompleted}
	rules := []struct {
		unchanged CELExprTreeNode
		verb      string
		message   string
	}{
		{unchanged(kfclusterv1alpha1.ClusterClaimCondTypeApproved), approveVerb, "setting or changing the Approved condition of a ClusterClaim requires the approve verb on it"},
		{
			LogicalAnd(unchanged(providerTypes...), RawCELExpr(fmt.Sprintf("%s == %s", provisionedClusterNameOf("object"), provisionedClusterNameOf("oldObject")))),
			"update", "setting or changing the Accepted or Completed condition or the provisioned cluster name of a ClusterClaim requires the update verb on it",
		},
		{unchanged(kfclusterv1alpha1.ClusterClaimCondTypeExpired), "delete", "setting or changing the Expired condition of a ClusterClaim requires the delete verb on it"},
	}
	validations := make([]admissionregistrationv1.Validation, 0, len(rules))
	for _, rule := range rules {
		celExpr, err := LogicalOr(rule.unchanged, mayOnClaim(rule.verb)).Build()
		if err != nil {
			return nil, errors.Wraps(err, "failed to build CEL expression")
		}
		validations = append(validations, admissionregistrationv1.Validation{
			Expression: celExpr,
			Message:    rule.message,
			Reason:     ptr.To(metav1.StatusReasonForbidden),
		})
	}

	policy := &admissionregistrationv1.ValidatingAdmissionPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name: clusterClaimApprovalVAPPolicyName,
		},
		Spec: admissionregistrationv1.ValidatingAdmissionPolicySpec{
			FailurePolicy: ptr.To(admissionregistrationv1.Fail),
			MatchConstraints: &admissionregistrationv1.MatchResources{
				ResourceRules: []admissionregistrationv1.NamedRuleWithOperations{
					{
						RuleWithOperations: admissionregistrationv1.RuleWithOperations{
							Operations: []admissionregistrationv1.OperationType{
								admissionregistrationv1.Update,
							},
							Rule: admissionregistrationv1.Rule{
								APIGroups:   []string{kfclusterv1alpha1.GroupVersion.Group},
								APIVersions: []string{kfclusterv1alpha1.GroupVersion.Version},
								// Conditions live on the status subresource; a write to the main
								// resource cannot change them.
								Resources: []string{"clusterclaims/status"},
							},
						},
					},
				},
			},
			Validations: validations,
		},
	}

	binding := &admissionregistrationv1.ValidatingAdmissionPolicyBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name: clusterClaimApprovalVAPPolicyBindingName,
		},
		Spec: admissionregistrationv1.ValidatingAdmissionPolicyBindingSpec{
			PolicyName: clusterClaimApprovalVAPPolicyName,
			ValidationActions: []admissionregistrationv1.ValidationAction{
				admissionregistrationv1.Deny,
			},
		},
	}
	return []PolicyWithBindings{
		{
			Policy:   policy,
			Bindings: []*admissionregistrationv1.ValidatingAdmissionPolicyBinding{binding},
		},
	}, nil
}
