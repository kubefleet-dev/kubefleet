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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/prometheus/client_golang/prometheus/testutil"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	clocktesting "k8s.io/utils/clock/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	clusterv1beta1 "github.com/kubefleet-dev/kubefleet/apis/cluster/v1beta1"
	kfclusterv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/cluster/v1alpha1"
	kfplacementv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/placement/v1alpha1"
	hubmetrics "github.com/kubefleet-dev/kubefleet/pkg/metrics/hub"
	kferrors "github.com/kubefleet-dev/kubefleet/pkg/utils/errors"
)

func policyFor(name, namespace string) kfplacementv1alpha1.PlacementPolicyAccessor {
	if namespace == "" {
		return &kfplacementv1alpha1.ClusterPlacementPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: name},
		}
	}
	return &kfplacementv1alpha1.PlacementPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
	}
}

func TestClaimName(t *testing.T) {
	policyA := policyFor("app", "tenant-a")
	policyB := policyFor("app", "tenant-b")
	clusterScoped := policyFor("app", "")

	nameA := claimName(policyA, 0)
	nameB := claimName(policyB, 0)
	nameCluster := claimName(clusterScoped, 0)

	if nameA == nameB {
		t.Errorf("claimName(tenant-a/app, 0) = claimName(tenant-b/app, 0) = %s, want distinct names", nameA)
	}
	if nameA == nameCluster {
		t.Errorf("claimName(tenant-a/app, 0) = claimName(cluster-scoped app, 0) = %s, want distinct names", nameA)
	}
	if got := claimName(policyA, 0); got != nameA {
		t.Errorf("claimName(tenant-a/app, 0) = %s on the second call, want the deterministic %s", got, nameA)
	}
	if nameIdx1 := claimName(policyA, 1); nameIdx1 == nameA {
		t.Errorf("claimName(tenant-a/app, 1) = claimName(tenant-a/app, 0) = %s, want distinct names per selector", nameA)
	}

	longPolicy := policyFor(strings.Repeat("x", 250), "tenant-a")
	if got := claimName(longPolicy, 0); len(got) > 253 {
		t.Errorf("claimName(long policy, 0) has length %d, want at most 253", len(got))
	}
}

// TestClaimNameValidity guards the generated claim name against the 253-character object name
// limit and DNS-1123 subdomain rules, including names whose truncation point lands on a
// separator.
func TestClaimNameValidity(t *testing.T) {
	testCases := []struct {
		name       string
		policyName string
	}{
		{
			name:       "short name",
			policyName: "app",
		},
		{
			name:       "long name",
			policyName: strings.Repeat("x", 250),
		},
		{
			name:       "dot at the truncation boundary",
			policyName: strings.Repeat("a", claimNameBaseMaxLength-1) + "." + strings.Repeat("a", 50),
		},
		{
			name:       "dash at the truncation boundary",
			policyName: strings.Repeat("a", claimNameBaseMaxLength-1) + "-" + strings.Repeat("a", 50),
		},
		{
			name:       "run of separators at the truncation boundary",
			policyName: strings.Repeat("a", claimNameBaseMaxLength-3) + "-.-" + strings.Repeat("a", 50),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := claimName(policyFor(tc.policyName, "tenant-a"), 0)
			if errs := validation.IsDNS1123Subdomain(got); len(errs) > 0 {
				t.Errorf("claimName(%q, 0) = %q, want a valid DNS-1123 subdomain, got errors %v", tc.policyName, got, errs)
			}
		})
	}
}

func TestDesiredClaims(t *testing.T) {
	policy := policyFor("app", "tenant-a")
	regionTerms := func(region string) []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm {
		return []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm{
			{MatchLabels: map[string]string{regionLabel: region}},
		}
	}

	testCases := []struct {
		name     string
		outcomes []selectorOutcome
		want     []desiredClaim
	}{
		{
			name: "one claim for the first unfulfilled selector",
			outcomes: []selectorOutcome{
				{
					counts:          resolvedCounts{desired: 1, minimum: 1},
					terms:           regionTerms("eastus"),
					whenUnfulfilled: kfplacementv1alpha1.WhenUnfulfilledOptionAddClusterClaim,
				},
			},
			want: []desiredClaim{{name: claimName(policyFor("app", "tenant-a"), 0), terms: regionTerms("eastus")}},
		},
		{
			name: "every unfulfilled selector is wanted; the limits apply at issuing, not here",
			outcomes: []selectorOutcome{
				{
					counts:          resolvedCounts{desired: 1, minimum: 1},
					terms:           regionTerms("eastus"),
					whenUnfulfilled: kfplacementv1alpha1.WhenUnfulfilledOptionAddClusterClaim,
				},
				{
					counts:          resolvedCounts{desired: 1, minimum: 1},
					terms:           regionTerms("westus"),
					whenUnfulfilled: kfplacementv1alpha1.WhenUnfulfilledOptionAddClusterClaim,
				},
			},
			want: []desiredClaim{
				{name: claimName(policyFor("app", "tenant-a"), 0), terms: regionTerms("eastus")},
				{name: claimName(policyFor("app", "tenant-a"), 1), terms: regionTerms("westus")},
			},
		},
		{
			name: "fulfilled selectors and KeepSearching selectors yield no claims",
			outcomes: []selectorOutcome{
				{
					counts:          resolvedCounts{desired: 1, minimum: 1},
					matched:         []string{"a"},
					terms:           regionTerms("eastus"),
					whenUnfulfilled: kfplacementv1alpha1.WhenUnfulfilledOptionAddClusterClaim,
				},
				{
					counts:          resolvedCounts{desired: 1, minimum: 1},
					terms:           regionTerms("westus"),
					whenUnfulfilled: kfplacementv1alpha1.WhenUnfulfilledOptionKeepSearching,
				},
			},
			want: []desiredClaim{},
		},
		{
			name: "a fulfilled earlier selector passes the budget to a later one",
			outcomes: []selectorOutcome{
				{
					counts:          resolvedCounts{desired: 1, minimum: 1},
					matched:         []string{"a"},
					terms:           regionTerms("eastus"),
					whenUnfulfilled: kfplacementv1alpha1.WhenUnfulfilledOptionAddClusterClaim,
				},
				{
					counts:          resolvedCounts{desired: 2, minimum: 2},
					matched:         []string{"a"},
					terms:           regionTerms("westus"),
					whenUnfulfilled: kfplacementv1alpha1.WhenUnfulfilledOptionAddClusterClaim,
				},
			},
			want: []desiredClaim{{name: claimName(policyFor("app", "tenant-a"), 1), terms: regionTerms("westus")}},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := desiredClaims(policy, tc.outcomes, openClass(), "")
			// The outcome field is a pointer back into tc.outcomes that carries no identity of its
			// own to assert here, and the class is the same open class for every case; the
			// name/terms selection is what this test pins. Their wiring is exercised by
			// TestClaimReadyToRotate, TestDesiredClaimsNoClass, and the integration tests.
			if diff := cmp.Diff(got, tc.want, cmp.AllowUnexported(desiredClaim{}), cmpopts.IgnoreFields(desiredClaim{}, "outcome", "class")); diff != "" {
				t.Errorf("desiredClaims(%v) mismatch (-got, +want):\n%s", tc.outcomes, diff)
			}
		})
	}
}

