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

// Command bugbash-fulfiller runs the reference cluster provider through the fulfiller framework
// against a hub, the way test/e2e/placement_policy_claim_fulfillment_test.go does in-process.
// Bug-bash scaffolding only; not part of the stack.
package main

import (
	"flag"
	"os"
	"time"

	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	clusterv1beta1 "github.com/kubefleet-dev/kubefleet/apis/cluster/v1beta1"
	kfclusterv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/cluster/v1alpha1"
	kfplacementv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/placement/v1alpha1"
	"github.com/kubefleet-dev/kubefleet/pkg/v1/fulfiller"
	"github.com/kubefleet-dev/kubefleet/pkg/v1/fulfiller/reference"
)

func main() {
	name := flag.String("provisioner-name", reference.ProvisionerName, "spec.provisionerName this fulfiller serves")
	behaviour := flag.String("behaviour", string(reference.Fulfill), "Fulfill|FailTransient|FailPermanent|NeverJoin")
	poll := flag.Duration("poll-interval", 2*time.Second, "framework poll interval")
	klog.InitFlags(nil)
	flag.Parse()
	ctrl.SetLogger(klog.Background())

	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{clientgoscheme.AddToScheme, clusterv1beta1.AddToScheme, kfplacementv1alpha1.AddToScheme, kfclusterv1alpha1.AddToScheme} {
		if err := add(scheme); err != nil {
			klog.ErrorS(err, "scheme")
			os.Exit(1)
		}
	}
	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{Scheme: scheme, Metrics: metricsserver.Options{BindAddress: "0"}})
	if err != nil {
		klog.ErrorS(err, "manager")
		os.Exit(1)
	}
	provider := reference.New(mgr.GetClient(), reference.Options{
		Behaviour:         reference.Behaviour(*behaviour),
		SimulateJoin:      true,
		JoinTarget:        reference.JoinInternalMemberCluster,
		HeartbeatInterval: 15 * time.Second,
		HubReader:         mgr.GetAPIReader(),
	})
	if err := mgr.Add(provider); err != nil {
		klog.ErrorS(err, "add provider")
		os.Exit(1)
	}
	if err := fulfiller.New(mgr.GetClient(), fulfiller.Options{
		ProvisionerName: *name,
		Provisioner:     provider,
		APIReader:       mgr.GetAPIReader(),
		PollInterval:    *poll,
		Recorder:        mgr.GetEventRecorder("bugbash-fulfiller"),
	}).SetupWithManager(mgr); err != nil {
		klog.ErrorS(err, "setup")
		os.Exit(1)
	}
	klog.InfoS("Starting", "provisionerName", *name, "behaviour", *behaviour)
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		klog.ErrorS(err, "run")
		os.Exit(1)
	}
}
