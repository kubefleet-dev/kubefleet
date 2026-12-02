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
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	clusterv1beta1 "github.com/kubefleet-dev/kubefleet/apis/cluster/v1beta1"
	kfplacementv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/placement/v1alpha1"
	"github.com/kubefleet-dev/kubefleet/pkg/propertyprovider"
)

// allEligible is a test eligibility gate that admits every cluster.
type allEligible struct{}

func (allEligible) IsEligible(*clusterv1beta1.MemberCluster) (bool, string) {
	return true, ""
}

func TestEvaluateSelectorsSkipsClustersWithUnevaluableData(t *testing.T) {
	spec := &kfplacementv1alpha1.PlacementPolicySpec{
		ClusterSelectors: []kfplacementv1alpha1.ClusterSelector{{
			Terms: []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm{{
				MatchClusterPropertyExpressions: []kfplacementv1alpha1.LabelClusterPropertyExpression{
					{Key: propertyprovider.NodeCountProperty, Operator: kfplacementv1alpha1.LabelClusterPropertyExpressionOperatorGe, Values: []string{"2"}},
				},
			}},
			Count: new(intstr.FromInt32(1)),
		}},
	}
	clusters := []clusterv1beta1.MemberCluster{
		*testCluster("good-cluster", nil, map[string]string{propertyprovider.NodeCountProperty: "4"}, nil),
		*testCluster("bad-data-cluster", nil, map[string]string{propertyprovider.NodeCountProperty: "not-a-number"}, nil),
	}

	outcomes, err := evaluateSelectors(spec, clusters, allEligible{}, nil)
	if err != nil {
		t.Fatalf("evaluateSelectors(%v) returned unexpected error: %v", spec, err)
	}
	if len(outcomes) != 1 {
		t.Fatalf("evaluateSelectors(%v) returned %d outcomes, want 1", spec, len(outcomes))
	}
	wantMatched := []string{"good-cluster"}
	if diff := cmp.Diff(outcomes[0].matched, wantMatched); diff != "" {
		t.Errorf("evaluateSelectors(%v) matched mismatch (-got, +want):\n%s", spec, diff)
	}
	if diff := cmp.Diff([]string{"bad-data-cluster"}, outcomes[0].unevaluable); diff != "" {
		t.Errorf("evaluateSelectors(%v) unevaluable mismatch (-want +got):\n%s", spec, diff)
	}
}

func TestAggregateCounts(t *testing.T) {
	testCases := []struct {
		name          string
		outcomes      []selectorOutcome
		wantDesired   int32
		wantScheduled int32
	}{
		{
			name: "integer counts sum per selector",
			outcomes: []selectorOutcome{
				{counts: resolvedCounts{desired: 2, minimum: 2}, matched: []string{"a", "b", "c"}, chosen: []string{"a", "b"}},
				{counts: resolvedCounts{desired: 3, minimum: 3}, matched: []string{"a"}, chosen: []string{"a"}},
			},
			wantDesired:   5,
			wantScheduled: 3,
		},
		{
			name: "selectAll desired floors at the minimum when unfulfilled",
			outcomes: []selectorOutcome{
				{counts: resolvedCounts{selectAll: true, minimum: 2}, matched: []string{"a"}, chosen: []string{"a"}},
			},
			wantDesired:   2,
			wantScheduled: 1,
		},
		{
			name: "selectAll desired follows the match count when fulfilled",
			outcomes: []selectorOutcome{
				{counts: resolvedCounts{selectAll: true, minimum: 1}, matched: []string{"a", "b", "c"}, chosen: []string{"a", "b", "c"}},
			},
			wantDesired:   3,
			wantScheduled: 3,
		},
		{
			name: "empty fleet with a bare selectAll selector shows the gap",
			outcomes: []selectorOutcome{
				{counts: resolvedCounts{selectAll: true, minimum: 1}},
			},
			wantDesired:   1,
			wantScheduled: 0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			desired, scheduled := aggregateCounts(tc.outcomes)
			if desired != tc.wantDesired || scheduled != tc.wantScheduled {
				t.Errorf("aggregateCounts(%v) = %d, %d, want %d, %d", tc.outcomes, desired, scheduled, tc.wantDesired, tc.wantScheduled)
			}
		})
	}
}