func TestClaimStillWanted(t *testing.T) {
	terms := func(region string) []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm {
		return []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm{{MatchLabels: map[string]string{regionLabel: region}}}
	}
	claimOf := func(region, class string) *kfclusterv1alpha1.ClusterClaim {
		return &kfclusterv1alpha1.ClusterClaim{Spec: kfclusterv1alpha1.ClusterClaimSpec{ClusterSelectorTerms: terms(region), ClusterProviderClassName: class}}
	}
	standard := classNamed("standard")
	testCases := []struct {
		name  string
		claim *kfclusterv1alpha1.ClusterClaim
		want  desiredClaim
		kept  bool
	}{
		{name: "same terms and class", claim: claimOf("eastus", "standard"), want: desiredClaim{terms: terms("eastus"), class: standard}, kept: true},
		{name: "terms changed", claim: claimOf("eastus", "standard"), want: desiredClaim{terms: terms("westus"), class: standard}, kept: false},
		{name: "class changed", claim: claimOf("eastus", "legacy"), want: desiredClaim{terms: terms("eastus"), class: standard}, kept: false},
		{name: "no class resolves: the stamp is not judged", claim: claimOf("eastus", "standard"), want: desiredClaim{terms: terms("eastus"), blocked: "no class"}, kept: true},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := claimStillWanted(tc.claim, tc.want); got != tc.kept {
				t.Errorf("claimStillWanted(%v, %v) = %t, want %t", tc.claim.Spec, tc.want, got, tc.kept)
			}
		})
	}
}

func TestApproveAutomatically(t *testing.T) {
	classWithApproval := func(mode kfclusterv1alpha1.ClusterClaimApprovalMode) *kfclusterv1alpha1.ClusterProviderClass {
		class := classNamed("auto")
		class.Spec.ApprovalMode = mode
		return class
	}
	claimWith := func(conditions ...metav1.Condition) *kfclusterv1alpha1.ClusterClaim {
		return &kfclusterv1alpha1.ClusterClaim{Status: kfclusterv1alpha1.ClusterClaimStatus{Conditions: conditions}}
	}
	denied := metav1.Condition{Type: kfclusterv1alpha1.ClusterClaimCondTypeApproved, Status: metav1.ConditionFalse, Reason: kfclusterv1alpha1.ClusterClaimApprovedCondReasonDenied}
	testCases := []struct {
		name        string
		claim       *kfclusterv1alpha1.ClusterClaim
		class       *kfclusterv1alpha1.ClusterProviderClass
		wantChanged bool
		wantReason  string
	}{
		{name: "automatic class stamps the approval", claim: claimWith(), class: classWithApproval(kfclusterv1alpha1.ClusterClaimApprovalModeAutomatic), wantChanged: true, wantReason: kfclusterv1alpha1.ClusterClaimApprovedCondReasonAutomaticallyApproved},
		{name: "manual class leaves it to an approver", claim: claimWith(), class: classWithApproval(kfclusterv1alpha1.ClusterClaimApprovalModeManual), wantChanged: false},
		{name: "no class resolves", claim: claimWith(), class: nil, wantChanged: false},
		{name: "an existing entry is never overwritten", claim: claimWith(denied), class: classWithApproval(kfclusterv1alpha1.ClusterClaimApprovalModeAutomatic), wantChanged: false, wantReason: kfclusterv1alpha1.ClusterClaimApprovedCondReasonDenied},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := approveAutomatically(tc.claim, tc.class, time.Now()); got != tc.wantChanged {
				t.Errorf("approveAutomatically() = %t, want %t", got, tc.wantChanged)
			}
			gotReason := ""
			if cond := meta.FindStatusCondition(tc.claim.Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeApproved); cond != nil {
				gotReason = cond.Reason
			}
			if gotReason != tc.wantReason {
				t.Errorf("approveAutomatically() left Approved reason %q, want %q", gotReason, tc.wantReason)
			}
		})
	}
}

