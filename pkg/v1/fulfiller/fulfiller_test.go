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
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	clusterv1beta1 "github.com/kubefleet-dev/kubefleet/apis/cluster/v1beta1"
	kfclusterv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/cluster/v1alpha1"
	"github.com/kubefleet-dev/kubefleet/pkg/utils/naming"
)

func claimNamed(name string, uid types.UID) *kfclusterv1alpha1.ClusterClaim {
	return &kfclusterv1alpha1.ClusterClaim{ObjectMeta: metav1.ObjectMeta{Name: name, UID: uid}}
}

func TestIsPermanent(t *testing.T) {
	base := errors.New("quota exceeded")
	testCases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "plain error is transient", err: base, want: false},
		{name: "marked error is permanent", err: Permanent(base), want: true},
		{name: "wrapped marked error is permanent", err: fmt.Errorf("provision: %w", Permanent(base)), want: true},
		{name: "nil is not permanent", err: nil, want: false},
		{name: "marking nil yields nil", err: Permanent(nil), want: false},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsPermanent(tc.err); got != tc.want {
				t.Errorf("IsPermanent(%v) = %t, want %t", tc.err, got, tc.want)
			}
		})
	}
}

// TestClusterNameFor pins the shape of the derived cluster name: a DNS label short enough for the
// fleet-member-<name> namespace the hub creates, stable for one claim, and distinct for two claims
// that KubeFleet issued under the same name. The cases check properties of the name rather than an
// exact value, since the exact value is a hash.
func TestClusterNameFor(t *testing.T) {
	long := strings.Repeat("a", 60) + "." + strings.Repeat("b", 60) + "-0-" + strings.Repeat("c", 80)
	testCases := []struct {
		name  string
		claim *kfclusterv1alpha1.ClusterClaim
	}{
		{name: "short claim name", claim: claimNamed("app-0-abcdef0123456789", "uid-1")},
		{name: "long dotted claim name", claim: claimNamed(long, "uid-2")},
		{name: "separator at the truncation point", claim: claimNamed(strings.Repeat("a", 32)+"."+strings.Repeat("b", 50), "uid-3")},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClusterNameFor(tc.claim)
			if errs := validation.IsDNS1123Label(got); len(errs) > 0 {
				t.Errorf("ClusterNameFor() = %q, want a DNS label, got errors %v", got, errs)
			}
			if suffix := got[strings.LastIndex(got, "-")+1:]; len(suffix) != naming.HashLength {
				t.Errorf("ClusterNameFor() = %q ends in a hash of %d characters, want the full %d", got, len(suffix), naming.HashLength)
			}
			if len(got) > 50 {
				t.Errorf("ClusterNameFor() = %q has length %d, want at most 50 so that fleet-member-%s fits a DNS label", got, len(got), got)
			}
			if again := ClusterNameFor(tc.claim); again != got {
				t.Errorf("ClusterNameFor() = %q on the second call, want the deterministic %q", again, got)
			}
		})
	}

	first, second := claimNamed("app-0-abc", "uid-1"), claimNamed("app-0-abc", "uid-2")
	if a, b := ClusterNameFor(first), ClusterNameFor(second); a == b {
		t.Errorf("ClusterNameFor() = %q for two claims of the same name and different UIDs, want distinct names", a)
	}
}

func TestStale(t *testing.T) {
	now := metav1.Now()
	earlier := metav1.NewTime(now.Add(-time.Hour))
	clusterCreatedAt := func(at metav1.Time) clusterv1beta1.MemberCluster {
		return clusterv1beta1.MemberCluster{ObjectMeta: metav1.ObjectMeta{Name: "c", CreationTimestamp: at}}
	}
	claimObservedAt := func(at *metav1.Time) *kfclusterv1alpha1.ClusterClaim {
		claim := claimNamed("c", "u")
		claim.Status.LastObservedMostRecentClusterCreationTimestamp = at
		return claim
	}
	testCases := []struct {
		name     string
		claim    *kfclusterv1alpha1.ClusterClaim
		clusters []clusterv1beta1.MemberCluster
		want     bool
	}{
		{name: "unset marker in an empty fleet is fresh", claim: claimObservedAt(nil), want: false},
		{name: "unset marker with clusters is fresh", claim: claimObservedAt(nil), clusters: []clusterv1beta1.MemberCluster{clusterCreatedAt(now)}, want: false},
		{name: "marker newer than every cluster is fresh", claim: claimObservedAt(&now), clusters: []clusterv1beta1.MemberCluster{clusterCreatedAt(earlier)}, want: false},
		{name: "a cluster newer than the marker is stale", claim: claimObservedAt(&earlier), clusters: []clusterv1beta1.MemberCluster{clusterCreatedAt(now)}, want: true},
		{name: "a cluster created at the marker's own second is fresh", claim: claimObservedAt(&now), clusters: []clusterv1beta1.MemberCluster{clusterCreatedAt(now)}, want: false},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := stale(tc.claim, tc.clusters); got != tc.want {
				t.Errorf("stale(marker=%v, clusters=%v) = %t, want %t", tc.claim.Status.LastObservedMostRecentClusterCreationTimestamp, tc.clusters, got, tc.want)
			}
		})
	}
}