func TestScheduledCondition(t *testing.T) {
	testCases := []struct {
		name       string
		outcomes   []selectorOutcome
		wantStatus metav1.ConditionStatus
		wantReason string
	}{
		{
			name: "all selectors fulfilled in full",
			outcomes: []selectorOutcome{
				{counts: resolvedCounts{desired: 1, minimum: 1}, matched: []string{"a"}},
			},
			wantStatus: metav1.ConditionTrue,
			wantReason: kfplacementv1alpha1.PlacementPolicyScheduledCondReasonFoundAllClusters,
		},
		{
			name: "floor reached but short of desired stays False per the binary contract",
			outcomes: []selectorOutcome{
				{counts: resolvedCounts{desired: 3, minimum: 1}, matched: []string{"a"}},
			},
			wantStatus: metav1.ConditionFalse,
			wantReason: kfplacementv1alpha1.PlacementPolicyScheduledCondReasonFailedToFindSomeClusters,
		},
		{
			name: "below the floor",
			outcomes: []selectorOutcome{
				{counts: resolvedCounts{desired: 3, minimum: 2}, matched: []string{"a"}},
			},
			wantStatus: metav1.ConditionFalse,
			wantReason: kfplacementv1alpha1.PlacementPolicyScheduledCondReasonFailedToFindSomeClusters,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := scheduledCondition(7, tc.outcomes, "")
			if got.Status != tc.wantStatus || got.Reason != tc.wantReason {
				t.Errorf("scheduledCondition(7, %v) = %s/%s, want %s/%s", tc.outcomes, got.Status, got.Reason, tc.wantStatus, tc.wantReason)
			}
			if got.ObservedGeneration != 7 {
				t.Errorf("scheduledCondition(7, %v) observedGeneration = %d, want 7", tc.outcomes, got.ObservedGeneration)
			}
			// The claim note rides on the message of an unmet condition only; a met one has nothing to explain.
			noted := scheduledCondition(7, tc.outcomes, "no new cluster claims are issued: why")
			wantSuffix := "; no new cluster claims are issued: why"
			if hasNote := strings.HasSuffix(noted.Message, wantSuffix); hasNote != (tc.wantStatus == metav1.ConditionFalse) {
				t.Errorf("scheduledCondition(7, %v, note) message = %q, want the note appended: %t", tc.outcomes, noted.Message, tc.wantStatus == metav1.ConditionFalse)
			}
		})
	}
}

func TestTolerationTolerates(t *testing.T) {
	noScheduleTaint := clusterv1beta1.Taint{Key: "workload", Value: "restricted", Effect: "NoSchedule"}

	testCases := []struct {
		name       string
		toleration kfplacementv1alpha1.Toleration
		want       bool
	}{
		{
			name:       "equal operator with matching value",
			toleration: kfplacementv1alpha1.Toleration{Key: "workload", Operator: "Equal", Value: "restricted", Effect: "NoSchedule"},
			want:       true,
		},
		{
			name:       "equal operator with mismatched value",
			toleration: kfplacementv1alpha1.Toleration{Key: "workload", Operator: "Equal", Value: "other", Effect: "NoSchedule"},
			want:       false,
		},
		{
			name:       "exists operator ignores the value",
			toleration: kfplacementv1alpha1.Toleration{Key: "workload", Operator: "Exists", Effect: "NoSchedule"},
			want:       true,
		},
		{
			name:       "empty key with exists matches every taint",
			toleration: kfplacementv1alpha1.Toleration{Operator: "Exists"},
			want:       true,
		},
		{
			name:       "empty effect matches every effect",
			toleration: kfplacementv1alpha1.Toleration{Key: "workload", Operator: "Equal", Value: "restricted"},
			want:       true,
		},
		{
			name:       "unrecognized operator tolerates nothing",
			toleration: kfplacementv1alpha1.Toleration{Key: "workload", Operator: "Fuzzy", Value: "restricted", Effect: "NoSchedule"},
			want:       false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := tolerationTolerates(&noScheduleTaint, &tc.toleration)
			if got != tc.want {
				t.Errorf("tolerationTolerates(%v, %v) = %t, want %t", noScheduleTaint, tc.toleration, got, tc.want)
			}
		})
	}
}

// eligibleExcept is a test eligibility gate that admits every cluster but the named ones.
type eligibleExcept []string

func (e eligibleExcept) IsEligible(cluster *clusterv1beta1.MemberCluster) (bool, string) {
	return !slices.Contains(e, cluster.Name), ""
}