func TestClaimReadyToRotate(t *testing.T) {
	completed := func() []metav1.Condition {
		return []metav1.Condition{{Type: kfclusterv1alpha1.ClusterClaimCondTypeCompleted, Status: metav1.ConditionTrue, Reason: kfclusterv1alpha1.ClusterClaimCompletedCondReasonFulfilled}}
	}
	claim := func(conds []metav1.Condition, provisioned *string) *kfclusterv1alpha1.ClusterClaim {
		return &kfclusterv1alpha1.ClusterClaim{
			Status: kfclusterv1alpha1.ClusterClaimStatus{Conditions: conds, ProvisionedClusterName: provisioned},
		}
	}
	// A count-of-3 selector with one eligible cluster: a deficit remains.
	deficit := &selectorOutcome{counts: resolvedCounts{desired: 3, minimum: 3}, matched: []string{"c1"}}

	testCases := []struct {
		name    string
		claim   *kfclusterv1alpha1.ClusterClaim
		outcome *selectorOutcome
		want    bool
	}{
		{
			name:    "completed with an eligible cluster while a deficit remains rotates",
			claim:   claim(completed(), new("c1")),
			outcome: deficit,
			want:    true,
		},
		{
			name:    "not yet completed does not rotate",
			claim:   claim(nil, nil),
			outcome: deficit,
			want:    false,
		},
		{
			// The provisioner completed but its cluster has not joined/become eligible yet: waiting
			// here is what keeps a second claim from being issued mid-join (no double-provisioning).
			name:    "completed but the provisioned cluster is not eligible yet does not rotate",
			claim:   claim(completed(), new("c2")),
			outcome: deficit,
			want:    false,
		},
		{
			name:    "completed with no provisioned cluster recorded does not rotate",
			claim:   claim(completed(), nil),
			outcome: deficit,
			want:    false,
		},
		{
			// The selector is already at its desired count; the claim is withdrawn (not rotated) by
			// the fulfilled path, so rotation must not fire.
			name:    "satisfied in full does not rotate",
			claim:   claim(completed(), new("c1")),
			outcome: &selectorOutcome{counts: resolvedCounts{desired: 1, minimum: 1}, matched: []string{"c1"}},
			want:    false,
		},
		{
			// count: All with a minCount floor is satisfied in full at the floor, so a completed
			// claim below the floor still has a deficit and rotates, mirroring the integer case.
			name:    "select-all below its minCount floor rotates",
			claim:   claim(completed(), new("c1")),
			outcome: &selectorOutcome{counts: resolvedCounts{selectAll: true, minimum: 2}, matched: []string{"c1"}},
			want:    true,
		},
		{
			name:    "a nil outcome does not rotate",
			claim:   claim(completed(), new("c1")),
			outcome: nil,
			want:    false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := claimReadyToRotate(tc.claim, tc.outcome); got != tc.want {
				t.Errorf("claimReadyToRotate() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestClaimBelongsTo checks that ownership survives a version change but not a group change.
func TestClaimBelongsTo(t *testing.T) {
	ref := &kfplacementv1alpha1.ObjectReference{
		APIGroup: kfplacementv1alpha1.GroupVersion.Group, APIVersion: "v1alpha1",
		Kind: kfplacementv1alpha1.PlacementPolicyKind, Namespace: "work", Name: "app",
	}
	withRef := func(mutate func(r *kfplacementv1alpha1.ObjectReference)) *kfclusterv1alpha1.ClusterClaim {
		got := ref.DeepCopy()
		mutate(got)
		return &kfclusterv1alpha1.ClusterClaim{Spec: kfclusterv1alpha1.ClusterClaimSpec{PlacementPolicyRef: got}}
	}
	testCases := []struct {
		name  string
		claim *kfclusterv1alpha1.ClusterClaim
		want  bool
	}{
		{name: "same reference", claim: withRef(func(*kfplacementv1alpha1.ObjectReference) {}), want: true},
		{name: "another version", claim: withRef(func(r *kfplacementv1alpha1.ObjectReference) { r.APIVersion = "v1" }), want: true},
		{name: "another group", claim: withRef(func(r *kfplacementv1alpha1.ObjectReference) { r.APIGroup = "other.example.dev" }), want: false},
		{name: "another name", claim: withRef(func(r *kfplacementv1alpha1.ObjectReference) { r.Name = "other" }), want: false},
		{name: "no reference", claim: &kfclusterv1alpha1.ClusterClaim{}, want: false},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := claimBelongsTo(tc.claim, ref); got != tc.want {
				t.Errorf("claimBelongsTo() = %t, want %t", got, tc.want)
			}
		})
	}
}

// TestReconcileClaimsNameOccupied pins how a create that finds its deterministic name taken is
// handled: a claim of the policy the cache has yet to show holds a budget slot, while a claim of
// another policy under the name is reported instead of leaving the selector silently unfulfilled.
func TestReconcileClaimsNameOccupied(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := kfplacementv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() = %v, want no error", err)
	}
	if err := kfclusterv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() = %v, want no error", err)
	}
	terms := []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm{{MatchLabels: map[string]string{regionLabel: "eastus"}}}
	outcomes := []selectorOutcome{{
		counts:          resolvedCounts{desired: 1, minimum: 1},
		terms:           terms,
		whenUnfulfilled: kfplacementv1alpha1.WhenUnfulfilledOptionAddClusterClaim,
	}}

	testCases := []struct {
		name            string
		occupantRef     *kfplacementv1alpha1.ObjectReference
		wantOutstanding int32
		wantErr         bool
	}{
		{
			name:            "a claim of the policy that the cache has yet to show",
			occupantRef:     policyReference(policyFor("pp", "default")),
			wantOutstanding: 1,
		},
		{
			name:        "a claim of another policy",
			occupantRef: policyReference(policyFor("other", "default")),
			wantErr:     true,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			policy := &kfplacementv1alpha1.PlacementPolicy{ObjectMeta: metav1.ObjectMeta{Name: "pp", Namespace: "default"}}
			occupant := &kfclusterv1alpha1.ClusterClaim{
				ObjectMeta: metav1.ObjectMeta{Name: claimName(policy, 0)},
				Spec:       kfclusterv1alpha1.ClusterClaimSpec{PlacementPolicyRef: tc.occupantRef, ClusterSelectorTerms: terms},
			}
			// The API server holds the occupant; the cache has yet to see it, so both its list and
			// a cached read come back without it.
			class := &kfclusterv1alpha1.ClusterProviderClass{ObjectMeta: metav1.ObjectMeta{Name: testClassName}}
			apiServer := fake.NewClientBuilder().WithScheme(scheme).WithObjects(policy, class, occupant).Build()
			cache := interceptor.NewClient(apiServer, interceptor.Funcs{
				List: func(ctx context.Context, cl client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
					if _, isClaims := list.(*kfclusterv1alpha1.ClusterClaimList); isClaims {
						return nil
					}
					return cl.List(ctx, list, opts...)
				},
				Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					if _, isClaim := obj.(*kfclusterv1alpha1.ClusterClaim); isClaim {
						return apierrors.NewNotFound(kfclusterv1alpha1.GroupVersion.WithResource("clusterclaims").GroupResource(), key.Name)
					}
					return cl.Get(ctx, key, obj, opts...)
				},
			})

			r := NewReconciler(cache, apiServer, snapshotStub{}, nil)
			wanted := []desiredClaim{{name: claimName(policy, 0), terms: terms, class: class, outcome: &outcomes[0]}}
			rep, err := r.reconcileClaims(context.Background(), claimRound{policy: policy, wanted: wanted, limit: 1, now: time.Now()})
			outstanding := rep.outstanding
			if (err != nil) != tc.wantErr {
				t.Fatalf("reconcileClaims() = %v, want error %t", err, tc.wantErr)
			}
			if tc.wantErr {
				if got := kferrors.Category(err); got != kferrors.ErrCategoryUser {
					t.Errorf("reconcileClaims() error category = %q, want %q", got, kferrors.ErrCategoryUser)
				}
			}
			if outstanding != tc.wantOutstanding {
				t.Errorf("reconcileClaims() = %d outstanding, want %d", outstanding, tc.wantOutstanding)
			}

			got := &kfclusterv1alpha1.ClusterClaim{}
			if err := apiServer.Get(context.Background(), client.ObjectKeyFromObject(occupant), got); err != nil {
				t.Fatalf("Get(occupant) = %v, want the occupant left in place", err)
			}
			if diff := cmp.Diff(tc.occupantRef, got.Spec.PlacementPolicyRef); diff != "" {
				t.Errorf("occupant placementPolicyRef mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestReconcileClaimsCountsClaimsTheCacheHasYetToShow pins the one-claim budget under cache lag: a
// claim issued last round for selector 0, which the cache has yet to show, still holds the budget
// when selector 1 is the next one to want a claim, so no second claim is issued beside it.
func TestReconcileClaimsCountsClaimsTheCacheHasYetToShow(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := kfplacementv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() = %v, want no error", err)
	}
	if err := kfclusterv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() = %v, want no error", err)
	}
	policy := &kfplacementv1alpha1.PlacementPolicy{ObjectMeta: metav1.ObjectMeta{Name: "pp", Namespace: "default"}}
	lagging := &kfclusterv1alpha1.ClusterClaim{
		ObjectMeta: metav1.ObjectMeta{Name: claimName(policy, 0), UID: "lagging-uid"},
		Spec: kfclusterv1alpha1.ClusterClaimSpec{
			PlacementPolicyRef:   policyReference(policy),
			ClusterSelectorTerms: []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm{{MatchLabels: map[string]string{regionLabel: "eastus"}}},
		},
	}
	apiServer := fake.NewClientBuilder().WithScheme(scheme).WithObjects(policy, lagging).Build()
	cache := interceptor.NewClient(apiServer, interceptor.Funcs{
		List: func(ctx context.Context, cl client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if _, isClaims := list.(*kfclusterv1alpha1.ClusterClaimList); isClaims {
				return nil
			}
			return cl.List(ctx, list, opts...)
		},
	})
	// Selector 0 has been satisfied since; selector 1 now wants a claim.
	outcomes := []selectorOutcome{
		{counts: resolvedCounts{desired: 1, minimum: 1}, matched: []string{"east-1"}, terms: lagging.Spec.ClusterSelectorTerms, whenUnfulfilled: kfplacementv1alpha1.WhenUnfulfilledOptionAddClusterClaim},
		{counts: resolvedCounts{desired: 1, minimum: 1}, terms: []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm{{MatchLabels: map[string]string{regionLabel: "westus"}}}, whenUnfulfilled: kfplacementv1alpha1.WhenUnfulfilledOptionAddClusterClaim},
	}

	r := NewReconciler(cache, apiServer, snapshotStub{}, nil)
	class := &kfclusterv1alpha1.ClusterProviderClass{ObjectMeta: metav1.ObjectMeta{Name: testClassName}}
	wanted, note := desiredClaims(policy, outcomes, class, "")
	if len(wanted) != 1 || wanted[0].blocked != "" {
		t.Fatalf("desiredClaims() = %+v (note %q), want selector 1's claim issuable", wanted, note)
	}
	rep, err := r.reconcileClaims(context.Background(), claimRound{policy: policy, wanted: wanted, limit: 1, now: time.Now()})
	if err != nil {
		t.Fatalf("reconcileClaims() = %v, want no error", err)
	}
	if outstanding := rep.outstanding; outstanding != 1 {
		t.Errorf("reconcileClaims() = %d outstanding, want the 1 claim the cache has yet to show", outstanding)
	}
	if err := apiServer.Get(context.Background(), client.ObjectKey{Name: claimName(policy, 1)}, &kfclusterv1alpha1.ClusterClaim{}); !apierrors.IsNotFound(err) {
		t.Errorf("Get(selector 1's claim) = %v, want NotFound: a second claim would exceed the budget of one", err)
	}
}

// TestReconcileClaimsProtectsClassOfKeptClaim pins that a claim the policy keeps protects its class:
// a class deleted while no provider held the claim, and created again under the name, has no in-use
// finalizer, and must get it back before a provider can take the claim.
func TestReconcileClaimsProtectsClassOfKeptClaim(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := kfplacementv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() = %v, want no error", err)
	}
	if err := kfclusterv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() = %v, want no error", err)
	}
	policy := &kfplacementv1alpha1.PlacementPolicy{ObjectMeta: metav1.ObjectMeta{Name: "pp", Namespace: "default"}}
	recreated := openClass()
	outcomes := []selectorOutcome{
		{counts: resolvedCounts{desired: 1, minimum: 1}, terms: []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm{{MatchLabels: map[string]string{regionLabel: "eastus"}}}, whenUnfulfilled: kfplacementv1alpha1.WhenUnfulfilledOptionAddClusterClaim},
	}
	wanted, _ := desiredClaims(policy, outcomes, recreated, "")
	kept := &kfclusterv1alpha1.ClusterClaim{
		ObjectMeta: metav1.ObjectMeta{Name: claimName(policy, 0), UID: "kept-uid", Labels: claimOwnershipLabels(policy)},
		Spec: kfclusterv1alpha1.ClusterClaimSpec{
			PlacementPolicyRef:       policyReference(policy),
			ClusterSelectorTerms:     outcomes[0].terms,
			ClusterProviderClassName: recreated.Name,
		},
	}
	c := withIndexes(fake.NewClientBuilder().WithScheme(scheme)).WithObjects(policy, recreated, kept).WithStatusSubresource(kept).Build()

	r := NewReconciler(c, c, snapshotStub{}, nil)
	rep, err := r.reconcileClaims(context.Background(), claimRound{policy: policy, wanted: wanted, limit: 1, now: time.Now()})
	if err != nil {
		t.Fatalf("reconcileClaims() = %v, want no error", err)
	}
	if rep.outstanding != 1 {
		t.Fatalf("reconcileClaims() = %d outstanding, want the 1 claim that is kept", rep.outstanding)
	}
	class := &kfclusterv1alpha1.ClusterProviderClass{}
	if err := c.Get(context.Background(), client.ObjectKey{Name: recreated.Name}, class); err != nil {
		t.Fatalf("Get() = %v, want no error", err)
	}
	if len(class.Finalizers) != 1 || class.Finalizers[0] != kfclusterv1alpha1.ClusterProviderClassInUseFinalizer {
		t.Errorf("reconcileClaims() left the class of a kept claim with finalizers %v, want the in-use finalizer", class.Finalizers)
	}
}

// TestCountUnseenClaims pins that claims are told apart by UID: a claim the cache shows is not
// counted again, while a successor under a name the cache still shows an old claim for is.
func TestCountUnseenClaims(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := kfplacementv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() = %v, want no error", err)
	}
	if err := kfclusterv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() = %v, want no error", err)
	}
	policy := &kfplacementv1alpha1.PlacementPolicy{ObjectMeta: metav1.ObjectMeta{Name: "pp", Namespace: "default"}}
	claim := func(name, uid string, ref *kfplacementv1alpha1.ObjectReference) *kfclusterv1alpha1.ClusterClaim {
		return &kfclusterv1alpha1.ClusterClaim{ObjectMeta: metav1.ObjectMeta{Name: name, UID: types.UID(uid)}, Spec: kfclusterv1alpha1.ClusterClaimSpec{PlacementPolicyRef: ref}}
	}
	own := policyReference(policy)
	seen := claim("pp-0", "seen", own)
	unseen := claim("pp-1", "unseen", own)
	foreign := claim("other-0", "foreign", policyReference(policyFor("other", "default")))
	apiServer := fake.NewClientBuilder().WithScheme(scheme).WithObjects(seen, unseen, foreign).Build()
	r := NewReconciler(apiServer, apiServer, snapshotStub{}, nil)

	// The cache shows the seen claim and a predecessor of the unseen one under its name.
	cached := []kfclusterv1alpha1.ClusterClaim{*seen, *claim("pp-1", "predecessor", own)}
	got, err := r.countUnseenClaims(context.Background(), policy, cached)
	if err != nil {
		t.Fatalf("countUnseenClaims() = %v, want no error", err)
	}
	if got != 1 {
		t.Errorf("countUnseenClaims() = %d, want 1: only the successor the cache has yet to show", got)
	}
}

func lifecycleScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := kfplacementv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := kfclusterv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := clusterv1beta1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return scheme
}

// TestExpireIfDue pins the expiry write against a fake clock and a fake API server: the Expired
// condition carries the controller's clock, not the wall clock, and a resourceVersion conflict --
// a provider's acceptance landing first -- leaves no stamp, no event, and no metric behind.
func TestExpireIfDue(t *testing.T) {
	fakeNow := time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)
	approvedAt := metav1.NewTime(fakeNow.Add(-time.Hour))
	policy := &kfplacementv1alpha1.PlacementPolicy{ObjectMeta: metav1.ObjectMeta{Name: "pp", Namespace: testLifecycleNamespace}}
	class := &kfclusterv1alpha1.ClusterProviderClass{ObjectMeta: metav1.ObjectMeta{Name: "c"}}
	newClaim := func() *kfclusterv1alpha1.ClusterClaim {
		return &kfclusterv1alpha1.ClusterClaim{
			ObjectMeta: metav1.ObjectMeta{Name: testClaimName, Generation: 3},
			Spec:       kfclusterv1alpha1.ClusterClaimSpec{PlacementPolicyRef: policyReference(policy)},
			Status: kfclusterv1alpha1.ClusterClaimStatus{Conditions: []metav1.Condition{
				{Type: kfclusterv1alpha1.ClusterClaimCondTypeApproved, Status: metav1.ConditionTrue, Reason: "Approved", LastTransitionTime: approvedAt},
			}},
		}
	}
	conflict := apierrors.NewConflict(schema.GroupResource{Group: kfclusterv1alpha1.GroupVersion.Group, Resource: "clusterclaims"}, testClaimName, nil)

	testCases := []struct {
		name        string
		updateErr   error
		wantExpired bool
	}{
		{name: "the stamp lands with the controller's clock", wantExpired: true},
		{name: "a conflict leaves nothing behind", updateErr: conflict, wantExpired: false},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			claim := newClaim()
			updates := 0
			c := fake.NewClientBuilder().WithScheme(lifecycleScheme(t)).WithObjects(claim).WithStatusSubresource(claim).
				WithInterceptorFuncs(interceptor.Funcs{
					SubResourceUpdate: func(ctx context.Context, cl client.Client, subResourceName string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
						updates++
						if tc.updateErr != nil {
							return tc.updateErr
						}
						return cl.Status().Update(ctx, obj, opts...)
					},
				}).Build()
			r := NewReconciler(c, c, snapshotStub{}, nil)
			r.clock = clocktesting.NewFakeClock(fakeNow)
			before := testutil.ToFloat64(hubmetrics.FleetPlacementPolicyClusterClaimExpirations.WithLabelValues(testLifecycleNamespace, "pp", kfclusterv1alpha1.ClusterClaimExpiredCondReasonPendingTimeout))

			deadline, err := r.expireIfDue(context.Background(), claim, class, &desiredClaim{}, claimRound{policy: policy, now: r.clock.Now()})
			if err != nil || !deadline.IsZero() {
				t.Fatalf("expireIfDue() = %v, %v; want a zero deadline and no error", deadline, err)
			}
			if updates != 1 {
				t.Errorf("expireIfDue() made %d status updates, want exactly one resourceVersion-conditional Update", updates)
			}
			if got := meta.FindStatusCondition(claim.Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeExpired) != nil; got != tc.wantExpired {
				t.Errorf("expireIfDue() left the caller's claim expired = %t, want %t: the caller reports the claim's state from it", got, tc.wantExpired)
			}
			fetched := &kfclusterv1alpha1.ClusterClaim{}
			if err := c.Get(context.Background(), types.NamespacedName{Name: testClaimName}, fetched); err != nil {
				t.Fatal(err)
			}
			expired := meta.FindStatusCondition(fetched.Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeExpired)
			after := testutil.ToFloat64(hubmetrics.FleetPlacementPolicyClusterClaimExpirations.WithLabelValues(testLifecycleNamespace, "pp", kfclusterv1alpha1.ClusterClaimExpiredCondReasonPendingTimeout))
			if !tc.wantExpired {
				if expired != nil || after != before {
					t.Errorf("expireIfDue() on conflict left Expired=%v and counted %v expiries, want none", expired, after-before)
				}
				return
			}
			if expired == nil || expired.Reason != kfclusterv1alpha1.ClusterClaimExpiredCondReasonPendingTimeout || !expired.LastTransitionTime.Time.Equal(fakeNow) || expired.ObservedGeneration != 3 {
				t.Errorf("expireIfDue() stamped %+v, want Expired/PendingTimeout at %v observing generation 3", expired, fakeNow)
			}
			if after != before+1 {
				t.Errorf("expireIfDue() counted %v expiries, want 1", after-before)
			}
		})
	}
}

