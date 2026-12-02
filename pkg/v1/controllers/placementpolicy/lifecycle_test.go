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
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	clusterv1beta1 "github.com/kubefleet-dev/kubefleet/apis/cluster/v1beta1"
	kfclusterv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/cluster/v1alpha1"
	kfplacementv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/placement/v1alpha1"
)

var testNow = time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)

func condAt(condType string, status metav1.ConditionStatus, reason string, at time.Time) metav1.Condition {
	return metav1.Condition{Type: condType, Status: status, Reason: reason, Message: "m", LastTransitionTime: metav1.NewTime(at)}
}

func claimWith(conditions ...metav1.Condition) *kfclusterv1alpha1.ClusterClaim {
	return &kfclusterv1alpha1.ClusterClaim{ObjectMeta: metav1.ObjectMeta{Name: "c"}, Status: kfclusterv1alpha1.ClusterClaimStatus{Conditions: conditions}}
}

var (
	approvedTrue   = condAt(kfclusterv1alpha1.ClusterClaimCondTypeApproved, metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimApprovedCondReasonApproved, testNow.Add(-time.Hour))
	denied         = condAt(kfclusterv1alpha1.ClusterClaimCondTypeApproved, metav1.ConditionFalse, kfclusterv1alpha1.ClusterClaimApprovedCondReasonDenied, testNow.Add(-time.Hour))
	rejected       = condAt(kfclusterv1alpha1.ClusterClaimCondTypeApproved, metav1.ConditionFalse, "Rejected", testNow.Add(-time.Hour))
	acceptedTrue   = condAt(kfclusterv1alpha1.ClusterClaimCondTypeAccepted, metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimAcceptedCondReasonAccepted, testNow.Add(-time.Hour))
	completedTrue  = condAt(kfclusterv1alpha1.ClusterClaimCondTypeCompleted, metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimCompletedCondReasonFulfilled, testNow.Add(-time.Hour))
	completedFalse = condAt(kfclusterv1alpha1.ClusterClaimCondTypeCompleted, metav1.ConditionFalse, "Provisioning", testNow.Add(-time.Hour))
	failed         = condAt(kfclusterv1alpha1.ClusterClaimCondTypeCompleted, metav1.ConditionFalse, kfclusterv1alpha1.ClusterClaimCompletedCondReasonFailed, testNow.Add(-time.Hour))
	expired        = condAt(kfclusterv1alpha1.ClusterClaimCondTypeExpired, metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimExpiredCondReasonPendingTimeout, testNow.Add(-time.Hour))
)

func TestTerminalCondition(t *testing.T) {
	testCases := []struct {
		name  string
		claim *kfclusterv1alpha1.ClusterClaim
		want  string // the reason of the terminal condition, "" for none
	}{
		{name: "no conditions", claim: claimWith()},
		{name: "approved", claim: claimWith(approvedTrue)},
		{name: "denied", claim: claimWith(denied), want: kfclusterv1alpha1.ClusterClaimApprovedCondReasonDenied},
		{name: "denied with a reason of the approver's own", claim: claimWith(rejected), want: "Rejected"},
		{name: "approval undecided", claim: claimWith(condAt(kfclusterv1alpha1.ClusterClaimCondTypeApproved, metav1.ConditionUnknown, "Reviewing", testNow))},
		{name: "in progress", claim: claimWith(approvedTrue, acceptedTrue, completedFalse)},
		{name: "fulfilled", claim: claimWith(approvedTrue, acceptedTrue, completedTrue)},
		{name: "failed", claim: claimWith(approvedTrue, acceptedTrue, failed), want: kfclusterv1alpha1.ClusterClaimCompletedCondReasonFailed},
		{name: "expired", claim: claimWith(approvedTrue, expired), want: kfclusterv1alpha1.ClusterClaimExpiredCondReasonPendingTimeout},
		{name: "expired wins over fulfilled", claim: claimWith(approvedTrue, completedTrue, expired), want: kfclusterv1alpha1.ClusterClaimExpiredCondReasonPendingTimeout},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := ""
			if cond := terminalCondition(tc.claim); cond != nil {
				got = cond.Reason
			}
			if got != tc.want {
				t.Errorf("terminalCondition(%v) reason = %q, want %q", tc.claim.Status.Conditions, got, tc.want)
			}
		})
	}
}