// TestEvaluateSelectorsKeepsClustersSelectedBefore pins that a scheduling decision sticks: a
// cluster whose binding records a selector's terms stays selected by it, counted when it is
// schedulable and sticky when it is not, even though it no longer matches, and is marked stale;
// a binding made for other terms, or for a cluster that has left, keeps nothing.
func TestEvaluateSelectorsKeepsClustersSelectedBefore(t *testing.T) {
	eastTerms := []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm{{MatchLabels: map[string]string{regionLabel: "east"}}}
	oldTerms := []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm{{MatchLabels: map[string]string{regionLabel: "central"}}}
	spec := &kfplacementv1alpha1.PlacementPolicySpec{
		ClusterSelectors: []kfplacementv1alpha1.ClusterSelector{{Terms: eastTerms, Count: new(intstr.FromInt32(3))}},
	}
	west := map[string]string{regionLabel: "west"}
	clusters := []clusterv1beta1.MemberCluster{
		*testCluster("east-1", map[string]string{regionLabel: "east"}, nil, nil),
		*testCluster("relabeled", west, nil, nil),
		*testCluster("relabeled-dark", west, nil, nil),
		*testCluster("bound-for-old-terms", west, nil, nil),
		*testCluster("never-bound", west, nil, nil),
	}
	recorded := map[string][]kfplacementv1alpha1.ClusterSelectorWithTermsOnly{
		"east-1":              {{Terms: eastTerms}},
		"relabeled":           {{Terms: oldTerms}, {Terms: eastTerms}},
		"relabeled-dark":      {{Terms: eastTerms}},
		"bound-for-old-terms": {{Terms: oldTerms}},
		"left-the-fleet":      {{Terms: eastTerms}},
	}

	outcomes, err := evaluateSelectors(spec, clusters, eligibleExcept{"relabeled-dark"}, recorded)
	if err != nil {
		t.Fatalf("evaluateSelectors() = %v, want no error", err)
	}
	if len(outcomes) != 1 {
		t.Fatalf("evaluateSelectors() = %d outcomes, want 1", len(outcomes))
	}
	if diff := cmp.Diff([]string{"east-1", "relabeled"}, outcomes[0].matched); diff != "" {
		t.Errorf("evaluateSelectors() matched mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"relabeled-dark"}, outcomes[0].sticky); diff != "" {
		t.Errorf("evaluateSelectors() sticky mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"relabeled", "relabeled-dark"}, outcomes[0].stale); diff != "" {
		t.Errorf("evaluateSelectors() stale mismatch (-want +got):\n%s", diff)
	}
}

// TestEvaluateSelectorsTaintedBoundClusters pins which clusters stand in the way of a cluster claim
// although they are not counted: the bound ones that only an untolerated taint keeps out.
func TestEvaluateSelectorsTaintedBoundClusters(t *testing.T) {
	terms := []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm{{MatchLabels: map[string]string{regionLabel: "east"}}}
	spec := &kfplacementv1alpha1.PlacementPolicySpec{
		ClusterSelectors: []kfplacementv1alpha1.ClusterSelector{{Terms: terms, Count: new(intstr.FromInt32(4))}},
	}
	taints := []clusterv1beta1.Taint{{Key: "maintenance", Value: "true", Effect: corev1.TaintEffectNoSchedule}}
	cluster := func(name, region string) clusterv1beta1.MemberCluster {
		mc := testCluster(name, map[string]string{regionLabel: region}, nil, nil)
		mc.Spec.Taints = taints
		return *mc
	}
	clusters := []clusterv1beta1.MemberCluster{
		cluster("bound", "east"), cluster("bound-relabeled", "west"), cluster("bound-elsewhere", "west"),
		cluster("bound-dark", "east"), cluster("never-bound", "east"),
	}
	selected := []kfplacementv1alpha1.ClusterSelectorWithTermsOnly{{Terms: terms}}
	recorded := map[string][]kfplacementv1alpha1.ClusterSelectorWithTermsOnly{
		"bound": selected, "bound-relabeled": selected, "bound-dark": selected, "bound-elsewhere": nil,
	}

	outcomes, err := evaluateSelectors(spec, clusters, eligibleExcept{"bound-dark"}, recorded)
	if err != nil || len(outcomes) != 1 {
		t.Fatalf("evaluateSelectors() = %d outcomes, %v, want 1 outcome and no error", len(outcomes), err)
	}
	if diff := cmp.Diff(outcomes[0].boundTainted, []string{"bound", "bound-relabeled"}); diff != "" {
		t.Errorf("evaluateSelectors() boundTainted mismatch (-got, +want):\n%s", diff)
	}
	if len(outcomes[0].matched) != 0 {
		t.Errorf("evaluateSelectors() matched = %v, want none: a tainted cluster is not counted", outcomes[0].matched)
	}
}

// TestScheduledConditionNamesTaintedBoundClusters pins that the condition says why a selector is
// short without a cluster claim, and only then.
func TestScheduledConditionNamesTaintedBoundClusters(t *testing.T) {
	outcome := func(desired int32, whenUnfulfilled kfplacementv1alpha1.WhenUnfulfilledOption) []selectorOutcome {
		return []selectorOutcome{{counts: resolvedCounts{desired: desired, minimum: desired}, boundTainted: []string{"a"}, whenUnfulfilled: whenUnfulfilled}}
	}
	testCases := []struct {
		name     string
		outcomes []selectorOutcome
		want     bool
	}{
		{name: "the tainted cluster covers the count", outcomes: outcome(1, kfplacementv1alpha1.WhenUnfulfilledOptionAddClusterClaim), want: true},
		{name: "a claim is wanted anyway", outcomes: outcome(2, kfplacementv1alpha1.WhenUnfulfilledOptionAddClusterClaim)},
		{name: "the selector never adds claims", outcomes: outcome(1, kfplacementv1alpha1.WhenUnfulfilledOptionKeepSearching)},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := scheduledCondition(1, tc.outcomes, "")
			if named := strings.Contains(got.Message, "in place of member clusters a, which stay bound"); named != tc.want {
				t.Errorf("scheduledCondition() message = %q, names the tainted cluster = %t, want %t", got.Message, named, tc.want)
			}
		})
	}
}