// TestRequeueAfterDeadline pins that the wait for a claim timer is measured when the round ends: time
// the round spent is not added to it, and a timer that fired meanwhile is reconciled at once.
func TestRequeueAfterDeadline(t *testing.T) {
	now := time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name     string
		deadline time.Time
		want     time.Duration
	}{
		{name: "no timer", want: fulfilledRequeueAfter},
		{name: "timer later than the periodic requeue", deadline: now.Add(time.Hour), want: fulfilledRequeueAfter},
		{name: "timer sooner than the periodic requeue", deadline: now.Add(time.Second), want: time.Second},
		{name: "timer that fired during the round", deadline: now.Add(-time.Second), want: time.Nanosecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewReconciler(nil, nil, nil, nil)
			r.clock = clocktesting.NewFakeClock(now)
			if got := r.requeueAfter(reconcile.Request{}, false, nil, tc.deadline); got != tc.want {
				t.Errorf("requeueAfter(deadline=%v) = %v, want %v", tc.deadline, got, tc.want)
			}
		})
	}
}

// TestIssueClaimFleetLimitUnderContention pins the fleet-wide limit's critical section: two
// policies issuing at once against a limit of one, for an Automatic class, end with exactly one
// claim, because the count and the create run under one mutex and the stamp inside it.
func TestIssueClaimFleetLimitUnderContention(t *testing.T) {
	class := &kfclusterv1alpha1.ClusterProviderClass{
		ObjectMeta: metav1.ObjectMeta{Name: "auto"},
		Spec:       kfclusterv1alpha1.ClusterProviderClassSpec{ProvisionerName: "p", ApprovalMode: kfclusterv1alpha1.ClusterClaimApprovalModeAutomatic},
	}
	c := fake.NewClientBuilder().WithScheme(lifecycleScheme(t)).WithObjects(class).WithStatusSubresource(&kfclusterv1alpha1.ClusterClaim{}).Build()
	r := NewReconciler(c, c, snapshotStub{}, nil, WithMaxConcurrentClusterClaims(1))

	outcomes := make([]issueOutcome, 2)
	var wg sync.WaitGroup
	for i := range outcomes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			policy := &kfplacementv1alpha1.PlacementPolicy{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("pp-%d", i), Namespace: testLifecycleNamespace}}
			w := &desiredClaim{name: claimName(policy, 0), class: class}
			var err error
			outcomes[i], err = r.issueClaim(context.Background(), policy, w, claimRound{now: time.Now()})
			if err != nil {
				t.Errorf("issueClaim() = %v, want no error", err)
			}
		}()
	}
	wg.Wait()

	claims := &kfclusterv1alpha1.ClusterClaimList{}
	if err := c.List(context.Background(), claims); err != nil {
		t.Fatal(err)
	}
	issuedCount, limitedCount := 0, 0
	for _, o := range outcomes {
		switch o {
		case issued:
			issuedCount++
		case issueLimited:
			limitedCount++
		}
	}
	if len(claims.Items) != 1 || issuedCount != 1 || limitedCount != 1 {
		t.Errorf("issueClaim() under contention created %d claims with outcomes %v, want one issued and one limited", len(claims.Items), outcomes)
	}
	if !meta.IsStatusConditionTrue(claims.Items[0].Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeApproved) {
		t.Errorf("issueClaim() left the Automatic-class claim unapproved; the stamp belongs inside the critical section")
	}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(class), class); err != nil || !controllerutil.ContainsFinalizer(class, kfclusterv1alpha1.ClusterProviderClassInUseFinalizer) {
		t.Errorf("issueClaim() left the class with finalizers %v (get = %v), want the in-use one", class.Finalizers, err)
	}
}

