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
	"slices"

	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/klog/v2"
	runtime "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kfclusterv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/cluster/v1alpha1"
	kfplacementv1alpha1 "github.com/kubefleet-dev/kubefleet/apis/kubefleet.dev/placement/v1alpha1"
	kferrors "github.com/kubefleet-dev/kubefleet/pkg/utils/errors"
)

// resolveClass returns the ClusterProviderClass the policy's cluster claims go to: the class the
// policy names, else the fleet's single default class. When there is none, the second value says
// why, in the words the Scheduled condition reports; a policy without a class issues no claims
// but is otherwise scheduled as usual (the FEP's "no cluster requests if proper support is
// unavailable").
func (r *Reconciler) resolveClass(ctx context.Context, policy kfplacementv1alpha1.PlacementPolicyAccessor) (*kfclusterv1alpha1.ClusterProviderClass, string, error) {
	if name := policy.GetSpec().ClusterProviderClassName; name != nil {
		class := &kfclusterv1alpha1.ClusterProviderClass{}
		if err := r.Get(ctx, client.ObjectKey{Name: *name}, class); err != nil {
			if errors.IsNotFound(err) {
				return nil, fmt.Sprintf("no new cluster claims are issued: the cluster provider class %q does not exist", *name), nil
			}
			return nil, "", err
		}
		if !class.DeletionTimestamp.IsZero() {
			return nil, fmt.Sprintf("no new cluster claims are issued: the cluster provider class %q is being deleted", *name), nil
		}
		return class, "", nil
	}

	classes := &kfclusterv1alpha1.ClusterProviderClassList{}
	if err := r.List(ctx, classes); err != nil {
		return nil, "", err
	}
	var defaults []*kfclusterv1alpha1.ClusterProviderClass
	for i := range classes.Items {
		// A default on its way out does not stand in the way of its replacement.
		if classes.Items[i].DeletionTimestamp.IsZero() && classes.Items[i].Annotations[kfclusterv1alpha1.IsDefaultClusterProviderClassAnnotation] == "true" {
			defaults = append(defaults, &classes.Items[i])
		}
	}
	switch len(defaults) {
	case 1:
		return defaults[0], "", nil
	case 0:
		return nil, "no new cluster claims are issued: the policy names no cluster provider class and the fleet has no default class", nil
	default:
		names := make([]string, 0, len(defaults))
		for _, class := range defaults {
			names = append(names, class.Name)
		}
		slices.Sort(names)
		return nil, fmt.Sprintf("no new cluster claims are issued: the policy names no cluster provider class and more than one class is marked as the default (%v)", names), nil
	}
}

// protectClass puts the in-use finalizer on a class; it must land before a claim of the class is
// created, so that no provider can hold a claim of an unprotected class. A class that is being
// deleted takes no new finalizer, and is left alone.
//
// The class comes from the cache, which can lag: right after a claim is issued it still shows the
// class without the finalizer this controller just put on. A write that conflicts is therefore
// judged again against the API server's copy, once, rather than failing the round.
func (r *Reconciler) protectClass(ctx context.Context, class *kfclusterv1alpha1.ClusterProviderClass) error {
	if class == nil || !class.DeletionTimestamp.IsZero() || !controllerutil.AddFinalizer(class, kfclusterv1alpha1.ClusterProviderClassInUseFinalizer) {
		return nil
	}
	err := r.Update(ctx, class)
	if errors.IsConflict(err) {
		// A copy that turns out to be on its way out keeps the conflict: no claim may be issued
		// for a class that could not be protected, and the next round sees the deletion.
		fresh := &kfclusterv1alpha1.ClusterProviderClass{}
		if getErr := r.uncachedReader.Get(ctx, client.ObjectKeyFromObject(class), fresh); getErr != nil {
			err = getErr
		} else if fresh.DeletionTimestamp.IsZero() {
			err = nil
			if controllerutil.AddFinalizer(fresh, kfclusterv1alpha1.ClusterProviderClassInUseFinalizer) {
				err = r.Update(ctx, fresh)
			}
		}
	}
	if err != nil {
		return kferrors.NewAPIServerError(err, "failed to add the in-use finalizer to the cluster provider class", false, "clusterProviderClass", klog.KObj(class))
	}
	return nil
}

