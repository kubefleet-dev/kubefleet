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

package webhook

import (
	"context"
	"encoding/pem"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	admv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/wait"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	clusterv1beta1 "github.com/kubefleet-dev/kubefleet/apis/cluster/v1beta1"
	placementv1 "github.com/kubefleet-dev/kubefleet/apis/placement/v1"
	placementv1beta1 "github.com/kubefleet-dev/kubefleet/apis/placement/v1beta1"
	"github.com/kubefleet-dev/kubefleet/cmd/hubagent/options"
	"github.com/kubefleet-dev/kubefleet/pkg/admissionpolicymanager"
	"github.com/kubefleet-dev/kubefleet/pkg/utils"
	"github.com/kubefleet-dev/kubefleet/pkg/webhook/work"
	testmanager "github.com/kubefleet-dev/kubefleet/test/utils/manager"
)

func TestWorkWriteAdmission(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS is required to run envtest")
	}
	ctx := t.Context()
	const (
		clusterName    = "test-cluster"
		namespace      = utils.FleetMemberNamespacePrefix + clusterName
		hubUsername    = "system:serviceaccount:fleet-system:hub"
		memberUsername = "system:serviceaccount:fleet-system:member"
		writersGroup   = "fleet-test:work-writers"
	)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	base := filepath.Join("..", "..", "config", "crd", "bases")
	env := &envtest.Environment{ErrorIfCRDPathMissing: true, CRDDirectoryPaths: []string{
		filepath.Join(base, "cluster.kubernetes-fleet.io_memberclusters.yaml"),
		filepath.Join(base, "placement.kubernetes-fleet.io_works.yaml"),
		filepath.Join(base, "placement.kubernetes-fleet.io_resourcebindings.yaml"),
		filepath.Join(base, "placement.kubernetes-fleet.io_clusterresourcebindings.yaml"),
		filepath.Join(base, "placement.kubernetes-fleet.io_resourcesnapshots.yaml"),
		filepath.Join(base, "placement.kubernetes-fleet.io_clusterresourcesnapshots.yaml"),
	}}
	cfg, err := env.Start()
	must(err)
	t.Cleanup(func() { must(env.Stop()) })
	scheme := runtime.NewScheme()
	must(clientgoscheme.AddToScheme(scheme))
	must(clusterv1beta1.AddToScheme(scheme))
	must(placementv1.AddToScheme(scheme))
	must(placementv1beta1.AddToScheme(scheme))

	admin, err := client.New(cfg, client.Options{Scheme: scheme})
	must(err)
	// Grant RBAC access through an ordinary group so a denial has to come from admission.
	must(admin.Create(ctx, &rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "work-writers"},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "cluster-admin"},
		Subjects:   []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: writersGroup}},
	}))
	as := func(username string, groups ...string) client.Client {
		t.Helper()
		config := rest.CopyConfig(cfg)
		config.Impersonate = rest.ImpersonationConfig{UserName: username, Groups: append(groups, writersGroup)}
		c, err := client.New(config, client.Options{Scheme: scheme})
		must(err)
		return c
	}
	hub, member := as(hubUsername), as(memberUsername)
	for _, ns := range []string{utils.FleetSystemNamespace, namespace} {
		must(admin.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}))
	}
	cluster := &clusterv1beta1.MemberCluster{
		ObjectMeta: metav1.ObjectMeta{Name: clusterName},
		Spec: clusterv1beta1.MemberClusterSpec{
			Identity: rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: "member", Namespace: utils.FleetSystemNamespace},
		},
	}
	must(admin.Create(ctx, cluster))

	writers := []string{hubUsername}
	must(admissionpolicymanager.EnsurePlacementWriteProtection(ctx, admin, writers, false))
	beta := &placementv1beta1.Work{ObjectMeta: metav1.ObjectMeta{Name: "work-beta", Namespace: namespace}}
	stable := &placementv1.Work{ObjectMeta: metav1.ObjectMeta{Name: "work-v1", Namespace: namespace}}
	// Wait for the policy and binding to reach the API server's admission cache.
	must(wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 10*time.Second, true, func(ctx context.Context) (bool, error) {
		err := member.Create(ctx, beta.DeepCopy(), client.DryRunAll)
		if policyDenied(err) {
			return true, nil
		}
		return false, err
	}))
	must(hub.Create(ctx, beta))
	must(hub.Create(ctx, stable))
	beta.Finalizers = []string{placementv1beta1.WorkFinalizer}
	if err := member.Update(ctx, beta, client.DryRunAll); !policyDenied(err) {
		t.Fatalf("member cleanup without webhook = %v, want policy denial", err)
	}

	server := httptest.NewTLSServer(&admission.Webhook{Handler: &work.Validator{WhiteListedUsers: []string{hubUsername}, MemberClusters: admin}})
	defer server.Close()
	config := Config{
		mgr:                  &testmanager.FakeManager{Client: admin},
		clientConnectionType: new(options.URL),
		serviceNamespace:     utils.FleetSystemNamespace,
		serviceURL:           server.URL,
		useCertManager:       true,
		webhookCertName:      "test-certificate",
	}
	webhooks := config.buildFleetValidatingWebhooks()
	i := slices.IndexFunc(webhooks, func(w admv1.ValidatingWebhook) bool { return w.Name == "fleet.work.validating" })
	if i < 0 {
		t.Fatal("Work webhook missing with guardrail disabled")
	}
	must(config.createValidatingWebhookConfiguration(ctx, webhooks[i:i+1], fleetValidatingWebhookCfgName))
	webhookConfigKey := client.ObjectKey{Name: fleetValidatingWebhookCfgName}
	var originalConfig, reconciledConfig admv1.ValidatingWebhookConfiguration
	must(admin.Get(ctx, webhookConfigKey, &originalConfig))
	// Simulate cert-manager injecting the CA before the next hub startup.
	originalConfig.Webhooks[0].ClientConfig.CABundle = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	must(admin.Update(ctx, &originalConfig))
	must(config.createValidatingWebhookConfiguration(ctx, webhooks[i:i+1], fleetValidatingWebhookCfgName))
	must(admin.Get(ctx, webhookConfigKey, &reconciledConfig))
	if reconciledConfig.UID != originalConfig.UID {
		t.Fatalf("reconciled webhook configuration UID = %s, want %s", reconciledConfig.UID, originalConfig.UID)
	}

	must(admissionpolicymanager.EnsurePlacementWriteProtection(ctx, admin, writers, true))
	optionalManager, err := admissionpolicymanager.New(admin, &admissionpolicymanager.PolicyGeneratorConfigs{})
	must(err)
	must(optionalManager.Start(ctx))
	webhookDenied := func(err error) bool {
		return apierrors.IsForbidden(err) && strings.Contains(err.Error(), "admission webhook \"fleet.work.validating\" denied the request")
	}
	// Wait for both the validating webhook and the updated policy to take effect.
	must(wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 10*time.Second, true, func(ctx context.Context) (bool, error) {
		err := as("other-member").Update(ctx, beta.DeepCopy(), client.DryRunAll)
		if err == nil {
			return false, fmt.Errorf("unassigned member cleanup was allowed while enabling the exception")
		}
		if !webhookDenied(err) && !policyDenied(err) {
			return false, err
		}
		err = member.Update(ctx, beta.DeepCopy(), client.DryRunAll)
		if policyDenied(err) {
			return false, nil
		}
		return err == nil, err
	}))
	if err := member.Create(ctx, &placementv1.Work{ObjectMeta: metav1.ObjectMeta{Name: "member-created", Namespace: namespace}}, client.DryRunAll); !policyDenied(err) {
		t.Fatalf("member Work v1 create = %v, want admission denial", err)
	}
	if err := member.Delete(ctx, stable, client.DryRunAll); !policyDenied(err) {
		t.Fatalf("member Work v1 delete = %v, want policy denial", err)
	}

	stable.Spec.ApplyStrategy = &placementv1.ApplyStrategy{Type: placementv1.ApplyStrategyTypeReportDiff}
	if err := member.Update(ctx, stable); !policyDenied(err) {
		t.Fatalf("member Work v1 strategy update = %v, want admission denial", err)
	}
	must(hub.Update(ctx, stable))
	stable.Spec.ApplyStrategy = nil
	must(as("oncall", "system:masters").Update(ctx, stable))
	stable.Finalizers = []string{placementv1beta1.WorkFinalizer}
	must(hub.Update(ctx, stable.DeepCopy(), client.DryRunAll))
	must(member.Update(ctx, stable))
	stable.Finalizers = nil
	must(member.Update(ctx, stable))

	beta.Finalizers = []string{placementv1beta1.WorkFinalizer}
	must(member.Update(ctx, beta))
	beta.Finalizers = []string{"example.com/other"}
	if err := member.Update(ctx, beta); !webhookDenied(err) {
		t.Fatalf("member replacing another finalizer = %v, want admission denial", err)
	}
	beta.Finalizers = nil
	beta.Spec.ApplyStrategy = &placementv1beta1.ApplyStrategy{Type: placementv1beta1.ApplyStrategyTypeReportDiff}
	if err := member.Update(ctx, beta); !policyDenied(err) && !webhookDenied(err) {
		t.Fatalf("member finalizer and spec update = %v, want admission denial", err)
	}
	beta.Spec.ApplyStrategy = nil
	if err := as("system:serviceaccount:another-namespace:member").Update(ctx, beta); !webhookDenied(err) {
		t.Fatalf("unassigned service account finalizer update = %v, want admission denial", err)
	}
	must(member.Update(ctx, beta))

	must(admin.Delete(ctx, cluster))
	beta.Finalizers = []string{placementv1beta1.WorkFinalizer}
	if err := member.Update(ctx, beta); err == nil || !strings.Contains(err.Error(), "verify member identity for Work finalizer update") {
		t.Fatalf("member Work update without MemberCluster = %v, want member identity lookup failure", err)
	}

	server.Close()
	if err := member.Update(ctx, beta); !apierrors.IsInternalError(err) || !strings.Contains(err.Error(), "failed calling webhook") {
		t.Fatalf("member cleanup with webhook down = %v, want webhook call failure", err)
	}
	beta.Finalizers = nil
	beta.Labels = map[string]string{"example.com/test": "updated"}
	if err := member.Update(ctx, beta); !policyDenied(err) {
		t.Fatalf("member Work update with webhook down = %v, want policy denial", err)
	}
	must(hub.Update(ctx, beta.DeepCopy(), client.DryRunAll))
	unsaved := &placementv1.Work{ObjectMeta: metav1.ObjectMeta{Name: "webhook-offline", Namespace: namespace}}
	must(hub.Create(ctx, unsaved))
	beta.Spec.ApplyStrategy = &placementv1beta1.ApplyStrategy{Type: placementv1beta1.ApplyStrategyTypeReportDiff}
	meta.SetStatusCondition(&beta.Status.Conditions, metav1.Condition{Type: "Applied", Status: metav1.ConditionTrue, Reason: "Test"})
	must(member.Status().Update(ctx, beta))
	if beta.Spec.ApplyStrategy != nil || len(beta.Labels) != 0 || len(beta.Finalizers) != 0 {
		t.Fatalf("Work after status update has spec %+v, labels %v and finalizers %v, want unchanged spec, labels and finalizers", beta.Spec, beta.Labels, beta.Finalizers)
	}

	testBindingAndSnapshotWrites(t, hub, member, as("system:serviceaccount:kube-system:generic-garbage-collector"), clusterName, namespace)
}