func TestJoined(t *testing.T) {
	agentStatus := func(joined metav1.ConditionStatus, generation int64) []clusterv1beta1.AgentStatus {
		return []clusterv1beta1.AgentStatus{{
			Type:       clusterv1beta1.MemberAgent,
			Conditions: []metav1.Condition{{Type: string(clusterv1beta1.AgentJoined), Status: joined, ObservedGeneration: generation}},
		}}
	}
	testCases := []struct {
		name    string
		cluster clusterv1beta1.MemberCluster
		want    bool
	}{
		{name: "no agent status", want: false},
		{name: "joined", cluster: clusterv1beta1.MemberCluster{Status: clusterv1beta1.MemberClusterStatus{AgentStatus: agentStatus(metav1.ConditionTrue, 1)}}, want: true},
		{name: "joined with a stale observed generation", cluster: clusterv1beta1.MemberCluster{ObjectMeta: metav1.ObjectMeta{Generation: 7}, Status: clusterv1beta1.MemberClusterStatus{AgentStatus: agentStatus(metav1.ConditionTrue, 1)}}, want: true},
		{name: "left", cluster: clusterv1beta1.MemberCluster{Status: clusterv1beta1.MemberClusterStatus{AgentStatus: agentStatus(metav1.ConditionFalse, 1)}}, want: false},
		{name: "join unknown", cluster: clusterv1beta1.MemberCluster{Status: clusterv1beta1.MemberClusterStatus{AgentStatus: agentStatus(metav1.ConditionUnknown, 1)}}, want: false},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := joined(&tc.cluster); got != tc.want {
				t.Errorf("joined(%v) = %t, want %t", tc.cluster.Status.AgentStatus, got, tc.want)
			}
		})
	}
}

func TestFailedAndDenied(t *testing.T) {
	cond := func(condType string, status metav1.ConditionStatus, reason string) metav1.Condition {
		return metav1.Condition{Type: condType, Status: status, Reason: reason}
	}
	testCases := []struct {
		name       string
		conditions []metav1.Condition
		wantFailed bool
		wantDenied bool
	}{
		{name: "no conditions"},
		{name: "failed", conditions: []metav1.Condition{cond(kfclusterv1alpha1.ClusterClaimCondTypeCompleted, metav1.ConditionFalse, kfclusterv1alpha1.ClusterClaimCompletedCondReasonFailed)}, wantFailed: true},
		{name: "fulfilled", conditions: []metav1.Condition{cond(kfclusterv1alpha1.ClusterClaimCondTypeCompleted, metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimCompletedCondReasonFulfilled)}},
		{name: "denied", conditions: []metav1.Condition{cond(kfclusterv1alpha1.ClusterClaimCondTypeApproved, metav1.ConditionFalse, kfclusterv1alpha1.ClusterClaimApprovedCondReasonDenied)}, wantDenied: true},
		{name: "denied with a reason of the approver's own", conditions: []metav1.Condition{cond(kfclusterv1alpha1.ClusterClaimCondTypeApproved, metav1.ConditionFalse, "Rejected")}, wantDenied: true},
		{name: "approval undecided", conditions: []metav1.Condition{cond(kfclusterv1alpha1.ClusterClaimCondTypeApproved, metav1.ConditionUnknown, "Reviewing")}},
		{name: "approved", conditions: []metav1.Condition{cond(kfclusterv1alpha1.ClusterClaimCondTypeApproved, metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimApprovedCondReasonApproved)}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			claim := claimNamed("c", "u")
			claim.Status.Conditions = tc.conditions
			if got := isFailed(claim); got != tc.wantFailed {
				t.Errorf("isFailed(%v) = %t, want %t", tc.conditions, got, tc.wantFailed)
			}
			if got := isDenied(claim); got != tc.wantDenied {
				t.Errorf("isDenied(%v) = %t, want %t", tc.conditions, got, tc.wantDenied)
			}
		})
	}
}

func TestProvisioningStart(t *testing.T) {
	early := metav1.NewTime(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	late := metav1.NewTime(early.Add(time.Hour))
	cond := func(condType string, at metav1.Time) metav1.Condition {
		return metav1.Condition{Type: condType, Status: metav1.ConditionTrue, LastTransitionTime: at}
	}
	testCases := []struct {
		name       string
		conditions []metav1.Condition
		want       time.Time
	}{
		{name: "not accepted", conditions: []metav1.Condition{cond(kfclusterv1alpha1.ClusterClaimCondTypeApproved, early)}},
		{name: "accepted after the approval", conditions: []metav1.Condition{cond(kfclusterv1alpha1.ClusterClaimCondTypeApproved, early), cond(kfclusterv1alpha1.ClusterClaimCondTypeAccepted, late)}, want: late.Time},
		{name: "approved again after acceptance", conditions: []metav1.Condition{cond(kfclusterv1alpha1.ClusterClaimCondTypeApproved, late), cond(kfclusterv1alpha1.ClusterClaimCondTypeAccepted, early)}, want: late.Time},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			claim := claimNamed("c", "u")
			claim.Status.Conditions = tc.conditions
			if got := provisioningStart(claim); !got.Equal(tc.want) {
				t.Errorf("provisioningStart(%v) = %v, want %v", tc.conditions, got, tc.want)
			}
		})
	}
}