// protectClassOf protects the class of a claim the policy keeps. A class deleted while no provider
// held its claims goes at once, and one created again under the name starts unprotected: the
// claims that were kept protect it here, before a provider can take one of them. When the policy
// resolves to no class right now -- the fleet has no default, or two -- the claim still names the
// class it was issued for, and a provider of that class can still take it.
func (r *Reconciler) protectClassOf(ctx context.Context, claim *kfclusterv1alpha1.ClusterClaim, resolved *kfclusterv1alpha1.ClusterProviderClass) error {
	class := resolved
	if class == nil && claim.Spec.ClusterProviderClassName != "" {
		class = &kfclusterv1alpha1.ClusterProviderClass{}
		if err := r.Get(ctx, client.ObjectKey{Name: claim.Spec.ClusterProviderClassName}, class); err != nil {
			if errors.IsNotFound(err) {
				return nil
			}
			return kferrors.NewAPIServerError(err, "failed to get the cluster provider class of a cluster claim", true, "clusterClaim", klog.KObj(claim))
		}
	}
	return r.protectClass(ctx, class)
}

// releaseClass lets a deleted class go once no provider holds a claim of it. Claims no provider
// has accepted do not keep it: they need nothing cleaned up. The claims are read from the API
// server, since a cache that lags an acceptance would let the class go under the provider. (A
// provider whose own cache lags the deletion can still accept a claim right after this read; that
// claim then waits for the class to be recreated, as any claim of a missing class does.)
func (r *Reconciler) releaseClass(ctx context.Context, req runtime.Request) (runtime.Result, error) {
	class := &kfclusterv1alpha1.ClusterProviderClass{}
	if err := r.Get(ctx, req.NamespacedName, class); err != nil {
		if errors.IsNotFound(err) {
			return runtime.Result{}, nil
		}
		klog.ErrorS(err, "Failed to get the cluster provider class", "clusterProviderClass", req.Name)
		return runtime.Result{}, kferrors.NewAPIServerError(err, "failed to get the cluster provider class", true, "clusterProviderClass", req.Name)
	}
	if class.DeletionTimestamp.IsZero() || !controllerutil.ContainsFinalizer(class, kfclusterv1alpha1.ClusterProviderClassInUseFinalizer) {
		return runtime.Result{}, nil
	}
	claims := &kfclusterv1alpha1.ClusterClaimList{}
	if err := r.uncachedReader.List(ctx, claims); err != nil {
		klog.ErrorS(err, "Failed to list the cluster claims of the fleet", "clusterProviderClass", klog.KObj(class))
		return runtime.Result{}, kferrors.NewAPIServerError(err, "failed to list the cluster claims of the fleet", false, "clusterProviderClass", klog.KObj(class))
	}
	for i := range claims.Items {
		claim := &claims.Items[i]
		if claim.Spec.ClusterProviderClassName == class.Name && controllerutil.ContainsFinalizer(claim, kfclusterv1alpha1.FulfillerFinalizer) {
			klog.V(2).InfoS("Keeping a deleted cluster provider class while a provider holds a claim of it", "clusterProviderClass", klog.KObj(class), "clusterClaim", klog.KObj(claim))
			// The claim watch re-queues the class when the provider releases the claim.
			return runtime.Result{}, nil
		}
	}
	controllerutil.RemoveFinalizer(class, kfclusterv1alpha1.ClusterProviderClassInUseFinalizer)
	if err := r.Update(ctx, class); client.IgnoreNotFound(err) != nil {
		klog.ErrorS(err, "Failed to release the cluster provider class", "clusterProviderClass", klog.KObj(class))
		return runtime.Result{}, kferrors.NewAPIServerError(err, "failed to release the cluster provider class", false, "clusterProviderClass", klog.KObj(class))
	}
	return runtime.Result{}, nil
}

// SetupWithManagerForClusterProviderClass registers the controller that releases deleted classes.
// It must run wherever the placement policy controllers do, since they put the finalizer on.
func (r *Reconciler) SetupWithManagerForClusterProviderClass(mgr runtime.Manager) error {
	return runtime.NewControllerManagedBy(mgr).
		Named("cluster-provider-class-controller").
		For(&kfclusterv1alpha1.ClusterProviderClass{}).
		Watches(&kfclusterv1alpha1.ClusterClaim{}, handler.EnqueueRequestsFromMapFunc(mapClaimToClass)).
		Complete(reconcile.Func(r.releaseClass))
}

// mapClaimToClass resolves a cluster claim to the class it was issued for.
func mapClaimToClass(_ context.Context, obj client.Object) []reconcile.Request {
	claim, ok := obj.(*kfclusterv1alpha1.ClusterClaim)
	if !ok || claim.Spec.ClusterProviderClassName == "" {
		return nil
	}
	return []reconcile.Request{{NamespacedName: client.ObjectKey{Name: claim.Spec.ClusterProviderClassName}}}
}
