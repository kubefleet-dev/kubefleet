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

	admv1 "k8s.io/api/admissionregistration/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	placementv1beta1 "github.com/kubefleet-dev/kubefleet/apis/placement/v1beta1"
	"github.com/kubefleet-dev/kubefleet/pkg/utils"
)

const (
	PlacementWriteVAPGeneratorName = "ProtectPlacementInternals"

	placementWritePolicyName        = "fleet-builtin-protect-placement-internals"
	placementWritePolicyBindingName = "fleet-builtin-protect-placement-internals-binding"
)

// PlacementWriteValidatingAdmissionPolicyGenerator protects Fleet's internal placement objects.
type PlacementWriteValidatingAdmissionPolicyGenerator struct {
	WhitelistedUsernames []string
}

func (g *PlacementWriteValidatingAdmissionPolicyGenerator) Name() string {
	return PlacementWriteVAPGeneratorName
}

func (g *PlacementWriteValidatingAdmissionPolicyGenerator) Validate() error {
	return validateCELStringLiterals(g.WhitelistedUsernames...)
}

func workCleanupFinalizerOnly() CELExprTreeNode {
	return LogicalAnd(
		finalizerPresenceChanged(placementv1beta1.WorkFinalizer),
		otherFinalizersUnchanged(placementv1beta1.WorkFinalizer),
		objectFieldUnchanged("?spec"),
		objectFieldUnchanged("metadata.?labels"),
		objectFieldUnchanged("metadata.?annotations"),
		objectFieldUnchanged("metadata.?ownerReferences"),
	)
}

func finalizerPresenceChanged(finalizer string) CELExprTreeNode {
	return RawCELExpr(fmt.Sprintf(`object.metadata.?finalizers.orValue([]).exists(f, f == "%[1]s") !=
		oldObject.metadata.?finalizers.orValue([]).exists(f, f == "%[1]s")`, finalizer))
}

func otherFinalizersUnchanged(finalizer string) CELExprTreeNode {
	return RawCELExpr(fmt.Sprintf(`object.metadata.?finalizers.orValue([]).filter(f, f != "%[1]s") ==
		oldObject.metadata.?finalizers.orValue([]).filter(f, f != "%[1]s")`, finalizer))
}

func objectFieldUnchanged(path string) CELExprTreeNode {
	return RawCELExpr(fmt.Sprintf(`object.%[1]s == oldObject.%[1]s`, path))
}

func (g *PlacementWriteValidatingAdmissionPolicyGenerator) PoliciesWithBindings() ([]PolicyWithBindings, error) {
	trusted := LogicalOr(isFromUserGroup(adminUserGroup), isFromUserGroup(kubeadmAdminUserGroup))
	for _, writer := range g.WhitelistedUsernames {
		trusted.Add(isFromUsername(writer))
	}
	// The garbage collector and namespace controller must be able to delete dependents.
	cleanup := LogicalAnd(RawCELExpr(`request.operation == "DELETE"`), LogicalOr(
		isFromUsername(kubeControllerManagerUserName),
		isFromUsername("system:serviceaccount:kube-system:generic-garbage-collector"),
		isFromUsername("system:serviceaccount:kube-system:namespace-controller"),
	))
	// Member agents toggle the Work cleanup finalizer; per-namespace member RBAC limits who can do so.
	memberCleanup := LogicalAnd(
		RawCELExpr(`request.operation == "UPDATE"`),
		RawCELExpr(`request.resource.resource == "works"`),
		isInNamespaceWithPrefix(utils.FleetMemberNamespacePrefix),
		workCleanupFinalizerOnly(),
	)
	allowed := LogicalOr(trusted, cleanup, memberCleanup)
	expression, err := allowed.Build()
	if err != nil {
		return nil, err
	}

	rule := func(operations []admv1.OperationType, resources ...string) admv1.NamedRuleWithOperations {
		return admv1.NamedRuleWithOperations{RuleWithOperations: admv1.RuleWithOperations{
			Operations: operations,
			Rule: admv1.Rule{
				APIGroups:   []string{placementv1beta1.GroupVersion.Group},
				APIVersions: []string{"*"},
				Resources:   resources,
			},
		}}
	}
	return []PolicyWithBindings{{
		Policy: &admv1.ValidatingAdmissionPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: placementWritePolicyName},
			Spec: admv1.ValidatingAdmissionPolicySpec{
				FailurePolicy: ptr.To(admv1.Fail),
				MatchConstraints: &admv1.MatchResources{
					ResourceRules: []admv1.NamedRuleWithOperations{
						rule([]admv1.OperationType{admv1.Create, admv1.Update, admv1.Delete},
							"works", "resourcebindings", "clusterresourcebindings", "resourcesnapshots", "clusterresourcesnapshots"),
						rule([]admv1.OperationType{admv1.Update},
							"resourcebindings/status", "clusterresourcebindings/status", "resourcesnapshots/status", "clusterresourcesnapshots/status"),
					},
				},
				Validations: []admv1.Validation{{
					Expression: expression,
					Message:    "only trusted writers may modify Fleet placement internals (except member Work cleanup finalizer changes and Kubernetes garbage collection)",
					Reason:     ptr.To(metav1.StatusReasonForbidden),
				}},
			},
		},
		Bindings: []*admv1.ValidatingAdmissionPolicyBinding{{
			ObjectMeta: metav1.ObjectMeta{Name: placementWritePolicyBindingName},
			Spec: admv1.ValidatingAdmissionPolicyBindingSpec{
				PolicyName:        placementWritePolicyName,
				ValidationActions: []admv1.ValidationAction{admv1.Deny},
			},
		}},
	}}, nil
}
