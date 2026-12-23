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
	"context"
	"fmt"

	admv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	placementv1beta1 "github.com/kubefleet-dev/kubefleet/apis/placement/v1beta1"
	"github.com/kubefleet-dev/kubefleet/pkg/utils"
)

const (
	placementWritePolicyName = "fleet-protect-placement-internals"
	placementWriteComponent  = "placement-write-protection"
)

// WorkCleanupFinalizerChangedCEL identifies updates that must also pass the Work webhook.
const WorkCleanupFinalizerChangedCEL = `((has(object.metadata.finalizers) && "` + placementv1beta1.WorkFinalizer +
	`" in object.metadata.finalizers) != (has(oldObject.metadata.finalizers) && "` + placementv1beta1.WorkFinalizer +
	`" in oldObject.metadata.finalizers))`

type placementWritePolicy struct {
	writers            []string
	allowWorkFinalizer bool
	owner              metav1.OwnerReference
}

// EnsurePlacementWriteProtection installs the mandatory policy without involving the optional policy manager's garbage collection.
// Enable the Work finalizer exception only after its validating webhook has been installed.
func EnsurePlacementWriteProtection(ctx context.Context, c client.Client, writers []string, allowWorkFinalizer bool) error {
	var ns corev1.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: utils.FleetSystemNamespace}, &ns); err != nil {
		return fmt.Errorf("identify owner of placement write policy: %w", err)
	}
	g := &placementWritePolicy{
		writers:            writers,
		allowWorkFinalizer: allowWorkFinalizer,
		owner:              *metav1.NewControllerRef(&ns, corev1.SchemeGroupVersion.WithKind("Namespace")),
	}
	g.owner.BlockOwnerDeletion = nil
	m := PolicyManager{
		Client:                  c,
		enabledPolicyGenerators: map[string]ValidatingAdmissionPolicyGenerator{g.Name(): g},
	}
	_, _, err := m.createOrUpdatePoliciesAndBindingsForEnabledGenerators(ctx)
	return err
}

func (g *placementWritePolicy) Name() string { return placementWritePolicyName }

func (g *placementWritePolicy) Validate() error { return validateCELStringLiterals(g.writers...) }

func (g *placementWritePolicy) PoliciesWithBindings() ([]PolicyWithBindings, error) {
	trusted := LogicalOr(isFromUserGroup(adminUserGroup), isFromUserGroup(kubeadmAdminUserGroup))
	for _, writer := range g.writers {
		trusted.Add(isFromUsername(writer))
	}
	// The garbage collector and namespace controller must be able to delete dependents.
	cleanup := LogicalAnd(RawCELExpr(`request.operation == "DELETE"`), LogicalOr(
		isFromUsername(kubeControllerManagerUserName),
		isFromUsername("system:serviceaccount:kube-system:generic-garbage-collector"),
		isFromUsername("system:serviceaccount:kube-system:namespace-controller"),
	))
	allowed := LogicalOr(trusted, cleanup)
	if g.allowWorkFinalizer {
		// CEL constrains the candidate; the fail-closed webhook checks the entire object diff and member identity.
		allowed.Add(LogicalAnd(
			RawCELExpr(`request.operation == "UPDATE" && request.resource.resource == "works"`),
			isInNamespaceWithPrefix(utils.FleetMemberNamespacePrefix),
			RawCELExpr(WorkCleanupFinalizerChangedCEL),
			RawCELExpr(`object.?spec == oldObject.?spec &&
				object.metadata.?labels == oldObject.metadata.?labels &&
				object.metadata.?annotations == oldObject.metadata.?annotations &&
				object.metadata.?ownerReferences == oldObject.metadata.?ownerReferences`),
		))
	}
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
	metadata := func(name string) metav1.ObjectMeta {
		return metav1.ObjectMeta{
			Name:            name,
			Labels:          map[string]string{VAPComponentKubeFleetLabelKey: placementWriteComponent},
			OwnerReferences: []metav1.OwnerReference{g.owner},
		}
	}
	return []PolicyWithBindings{{
		Policy: &admv1.ValidatingAdmissionPolicy{
			ObjectMeta: metadata(placementWritePolicyName),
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
					Message:    "only trusted writers may modify Fleet placement internals (except assigned-member Work cleanup and Kubernetes garbage collection)",
					Reason:     ptr.To(metav1.StatusReasonForbidden),
				}},
			},
		},
		Bindings: []*admv1.ValidatingAdmissionPolicyBinding{{
			ObjectMeta: metadata(placementWritePolicyName),
			Spec: admv1.ValidatingAdmissionPolicyBindingSpec{
				PolicyName:        placementWritePolicyName,
				ValidationActions: []admv1.ValidationAction{admv1.Deny},
			},
		}},
	}}, nil
}