// TestScheduledConditionNamesUnevaluableClusters pins that the clusters whose data cannot be
// evaluated are named on the condition, deduplicated across selectors and capped in number.
func TestScheduledConditionNamesUnevaluableClusters(t *testing.T) {
	testCases := []struct {
		name        string
		outcomes    []selectorOutcome
		wantMessage string
	}{
		{
			name:        "none",
			outcomes:    []selectorOutcome{{counts: resolvedCounts{desired: 1, minimum: 1}, matched: []string{"a"}}},
			wantMessage: "All cluster selectors have found their desired numbers of clusters",
		},
		{
			name: "deduplicated across selectors",
			outcomes: []selectorOutcome{
				{counts: resolvedCounts{desired: 1, minimum: 1}, matched: []string{"a"}, unevaluable: []string{"c", "b"}},
				{counts: resolvedCounts{desired: 1, minimum: 1}, matched: []string{"a"}, unevaluable: []string{"b"}},
			},
			wantMessage: "All cluster selectors have found their desired numbers of clusters; the data reported by member clusters b, c cannot be evaluated against the cluster selectors, so they keep any existing binding but are not counted",
		},
		{
			name: "capped",
			outcomes: []selectorOutcome{
				{counts: resolvedCounts{desired: 1, minimum: 1}, matched: []string{"a"}, unevaluable: []string{"b", "c", "d", "e", "f", "g", "h"}},
			},
			wantMessage: "All cluster selectors have found their desired numbers of clusters; the data reported by member clusters b, c, d, e, f and 2 more cannot be evaluated against the cluster selectors, so they keep any existing binding but are not counted",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scheduledCondition(1, tc.outcomes, "").Message; got != tc.wantMessage {
				t.Errorf("scheduledCondition().Message = %q, want %q", got, tc.wantMessage)
			}
		})
	}
}

// TestEvaluateSelectorsKeepsClustersSelectedBeforeAcrossSelectors pins that a decision sticks to
// the selector it was made for by terms, not by position: a cluster recorded for one selector that
// now matches only another is selected by both, and reordering the selectors keeps the pin.
func TestEvaluateSelectorsKeepsClustersSelectedBeforeAcrossSelectors(t *testing.T) {
	eastTerms := []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm{{MatchLabels: map[string]string{regionLabel: "east"}}}
	westTerms := []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm{{MatchLabels: map[string]string{regionLabel: "west"}}}
	spec := &kfplacementv1alpha1.PlacementPolicySpec{
		ClusterSelectors: []kfplacementv1alpha1.ClusterSelector{
			{Terms: westTerms, Count: new(intstr.FromInt32(1))},
			{Terms: eastTerms, Count: new(intstr.FromInt32(1))},
		},
	}
	clusters := []clusterv1beta1.MemberCluster{
		*testCluster("moved-west", map[string]string{regionLabel: "west"}, nil, nil),
	}
	recorded := map[string][]kfplacementv1alpha1.ClusterSelectorWithTermsOnly{"moved-west": {{Terms: eastTerms}}}

	outcomes, err := evaluateSelectors(spec, clusters, allEligible{}, recorded)
	if err != nil {
		t.Fatalf("evaluateSelectors() = %v, want no error", err)
	}
	var gotMatched [][]string
	for i := range outcomes {
		gotMatched = append(gotMatched, outcomes[i].matched)
	}
	if diff := cmp.Diff([][]string{{"moved-west"}, {"moved-west"}}, gotMatched); diff != "" {
		t.Errorf("evaluateSelectors() matched per selector mismatch (-want +got):\n%s", diff)
	}
}