func policyDenied(err error) bool {
	return apierrors.IsForbidden(err) && strings.Contains(err.Error(), "fleet-protect-placement-internals") &&
		strings.Contains(err.Error(), "only trusted writers may modify Fleet placement internals")
}

func testBindingAndSnapshotWrites(t *testing.T, hub, member, collector client.Client, clusterName, namespace string) {
	t.Helper()
	for _, resource := range []struct {
		kind      string
		namespace string
		versions  []string
	}{
		{"ResourceBinding", namespace, []string{"v1beta1"}},
		{"ClusterResourceBinding", "", []string{"v1", "v1beta1"}},
		{"ResourceSnapshot", namespace, []string{"v1beta1"}},
		{"ClusterResourceSnapshot", "", []string{"v1", "v1beta1"}},
	} {
		for _, version := range resource.versions {
			t.Run(resource.kind+"/"+version, func(t *testing.T) {
				ctx := t.Context()
				must := func(err error) {
					t.Helper()
					if err != nil {
						t.Fatal(err)
					}
				}
				spec := map[string]any{"selectedResources": []any{}}
				if strings.HasSuffix(resource.kind, "Binding") {
					spec = map[string]any{
						"state": "Scheduled", "resourceSnapshotName": "snapshot",
						"schedulingPolicySnapshotName": "policy", "targetCluster": clusterName,
						"clusterDecision": map[string]any{"clusterName": clusterName, "selected": true, "reason": "Test"},
					}
				}
				obj := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
				obj.SetAPIVersion(placementv1beta1.GroupVersion.Group + "/" + version)
				obj.SetKind(resource.kind)
				obj.SetName("test-" + version)
				obj.SetNamespace(resource.namespace)
				if err := member.Create(ctx, obj.DeepCopy(), client.DryRunAll); !policyDenied(err) {
					t.Fatalf("member create = %v, want policy denial", err)
				}
				must(hub.Create(ctx, obj))
				obj.SetLabels(map[string]string{"example.com/test": "updated"})
				if err := member.Update(ctx, obj.DeepCopy(), client.DryRunAll); !policyDenied(err) {
					t.Fatalf("member update = %v, want policy denial", err)
				}
				must(hub.Update(ctx, obj))
				if err := member.Status().Update(ctx, obj.DeepCopy(), client.DryRunAll); !policyDenied(err) {
					t.Fatalf("member status update = %v, want policy denial", err)
				}
				must(hub.Status().Update(ctx, obj))
				if err := member.Delete(ctx, obj, client.DryRunAll); !policyDenied(err) {
					t.Fatalf("member delete = %v, want policy denial", err)
				}
				if err := collector.Update(ctx, obj.DeepCopy(), client.DryRunAll); !policyDenied(err) {
					t.Fatalf("garbage collector update = %v, want policy denial", err)
				}
				must(collector.Delete(ctx, obj, client.DryRunAll))
				if err := member.DeleteAllOf(ctx, obj, client.InNamespace(resource.namespace), client.DryRunAll); !policyDenied(err) {
					t.Fatalf("member delete collection = %v, want policy denial", err)
				}
				must(hub.DeleteAllOf(ctx, obj, client.InNamespace(resource.namespace)))
			})
		}
	}
}
