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
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kfclusterv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/cluster/v1alpha1"
	kfplacementv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/placement/v1alpha1"
)

// Values shared by the class specs.
const (
	testProvisionerName = "test.kubefleet.dev"
	testRegion          = "eastus"
	testOtherRegion     = "westus"
	testThirdRegion     = "australiaeast"
	// testLifecycleNamespace holds the policies of the claim lifecycle specs.
	testLifecycleNamespace = "work"
	testClassName          = "standard"
	testClaimName          = "claim"
	testEnvValue           = "prod"
	testThreeName          = "three"
	testEnvLabel           = "env"
	isDefaultClassValue    = "true"
)

// openClass builds the class most tests in this package issue their claims to.
func openClass() *kfclusterv1alpha1.ClusterProviderClass {
	return classNamed("open")
}

func classNamed(name string) *kfclusterv1alpha1.ClusterProviderClass {
	return &kfclusterv1alpha1.ClusterProviderClass{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:       kfclusterv1alpha1.ClusterProviderClassSpec{ProvisionerName: testProvisionerName},
	}
}

// TestDesiredClaimsNoClass pins that a policy with no class gets no claim issued -- yet the claim
// stays wanted, so an outstanding one is kept -- and that the note says why, and nothing when no
// claim is wanted.
func TestDesiredClaimsNoClass(t *testing.T) {
	policy := policyFor("app", "tenant-a")
	regionTerms := func(region string) []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm {
		return []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm{{MatchLabels: map[string]string{regionLabel: region}}}
	}
	unfulfilled := func(terms []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm) selectorOutcome {
		return selectorOutcome{counts: resolvedCounts{desired: 1, minimum: 1}, terms: terms, whenUnfulfilled: kfplacementv1alpha1.WhenUnfulfilledOptionAddClusterClaim}
	}
	satisfied := func(terms []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm) selectorOutcome {
		o := unfulfilled(terms)
		o.matched = []string{"a"}
		return o
	}
	const noClass = "no new cluster claims are issued: the fleet has no default class"

	testCases := []struct {
		name         string
		class        *kfclusterv1alpha1.ClusterProviderClass
		noClass      string
		outcomes     []selectorOutcome
		wantWanted   []string
		wantIssuable []string
		wantNote     string
	}{
		{
			name:         "no class: wanted but not issuable, and the note says why",
			noClass:      noClass,
			outcomes:     []selectorOutcome{unfulfilled(regionTerms(testRegion))},
			wantWanted:   []string{claimName(policy, 0)},
			wantIssuable: []string{},
			wantNote:     noClass,
		},
		{
			name:         "no class and nothing wanted: no note",
			noClass:      noClass,
			outcomes:     []selectorOutcome{satisfied(regionTerms(testRegion))},
			wantWanted:   []string{},
			wantIssuable: []string{},
		},
		{
			name:         "a class resolves: wanted and issuable",
			class:        openClass(),
			outcomes:     []selectorOutcome{unfulfilled(regionTerms(testRegion))},
			wantWanted:   []string{claimName(policy, 0)},
			wantIssuable: []string{claimName(policy, 0)},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got, note := desiredClaims(policy, tc.outcomes, tc.class, tc.noClass)
			wanted, issuable := []string{}, []string{}
			for _, w := range got {
				wanted = append(wanted, w.name)
				if w.blocked == "" {
					issuable = append(issuable, w.name)
				}
				if w.class != tc.class {
					t.Errorf("desiredClaims() stamped class %v, want %v", w.class, tc.class)
				}
			}
			if diff := cmp.Diff(wanted, tc.wantWanted); diff != "" {
				t.Errorf("desiredClaims() wanted names mismatch (-got, +want):\n%s", diff)
			}
			if diff := cmp.Diff(issuable, tc.wantIssuable); diff != "" {
				t.Errorf("desiredClaims() issuable names mismatch (-got, +want):\n%s", diff)
			}
			if note != tc.wantNote {
				t.Errorf("desiredClaims() note = %q, want %q", note, tc.wantNote)
			}
		})
	}
}

func TestResolveClass(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := kfplacementv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() = %v, want no error", err)
	}
	if err := kfclusterv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() = %v, want no error", err)
	}
	defaultClass := func(name string) *kfclusterv1alpha1.ClusterProviderClass {
		class := classNamed(name)
		class.Annotations = map[string]string{kfclusterv1alpha1.IsDefaultClusterProviderClassAnnotation: isDefaultClassValue}
		return class
	}
	policyNaming := func(class string) kfplacementv1alpha1.PlacementPolicyAccessor {
		policy := policyFor("app", "tenant-a")
		policy.GetSpec().ClusterProviderClassName = ptr.To(class)
		return policy
	}

	testCases := []struct {
		name      string
		classes   []*kfclusterv1alpha1.ClusterProviderClass
		policy    kfplacementv1alpha1.PlacementPolicyAccessor
		wantClass string
		wantWhy   string
	}{
		{name: "explicit class", classes: []*kfclusterv1alpha1.ClusterProviderClass{classNamed("standard"), defaultClass("other")}, policy: policyNaming("standard"), wantClass: "standard"},
		{name: "explicit class that does not exist", classes: []*kfclusterv1alpha1.ClusterProviderClass{defaultClass("other")}, policy: policyNaming("missing"), wantWhy: `no new cluster claims are issued: the cluster provider class "missing" does not exist`},
		{name: "single default", classes: []*kfclusterv1alpha1.ClusterProviderClass{classNamed("standard"), defaultClass("fleet-default")}, policy: policyFor("app", "tenant-a"), wantClass: "fleet-default"},
		{name: "no default", classes: []*kfclusterv1alpha1.ClusterProviderClass{classNamed("standard")}, policy: policyFor("app", "tenant-a"), wantWhy: "no new cluster claims are issued: the policy names no cluster provider class and the fleet has no default class"},
		{name: "two defaults", classes: []*kfclusterv1alpha1.ClusterProviderClass{defaultClass("b"), defaultClass("a")}, policy: policyFor("app", "tenant-a"), wantWhy: "no new cluster claims are issued: the policy names no cluster provider class and more than one class is marked as the default ([a b])"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			builder := fake.NewClientBuilder().WithScheme(scheme)
			for _, class := range tc.classes {
				builder = builder.WithObjects(class)
			}
			r := NewReconciler(builder.Build(), nil, nil, nil)
			class, why, err := r.resolveClass(context.Background(), tc.policy)
			if err != nil {
				t.Fatalf("resolveClass() = %v, want no error", err)
			}
			gotClass := ""
			if class != nil {
				gotClass = class.Name
			}
			if diff := cmp.Diff([]string{gotClass, why}, []string{tc.wantClass, tc.wantWhy}, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("resolveClass() (class, why) mismatch (-got, +want):\n%s", diff)
			}
		})
	}
}
