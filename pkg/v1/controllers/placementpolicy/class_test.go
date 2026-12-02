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
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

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
	tainted := func(o selectorOutcome, names ...string) selectorOutcome {
		o.sticky, o.boundTainted = names, names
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
		{
			name:         "served by a bound cluster that is only tainted: nothing wanted",
			class:        openClass(),
			outcomes:     []selectorOutcome{tainted(unfulfilled(regionTerms(testRegion)), "a")},
			wantWanted:   []string{},
			wantIssuable: []string{},
		},
		{
			name:         "count All, served by a bound cluster that is only tainted: nothing wanted",
			class:        openClass(),
			outcomes:     []selectorOutcome{tainted(selectorOutcome{counts: resolvedCounts{selectAll: true, minimum: 1}, terms: regionTerms(testRegion), whenUnfulfilled: kfplacementv1alpha1.WhenUnfulfilledOptionAddClusterClaim}, "a")},
			wantWanted:   []string{},
			wantIssuable: []string{},
		},
		{
			name:         "a tainted bound cluster does not cover the whole count: wanted",
			class:        openClass(),
			outcomes:     []selectorOutcome{tainted(selectorOutcome{counts: resolvedCounts{desired: 2, minimum: 1}, terms: regionTerms(testRegion), whenUnfulfilled: kfplacementv1alpha1.WhenUnfulfilledOptionAddClusterClaim}, "a")},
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

// deleting marks a class as deleted but kept by the in-use finalizer.
func deleting(class *kfclusterv1alpha1.ClusterProviderClass) *kfclusterv1alpha1.ClusterProviderClass {
	class.DeletionTimestamp = ptr.To(metav1.Now())
	class.Finalizers = []string{kfclusterv1alpha1.ClusterProviderClassInUseFinalizer}
	return class
}

// TestProtectClass pins that a class gets the in-use finalizer once, and that a class being
// deleted, which the API server lets no finalizer be added to, is left alone.
func TestProtectClass(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := kfclusterv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() = %v, want no error", err)
	}
	onItsWayOut := classNamed(testClassName)
	onItsWayOut.DeletionTimestamp = ptr.To(metav1.Now())
	onItsWayOut.Finalizers = []string{"example.com/other"}

	testCases := []struct {
		name          string
		class         *kfclusterv1alpha1.ClusterProviderClass
		wantProtected bool
	}{
		{name: "a class without the finalizer gets it", class: classNamed(testClassName), wantProtected: true},
		{name: "a class being deleted is left alone", class: onItsWayOut},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tc.class).Build()
			r := NewReconciler(c, c, nil, nil)
			if err := r.protectClass(context.Background(), tc.class); err != nil {
				t.Fatalf("protectClass() = %v, want no error", err)
			}
			class := &kfclusterv1alpha1.ClusterProviderClass{}
			if err := c.Get(context.Background(), client.ObjectKey{Name: testClassName}, class); err != nil {
				t.Fatalf("Get() = %v, want no error", err)
			}
			if got := controllerutil.ContainsFinalizer(class, kfclusterv1alpha1.ClusterProviderClassInUseFinalizer); got != tc.wantProtected {
				t.Errorf("protectClass() left the class protected = %t, want %t", got, tc.wantProtected)
			}
		})
	}
	if err := NewReconciler(nil, nil, nil, nil).protectClass(context.Background(), nil); err != nil {
		t.Errorf("protectClass(nil) = %v, want no error", err)
	}

	t.Run("a copy the cache has yet to refresh is judged against the API server", func(t *testing.T) {
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(classNamed(testClassName)).Build()
		key := client.ObjectKey{Name: testClassName}
		stale := &kfclusterv1alpha1.ClusterProviderClass{}
		if err := c.Get(context.Background(), key, stale); err != nil {
			t.Fatalf("Get() = %v, want no error", err)
		}
		// Someone else writes the class after the cache read it.
		current := stale.DeepCopy()
		current.Labels = map[string]string{"changed": "since"}
		if err := c.Update(context.Background(), current); err != nil {
			t.Fatalf("Update() = %v, want no error", err)
		}
		if err := NewReconciler(c, c, nil, nil).protectClass(context.Background(), stale); err != nil {
			t.Fatalf("protectClass(stale copy) = %v, want no error", err)
		}
		class := &kfclusterv1alpha1.ClusterProviderClass{}
		if err := c.Get(context.Background(), key, class); err != nil {
			t.Fatalf("Get() = %v, want no error", err)
		}
		if !controllerutil.ContainsFinalizer(class, kfclusterv1alpha1.ClusterProviderClassInUseFinalizer) || class.Labels["changed"] != "since" {
			t.Errorf("protectClass(stale copy) left finalizers %v and labels %v, want the in-use finalizer and the other writer's label kept", class.Finalizers, class.Labels)
		}
	})
}