// TestReconcileClaimsCountsUnlistedClaim pins the per-policy limit under informer-cache lag: the
// previous round's create is not in the list yet, its name comes back AlreadyExists, and that
// slot must still count, or the next selector would be issued past the limit.
func TestReconcileClaimsCountsUnlistedClaim(t *testing.T) {
	policy := &kfplacementv1alpha1.PlacementPolicy{ObjectMeta: metav1.ObjectMeta{Name: "pp", Namespace: testLifecycleNamespace}}
	class := openClass()
	terms := func(region string) []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm {
		return []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm{{MatchLabels: map[string]string{regionLabel: region}}}
	}
	first := &kfclusterv1alpha1.ClusterClaim{
		ObjectMeta: metav1.ObjectMeta{Name: claimName(policy, 0), Labels: claimOwnershipLabels(policy)},
		Spec:       kfclusterv1alpha1.ClusterClaimSpec{PlacementPolicyRef: policyReference(policy), ClusterSelectorTerms: terms("a"), ClusterProviderClassName: class.Name},
	}
	apiServer := fake.NewClientBuilder().WithScheme(lifecycleScheme(t)).WithObjects(policy, class, first).WithStatusSubresource(first).Build()
	// The cache lags: its claim list shows nothing, although the API server holds the first claim.
	c := interceptor.NewClient(apiServer, interceptor.Funcs{
		List: func(ctx context.Context, cl client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if _, isClaims := list.(*kfclusterv1alpha1.ClusterClaimList); isClaims {
				return nil
			}
			return cl.List(ctx, list, opts...)
		},
	})
	r := NewReconciler(c, apiServer, snapshotStub{}, nil, WithMaxConcurrentClusterClaims(5))
	outcomes := []selectorOutcome{
		{counts: resolvedCounts{desired: 1, minimum: 1}, terms: terms("a"), whenUnfulfilled: kfplacementv1alpha1.WhenUnfulfilledOptionAddClusterClaim},
		{counts: resolvedCounts{desired: 1, minimum: 1}, terms: terms("b"), whenUnfulfilled: kfplacementv1alpha1.WhenUnfulfilledOptionAddClusterClaim},
	}
	wanted, _ := desiredClaims(policy, outcomes, class, "")
	report, err := r.reconcileClaims(context.Background(), claimRound{policy: policy, wanted: wanted, limit: 1, now: time.Now()})
	if err != nil {
		t.Fatalf("reconcileClaims() = %v, want no error", err)
	}
	if report.outstanding != 1 {
		t.Errorf("reconcileClaims() counted %d outstanding, want 1 for the unlisted claim", report.outstanding)
	}
	if want := map[string]int{claimStatePending: 1}; !cmp.Equal(report.states, want) {
		t.Errorf("reconcileClaims() reported states %v, want %v so that the metric sums to the outstanding count", report.states, want)
	}
	if err := c.Get(context.Background(), types.NamespacedName{Name: claimName(policy, 1)}, &kfclusterv1alpha1.ClusterClaim{}); !apierrors.IsNotFound(err) {
		t.Errorf("reconcileClaims() issued the second selector's claim past the limit (get = %v), want NotFound", err)
	}
}