// TestControllerName checks that two provisioner names that sanitize alike still get distinct
// controller names, since controller-runtime refuses to start two controllers of one name.
func TestControllerName(t *testing.T) {
	a, b := controllerName("infra.example.dev"), controllerName("infra-example.dev")
	if a == b {
		t.Errorf("controllerName() = %q for both infra.example.dev and infra-example.dev, want distinct names", a)
	}
	if again := controllerName("infra.example.dev"); again != a {
		t.Errorf("controllerName(infra.example.dev) = %q on the second call, want the deterministic %q", again, a)
	}
}

var errCleanup = errors.New("cloud API unavailable")

// failingProvisioner fails every Deprovision and counts the calls.
type failingProvisioner struct{ deprovisions int }

func (p *failingProvisioner) Provision(context.Context, Request) error { return nil }

func (p *failingProvisioner) Deprovision(context.Context, Request) error {
	p.deprovisions++
	return errCleanup
}

// claimHandlers are the handlers that clean up after a claim that was withdrawn, expired, or denied.
var claimHandlers = []struct {
	name   string
	handle func(r *Reconciler, claim *kfclusterv1alpha1.ClusterClaim, req Request) error
}{
	{name: "withdrawn past the hold bound", handle: func(r *Reconciler, claim *kfclusterv1alpha1.ClusterClaim, req Request) error {
		claim.DeletionTimestamp = &metav1.Time{Time: time.Now().Add(-2 * MaxWithdrawalHold)}
		return r.withdrawn(context.Background(), claim, req)
	}},
	{name: "expired at the join timeout", handle: func(r *Reconciler, claim *kfclusterv1alpha1.ClusterClaim, req Request) error {
		return r.expired(context.Background(), claim, req, kfclusterv1alpha1.ClusterClaimExpiredCondReasonJoinTimeout)
	}},
	{name: "denied", handle: func(r *Reconciler, claim *kfclusterv1alpha1.ClusterClaim, req Request) error {
		return r.denied(context.Background(), claim, req)
	}},
}

// TestCleanupFailure checks that a claim whose never-joined cluster the provider cannot remove
// stays held: the handler returns the provider's error, so the round is retried, and leaves the
// finalizer in place.
func TestCleanupFailure(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := clusterv1beta1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() = %v, want no error", err)
	}
	for _, tc := range claimHandlers {
		t.Run(tc.name, func(t *testing.T) {
			claim := claimNamed("app-0-abc", "uid-1")
			claim.Finalizers = []string{kfclusterv1alpha1.FulfillerFinalizer}
			req := Request{ClaimName: claim.Name, ClaimUID: claim.UID, ClusterName: ClusterNameFor(claim)}
			registered := &clusterv1beta1.MemberCluster{ObjectMeta: metav1.ObjectMeta{Name: req.ClusterName, Labels: req.OwnershipLabels()}}
			provisioner := &failingProvisioner{}
			r := New(nil, Options{
				Provisioner: provisioner,
				APIReader:   fake.NewClientBuilder().WithScheme(scheme).WithObjects(registered).Build(),
			})

			if err := tc.handle(r, claim, req); !errors.Is(err, errCleanup) {
				t.Errorf("handler error = %v, want %v", err, errCleanup)
			}
			if provisioner.deprovisions != 1 {
				t.Errorf("Deprovision was called %d times, want 1", provisioner.deprovisions)
			}
			if !accepted(claim) {
				t.Errorf("the claim lost the finalizer %s, want it held until the cleanup succeeds", kfclusterv1alpha1.FulfillerFinalizer)
			}
		})
	}
}

// TestCleanupSkipsUnacceptedClaim checks that nothing is deprovisioned for a claim this provider
// never took: without its finalizer on the claim, the provider started nothing for it.
func TestCleanupSkipsUnacceptedClaim(t *testing.T) {
	for _, tc := range claimHandlers {
		t.Run(tc.name, func(t *testing.T) {
			claim := claimNamed("app-0-abc", "uid-1")
			provisioner := &failingProvisioner{}
			r := New(nil, Options{Provisioner: provisioner})

			if err := tc.handle(r, claim, Request{ClaimName: claim.Name, ClaimUID: claim.UID}); err != nil {
				t.Errorf("handler error = %v, want none", err)
			}
			if provisioner.deprovisions != 0 {
				t.Errorf("Deprovision was called %d times, want 0", provisioner.deprovisions)
			}
		})
	}
}