func TestClaimState(t *testing.T) {
	terminating := claimWith(approvedTrue)
	terminating.DeletionTimestamp = ptr.To(metav1.NewTime(testNow))
	finalized := claimWith(approvedTrue)
	finalized.Finalizers = []string{kfclusterv1alpha1.FulfillerFinalizer}
	testCases := []struct {
		name  string
		claim *kfclusterv1alpha1.ClusterClaim
		want  string
	}{
		{name: "pending", claim: claimWith(), want: claimStatePending},
		{name: "approved", claim: claimWith(approvedTrue), want: claimStateApproved},
		{name: "accepted by condition", claim: claimWith(approvedTrue, acceptedTrue), want: claimStateAccepted},
		{name: "accepted by finalizer alone", claim: finalized, want: claimStateAccepted},
		{name: "completed", claim: claimWith(approvedTrue, acceptedTrue, completedTrue), want: claimStateCompleted},
		{name: "terminal", claim: claimWith(approvedTrue, acceptedTrue, failed), want: claimStateTerminal},
		{name: "terminating wins", claim: terminating, want: claimStateTerminating},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := claimState(tc.claim); got != tc.want {
				t.Errorf("claimState() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestJudgeExpiry(t *testing.T) {
	cluster := &clusterv1beta1.MemberCluster{ObjectMeta: metav1.ObjectMeta{Name: "mc"}}
	always := func(*clusterv1beta1.MemberCluster) bool { return true }
	never := func(*clusterv1beta1.MemberCluster) bool { return false }
	unmatched := func(*clusterv1beta1.MemberCluster) string { return "it does not satisfy the selector's term" }
	withCluster := func(claim *kfclusterv1alpha1.ClusterClaim) *kfclusterv1alpha1.ClusterClaim {
		claim.Status.ProvisionedClusterName = ptr.To("mc")
		return claim
	}
	finalized := claimWith(approvedTrue)
	finalized.Finalizers = []string{kfclusterv1alpha1.FulfillerFinalizer}
	tenMinutes := &metav1.Duration{Duration: 10 * time.Minute}
	finalizedAt := func(approvedAt time.Time) *kfclusterv1alpha1.ClusterClaim {
		claim := claimWith(condAt(kfclusterv1alpha1.ClusterClaimCondTypeApproved, metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimApprovedCondReasonApproved, approvedAt))
		claim.Finalizers = []string{kfclusterv1alpha1.FulfillerFinalizer}
		return claim
	}
	approvedLongAgo := condAt(kfclusterv1alpha1.ClusterClaimCondTypeApproved, metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimApprovedCondReasonApproved, testNow.Add(-3*time.Hour))

	testCases := []struct {
		name         string
		claim        *kfclusterv1alpha1.ClusterClaim
		class        kfclusterv1alpha1.ClusterProviderClassSpec
		cluster      *clusterv1beta1.MemberCluster
		eligible     func(*clusterv1beta1.MemberCluster) bool
		wantReason   string
		wantMessage  string
		wantDeadline time.Time
	}{
		{name: "unapproved never expires", claim: claimWith()},
		{name: "denied never expires", claim: claimWith(denied)},
		{name: "approved within the default TTL", claim: claimWith(condAt(kfclusterv1alpha1.ClusterClaimCondTypeApproved, metav1.ConditionTrue, "Approved", testNow.Add(-time.Minute))), wantDeadline: testNow.Add(29 * time.Minute)},
		{name: "approved past the default TTL", claim: claimWith(approvedTrue), wantReason: kfclusterv1alpha1.ClusterClaimExpiredCondReasonPendingTimeout, wantMessage: "no provider accepted this claim within 30m0s of its approval"},
		{name: "approved past a class TTL", claim: claimWith(condAt(kfclusterv1alpha1.ClusterClaimCondTypeApproved, metav1.ConditionTrue, "Approved", testNow.Add(-11*time.Minute))), class: kfclusterv1alpha1.ClusterProviderClassSpec{AcceptanceTimeout: tenMinutes}, wantReason: kfclusterv1alpha1.ClusterClaimExpiredCondReasonPendingTimeout, wantMessage: "within 10m0s"},
		{name: "approved exactly at the TTL expires", claim: claimWith(condAt(kfclusterv1alpha1.ClusterClaimCondTypeApproved, metav1.ConditionTrue, "Approved", testNow.Add(-defaultAcceptanceTimeout))), wantReason: kfclusterv1alpha1.ClusterClaimExpiredCondReasonPendingTimeout},
		{name: "completed exactly at the join timeout expires", claim: withCluster(claimWith(approvedTrue, acceptedTrue, condAt(kfclusterv1alpha1.ClusterClaimCondTypeCompleted, metav1.ConditionTrue, "Fulfilled", testNow.Add(-defaultJoinTimeout)))), wantReason: kfclusterv1alpha1.ClusterClaimExpiredCondReasonJoinTimeout},
		{name: "accepted is never pending-expired", claim: claimWith(approvedTrue, acceptedTrue), wantDeadline: testNow.Add(provisioningExpiryGrace)},
		{name: "the provider finalizer alone counts as accepted, and its clock cannot have started before the acceptance timeout ran out", claim: finalized, wantDeadline: testNow.Add(defaultAcceptanceTimeout + provisioningExpiryGrace)},
		{name: "a claim taken late, with only the finalizer on yet, is not expired on the approval's clock", claim: finalizedAt(testNow.Add(-20 * time.Minute)), class: kfclusterv1alpha1.ClusterProviderClassSpec{ProvisioningTimeout: tenMinutes}, wantDeadline: testNow.Add(25 * time.Minute)},
		{name: "a claim with only the finalizer on for far too long expires", claim: finalizedAt(testNow.Add(-46 * time.Minute)), class: kfclusterv1alpha1.ClusterProviderClassSpec{ProvisioningTimeout: tenMinutes}, wantReason: kfclusterv1alpha1.ClusterClaimExpiredCondReasonProvisioningTimeout},
		{name: "accepted, and silent past the provisioning timeout and the grace", claim: claimWith(approvedLongAgo, condAt(kfclusterv1alpha1.ClusterClaimCondTypeAccepted, metav1.ConditionTrue, "Accepted", testNow.Add(-defaultProvisioningTimeout-provisioningExpiryGrace))), wantReason: kfclusterv1alpha1.ClusterClaimExpiredCondReasonProvisioningTimeout, wantMessage: "the provider that accepted this claim neither fulfilled nor failed it within 5m0s of its provisioning timeout of 1h0m0s; it may have stopped running, or be stuck cleaning up"},
		{name: "accepted, past the timeout but inside the grace, is the provider's to fail", claim: claimWith(approvedLongAgo, condAt(kfclusterv1alpha1.ClusterClaimCondTypeAccepted, metav1.ConditionTrue, "Accepted", testNow.Add(-defaultProvisioningTimeout-time.Minute))), wantDeadline: testNow.Add(provisioningExpiryGrace - time.Minute)},
		{name: "accepted and still reporting progress expires all the same", claim: claimWith(approvedLongAgo, condAt(kfclusterv1alpha1.ClusterClaimCondTypeAccepted, metav1.ConditionTrue, "Accepted", testNow.Add(-2*time.Hour)), completedFalse), wantReason: kfclusterv1alpha1.ClusterClaimExpiredCondReasonProvisioningTimeout},
		{name: "accepted past a class provisioning timeout", claim: claimWith(approvedTrue, condAt(kfclusterv1alpha1.ClusterClaimCondTypeAccepted, metav1.ConditionTrue, "Accepted", testNow.Add(-16*time.Minute))), class: kfclusterv1alpha1.ClusterProviderClassSpec{ProvisioningTimeout: tenMinutes}, wantReason: kfclusterv1alpha1.ClusterClaimExpiredCondReasonProvisioningTimeout},
		{name: "a denied claim approved again restarts the provisioning clock", claim: claimWith(condAt(kfclusterv1alpha1.ClusterClaimCondTypeApproved, metav1.ConditionTrue, "Approved", testNow.Add(-time.Minute)), condAt(kfclusterv1alpha1.ClusterClaimCondTypeAccepted, metav1.ConditionTrue, "Accepted", testNow.Add(-2*time.Hour))), wantDeadline: testNow.Add(defaultProvisioningTimeout + provisioningExpiryGrace - time.Minute)},
		{name: "completed within the join timeout", claim: withCluster(claimWith(approvedTrue, acceptedTrue, condAt(kfclusterv1alpha1.ClusterClaimCondTypeCompleted, metav1.ConditionTrue, "Fulfilled", testNow.Add(-time.Minute)))), cluster: cluster, eligible: never, wantDeadline: testNow.Add(29 * time.Minute)},
		{name: "completed, cluster never registered", claim: withCluster(claimWith(approvedTrue, acceptedTrue, completedTrue)), wantReason: kfclusterv1alpha1.ClusterClaimExpiredCondReasonJoinTimeout, wantMessage: `the cluster "mc" provisioned for this claim has not joined the fleet within 30m0s`},
		{name: "completed, cluster registered but not eligible", claim: withCluster(claimWith(approvedTrue, acceptedTrue, completedTrue)), cluster: cluster, eligible: never, wantReason: kfclusterv1alpha1.ClusterClaimExpiredCondReasonJoinTimeout},
		{name: "completed, cluster eligible but not counted", claim: withCluster(claimWith(approvedTrue, acceptedTrue, completedTrue)), cluster: cluster, eligible: always, wantReason: kfclusterv1alpha1.ClusterClaimExpiredCondReasonNotMatching, wantMessage: "it does not satisfy the selector's term"},
		{name: "completed past a class join timeout", claim: withCluster(claimWith(approvedTrue, acceptedTrue, condAt(kfclusterv1alpha1.ClusterClaimCondTypeCompleted, metav1.ConditionTrue, "Fulfilled", testNow.Add(-11*time.Minute)))), class: kfclusterv1alpha1.ClusterProviderClassSpec{JoinTimeout: tenMinutes}, wantReason: kfclusterv1alpha1.ClusterClaimExpiredCondReasonJoinTimeout},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			eligible := tc.eligible
			if eligible == nil {
				eligible = never
			}
			verdict, deadline := judgeExpiry(tc.claim, &tc.class, testNow, tc.cluster, eligible, unmatched)
			gotReason, gotMessage := "", ""
			if verdict != nil {
				gotReason, gotMessage = verdict.reason, verdict.message
			}
			if gotReason != tc.wantReason || !strings.Contains(gotMessage, tc.wantMessage) {
				t.Errorf("judgeExpiry() = %q/%q, want %q with message containing %q", gotReason, gotMessage, tc.wantReason, tc.wantMessage)
			}
			if !deadline.Equal(tc.wantDeadline) {
				t.Errorf("judgeExpiry() deadline = %v, want %v", deadline, tc.wantDeadline)
			}
		})
	}
}

func TestRetryDeadline(t *testing.T) {
	retry := kfclusterv1alpha1.ClusterProviderClassSpec{FailurePolicy: kfclusterv1alpha1.ClusterClaimFailurePolicy{Action: kfclusterv1alpha1.ClusterClaimFailureActionRetry}}
	retrySoon := kfclusterv1alpha1.ClusterProviderClassSpec{FailurePolicy: kfclusterv1alpha1.ClusterClaimFailurePolicy{Action: kfclusterv1alpha1.ClusterClaimFailureActionRetry, RetryAfter: &metav1.Duration{Duration: time.Minute}}}
	testCases := []struct {
		name         string
		terminal     metav1.Condition
		class        kfclusterv1alpha1.ClusterProviderClassSpec
		wantRetry    bool
		wantDeadline time.Time
	}{
		{name: "hold by default", terminal: failed},
		{name: "hold explicitly", terminal: failed, class: kfclusterv1alpha1.ClusterProviderClassSpec{FailurePolicy: kfclusterv1alpha1.ClusterClaimFailurePolicy{Action: kfclusterv1alpha1.ClusterClaimFailureActionHold}}},
		{name: "retry a failure after the default", terminal: failed, class: retry, wantRetry: true, wantDeadline: failed.LastTransitionTime.Add(defaultRetryAfter)},
		{name: "retry an expiry after the class's wait", terminal: expired, class: retrySoon, wantRetry: true, wantDeadline: expired.LastTransitionTime.Add(time.Minute)},
		{name: "a denial is always held", terminal: denied, class: retry},
		{name: "a denial is held whatever its reason", terminal: rejected, class: retry},
		{name: "a NotMatching expiry is held: its cluster is a member nobody deprovisions", terminal: condAt(kfclusterv1alpha1.ClusterClaimCondTypeExpired, metav1.ConditionTrue, kfclusterv1alpha1.ClusterClaimExpiredCondReasonNotMatching, testNow), class: retry},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			deadline, retry := retryDeadline(&tc.terminal, &tc.class)
			if retry != tc.wantRetry || !deadline.Equal(tc.wantDeadline) {
				t.Errorf("retryDeadline(%s) = %v, %t, want %v, %t", tc.terminal.Reason, deadline, retry, tc.wantDeadline, tc.wantRetry)
			}
		})
	}
}