// TestSyncKeptClaimApprovesWithinFleetLimit pins the fleet-wide limit on the approval a kept
// claim receives after the fact -- a class flipped from Manual to Automatic with claims waiting:
// only as many are approved as the limit allows, and the rest say what they wait for.
func TestSyncKeptClaimApprovesWithinFleetLimit(t *testing.T) {
	class := &kfclusterv1alpha1.ClusterProviderClass{
		ObjectMeta: metav1.ObjectMeta{Name: "auto"},
		Spec:       kfclusterv1alpha1.ClusterProviderClassSpec{ProvisionerName: "p", ApprovalMode: kfclusterv1alpha1.ClusterClaimApprovalModeAutomatic},
	}
	objs := []client.Object{class}
	var policies []*kfplacementv1alpha1.PlacementPolicy
	var claims []*kfclusterv1alpha1.ClusterClaim
	for i := range 3 {
		policy := &kfplacementv1alpha1.PlacementPolicy{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("pp-%d", i), Namespace: testLifecycleNamespace}}
		claim := &kfclusterv1alpha1.ClusterClaim{
			ObjectMeta: metav1.ObjectMeta{Name: claimName(policy, 0), UID: types.UID(policy.Name), Labels: claimOwnershipLabels(policy)},
			Spec:       kfclusterv1alpha1.ClusterClaimSpec{PlacementPolicyRef: policyReference(policy), ClusterProviderClassName: class.Name},
		}
		policies, claims, objs = append(policies, policy), append(claims, claim), append(objs, policy, claim)
	}
	c := fake.NewClientBuilder().WithScheme(lifecycleScheme(t)).WithObjects(objs...).WithStatusSubresource(&kfclusterv1alpha1.ClusterClaim{}).Build()
	r := NewReconciler(c, c, snapshotStub{}, nil, WithMaxConcurrentClusterClaims(2))

	approved, waiting := 0, 0
	for i, claim := range claims {
		rep := claimReport{states: map[string]int{}}
		if err := r.syncKeptClaim(context.Background(), claim, &desiredClaim{name: claim.Name, class: class}, claimRound{policy: policies[i], now: time.Now()}, &rep); err != nil {
			t.Fatalf("syncKeptClaim() = %v, want no error", err)
		}
		fetched := &kfclusterv1alpha1.ClusterClaim{}
		if err := c.Get(context.Background(), types.NamespacedName{Name: claim.Name}, fetched); err != nil {
			t.Fatal(err)
		}
		if meta.IsStatusConditionTrue(fetched.Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeApproved) {
			approved++
		}
		waiting += len(rep.held)
	}
	if approved != 2 || waiting != 1 {
		t.Errorf("syncKeptClaim() approved %d claims and reported %d waiting, want 2 and 1 under a fleet-wide limit of 2", approved, waiting)
	}

	// The cache lags the approval this controller gave the first claim: it is not held back by
	// its own slot.
	rep := claimReport{states: map[string]int{}}
	if err := r.syncKeptClaim(context.Background(), claims[1], &desiredClaim{name: claims[1].Name, class: class}, claimRound{policy: policies[1], now: time.Now()}, &rep); err != nil || len(rep.held) != 0 {
		t.Errorf("syncKeptClaim() on a stale copy of an approved claim = %v, held %v; want no error and nothing held", err, rep.held)
	}
}

