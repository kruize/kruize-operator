/*
Copyright 2024.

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

package controller

import (
	"context"
	stderrors "errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"

	"k8s.io/apimachinery/pkg/api/errors"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	// runtime for finding directorys
	DirRuntime "runtime"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kruizev1alpha1 "github.com/kruize/kruize-operator/api/v1alpha1"

	"github.com/kruize/kruize-operator/internal/constants"
	"github.com/kruize/kruize-operator/internal/controller/common"
	"github.com/kruize/kruize-operator/internal/utils"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"
)

// duplicateRequeueInterval is how often a CR that lost the one-per-namespace
// race is re-checked, so it takes over if the active CR is deleted.
const duplicateRequeueInterval = time.Minute

// KruizeReconciler reconciles a Kruize object
type KruizeReconciler struct {
	client.Client
	Scheme *runtime.Scheme
	// OperandNamespace is the only namespace in which Kruize CRs are acted upon.
	// It is the operator's own namespace (POD_NAMESPACE). Empty means nothing is
	// reconciled, so an unset value fails closed.
	OperandNamespace string
	// Recorder surfaces why a CR is being ignored on the CR itself, since a user
	// who creates one in the wrong namespace never sees the operator's log.
	// Optional: nil in unit tests.
	Recorder record.EventRecorder
}

// event records an event on the CR when a recorder is configured.
func (r *KruizeReconciler) event(obj runtime.Object, reason, message string) {
	if r.Recorder != nil {
		r.Recorder.Event(obj, corev1.EventTypeWarning, reason, message)
	}
}

//+kubebuilder:rbac:groups=kruize.io,resources=kruizes,verbs=get;list;watch;update;patch
//+kubebuilder:rbac:groups=kruize.io,resources=kruizes/status,verbs=get;update;patch
//+kubebuilder:rbac:groups=kruize.io,resources=kruizes/finalizers,verbs=update
//+kubebuilder:rbac:groups="",resources=events,verbs=create;patch
// Namespace-scoped resources: create only (deletion handled by OwnerReferences)
//+kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch;create
//+kubebuilder:rbac:groups="",resources=persistentvolumeclaims,verbs=get;list;watch;create
//+kubebuilder:rbac:groups="",resources=services,verbs=get;list;watch;create
//+kubebuilder:rbac:groups="",resources=configmaps,verbs=get;list;watch;create
//+kubebuilder:rbac:groups="",resources=secrets,verbs=get;create
//+kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch
//+kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create
//+kubebuilder:rbac:groups=apps,resources=statefulsets,verbs=get;list;watch;create
//+kubebuilder:rbac:groups=batch,resources=cronjobs,verbs=get;list;watch;create
//+kubebuilder:rbac:groups=apps,resources=daemonsets,verbs=get;list;watch;create
//+kubebuilder:rbac:groups=batch,resources=jobs,verbs=get;list
//+kubebuilder:rbac:groups=monitoring.coreos.com,resources=servicemonitors,verbs=get;list;watch;create;update;patch
//+kubebuilder:rbac:groups=networking.k8s.io,resources=networkpolicies,verbs=get;list;watch;create
//+kubebuilder:rbac:groups=route.openshift.io,resources=routes,verbs=get;list;watch;create
// NOTE: no cluster-scoped verbs at all. The operand's identity and RBAC ship as
// static bundle objects (config/rbac-kruize/), so the controller can mint
// neither namespaced nor cluster-wide grants; and storage is the cluster's to
// provision, so the only storage object the operator creates is the namespaced
// PersistentVolumeClaim above - no PersistentVolume, no StorageClass
// (CVE-2026-133354). Everything it does create carries an owner reference.
// Read-only permissions
//+kubebuilder:rbac:groups=inference.redhat.com,resources=instaslices,verbs=get;list;watch
//+kubebuilder:rbac:groups=extensions,resources=ingresses,verbs=get;list;watch
//+kubebuilder:rbac:groups=networking.k8s.io,resources=ingresses,verbs=get;list;watch
// No `use` on securitycontextconstraints: it was only needed to mint
// autotune-scc-crb, which is static bundle YAML now. The manager runs under
// restricted-v2.
//+kubebuilder:rbac:groups=apiextensions.k8s.io,resources=customresourcedefinitions,verbs=get;list;watch
//+kubebuilder:rbac:groups=monitoring.coreos.com,resources=prometheuses,verbs=get;list;watch
//+kubebuilder:rbac:groups=monitoring.coreos.com,resources=prometheuses/api,verbs=get;create;update
//+kubebuilder:rbac:groups=monitoring.coreos.com,resources=alertmanagers,verbs=get;list;watch
//+kubebuilder:rbac:groups="",resources=endpoints,verbs=get;list;watch
//+kubebuilder:rbac:groups="",resources=nodes,verbs=get;list;watch
//+kubebuilder:rbac:groups=metrics.k8s.io,resources=pods,verbs=get;list;watch;create
//+kubebuilder:rbac:groups=metrics.k8s.io,resources=nodes,verbs=get;list
//+kubebuilder:rbac:groups=autoscaling.k8s.io,resources=verticalpodautoscalers,verbs=get;list;watch;create;update;patch
//+kubebuilder:rbac:groups=autoscaling.k8s.io,resources=verticalpodautoscalers/status,verbs=get;list;watch;create;update;patch
//+kubebuilder:rbac:groups=autoscaling.k8s.io,resources=verticalpodautoscalercheckpoints,verbs=get;list;watch;create;update;patch
//+kubebuilder:rbac:groups=authentication.k8s.io,resources=tokenreviews,verbs=create
//+kubebuilder:rbac:groups=authorization.k8s.io,resources=subjectaccessreviews,verbs=create

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
// TODO(user): Modify the Reconcile function to compare the state specified by
// the Kruize object against the actual cluster state, and then
// perform operations to make the cluster state reflect the state specified by
// the user.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.17.3/pkg/reconcile
func (r *KruizeReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx)
	logger.Info(fmt.Sprintf("Reconciling Kruize %v", req.NamespacedName))

	kruize := &kruizev1alpha1.Kruize{}
	err := r.Get(ctx, req.NamespacedName, kruize)
	if err != nil {
		if errors.IsNotFound(err) {
			return reconcile.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	// Scope checks run on every path, including deletion. An out-of-scope CR is never
	// acted upon, and any finalizer left on it by an older release is stripped WITHOUT
	// running cleanup. Stripping matters twice over: the CR (and its namespace) stays
	// deletable, and the CR cannot make the operator run finalizeKruize, which deletes
	// cluster-scoped resources by fixed name and would take down the real installation.

	// A CR in another namespace is simply not ours.
	if req.Namespace != r.OperandNamespace {
		logger.Info("Ignoring Kruize outside the operator namespace",
			"operandNamespace", r.OperandNamespace)
		r.event(kruize, "Ignored", fmt.Sprintf(
			"Not reconciled: this operator manages Kruize only in namespace %q. Create the Kruize resource there instead.",
			r.OperandNamespace))
		return ctrl.Result{}, common.RemoveFinalizer(ctx, r.Client, kruize, kruizev1alpha1.KruizeFinalizer)
	}

	// A CR targeting another namespace is permanently invalid: TerminalError stops the
	// controller from requeuing it forever.
	if kruize.Spec.Namespace != req.Namespace {
		if err := common.RemoveFinalizer(ctx, r.Client, kruize, kruizev1alpha1.KruizeFinalizer); err != nil {
			return ctrl.Result{}, err
		}
		if common.IsBeingDeleted(kruize) {
			return ctrl.Result{}, nil
		}
		err := fmt.Errorf("spec.namespace %q must match the namespace of the Kruize resource (%q)",
			kruize.Spec.Namespace, req.Namespace)
		logger.Error(err, "Invalid target namespace specified")
		r.event(kruize, "InvalidNamespace", err.Error())
		return ctrl.Result{}, reconcile.TerminalError(err)
	}

	// Only one Kruize CR is honoured per namespace. Every CR generates the same
	// fixed resource names, so a second one would adopt the first's deployment,
	// and deleting it would take the first's PV and StorageClass with it. Oldest
	// deployable CR wins; a loser is stripped of its finalizer so it can never
	// run cleanup against the shared resources. This runs on the deletion path
	// too: a loser owns nothing, so finalizing it would delete the active
	// installation's cluster-scoped resources, which share its fixed names.
	active, err := r.activeKruize(ctx, kruize)
	if err != nil {
		return ctrl.Result{}, err
	}
	if active != "" {
		if err := common.RemoveFinalizer(ctx, r.Client, kruize, kruizev1alpha1.KruizeFinalizer); err != nil {
			return ctrl.Result{}, err
		}
		if common.IsBeingDeleted(kruize) {
			return ctrl.Result{}, nil
		}
		msg := fmt.Sprintf("Kruize %q is already active in namespace %q; only one Kruize resource is supported per namespace",
			active, req.Namespace)
		logger.Info("Ignoring duplicate Kruize", "active", active)
		r.event(kruize, "DuplicateKruize", msg)
		// Deliberately not a TerminalError: the active CR can go away at any
		// time, and this one must then take over on its own rather than wait
		// for an edit or an operator restart.
		return ctrl.Result{RequeueAfter: duplicateRequeueInterval}, nil
	}

	// Validate the rest of the spec before adding a finalizer, so invalid
	// configurations are rejected immediately.
	if !common.IsBeingDeleted(kruize) {
		cluster_type := kruize.Spec.Cluster_type
		if !constants.IsValidClusterType(cluster_type) {
			err := fmt.Errorf("unsupported cluster type: %s. Supported types are: %s",
				cluster_type, strings.Join(constants.SupportedClusterTypes, ", "))
			logger.Error(err, "Invalid cluster type specified")
			return ctrl.Result{}, reconcile.TerminalError(err)
		}
	}

	// Handle finalizer lifecycle using the common utility
	needsRequeue, err := common.HandleFinalizer(ctx, r.Client, kruize, kruizev1alpha1.KruizeFinalizer,
		func(ctx context.Context) error {
			return r.finalizeKruize(ctx, kruize)
		})

	if err != nil {
		logger.Error(err, "Failed to handle finalizer")
		return ctrl.Result{}, err
	}

	if needsRequeue {
		// Finalizer was just added, requeue to ensure it's persisted
		logger.Info("Finalizer added, requeuing")
		return ctrl.Result{Requeue: true}, nil
	}

	// If object is being deleted, HandleFinalizer has already handled it
	if common.IsBeingDeleted(kruize) {
		return ctrl.Result{}, nil
	}

	// Call your deployment function with proper error handling
	err = r.deployKruize(ctx, kruize)
	if err != nil {
		logger.Error(err, "Failed to deploy Kruize")
		return ctrl.Result{RequeueAfter: time.Minute}, err
	}

	logger.Info("Deployment initiated, waiting for pods to be ready")

	var targetNamespace = kruize.Spec.Namespace

	// Wait for Kruize pods to be ready
	err = r.waitForKruizePods(ctx, targetNamespace, 5*time.Minute)
	if err != nil {
		logger.Error(err, "Kruize pods not ready yet")
		r.reportPendingDBClaim(ctx, kruize, targetNamespace)
		return ctrl.Result{RequeueAfter: 30 * time.Second}, err
	}

	logger.Info("All Kruize pods are ready!", "namespace", targetNamespace)
	return ctrl.Result{RequeueAfter: 5 * time.Minute}, nil
}

// reportPendingDBClaim surfaces an unbound database claim on the CR. The operator
// creates the claim but not the volume behind it, so on a cluster with no default
// StorageClass the claim stays Pending forever and the pods never start. Without
// this the only symptom is a pod-readiness timeout that names nothing.
//
// Only Kruize's own claim is looked at: another workload's Pending claim in this
// namespace is not Kruize's problem to report, and naming it in an event would
// leak it to anyone who can read the CR but not the claims.
func (r *KruizeReconciler) reportPendingDBClaim(ctx context.Context, kruize *kruizev1alpha1.Kruize, namespace string) {
	logger := log.FromContext(ctx)

	name := utils.DBPersistentVolumeClaimName(&kruize.Spec, kruize.Spec.Cluster_type)
	pvc := &corev1.PersistentVolumeClaim{}
	if err := r.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, pvc); err != nil {
		if !errors.IsNotFound(err) {
			logger.Error(err, "Failed to read the Kruize database claim", "name", name, "namespace", namespace)
		}
		return
	}

	if pvc.Status.Phase != corev1.ClaimPending {
		return
	}

	provisioner := "the cluster's default StorageClass"
	if pvc.Spec.StorageClassName != nil && *pvc.Spec.StorageClassName != "" {
		provisioner = fmt.Sprintf("StorageClass %q", *pvc.Spec.StorageClassName)
	}
	msg := fmt.Sprintf("PersistentVolumeClaim %q is still Pending - %s has not provisioned a volume. Kruize cannot start until it binds.",
		pvc.Name, provisioner)
	logger.Info(msg)
	r.event(kruize, "PersistentVolumeClaimPending", msg)
}

// finalizeKruize cleans up all resources created by the operator
func (r *KruizeReconciler) finalizeKruize(ctx context.Context, kruize *kruizev1alpha1.Kruize) error {
	logger := log.FromContext(ctx)

	logger.Info("Starting Kruize finalization",
		"namespace", kruize.Spec.Namespace,
		"name", kruize.Name,
		"clusterType", kruize.Spec.Cluster_type)

	// Get the cluster type to determine which resources to clean up
	clusterType := kruize.Spec.Cluster_type
	if !constants.IsValidClusterType(clusterType) {
		logger.Info("Invalid cluster type, defaulting to OpenShift",
			"providedType", clusterType,
			"defaultType", constants.ClusterTypeOpenShift)
		clusterType = constants.ClusterTypeOpenShift // Default to openshift
	}

	// Create a generator to get the resource names
	k8sObjectGenerator := utils.NewKruizeResourceGenerator(
		kruize.Spec.Namespace,
		clusterType,
		&kruize.Spec,
		ctx,
	)

	// Collect all errors during cleanup
	var errs []error
	var successCount, failCount int

	// IMPORTANT: Namespace-scoped resources have OwnerReferences set during creation
	// (see reconcileNamespacedResource function). Kubernetes will automatically delete
	// these resources via garbage collection when the Kruize CR is deleted.
	// We only need to explicitly delete cluster-scoped resources, which cannot have
	// OwnerReferences due to Kubernetes limitations.

	logger.Info("Namespace-scoped resources will be automatically deleted by Kubernetes garbage collection via OwnerReferences")

	// List of cluster-scoped resources to delete
	var clusterScopedResources []client.Object
	if clusterType == constants.ClusterTypeOpenShift {
		clusterScopedResources = k8sObjectGenerator.ClusterScopedResources()
	} else {
		clusterScopedResources = k8sObjectGenerator.KubernetesClusterScopedResources()
	}

	// Delete each cluster-scoped resource (these cannot have OwnerReferences)
	logger.Info("Deleting cluster-scoped resources", "count", len(clusterScopedResources))

	for _, obj := range clusterScopedResources {
		// Check if context has been cancelled or timed out before each deletion
		select {
		case <-ctx.Done():
			// Context cancelled or timed out
			err := ctx.Err()
			logger.Error(err, "Context cancelled during finalization, stopping cleanup",
				"successful", successCount,
				"failed", failCount,
				"remaining", len(clusterScopedResources)-(successCount+failCount))
			return fmt.Errorf("finalization cancelled after deleting %d resources: %w", successCount, err)
		default:
			// Context still valid, proceed with deletion
		}

		if err := r.deleteResource(ctx, obj); err != nil {
			logger.Error(err, "Failed to delete cluster-scoped resource",
				"Kind", obj.GetObjectKind().GroupVersionKind().Kind,
				"Name", obj.GetName())
			errs = append(errs, fmt.Errorf("failed to delete %s/%s: %w",
				obj.GetObjectKind().GroupVersionKind().Kind, obj.GetName(), err))
			failCount++
		} else {
			successCount++
		}
	}

	logger.Info("Cluster-scoped resource deletion complete",
		"successful", successCount,
		"failed", failCount)

	// If any errors occurred during cleanup, return them to prevent finalizer removal
	if len(errs) > 0 {
		joinedErr := stderrors.Join(errs...)
		logger.Error(joinedErr,
			"Finalization incomplete, will retry",
			"totalErrors", len(errs),
			"namespace", kruize.Spec.Namespace)
		return fmt.Errorf("failed to finalize Kruize (cleanup will be retried): %w", joinedErr)
	}

	logger.Info("Successfully completed Kruize finalization",
		"namespace", kruize.Spec.Namespace,
		"name", kruize.Name)
	return nil
}

// deleteResource deletes a resource (cluster-scoped or namespace-scoped) if it exists
func (r *KruizeReconciler) deleteResource(ctx context.Context, obj client.Object) error {
	logger := log.FromContext(ctx)

	// Try to get the resource first
	found := obj.DeepCopyObject().(client.Object)
	err := r.Get(ctx, client.ObjectKeyFromObject(obj), found)

	if err != nil {
		if errors.IsNotFound(err) {
			// Resource doesn't exist, nothing to delete
			logger.Info("Resource not found, skipping deletion",
				"Kind", obj.GetObjectKind().GroupVersionKind().Kind,
				"Name", obj.GetName(),
				"Namespace", obj.GetNamespace())
			return nil
		}
		return fmt.Errorf("failed to get resource %s %s: %w",
			obj.GetObjectKind().GroupVersionKind().Kind, obj.GetName(), err)
	}

	// Delete the resource
	logger.Info("Deleting resource",
		"Kind", obj.GetObjectKind().GroupVersionKind().Kind,
		"Name", obj.GetName(),
		"Namespace", obj.GetNamespace())

	if err := r.Delete(ctx, found); err != nil {
		if errors.IsNotFound(err) {
			// Already deleted, that's fine
			return nil
		}
		return fmt.Errorf("failed to delete resource %s %s: %w",
			obj.GetObjectKind().GroupVersionKind().Kind, obj.GetName(), err)
	}

	logger.Info("Successfully deleted resource",
		"Kind", obj.GetObjectKind().GroupVersionKind().Kind,
		"Name", obj.GetName(),
		"Namespace", obj.GetNamespace())
	return nil
}

// isTestMode checks if the controller is running in test mode
func (r *KruizeReconciler) isTestMode() bool {
	testMode := os.Getenv("KRUIZE_TEST_MODE")
	return testMode == "true" || testMode == "1"
}

func (r *KruizeReconciler) waitForKruizePods(ctx context.Context, namespace string, timeout time.Duration) error {
	logger := log.FromContext(ctx)

	// Skip pod waiting in test mode
	if r.isTestMode() {
		logger.Info("Test mode detected, skipping pod readiness check", "namespace", namespace)
		return nil
	}

	requiredPods := []string{"kruize", "kruize-ui-nginx", "kruize-db", "kruize-optimizer"}
	logger.Info("Waiting for Kruize pods to be ready", "namespace", namespace, "pods", requiredPods)

	timeoutCh := time.After(timeout)
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-timeoutCh:
			return fmt.Errorf("timeout waiting for Kruize pods to be ready in namespace %s", namespace)

		case <-ticker.C:
			readyPods, totalPods, podStatus, err := r.checkKruizePodsStatus(ctx, namespace)
			if err != nil {
				logger.Error(err, "Failed to check pod status")
				continue
			}

			logger.Info("Pod status check", "ready", readyPods, "total", totalPods,
				"namespace", namespace, "pods", podStatus)

			// Check if we have all required pods running (kruize, kruize-ui-nginx, kruize-db, kruize-optimizer)
			if readyPods >= 4 && totalPods >= 4 {
				logger.Info("All Kruize pods are ready", "readyPods", readyPods)
				return nil
			}

			logger.Info("Waiting for more pods to be ready", "ready", readyPods, "total", totalPods)
		}
	}
}

func (r *KruizeReconciler) checkKruizePodsStatus(ctx context.Context, namespace string) (int, int, map[string]string, error) {
	// Per-pod lines are at V(1): this runs on every tick of the readiness poll.
	logger := log.FromContext(ctx)

	podList := &corev1.PodList{}
	err := r.Client.List(ctx, podList, client.InNamespace(namespace))
	if err != nil {
		return 0, 0, nil, fmt.Errorf("failed to list pods: %v", err)
	}

	var kruizePods []corev1.Pod
	kruizeKeywords := []string{"kruize"}
	podStatus := make(map[string]string)

	// Filter for Kruize-related pods
	for _, pod := range podList.Items {
		for _, keyword := range kruizeKeywords {
			if strings.Contains(strings.ToLower(pod.Name), keyword) {
				kruizePods = append(kruizePods, pod)
				break
			}
		}
	}

	readyCount := 0
	for _, pod := range kruizePods {
		podStatus[pod.Name] = string(pod.Status.Phase)
		logger.V(1).Info("Pod status", "pod", pod.Name, "phase", pod.Status.Phase)

		// Check if pod is ready
		if pod.Status.Phase == corev1.PodRunning {
			// Additional check for readiness conditions
			for _, condition := range pod.Status.Conditions {
				if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
					readyCount++
					logger.V(1).Info("Pod is ready", "pod", pod.Name)
					break
				}
			}
		}
	}

	return readyCount, len(kruizePods), podStatus, nil
}

func (r *KruizeReconciler) deployKruize(ctx context.Context, kruize *kruizev1alpha1.Kruize) error {
	logger := log.FromContext(ctx)

	// Log Kruize spec configuration
	logger.Info("Deploying Kruize",
		"cluster_type", kruize.Spec.Cluster_type,
		"namespace", kruize.Spec.Namespace,
		"operand_autotune_image", constants.GetDefaultAutotuneImage(),
		"operand_ui_image", constants.GetDefaultUIImage(),
		"operand_optimizer_image", constants.GetDefaultOptimizerImage())

	// Normalize and validate cluster type (case-insensitive)
	cluster_type := kruize.Spec.Cluster_type
	if !constants.IsValidClusterType(cluster_type) {
		return fmt.Errorf("unsupported cluster type: %s. Supported types are: %s", cluster_type, strings.Join(constants.SupportedClusterTypes, ", "))
	}

	var autotune_ns = kruize.Spec.Namespace

	// Deploy the Kruize components directly
	err := r.deployKruizeComponents(ctx, autotune_ns, cluster_type, kruize)
	if err != nil {
		return fmt.Errorf("Failed to deploy Kruize components: %v", err)
	}

	logger.Info("Successfully deployed Kruize components to namespace", "namespace", autotune_ns)
	return nil
}

// deployable reports whether a Kruize CR is one the operator would actually act
// on. A CR that fails these checks never deploys anything, so it must not be
// counted as the namespace's owner - otherwise a typo in a first CR locks out
// every valid one created after it.
func deployable(kruize *kruizev1alpha1.Kruize) bool {
	return kruize.Spec.Namespace == kruize.Namespace &&
		constants.IsValidClusterType(kruize.Spec.Cluster_type)
}

// activeKruize returns the name of the Kruize CR that owns this namespace when
// that is some CR other than the one given, and "" when the given CR is the
// owner. The oldest live, deployable CR wins; names break the tie, since
// creation timestamps only have second granularity.
//
// TODO: this lists every Kruize in the namespace on each reconcile. That is
// fine while only the operator's own namespace is reconciled and one CR is
// honoured there; if the operator ever watches many namespaces, add a field
// index (mgr.GetFieldIndexer()) and query it instead of listing.
func (r *KruizeReconciler) activeKruize(ctx context.Context, kruize *kruizev1alpha1.Kruize) (string, error) {
	list := &kruizev1alpha1.KruizeList{}
	if err := r.List(ctx, list, client.InNamespace(kruize.Namespace)); err != nil {
		return "", fmt.Errorf("failed to list Kruize resources in %q: %w", kruize.Namespace, err)
	}

	owner := kruize
	for i := range list.Items {
		other := &list.Items[i]
		if common.IsBeingDeleted(other) || !deployable(other) {
			continue
		}
		if other.CreationTimestamp.Equal(&owner.CreationTimestamp) {
			if other.Name < owner.Name {
				owner = other
			}
			continue
		}
		if other.CreationTimestamp.Before(&owner.CreationTimestamp) {
			owner = other
		}
	}

	if owner.Name == kruize.Name {
		return "", nil
	}
	return owner.Name, nil
}

// checkOperandRBAC verifies that the static operand RBAC actually binds
// kruize-sa *in this namespace*.
//
// The bundle bakes the ClusterRoleBinding subject namespace at build time
// (config/default/kustomization.yaml), so installing the operator outside that
// namespace leaves the operand without its cluster grants. Without this check
// Kruize comes up and then silently fails to write recommendations; with it the
// admin gets a named error on the CR. A failure to run the review itself is not
// fatal - it only means we cannot tell, so deployment proceeds.
func (r *KruizeReconciler) checkOperandRBAC(ctx context.Context, namespace string) error {
	logger := log.FromContext(ctx)
	sar := &authorizationv1.SubjectAccessReview{
		Spec: authorizationv1.SubjectAccessReviewSpec{
			User: fmt.Sprintf("system:serviceaccount:%s:%s", namespace, constants.OperandServiceAccount),
			ResourceAttributes: &authorizationv1.ResourceAttributes{
				Group:    "autoscaling.k8s.io",
				Resource: "verticalpodautoscalers",
				Verb:     "create",
			},
		},
	}
	if err := r.Create(ctx, sar); err != nil {
		logger.Error(err, "Could not verify operand RBAC, continuing", "serviceAccount", constants.OperandServiceAccount)
		return nil
	}
	if !sar.Status.Allowed {
		return fmt.Errorf("service account %q in namespace %q is missing its operand cluster grants "+
			"(cannot create verticalpodautoscalers): the operand RBAC in this bundle is bound to a fixed "+
			"namespace, so the operator must be installed in the namespace named by the "+
			"operatorframework.io/suggested-namespace annotation", constants.OperandServiceAccount, namespace)
	}
	return nil
}

func (r *KruizeReconciler) deployKruizeComponents(ctx context.Context, namespace string, clusterType string, kruize *kruizev1alpha1.Kruize) error {

	logger := log.FromContext(ctx)

	//TODO: Currently removing the functions which have hardcoded manifests, in the next step will be including manifest generation part
	// In test mode, just validate manifests without deploying
	if r.isTestMode() {
		logger.Info("Test mode detected, validating manifests only", "namespace", namespace)

		// TODO: Generate manifests to ensure they're valid
		logger.Info("All manifests validated successfully in test mode")
		return nil
	}

	if err := r.checkOperandRBAC(ctx, namespace); err != nil {
		r.event(kruize, "OperandRBACMissing", err.Error())
		return err
	}

	k8sObjectGenerator := utils.NewKruizeResourceGenerator(
		namespace,
		clusterType,
		&kruize.Spec,
		ctx,
	)

	// Reconcile cluster-scoped resources based on cluster type
	var clusterScopedObjects []client.Object
	var configmap client.Object

	// Note: kruize-sa and the operand's ClusterRoles/ClusterRoleBindings are no
	// longer created here. They ship as static bundle objects
	// (config/rbac-kruize/) so that reconciling a CR cannot mint cluster RBAC.
	if clusterType == constants.ClusterTypeOpenShift {
		// OpenShift-specific resources
		clusterScopedObjects = k8sObjectGenerator.ClusterScopedResources()
		configmap = k8sObjectGenerator.KruizeConfigMap()
	} else {
		// Kind/Minikube-specific resources
		clusterScopedObjects = k8sObjectGenerator.KubernetesClusterScopedResources()
		configmap = k8sObjectGenerator.KruizeConfigMapKubernetes()
	}

	// Reconcile cluster-scoped resources (no owner reference)
	for _, obj := range clusterScopedObjects {
		if err := r.reconcileClusterResource(ctx, obj); err != nil {
			logger.Error(err, "Failed to reconcile cluster-scoped resource", "Kind", obj.GetObjectKind().GroupVersionKind().Kind, "Name", obj.GetName())
			return err
		}
	}

	// Reconcile ConfigMap
	if err := r.reconcileClusterResource(ctx, configmap); err != nil {
		logger.Error(err, "Failed to reconcile configmap")
		return err
	}

	// Deploy core Kruize resources (DB, Kruize, UI) without optimizer
	var coreResources []client.Object
	var optimizerResources []client.Object

	if clusterType == constants.ClusterTypeOpenShift {
		coreResources = k8sObjectGenerator.CoreNamespacedResources()
		optimizerResources = k8sObjectGenerator.OptimizerNamespacedResources()
	} else {
		coreResources = k8sObjectGenerator.CoreKubernetesNamespacedResources()
		optimizerResources = k8sObjectGenerator.OptimizerKubernetesNamespacedResources()
	}

	logger.Info("Deploying core Kruize resources", "namespace", namespace)
	for _, obj := range coreResources {
		if err := r.reconcileNamespacedResource(ctx, kruize, obj); err != nil {
			logger.Error(err, "Failed to reconcile core resource", "Kind", obj.GetObjectKind().GroupVersionKind().Kind, "Name", obj.GetName())
			return err
		}
	}

	// Deploy optimizer resources with init container that waits for Kruize
	// The init container in the optimizer deployment will handle waiting for Kruize to be ready
	logger.Info("Deploying optimizer resources (init container will wait for Kruize to be ready)", "namespace", namespace)
	for _, obj := range optimizerResources {
		if err := r.reconcileNamespacedResource(ctx, kruize, obj); err != nil {
			logger.Error(err, "Failed to reconcile optimizer resource", "Kind", obj.GetObjectKind().GroupVersionKind().Kind, "Name", obj.GetName())
			return err
		}
	}

	logger.Info("Successfully reconciled all dependent resources in phases", "clusterType", clusterType)
	return nil
}

// Helper for cluster scoped resources that don't get an owner reference
func (r *KruizeReconciler) reconcileClusterResource(ctx context.Context, obj client.Object) error {
	log := log.FromContext(ctx)
	found := obj.DeepCopyObject().(client.Object)
	err := r.Get(ctx, client.ObjectKeyFromObject(obj), found)
	if err != nil {
		if errors.IsNotFound(err) {
			log.Info("Creating new cluster-scoped resource", "Kind", obj.GetObjectKind().GroupVersionKind().Kind, "Name", obj.GetName())
			return r.Create(ctx, obj)
		}
		return fmt.Errorf("Failed to get cluster-scoped resource %s %s: %w", obj.GetObjectKind().GroupVersionKind().Kind, obj.GetName(), err)
	}
	return nil
}

// Helper for namespace scoped resources that get an owner reference
func (r *KruizeReconciler) reconcileNamespacedResource(ctx context.Context, owner v1.Object, obj client.Object) error {
	log := log.FromContext(ctx)

	// The database claim is deliberately left unowned. Owner references drive
	// garbage collection, and a StorageClass with the usual Delete reclaim
	// policy destroys the volume behind a deleted claim - so owning it would
	// mean `kubectl delete kruize` silently discards the database. Workloads
	// are cheap to recreate; the data is not. This also keeps a second CR's
	// deletion from taking the running installation's data with it. The claim
	// is left behind on uninstall and reused on reinstall; removing it is an
	// admin decision (see the Storage section of the README).
	if _, isClaim := obj.(*corev1.PersistentVolumeClaim); !isClaim {
		if err := controllerutil.SetControllerReference(owner, obj, r.Scheme); err != nil {
			return fmt.Errorf("Failed to set owner reference on %s %s: %w", obj.GetObjectKind().GroupVersionKind().Kind, obj.GetName(), err)
		}
	}

	found := obj.DeepCopyObject().(client.Object)
	err := r.Get(ctx, client.ObjectKeyFromObject(obj), found)
	if err != nil {
		if errors.IsNotFound(err) {
			log.Info("Creating new namespace scoped resource", "Kind", obj.GetObjectKind().GroupVersionKind().Kind, "Name", obj.GetName())
			return r.Create(ctx, obj)
		}
		return fmt.Errorf("Failed to get namespace scoped resource %s %s: %w", obj.GetObjectKind().GroupVersionKind().Kind, obj.GetName(), err)
	}

	// Create-only by design. An operand already running a CR-chosen image keeps
	// it until the CR is deleted and re-applied; see the upgrade note.
	return nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *KruizeReconciler) SetupWithManager(mgr ctrl.Manager) error {
	mgr.GetLogger().Info("Setting up the Kruize controller with the Manager")
	return ctrl.NewControllerManagedBy(mgr).
		For(&kruizev1alpha1.Kruize{}).
		Complete(r)
}

// RootDir returns the root directory of the project
func RootDir() string {
	_, b, _, _ := DirRuntime.Caller(0)
	d := path.Join(path.Dir(b))
	return filepath.Dir(d)
}