// TestProtectClassStaleCopyOfDeletedClass pins that a class the cache still shows as live, but
// which is being deleted, is not reported as protected: a claim issued on that word would be of a
// class nothing holds.
func TestProtectClassStaleCopyOfDeletedClass(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := kfclusterv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() = %v, want no error", err)
	}
	live := classNamed(testClassName)
	live.Finalizers = []string{"example.com/other"}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(live).Build()
	key := client.ObjectKey{Name: testClassName}
	stale := &kfclusterv1alpha1.ClusterProviderClass{}
	if err := c.Get(context.Background(), key, stale); err != nil {
		t.Fatalf("Get() = %v, want no error", err)
	}
	if err := c.Delete(context.Background(), live); err != nil {
		t.Fatalf("Delete() = %v, want no error", err)
	}
	if err := NewReconciler(c, c, nil, nil).protectClass(context.Background(), stale); err == nil {
		t.Errorf("protectClass(stale copy of a class being deleted) = nil, want an error: the class is not protected")
	}
}

// TestProtectClassOf pins that a kept claim protects the class it names when the policy resolves
// to no class at all, and that a claim whose class is gone is no error.
func TestProtectClassOf(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := kfclusterv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() = %v, want no error", err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(classNamed(testClassName)).Build()
	r := NewReconciler(c, c, nil, nil)
	claimOf := func(class string) *kfclusterv1alpha1.ClusterClaim {
		return &kfclusterv1alpha1.ClusterClaim{ObjectMeta: metav1.ObjectMeta{Name: testClaimName}, Spec: kfclusterv1alpha1.ClusterClaimSpec{ClusterProviderClassName: class}}
	}
	for _, claim := range []*kfclusterv1alpha1.ClusterClaim{claimOf("gone"), claimOf(""), claimOf(testClassName)} {
		if err := r.protectClassOf(context.Background(), claim, nil); err != nil {
			t.Fatalf("protectClassOf(claim of %q) = %v, want no error", claim.Spec.ClusterProviderClassName, err)
		}
	}
	class := &kfclusterv1alpha1.ClusterProviderClass{}
	if err := c.Get(context.Background(), client.ObjectKey{Name: testClassName}, class); err != nil {
		t.Fatalf("Get() = %v, want no error", err)
	}
	if !controllerutil.ContainsFinalizer(class, kfclusterv1alpha1.ClusterProviderClassInUseFinalizer) {
		t.Errorf("protectClassOf() left the class a kept claim names without the in-use finalizer")
	}
}

// TestReleaseClass pins which claims keep a deleted class: only those of the class that a provider
// has accepted, since only those need the class to be cleaned up.
func TestReleaseClass(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := kfclusterv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() = %v, want no error", err)
	}
	claimOf := func(class string, finalizers ...string) *kfclusterv1alpha1.ClusterClaim {
		return &kfclusterv1alpha1.ClusterClaim{
			ObjectMeta: metav1.ObjectMeta{Name: testClaimName, Finalizers: finalizers},
			Spec:       kfclusterv1alpha1.ClusterClaimSpec{ClusterProviderClassName: class},
		}
	}
	inUse := classNamed(testClassName)
	inUse.Finalizers = []string{kfclusterv1alpha1.ClusterProviderClassInUseFinalizer}

	testCases := []struct {
		name     string
		class    *kfclusterv1alpha1.ClusterProviderClass
		claim    *kfclusterv1alpha1.ClusterClaim
		wantGone bool
	}{
		{name: "a claim a provider holds keeps the class", class: deleting(classNamed(testClassName)), claim: claimOf(testClassName, kfclusterv1alpha1.FulfillerFinalizer)},
		{name: "a claim no provider accepted does not", class: deleting(classNamed(testClassName)), claim: claimOf(testClassName), wantGone: true},
		{name: "a held claim of another class does not", class: deleting(classNamed(testClassName)), claim: claimOf("other", kfclusterv1alpha1.FulfillerFinalizer), wantGone: true},
		{name: "a class that is not deleted keeps its finalizer", class: inUse, claim: claimOf(testClassName)},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tc.class, tc.claim).Build()
			key := client.ObjectKey{Name: testClassName}
			if _, err := NewReconciler(c, c, nil, nil).releaseClass(context.Background(), reconcile.Request{NamespacedName: key}); err != nil {
				t.Fatalf("releaseClass() = %v, want no error", err)
			}
			class := &kfclusterv1alpha1.ClusterProviderClass{}
			err := c.Get(context.Background(), key, class)
			if client.IgnoreNotFound(err) != nil {
				t.Fatalf("Get() = %v, want no error", err)
			}
			if gone := err != nil; gone != tc.wantGone {
				t.Errorf("releaseClass() let the class go = %t, want %t", gone, tc.wantGone)
			}
			if err == nil && !controllerutil.ContainsFinalizer(class, kfclusterv1alpha1.ClusterProviderClassInUseFinalizer) {
				t.Errorf("releaseClass() removed the finalizer of a class it should keep")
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
		{name: "explicit class being deleted", classes: []*kfclusterv1alpha1.ClusterProviderClass{deleting(classNamed("standard")), defaultClass("other")}, policy: policyNaming("standard"), wantWhy: `no new cluster claims are issued: the cluster provider class "standard" is being deleted`},
		{name: "default being deleted beside its replacement", classes: []*kfclusterv1alpha1.ClusterProviderClass{deleting(defaultClass("old")), defaultClass("new")}, policy: policyFor("app", "tenant-a"), wantClass: "new"},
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