func TestHeldNoteBounded(t *testing.T) {
	long := &metav1.Condition{Type: kfclusterv1alpha1.ClusterClaimCondTypeCompleted, Reason: kfclusterv1alpha1.ClusterClaimCompletedCondReasonFailed, Message: strings.Repeat("x", 4096)}
	got := heldNote(claimWith(), long)
	if len(got) > maxHeldMessageLength+128 || !strings.HasSuffix(got, "...") {
		t.Errorf("heldNote() = %d chars ending %q, want the message truncated to %d with an ellipsis", len(got), got[len(got)-8:], maxHeldMessageLength)
	}
	// The cut lands inside a two-byte rune, which is dropped rather than split.
	long.Message = strings.Repeat("é", 2048)
	if got := heldNote(claimWith(), long); !utf8.ValidString(got) {
		t.Errorf("heldNote() = %q, want valid UTF-8", got[len(got)-8:])
	}
}

func TestWhyUnmatched(t *testing.T) {
	terms := []kfplacementv1alpha1.ClusterLabelAndPropertySelectorTerm{
		{MatchLabels: map[string]string{testEnvLabel: testEnvValue}},
		{MatchLabels: map[string]string{regionLabel: testRegion}},
	}
	taint := clusterv1beta1.Taint{Key: "dedicated", Value: "x", Effect: corev1.TaintEffectNoSchedule}
	testCases := []struct {
		name        string
		cluster     *clusterv1beta1.MemberCluster
		tolerations []kfplacementv1alpha1.Toleration
		want        string
	}{
		{name: "taint not tolerated", cluster: &clusterv1beta1.MemberCluster{Spec: clusterv1beta1.MemberClusterSpec{Taints: []clusterv1beta1.Taint{taint}}}, want: "its taints are not tolerated by the policy"},
		{name: "no term satisfied", cluster: &clusterv1beta1.MemberCluster{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{testEnvLabel: "dev", regionLabel: testOtherRegion}}}, want: "it satisfies none of the selector's 2 terms"},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := whyUnmatched(tc.cluster, terms, tc.tolerations); got != tc.want {
				t.Errorf("whyUnmatched() = %q, want %q", got, tc.want)
			}
		})
	}
}