// TestSyncKeptClaimJudgesTimersByTheClaimsOwnClass pins that a kept claim's timers do not depend
// on the policy resolving a class right now: with the fleet's default ambiguous the claim's own
// class still times it, and with that class deleted the documented defaults do.
func TestSyncKeptClaimJudgesTimersByTheClaimsOwnClass(t *testing.T) {
	fakeNow := time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)
	policy := &kfplacementv1alpha1.PlacementPolicy{ObjectMeta: metav1.ObjectMeta{Name: "pp", Namespace: testLifecycleNamespace}}
	class := &kfclusterv1alpha1.ClusterProviderClass{
		ObjectMeta: metav1.ObjectMeta{Name: "c"},
		Spec:       kfclusterv1alpha1.ClusterProviderClassSpec{ProvisionerName: "p", AcceptanceTimeout: &metav1.Duration{Duration: time.Minute}},
	}
	testCases := []struct {
		name        string
		approvedAgo time.Duration
		classExists bool
		wantExpired bool
	}{
		{name: "its own class times it", approvedAgo: 2 * time.Minute, classExists: true, wantExpired: true},
		{name: "its own class gives it time", approvedAgo: 30 * time.Second, classExists: true},
		{name: "a deleted class leaves the default", approvedAgo: 2 * defaultAcceptanceTimeout, wantExpired: true},
		{name: "the default gives it time", approvedAgo: 2 * time.Minute},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			claim := &kfclusterv1alpha1.ClusterClaim{
				ObjectMeta: metav1.ObjectMeta{Name: testClaimName, Labels: claimOwnershipLabels(policy)},
				Spec:       kfclusterv1alpha1.ClusterClaimSpec{PlacementPolicyRef: policyReference(policy), ClusterProviderClassName: class.Name},
				Status: kfclusterv1alpha1.ClusterClaimStatus{Conditions: []metav1.Condition{
					{Type: kfclusterv1alpha1.ClusterClaimCondTypeApproved, Status: metav1.ConditionTrue, Reason: "Approved", LastTransitionTime: metav1.NewTime(fakeNow.Add(-tc.approvedAgo))},
				}},
			}
			objs := []client.Object{claim}
			if tc.classExists {
				objs = append(objs, class.DeepCopy())
			}
			c := fake.NewClientBuilder().WithScheme(lifecycleScheme(t)).WithObjects(objs...).WithStatusSubresource(claim).Build()
			r := NewReconciler(c, c, snapshotStub{}, nil)
			rep := claimReport{states: map[string]int{}}
			// The policy resolves to no class: blocked, as with two default classes.
			w := &desiredClaim{name: claim.Name, blocked: "no class"}
			if err := r.syncKeptClaim(context.Background(), claim, w, claimRound{policy: policy, now: fakeNow}, &rep); err != nil {
				t.Fatalf("syncKeptClaim() = %v, want no error", err)
			}
			if got := meta.IsStatusConditionTrue(claim.Status.Conditions, kfclusterv1alpha1.ClusterClaimCondTypeExpired); got != tc.wantExpired {
				t.Errorf("syncKeptClaim() left the claim expired = %t, want %t", got, tc.wantExpired)
			}
		})
	}
}

// TestCountFleetClaimsSkipsOwnerlessUnapprovedClaims pins what holds a fleet-wide slot: an
// Automatic-class claim counts before its approval lands only while its policy exists, so a claim
// that names no policy, which nothing will ever approve or withdraw, does not hold a slot forever.
func TestCountFleetClaimsSkipsOwnerlessUnapprovedClaims(t *testing.T) {
	class := &kfclusterv1alpha1.ClusterProviderClass{
		ObjectMeta: metav1.ObjectMeta{Name: "auto"},
		Spec:       kfclusterv1alpha1.ClusterProviderClassSpec{ProvisionerName: "p", ApprovalMode: kfclusterv1alpha1.ClusterClaimApprovalModeAutomatic},
	}
	policy := &kfplacementv1alpha1.PlacementPolicy{ObjectMeta: metav1.ObjectMeta{Name: "pp", Namespace: testLifecycleNamespace}}
	gone := &kfplacementv1alpha1.PlacementPolicy{ObjectMeta: metav1.ObjectMeta{Name: "gone", Namespace: testLifecycleNamespace}}
	claimOf := func(name string, owner *kfplacementv1alpha1.PlacementPolicy, approved bool) *kfclusterv1alpha1.ClusterClaim {
		claim := &kfclusterv1alpha1.ClusterClaim{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec:       kfclusterv1alpha1.ClusterClaimSpec{PlacementPolicyRef: policyReference(owner), ClusterProviderClassName: class.Name},
		}
		if approved {
			claim.Status.Conditions = []metav1.Condition{{Type: kfclusterv1alpha1.ClusterClaimCondTypeApproved, Status: metav1.ConditionTrue, Reason: "Approved"}}
		}
		return claim
	}
	c := fake.NewClientBuilder().WithScheme(lifecycleScheme(t)).WithObjects(class, policy,
		claimOf("owned-unapproved", policy, false),
		claimOf("ownerless-unapproved", gone, false),
		claimOf("ownerless-approved", gone, true),
	).Build()
	r := NewReconciler(c, c, snapshotStub{}, nil)

	active, approved, err := r.countFleetClaims(context.Background(), "")
	if err != nil || active != 2 || approved != 1 {
		t.Errorf("countFleetClaims() = %d active, %d approved, %v; want 2 active (owned-unapproved, ownerless-approved), 1 approved, and no error", active, approved, err)
	}
}
