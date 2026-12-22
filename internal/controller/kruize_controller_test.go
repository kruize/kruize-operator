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

	"os"
	"time"
	"fmt"

	"crypto/tls"
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kruizev1alpha1 "github.com/kruize/kruize-operator/api/v1alpha1"
	"github.com/kruize/kruize-operator/internal/constants"
	"github.com/kruize/kruize-operator/internal/controller/common"
	"github.com/kruize/kruize-operator/internal/utils"
)

// getTestContext returns a context for use in tests
func getTestContext() context.Context {
	return context.Background()
}

// Helper functions to create test specs with custom resource configurations

// createKruizeAppConfig creates a KruizeAppConfig with the given resource values
func createKruizeAppConfig(cpuRequest, cpuLimit, memoryRequest, memoryLimit string) *kruizev1alpha1.KruizeAppConfig {
	config := &kruizev1alpha1.KruizeAppConfig{
		Resources: &kruizev1alpha1.KubernetesResourceRequirements{},
	}
	
	if cpuRequest != "" || memoryRequest != "" {
		config.Resources.Requests = &kruizev1alpha1.ResourceList{}
		if cpuRequest != "" {
			config.Resources.Requests.CPU = cpuRequest
		}
		if memoryRequest != "" {
			config.Resources.Requests.Memory = memoryRequest
		}
	}
	
	if cpuLimit != "" || memoryLimit != "" {
		config.Resources.Limits = &kruizev1alpha1.ResourceList{}
		if cpuLimit != "" {
			config.Resources.Limits.CPU = cpuLimit
		}
		if memoryLimit != "" {
			config.Resources.Limits.Memory = memoryLimit
		}
	}
	
	return config
}

// createKruizeDBConfig creates a KruizeDBConfig with the given resource values
func createKruizeDBConfig(cpuRequest, cpuLimit, memoryRequest, memoryLimit string) *kruizev1alpha1.KruizeDBConfig {
	config := &kruizev1alpha1.KruizeDBConfig{
		Resources: &kruizev1alpha1.KubernetesResourceRequirements{},
	}
	
	if cpuRequest != "" || memoryRequest != "" {
		config.Resources.Requests = &kruizev1alpha1.ResourceList{}
		if cpuRequest != "" {
			config.Resources.Requests.CPU = cpuRequest
		}
		if memoryRequest != "" {
			config.Resources.Requests.Memory = memoryRequest
		}
	}
	
	if cpuLimit != "" || memoryLimit != "" {
		config.Resources.Limits = &kruizev1alpha1.ResourceList{}
		if cpuLimit != "" {
			config.Resources.Limits.CPU = cpuLimit
		}
		if memoryLimit != "" {
			config.Resources.Limits.Memory = memoryLimit
		}
	}
	
	return config
}

// findTypedResource is a helper function to find a specific resource by type, name, and optionally by label
func findTypedResource[T client.Object](resources []client.Object, name string, labelKey string, labelValue string) T {
	var zero T
	for _, resource := range resources {
		if typed, ok := resource.(T); ok {
			if typed.GetName() == name {
				// If no label key is provided, match by name only
				if labelKey == "" {
					return typed
				}
				// Otherwise, match by both name and label
				if labels := typed.GetLabels(); labels != nil && labels[labelKey] == labelValue {
					return typed
				}
			}
		}
	}
	return zero
}

// expectNoResourcesOwnedBy asserts that the given Kruize CR produced no Deployments
// or Services in the namespace. Namespaced resources the operator creates carry an
// owner reference back to the CR, so matching on that is what distinguishes "this CR
// deployed nothing" from "the namespace happens to be empty".
func expectNoResourcesOwnedBy(ctx context.Context, owner *kruizev1alpha1.Kruize, namespace string) {
	ownedBy := func(refs []metav1.OwnerReference) bool {
		for _, ref := range refs {
			if ref.UID == owner.GetUID() {
				return true
			}
		}
		return false
	}

	deployments := &appsv1.DeploymentList{}
	Expect(k8sClient.List(ctx, deployments, client.InNamespace(namespace))).To(Succeed())
	for _, item := range deployments.Items {
		Expect(ownedBy(item.OwnerReferences)).To(BeFalse(),
			"Deployment %q should not have been created by %q", item.Name, owner.GetName())
	}

	services := &corev1.ServiceList{}
	Expect(k8sClient.List(ctx, services, client.InNamespace(namespace))).To(Succeed())
	for _, item := range services.Items {
		Expect(ownedBy(item.OwnerReferences)).To(BeFalse(),
			"Service %q should not have been created by %q", item.Name, owner.GetName())
	}
}

// expectOperandImageDefaults asserts that every operand container carrying a
// configurable image runs the operator's choice, whatever the CR asked for.
func expectOperandImageDefaults(resources []client.Object) {
	want := map[string]string{
		"kruize":                    constants.GetDefaultAutotuneImage(),
		"kruize-ui-nginx-container": constants.GetDefaultUIImage(),
		"kruize-optimizer":          constants.GetDefaultOptimizerImage(),
	}
	checked := 0
	for _, obj := range resources {
		deployment, ok := obj.(*appsv1.Deployment)
		if !ok {
			continue
		}
		for _, c := range deployment.Spec.Template.Spec.Containers {
			image, tracked := want[c.Name]
			if !tracked {
				continue
			}
			ExpectWithOffset(1, c.Image).To(Equal(image),
				"container %s in %s must run the operator's image", c.Name, deployment.Name)
			checked++
		}
	}
	ExpectWithOffset(1, checked).To(BeNumerically(">=", 2),
		"expected to find the operand containers to check")
}

// findContainerByName is a helper function to find a specific container by name in a container list
func findContainerByName(containers []corev1.Container, name string) *corev1.Container {
	for i := range containers {
		if containers[i].Name == name {
			return &containers[i]
		}
	}
	return nil
}

// Helper function to find a Deployment by name in a list of resources
func findDeployment(resources []client.Object, name string) *appsv1.Deployment {
	for _, resource := range resources {
		if resource.GetObjectKind().GroupVersionKind().Kind == "Deployment" && resource.GetName() == name {
			if deployment, ok := resource.(*appsv1.Deployment); ok {
				return deployment
			}
		}
	}
	return nil
}

// Helper function to find a PersistentVolumeClaim in a list of resources
func findPersistentVolumeClaim(resources []client.Object) *corev1.PersistentVolumeClaim {
	for _, resource := range resources {
		if resource.GetObjectKind().GroupVersionKind().Kind == "PersistentVolumeClaim" {
			if pvc, ok := resource.(*corev1.PersistentVolumeClaim); ok {
				return pvc
			}
		}
	}
	return nil
}

// Helper function to get the first container from a deployment and verify it exists
func getContainer(deployment *appsv1.Deployment, expectedName string) *corev1.Container {
	Expect(deployment).NotTo(BeNil(), "Deployment should exist")
	Expect(deployment.Spec.Template.Spec.Containers).NotTo(BeEmpty(), "Deployment should have containers")
	container := &deployment.Spec.Template.Spec.Containers[0]
	Expect(container.Name).To(Equal(expectedName), "Container name should match")
	return container
}

var _ = Describe("Kruize Controller", func() {
	ctx := context.Background()

	//setting test mode for the controller
	BeforeEach(func() {
		os.Setenv("KRUIZE_TEST_MODE", "true")
	})

	AfterEach(func() {
		os.Unsetenv("KRUIZE_TEST_MODE")
	})
	Context("Test mode behavior", func() {
		var reconciler *KruizeReconciler

		BeforeEach(func() {
			reconciler = &KruizeReconciler{
				Client:           k8sClient,
				Scheme:           k8sClient.Scheme(),
				OperandNamespace: "default",
			}
		})

		It("should detect test mode correctly", func() {
			os.Setenv("KRUIZE_TEST_MODE", "true")
			Expect(reconciler.isTestMode()).To(BeTrue())

			os.Setenv("KRUIZE_TEST_MODE", "false")
			Expect(reconciler.isTestMode()).To(BeFalse())

			os.Unsetenv("KRUIZE_TEST_MODE")
			Expect(reconciler.isTestMode()).To(BeFalse())
		})

		It("should skip pod waiting in test mode", func() {
			os.Setenv("KRUIZE_TEST_MODE", "true")

			// This should return immediately without error
			err := reconciler.waitForKruizePods(ctx, "test-namespace", time.Second*1)
			Expect(err).NotTo(HaveOccurred())
		})
	})
	Context("When reconciling different cluster types", func() {
		DescribeTable("should handle supported cluster types",
			func(clusterType, testName string) {
				kruize := &kruizev1alpha1.Kruize{
					ObjectMeta: metav1.ObjectMeta{
						Name:      testName,
						Namespace: "default",
					},
					Spec: kruizev1alpha1.KruizeSpec{
						Cluster_type: clusterType,
						Namespace:    "default",
					},
				}
				Expect(k8sClient.Create(ctx, kruize)).To(Succeed())

				defer func() {
					Expect(k8sClient.Delete(ctx, kruize)).To(Succeed())
				}()

				controllerReconciler := &KruizeReconciler{
					Client:           k8sClient,
					Scheme:           k8sClient.Scheme(),
					OperandNamespace: "default",
				}

				_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
					NamespacedName: types.NamespacedName{
						Name:      testName,
						Namespace: "default",
					},
				})
				Expect(err).NotTo(HaveOccurred())
			},
			Entry("OpenShift cluster type", constants.ClusterTypeOpenShift, "test-kruize-openshift"),
			Entry("minikube cluster type", constants.ClusterTypeMinikube, "test-kruize-minikube"),
			Entry("kind cluster type", constants.ClusterTypeKind, "test-kruize-kind"),
		)

		DescribeTable("should reject invalid cluster types",
			func(clusterType, testName, expectedErrorSubstring string, shouldCheckSupportedTypes bool) {
				kruize := &kruizev1alpha1.Kruize{
					ObjectMeta: metav1.ObjectMeta{
						Name:      testName,
						Namespace: "default",
					},
					Spec: kruizev1alpha1.KruizeSpec{
						Cluster_type: clusterType,
						Namespace:    "default",
					},
				}
				Expect(k8sClient.Create(ctx, kruize)).To(Succeed())

				defer func() {
					Expect(k8sClient.Delete(ctx, kruize)).To(Succeed())
				}()

				controllerReconciler := &KruizeReconciler{
					Client:           k8sClient,
					Scheme:           k8sClient.Scheme(),
					OperandNamespace: "default",
				}

				_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
					NamespacedName: types.NamespacedName{
						Name:      testName,
						Namespace: "default",
					},
				})
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("unsupported cluster type"))
				if expectedErrorSubstring != "" {
					Expect(err.Error()).To(ContainSubstring(expectedErrorSubstring))
				}
				if shouldCheckSupportedTypes {
					Expect(err.Error()).To(ContainSubstring("Supported types are:"))
				}
			},
			Entry("invalid cluster type", "invalid-cluster", "test-kruize-invalid", "invalid-cluster", false),
			Entry("empty cluster type", "", "test-kruize-empty", "", false),
			Entry("unknown cluster type with supported types message", "unknown", "test-kruize-unknown", "", true),
		)

		DescribeTable("should handle case-insensitive cluster types",
			func(clusterType, testName string) {
				kruize := &kruizev1alpha1.Kruize{
					ObjectMeta: metav1.ObjectMeta{
						Name:      testName,
						Namespace: "default",
					},
					Spec: kruizev1alpha1.KruizeSpec{
						Cluster_type: clusterType,
						Namespace:    "default",
					},
				}
				Expect(k8sClient.Create(ctx, kruize)).To(Succeed())

				defer func() {
					Expect(k8sClient.Delete(ctx, kruize)).To(Succeed())
				}()

				controllerReconciler := &KruizeReconciler{
					Client:           k8sClient,
					Scheme:           k8sClient.Scheme(),
					OperandNamespace: "default",
				}

				_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
					NamespacedName: types.NamespacedName{
						Name:      testName,
						Namespace: "default",
					},
				})
				Expect(err).NotTo(HaveOccurred())
			},
			Entry("OpenShift with capital O", "OpenShift", "test-kruize-openshift-capital"),
			Entry("MINIKUBE all caps", "MINIKUBE", "test-kruize-minikube-caps"),
			Entry("Kind with capital K", "Kind", "test-kruize-kind-capital"),
			Entry("MixedCase minikube", "MiniKube", "test-kruize-minikube-mixed"),
		)

		DescribeTable("should not create resources for unsupported cluster types",
			func(clusterType, testName string) {
				kruize := &kruizev1alpha1.Kruize{
					ObjectMeta: metav1.ObjectMeta{
						Name:      testName,
						Namespace: "default",
					},
					Spec: kruizev1alpha1.KruizeSpec{
						Cluster_type: clusterType,
						Namespace:    "default",
					},
				}
				Expect(k8sClient.Create(ctx, kruize)).To(Succeed())

				defer func() {
					Expect(k8sClient.Delete(ctx, kruize)).To(Succeed())
				}()

				controllerReconciler := &KruizeReconciler{
					Client:           k8sClient,
					Scheme:           k8sClient.Scheme(),
					OperandNamespace: "default",
				}

				// Attempt reconciliation - should fail with validation error
				_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
					NamespacedName: types.NamespacedName{
						Name:      testName,
						Namespace: "default",
					},
				})

				// Verify error is returned
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("unsupported cluster type"))
				Expect(err.Error()).To(ContainSubstring(clusterType))

				// The CR targets "default", so that is where anything it created would
				// land. Match on owner reference rather than namespace contents, so the
				// assertion is about this CR and not about what other specs left behind.
				expectNoResourcesOwnedBy(ctx, kruize, "default")
			},
			Entry("gke cluster type", "gke", "test-kruize-gke"),
			Entry("eks cluster type", "eks", "test-kruize-eks"),
		)
	})

	Context("Namespace gating", func() {
		It("should ignore a CR outside the operator namespace and strip its finalizer", func() {
			kruize := &kruizev1alpha1.Kruize{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "test-kruize-foreign-ns",
					Namespace:  "default",
					Finalizers: []string{kruizev1alpha1.KruizeFinalizer},
				},
				Spec: kruizev1alpha1.KruizeSpec{
					Cluster_type: constants.ClusterTypeOpenShift,
					Namespace:    "default",
				},
			}
			Expect(k8sClient.Create(ctx, kruize)).To(Succeed())
			defer func() {
				_ = k8sClient.Delete(ctx, kruize)
			}()

			// Operator lives elsewhere, so this CR is out of scope.
			reconciler := &KruizeReconciler{
				Client:           k8sClient,
				Scheme:           k8sClient.Scheme(),
				OperandNamespace: "openshift-tuning",
			}

			_, err := reconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: types.NamespacedName{Name: kruize.Name, Namespace: kruize.Namespace},
			})
			Expect(err).NotTo(HaveOccurred())

			By("verifying the finalizer was stripped so the CR stays deletable")
			fetched := &kruizev1alpha1.Kruize{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: kruize.Name, Namespace: kruize.Namespace}, fetched)).To(Succeed())
			Expect(fetched.GetFinalizers()).NotTo(ContainElement(kruizev1alpha1.KruizeFinalizer))
		})

		It("should record an event on a CR it ignores", func() {
			// A user who creates a CR in the wrong namespace never reads the operator
			// log, so the reason has to land on the CR itself.
			kruize := &kruizev1alpha1.Kruize{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-kruize-ignored-event",
					Namespace: "default",
				},
				Spec: kruizev1alpha1.KruizeSpec{
					Cluster_type: constants.ClusterTypeOpenShift,
					Namespace:    "default",
				},
			}
			Expect(k8sClient.Create(ctx, kruize)).To(Succeed())
			defer func() {
				_ = k8sClient.Delete(ctx, kruize)
			}()

			recorder := record.NewFakeRecorder(10)
			reconciler := &KruizeReconciler{
				Client:           k8sClient,
				Scheme:           k8sClient.Scheme(),
				OperandNamespace: "openshift-tuning",
				Recorder:         recorder,
			}

			_, err := reconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: types.NamespacedName{Name: kruize.Name, Namespace: kruize.Namespace},
			})
			Expect(err).NotTo(HaveOccurred())

			Eventually(recorder.Events).Should(Receive(And(
				ContainSubstring("Ignored"),
				ContainSubstring("openshift-tuning"),
			)))
		})

		It("should ignore every CR when OperandNamespace is unset", func() {
			// Fail closed: an operator that could not determine its own namespace must
			// act on nothing, rather than treating "" as a wildcard.
			kruize := &kruizev1alpha1.Kruize{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "test-kruize-unset-operand-ns",
					Namespace:  "default",
					Finalizers: []string{kruizev1alpha1.KruizeFinalizer},
				},
				Spec: kruizev1alpha1.KruizeSpec{
					Cluster_type: constants.ClusterTypeOpenShift,
					Namespace:    "default",
				},
			}
			Expect(k8sClient.Create(ctx, kruize)).To(Succeed())
			defer func() {
				_ = k8sClient.Delete(ctx, kruize)
			}()

			reconciler := &KruizeReconciler{
				Client:           k8sClient,
				Scheme:           k8sClient.Scheme(),
				OperandNamespace: "",
			}

			_, err := reconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: types.NamespacedName{Name: kruize.Name, Namespace: kruize.Namespace},
			})
			Expect(err).NotTo(HaveOccurred())

			By("verifying nothing was deployed and the CR stays deletable")
			expectNoResourcesOwnedBy(ctx, kruize, "default")
			fetched := &kruizev1alpha1.Kruize{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: kruize.Name, Namespace: kruize.Namespace}, fetched)).To(Succeed())
			Expect(fetched.GetFinalizers()).NotTo(ContainElement(kruizev1alpha1.KruizeFinalizer))
		})

		It("should terminally reject a live CR whose spec.namespace does not match", func() {
			// The deletion case is covered below; this is the live path, which must
			// never reach deployKruize.
			kruize := &kruizev1alpha1.Kruize{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "test-kruize-live-ns-mismatch",
					Namespace:  "default",
					Finalizers: []string{kruizev1alpha1.KruizeFinalizer},
				},
				Spec: kruizev1alpha1.KruizeSpec{
					Cluster_type: constants.ClusterTypeOpenShift,
					Namespace:    "some-other-namespace",
				},
			}
			Expect(k8sClient.Create(ctx, kruize)).To(Succeed())
			defer func() {
				_ = k8sClient.Delete(ctx, kruize)
			}()

			reconciler := &KruizeReconciler{
				Client:           k8sClient,
				Scheme:           k8sClient.Scheme(),
				OperandNamespace: "default",
			}

			_, err := reconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: types.NamespacedName{Name: kruize.Name, Namespace: kruize.Namespace},
			})

			By("verifying the error is terminal, so the CR is not requeued forever")
			Expect(err).To(HaveOccurred())
			Expect(stderrors.Is(err, reconcile.TerminalError(nil))).To(BeTrue(),
				"expected a TerminalError, got %v", err)
			Expect(err.Error()).To(ContainSubstring("must match the namespace of the Kruize resource"))

			By("verifying it never got as far as deploying anything")
			expectNoResourcesOwnedBy(ctx, kruize, "default")

			By("verifying the finalizer was stripped so the CR stays deletable")
			fetched := &kruizev1alpha1.Kruize{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: kruize.Name, Namespace: kruize.Namespace}, fetched)).To(Succeed())
			Expect(fetched.GetFinalizers()).NotTo(ContainElement(kruizev1alpha1.KruizeFinalizer))
		})

		It("should not run cleanup when deleting a CR that targets another namespace", func() {
			// An out-of-scope CR must be released without its finalizer running any
			// cleanup. Nothing cluster-scoped is generated any more, so the check is
			// that the CR is let go rather than left Terminating.
			generator := utils.NewKruizeResourceGenerator("some-other-namespace",
				constants.ClusterTypeOpenShift, &kruizev1alpha1.KruizeSpec{}, getTestContext())
			Expect(generator.ClusterScopedResources()).To(BeEmpty(),
				"a shared object here would be deletable by a CR that never deployed it")

			kruize := &kruizev1alpha1.Kruize{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "test-kruize-stale-cross-ns",
					Namespace:  "default",
					Finalizers: []string{kruizev1alpha1.KruizeFinalizer},
				},
				Spec: kruizev1alpha1.KruizeSpec{
					Cluster_type: constants.ClusterTypeOpenShift,
					Namespace:    "some-other-namespace",
				},
			}
			Expect(k8sClient.Create(ctx, kruize)).To(Succeed())
			Expect(k8sClient.Delete(ctx, kruize)).To(Succeed())

			reconciler := &KruizeReconciler{
				Client:           k8sClient,
				Scheme:           k8sClient.Scheme(),
				OperandNamespace: "default",
			}

			_, err := reconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: types.NamespacedName{Name: kruize.Name, Namespace: kruize.Namespace},
			})
			Expect(err).NotTo(HaveOccurred())

			By("verifying the CR was released")
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: kruize.Name, Namespace: kruize.Namespace},
				&kruizev1alpha1.Kruize{})).To(MatchError(ContainSubstring("not found")))

		})

		It("should reject spec.namespace pointing at another namespace without requeuing", func() {
			kruize := &kruizev1alpha1.Kruize{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-kruize-foreign-spec-ns",
					Namespace: "default",
				},
				Spec: kruizev1alpha1.KruizeSpec{
					Cluster_type: constants.ClusterTypeOpenShift,
					Namespace:    "some-other-namespace",
				},
			}
			Expect(k8sClient.Create(ctx, kruize)).To(Succeed())
			defer func() {
				_ = k8sClient.Delete(ctx, kruize)
			}()

			reconciler := &KruizeReconciler{
				Client:           k8sClient,
				Scheme:           k8sClient.Scheme(),
				OperandNamespace: "default",
			}

			_, err := reconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: types.NamespacedName{Name: kruize.Name, Namespace: kruize.Namespace},
			})
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("must match the namespace of the Kruize resource"))
			Expect(stderrors.Is(err, reconcile.TerminalError(nil))).To(BeTrue(), "error should be terminal so it is not requeued")
		})
	})

	Context("Resource generation", func() {
		It("should generate no cluster-scoped resources for OpenShift", func() {
			// Nothing cluster-scoped is left: operand RBAC is static
			// (config/rbac-kruize/) and storage is the cluster's to provision.
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, &kruizev1alpha1.KruizeSpec{}, getTestContext())
			Expect(generator.ClusterScopedResources()).To(BeEmpty())
		})

		It("should generate namespaced resources for OpenShift", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, &kruizev1alpha1.KruizeSpec{}, getTestContext())
			coreResources := generator.CoreNamespacedResources()
			optimizerResources := generator.OptimizerNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)
			Expect(namespacedResources).NotTo(BeEmpty())
			Expect(len(namespacedResources)).To(BeNumerically(">", 0))
		})

		It("should generate no Kubernetes cluster-scoped resources", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeMinikube, &kruizev1alpha1.KruizeSpec{}, getTestContext())
			Expect(generator.KubernetesClusterScopedResources()).To(BeEmpty())
		})

		It("should generate Kubernetes namespaced resources", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeMinikube, &kruizev1alpha1.KruizeSpec{}, getTestContext())
			coreResources := generator.CoreKubernetesNamespacedResources()
			optimizerResources := generator.OptimizerKubernetesNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)
			Expect(namespacedResources).NotTo(BeEmpty())
			Expect(len(namespacedResources)).To(BeNumerically(">", 0))
		})

		It("should run the operator's images, whatever the CR holds", func() {
			// The CR has no image fields: nothing a CR author writes can change what
			// runs under kruize-sa and its cluster grants.
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, &kruizev1alpha1.KruizeSpec{}, getTestContext())

			Expect(generator.Autotune_image).To(Equal(constants.GetDefaultAutotuneImage()))
			Expect(generator.Autotune_ui_image).To(Equal(constants.GetDefaultUIImage()))
			Expect(generator.Optimizer_image).To(Equal(constants.GetDefaultOptimizerImage()))

			// Generator fields are not what runs: check the pod specs too.
			resources := append(generator.CoreNamespacedResources(), generator.OptimizerNamespacedResources()...)
			expectOperandImageDefaults(resources)
		})

		It("should apply custom ResourceConfig to Kruize and Database deployments", func() {
			cpuRequest := "200m"
			cpuLimit := "500m"
			memRequest := "256Mi"
			memLimit := "512Mi"

			kruize := &kruizev1alpha1.Kruize{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-kruize",
					Namespace: "test-namespace",
				},
				Spec: kruizev1alpha1.KruizeSpec{
					KruizeDB: createKruizeDBConfig(cpuRequest, cpuLimit, memRequest, memLimit),
					Kruize:   createKruizeAppConfig(cpuRequest, cpuLimit, memRequest, memLimit),
				},
			}

			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, &kruize.Spec, getTestContext())

			coreResources := generator.CoreNamespacedResources()
			optimizerResources := generator.OptimizerNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)
			Expect(namespacedResources).NotTo(BeEmpty())

			kruizeDeployment := findDeployment(namespacedResources, "kruize")
			dbDeployment := findDeployment(namespacedResources, "kruize-db-deployment")

			Expect(kruizeDeployment).NotTo(BeNil(), "expected Kruize deployment to be generated")
			Expect(dbDeployment).NotTo(BeNil(), "expected Database deployment to be generated")

			// Verify Kruize container resources
			kruizeContainer := findContainerByName(kruizeDeployment.Spec.Template.Spec.Containers, "kruize")
			Expect(kruizeContainer).NotTo(BeNil(), "expected to find kruize container")
			Expect(kruizeContainer.Resources.Requests.Cpu().String()).To(Equal(cpuRequest))
			Expect(kruizeContainer.Resources.Limits.Cpu().String()).To(Equal(cpuLimit))
			Expect(kruizeContainer.Resources.Requests.Memory().String()).To(Equal(memRequest))
			Expect(kruizeContainer.Resources.Limits.Memory().String()).To(Equal(memLimit))

			// Verify Database container resources
			dbContainer := findContainerByName(dbDeployment.Spec.Template.Spec.Containers, "kruize-db")
			Expect(dbContainer).NotTo(BeNil(), "expected to find kruize-db container")
			Expect(dbContainer.Resources.Requests.Cpu().String()).To(Equal(cpuRequest))
			Expect(dbContainer.Resources.Limits.Cpu().String()).To(Equal(cpuLimit))
			Expect(dbContainer.Resources.Requests.Memory().String()).To(Equal(memRequest))
			Expect(dbContainer.Resources.Limits.Memory().String()).To(Equal(memLimit))
		})

		It("should allow partial resource overrides while preserving defaults", func() {
			// First, generate resources with default configuration to capture default resources
			defaultGenerator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, &kruizev1alpha1.KruizeSpec{}, getTestContext())
			defaultCoreResources := defaultGenerator.CoreNamespacedResources()
			defaultOptimizerResources := defaultGenerator.OptimizerNamespacedResources()
			defaultNamespacedResources := append(defaultCoreResources, defaultOptimizerResources...)

			defaultKruizeDeployment := findDeployment(defaultNamespacedResources, "kruize")
			defaultDBDeployment := findDeployment(defaultNamespacedResources, "kruize-db-deployment")

			Expect(defaultKruizeDeployment).NotTo(BeNil(), "default Kruize deployment should exist")
			Expect(defaultDBDeployment).NotTo(BeNil(), "default DB deployment should exist")

			defaultKruizeContainer := findContainerByName(defaultKruizeDeployment.Spec.Template.Spec.Containers, "kruize")
			defaultDBContainer := findContainerByName(defaultDBDeployment.Spec.Template.Spec.Containers, "kruize-db")
			Expect(defaultKruizeContainer).NotTo(BeNil(), "default kruize container should exist")
			Expect(defaultDBContainer).NotTo(BeNil(), "default kruize-db container should exist")

			// Now, create a spec that only overrides the CPU request for both components
			partialSpec := &kruizev1alpha1.KruizeSpec{
				KruizeDB: createKruizeDBConfig("250m", "", "", ""),
				Kruize:   createKruizeAppConfig("300m", "", "", ""),
			}
			partialGenerator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, partialSpec, getTestContext())
			partialCoreResources := partialGenerator.CoreNamespacedResources()
			partialOptimizerResources := partialGenerator.OptimizerNamespacedResources()
			partialNamespacedResources := append(partialCoreResources, partialOptimizerResources...)

			partialKruizeDeployment := findDeployment(partialNamespacedResources, "kruize")
			partialDBDeployment := findDeployment(partialNamespacedResources, "kruize-db-deployment")

			Expect(partialKruizeDeployment).NotTo(BeNil(), "partial Kruize deployment should exist")
			Expect(partialDBDeployment).NotTo(BeNil(), "partial DB deployment should exist")

			partialKruizeContainer := findContainerByName(partialKruizeDeployment.Spec.Template.Spec.Containers, "kruize")
			partialDBContainer := findContainerByName(partialDBDeployment.Spec.Template.Spec.Containers, "kruize-db")
			Expect(partialKruizeContainer).NotTo(BeNil(), "partial kruize container should exist")
			Expect(partialDBContainer).NotTo(BeNil(), "partial kruize-db container should exist")

			// Verify that the CPU request was overridden for DB
			Expect(partialDBContainer.Resources.Requests.Cpu().String()).To(Equal("250m"))
			// Verify that CPU limit and memory request/limit are still using the defaults for DB
			Expect(partialDBContainer.Resources.Limits.Cpu().String()).To(Equal(defaultDBContainer.Resources.Limits.Cpu().String()))
			Expect(partialDBContainer.Resources.Requests.Memory().String()).To(Equal(defaultDBContainer.Resources.Requests.Memory().String()))
			Expect(partialDBContainer.Resources.Limits.Memory().String()).To(Equal(defaultDBContainer.Resources.Limits.Memory().String()))

			// Verify that the CPU request was overridden for Kruize
			Expect(partialKruizeContainer.Resources.Requests.Cpu().String()).To(Equal("300m"))
			// Verify that CPU limit and memory request/limit are still using the defaults for Kruize
			Expect(partialKruizeContainer.Resources.Limits.Cpu().String()).To(Equal(defaultKruizeContainer.Resources.Limits.Cpu().String()))
			Expect(partialKruizeContainer.Resources.Requests.Memory().String()).To(Equal(defaultKruizeContainer.Resources.Requests.Memory().String()))
			Expect(partialKruizeContainer.Resources.Limits.Memory().String()).To(Equal(defaultKruizeContainer.Resources.Limits.Memory().String()))
		})
	})

	Context("RBAC and ConfigMap manifest generation", func() {
		// CVE-2026-133354: reconciling a Kruize CR must never produce cluster-scoped
		// RBAC. The operand's ServiceAccount, ClusterRoles and ClusterRoleBindings
		// are static bundle objects (config/rbac-kruize/) installed by a
		// cluster-admin, so the operator needs no RBAC-minting permissions.
		assertNoRBACGenerated := func(clusterResources []client.Object) {
			for _, resource := range clusterResources {
				kind := resource.GetObjectKind().GroupVersionKind().Kind
				Expect(kind).NotTo(Or(
					Equal("ClusterRole"),
					Equal("ClusterRoleBinding"),
					Equal("Role"),
					Equal("RoleBinding"),
					Equal("ServiceAccount"),
				), "generated a %q (%q) at runtime; operand RBAC must stay static", kind, resource.GetName())
			}
		}

		It("should not generate any RBAC for OpenShift", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, &kruizev1alpha1.KruizeSpec{}, getTestContext())

			assertNoRBACGenerated(generator.ClusterScopedResources())
		})

		It("should not generate any RBAC for Kubernetes", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeMinikube, &kruizev1alpha1.KruizeSpec{}, getTestContext())

			assertNoRBACGenerated(generator.KubernetesClusterScopedResources())
		})

		It("should run the operand workloads as kruize-sa on both paths", func() {
			// The static ClusterRoleBindings target kruize-sa. If a deployment
			// silently falls back to the namespace's default SA it gets none of
			// those grants -- and the default SA must not be granted them.
			for _, clusterType := range []string{constants.ClusterTypeOpenShift, constants.ClusterTypeMinikube} {
				generator := utils.NewKruizeResourceGenerator("test-namespace", clusterType, &kruizev1alpha1.KruizeSpec{}, getTestContext())

				var resources []client.Object
				if clusterType == constants.ClusterTypeOpenShift {
					resources = generator.CoreNamespacedResources()
				} else {
					resources = generator.CoreKubernetesNamespacedResources()
				}

				for _, name := range []string{"kruize", "kruize-db-deployment"} {
					deployment := findTypedResource[*appsv1.Deployment](resources, name, "", "")
					Expect(deployment).NotTo(BeNil(), "%s deployment missing for %s", name, clusterType)
					Expect(deployment.Spec.Template.Spec.ServiceAccountName).To(Equal("kruize-sa"),
						"%s on %s must run as kruize-sa", name, clusterType)
				}
			}
		})

		It("should generate ConfigMap correctly for OpenShift", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, &kruizev1alpha1.KruizeSpec{}, getTestContext())

			configMap := generator.KruizeConfigMap()
			Expect(configMap).NotTo(BeNil())
			Expect(configMap.GetName()).To(Equal("kruizeconfig"))
			Expect(configMap.GetNamespace()).To(Equal("test-namespace"))
			Expect(configMap.Data).NotTo(BeEmpty())
		})

		It("should generate ConfigMap correctly for Kubernetes", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeMinikube, &kruizev1alpha1.KruizeSpec{}, getTestContext())
			configMap := generator.KruizeConfigMapKubernetes()
			Expect(configMap).NotTo(BeNil())
			Expect(configMap.GetName()).To(Equal("kruizeconfig"))
			Expect(configMap.GetNamespace()).To(Equal("test-namespace"))
			Expect(configMap.Data).NotTo(BeEmpty())
		})
	})

	Context("Data source configuration validation", func() {
		It("should have valid data source configuration in ConfigMap for OpenShift", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, &kruizev1alpha1.KruizeSpec{}, getTestContext())

			configMap := generator.KruizeConfigMap()
			Expect(configMap.Data).To(HaveKey("kruizeconfigjson"))

			// Verify the config contains expected data source fields
			configData := configMap.Data["kruizeconfigjson"]
			Expect(configData).To(ContainSubstring("datasource"))
		})

		It("should have valid data source configuration in ConfigMap for Kubernetes", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeMinikube, &kruizev1alpha1.KruizeSpec{}, getTestContext())

			configMap := generator.KruizeConfigMapKubernetes()
			Expect(configMap.Data).To(HaveKey("kruizeconfigjson"))

			// Verify the config contains expected data source fields
			configData := configMap.Data["kruizeconfigjson"]
			Expect(configData).To(ContainSubstring("datasource"))
		})
	})

	Context("Kruize deployment manifest generation", func() {
		DescribeTable("should generate valid Kruize deployment manifest with default resources",
			func(clusterType string, resourceMethod func(*utils.KruizeResourceGenerator) []client.Object) {
				generator := utils.NewKruizeResourceGenerator("test-namespace", clusterType, &kruizev1alpha1.KruizeSpec{}, getTestContext())

				namespacedResources := resourceMethod(generator)

				// Check for Deployment resources and validate default resource configuration
				kruizeDeployment := findDeployment(namespacedResources, "kruize")
				kruizeDBDeployment := findDeployment(namespacedResources, "kruize-db-deployment")

				Expect(kruizeDeployment).NotTo(BeNil(), "Kruize deployment should be generated")
				Expect(kruizeDBDeployment).NotTo(BeNil(), "Kruize DB deployment should be generated")

				// Validate Kruize deployment has default resource configuration
				kruizeContainer := getContainer(kruizeDeployment, "kruize")
				expectedKruizeCPURequest := constants.DefaultKruizeCPURequest
				expectedKruizeMemoryRequest := constants.DefaultKruizeMemoryRequest
				expectedKruizeCPULimit := constants.DefaultKruizeCPULimit
				expectedKruizeMemoryLimit := constants.DefaultKruizeMemoryLimit
				expectedDBCPURequest := constants.DefaultDBCPURequest
				expectedDBMemoryRequest := constants.DefaultDBMemoryRequest
				expectedDBCPULimit := constants.DefaultDBCPULimit
				expectedDBMemoryLimit := constants.DefaultDBMemoryLimit

				if clusterType == constants.ClusterTypeMinikube || clusterType == constants.ClusterTypeKind {
					// For minikube/kind, resources should be empty if not specified in the CR
					// This allows flexible resource allocation in local development environments
					Expect(kruizeContainer.Resources.Requests).To(Or(BeNil(), BeEmpty()))
					Expect(kruizeContainer.Resources.Limits).To(Or(BeNil(), BeEmpty()))
					
					// Validate DB deployment has empty resource configuration
					dbContainer := getContainer(kruizeDBDeployment, "kruize-db")
					Expect(dbContainer.Resources.Requests).To(Or(BeNil(), BeEmpty()))
					Expect(dbContainer.Resources.Limits).To(Or(BeNil(), BeEmpty()))
				} else {
					// For OpenShift, validate default resource configuration
					// Note: .Cmp() returns 0 when quantities are equal, -1 when less, 1 when greater
					Expect(kruizeContainer.Resources.Requests.Cpu().Cmp(resource.MustParse(expectedKruizeCPURequest))).To(Equal(0))
					Expect(kruizeContainer.Resources.Requests.Memory().Cmp(resource.MustParse(expectedKruizeMemoryRequest))).To(Equal(0))
					Expect(kruizeContainer.Resources.Limits.Cpu().Cmp(resource.MustParse(expectedKruizeCPULimit))).To(Equal(0))
					Expect(kruizeContainer.Resources.Limits.Memory().Cmp(resource.MustParse(expectedKruizeMemoryLimit))).To(Equal(0))

					// Validate DB deployment has default resource configuration
					dbContainer := getContainer(kruizeDBDeployment, "kruize-db")
					Expect(dbContainer.Resources.Requests.Cpu().Cmp(resource.MustParse(expectedDBCPURequest))).To(Equal(0))
					Expect(dbContainer.Resources.Requests.Memory().Cmp(resource.MustParse(expectedDBMemoryRequest))).To(Equal(0))
					Expect(dbContainer.Resources.Limits.Cpu().Cmp(resource.MustParse(expectedDBCPULimit))).To(Equal(0))
					Expect(dbContainer.Resources.Limits.Memory().Cmp(resource.MustParse(expectedDBMemoryLimit))).To(Equal(0))
				}
			},
			Entry("for OpenShift", constants.ClusterTypeOpenShift, func(g *utils.KruizeResourceGenerator) []client.Object {
				coreResources := g.CoreNamespacedResources()
				optimizerResources := g.OptimizerNamespacedResources()
				return append(coreResources, optimizerResources...)
			}),
			Entry("for Kubernetes", constants.ClusterTypeMinikube, func(g *utils.KruizeResourceGenerator) []client.Object {
				coreResources := g.CoreKubernetesNamespacedResources()
				optimizerResources := g.OptimizerKubernetesNamespacedResources()
				return append(coreResources, optimizerResources...)
			}),
		)

		DescribeTable("should generate valid Kruize deployment manifest with custom resources",
			func(clusterType string, resourceMethod func(*utils.KruizeResourceGenerator) []client.Object) {
				customSpec := &kruizev1alpha1.KruizeSpec{
					Kruize:   createKruizeAppConfig("2.0", "2.5", "1Gi", "1.5Gi"),
					KruizeDB: createKruizeDBConfig("0.75", "1.5", "512Mi", "1Gi"),
				}
				generator := utils.NewKruizeResourceGenerator("test-namespace", clusterType, customSpec, getTestContext())
				namespacedResources := resourceMethod(generator)

				// Check for Deployment resources and validate custom resource configuration
				kruizeDeployment := findDeployment(namespacedResources, "kruize")
				kruizeDBDeployment := findDeployment(namespacedResources, "kruize-db-deployment")

				Expect(kruizeDeployment).NotTo(BeNil(), "Kruize deployment should be generated")
				Expect(kruizeDBDeployment).NotTo(BeNil(), "Kruize DB deployment should be generated")

				// Validate Kruize deployment has custom resource configuration
				kruizeContainer := getContainer(kruizeDeployment, "kruize")
				Expect(kruizeContainer.Resources.Requests.Cpu().String()).To(Equal("2"))
				Expect(kruizeContainer.Resources.Requests.Memory().String()).To(Equal("1Gi"))
				Expect(kruizeContainer.Resources.Limits.Cpu().String()).To(Equal("2500m"))
				Expect(kruizeContainer.Resources.Limits.Memory().String()).To(Equal("1536Mi"))

				// Validate DB deployment has custom resource configuration
				dbContainer := getContainer(kruizeDBDeployment, "kruize-db")
				Expect(dbContainer.Resources.Requests.Cpu().String()).To(Equal("750m"))
				Expect(dbContainer.Resources.Requests.Memory().String()).To(Equal("512Mi"))
				Expect(dbContainer.Resources.Limits.Cpu().String()).To(Equal("1500m"))
				Expect(dbContainer.Resources.Limits.Memory().String()).To(Equal("1Gi"))
			},
			Entry("for OpenShift", constants.ClusterTypeOpenShift, func(g *utils.KruizeResourceGenerator) []client.Object {
				coreResources := g.CoreNamespacedResources()
				optimizerResources := g.OptimizerNamespacedResources()
				return append(coreResources, optimizerResources...)
			}),
			Entry("for Kubernetes", constants.ClusterTypeMinikube, func(g *utils.KruizeResourceGenerator) []client.Object {
				coreResources := g.CoreKubernetesNamespacedResources()
				optimizerResources := g.OptimizerKubernetesNamespacedResources()
				return append(coreResources, optimizerResources...)
			}),
		)
	})

	Context("Pod creation validation", func() {
		It("should generate Kruize pod specification", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, &kruizev1alpha1.KruizeSpec{}, getTestContext())

			coreResources := generator.CoreNamespacedResources()
			optimizerResources := generator.OptimizerNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)

			// Find the Kruize deployment
			kruizeDeployment := findDeployment(namespacedResources, "kruize")
			getContainer(kruizeDeployment, "kruize")
		})

		It("should generate Kruize-ui deployment specification", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, &kruizev1alpha1.KruizeSpec{}, getTestContext())

			coreResources := generator.CoreNamespacedResources()
			optimizerResources := generator.OptimizerNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)
			
			// Find the Kruize UI deployment
			var kruizeUIDeployment *appsv1.Deployment
			for _, resource := range namespacedResources {
				if resource.GetObjectKind().GroupVersionKind().Kind == "Deployment" && resource.GetName() == "kruize-ui-nginx" {
					var ok bool
					kruizeUIDeployment, ok = resource.(*appsv1.Deployment)
					Expect(ok).To(BeTrue(), "Resource should be a valid Deployment")
					break
				}
			}
			
			Expect(kruizeUIDeployment).NotTo(BeNil(), "Kruize UI deployment should exist")
			Expect(kruizeUIDeployment.Spec.Template.Spec.Containers).NotTo(BeEmpty())
		})

		It("should generate Kruize-db pod specification", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, &kruizev1alpha1.KruizeSpec{}, getTestContext())

			coreResources := generator.CoreNamespacedResources()
			optimizerResources := generator.OptimizerNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)

			// Find the Kruize DB deployment
			kruizeDBDeployment := findDeployment(namespacedResources, "kruize-db-deployment")
			getContainer(kruizeDBDeployment, "kruize-db")
		})

		It("should apply custom resource configuration to Kruize deployment", func() {
			customSpec := &kruizev1alpha1.KruizeSpec{
				Kruize: createKruizeAppConfig("1.0", "2.0", "1Gi", "2Gi"),
			}
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, customSpec, getTestContext())

			coreResources := generator.CoreNamespacedResources()
			optimizerResources := generator.OptimizerNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)

			// Find the Kruize deployment
			kruizeDeployment := findDeployment(namespacedResources, "kruize")
			container := getContainer(kruizeDeployment, "kruize")
			
			// Verify custom resource requests
			Expect(container.Resources.Requests.Cpu().String()).To(Equal("1"))
			Expect(container.Resources.Requests.Memory().String()).To(Equal("1Gi"))
			
			// Verify custom resource limits
			Expect(container.Resources.Limits.Cpu().String()).To(Equal("2"))
			Expect(container.Resources.Limits.Memory().String()).To(Equal("2Gi"))
		})

		It("should apply custom resource configuration to Database deployment", func() {
			customSpec := &kruizev1alpha1.KruizeSpec{
				KruizeDB: createKruizeDBConfig("0.25", "1.0", "256Mi", "512Mi"),
			}
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, customSpec, getTestContext())

			coreResources := generator.CoreNamespacedResources()
			optimizerResources := generator.OptimizerNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)

			// Find the Kruize DB deployment
			kruizeDBDeployment := findDeployment(namespacedResources, "kruize-db-deployment")
			container := getContainer(kruizeDBDeployment, "kruize-db")
			
			// Verify custom resource requests
			Expect(container.Resources.Requests.Cpu().String()).To(Equal("250m"))
			Expect(container.Resources.Requests.Memory().String()).To(Equal("256Mi"))
			
			// Verify custom resource limits
			Expect(container.Resources.Limits.Cpu().String()).To(Equal("1"))
			Expect(container.Resources.Limits.Memory().String()).To(Equal("512Mi"))
		})

		It("should use default resources when ResourceConfig is nil", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, &kruizev1alpha1.KruizeSpec{}, getTestContext())

			coreResources := generator.CoreNamespacedResources()
			optimizerResources := generator.OptimizerNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)

			// Find the Kruize deployment
			kruizeDeployment := findDeployment(namespacedResources, "kruize")
			container := getContainer(kruizeDeployment, "kruize")
			
			// Verify default resource requests
			Expect(container.Resources.Requests.Cpu().String()).To(Equal("700m"))
			Expect(container.Resources.Requests.Memory().String()).To(Equal("768Mi"))
			
			// Verify default resource limits
			Expect(container.Resources.Limits.Cpu().String()).To(Equal("700m"))
			Expect(container.Resources.Limits.Memory().String()).To(Equal("768Mi"))
		})

		It("should apply partial custom resource configuration with defaults", func() {
			customSpec := &kruizev1alpha1.KruizeSpec{
				Kruize: createKruizeAppConfig("1.5", "", "", "3Gi"),
			}
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, customSpec, getTestContext())

			coreResources := generator.CoreNamespacedResources()
			optimizerResources := generator.OptimizerNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)

			// Find the Kruize deployment
			kruizeDeployment := findDeployment(namespacedResources, "kruize")
			container := getContainer(kruizeDeployment, "kruize")
			
			// Verify custom CPU request
			Expect(container.Resources.Requests.Cpu().String()).To(Equal("1500m"))
			// Verify default memory request
			Expect(container.Resources.Requests.Memory().String()).To(Equal("768Mi"))
			
			// Verify default CPU limit
			Expect(container.Resources.Limits.Cpu().String()).To(Equal("700m"))
			// Verify custom memory limit
			Expect(container.Resources.Limits.Memory().String()).To(Equal("3Gi"))
		})
	})

	Context("Partial ResourceConfig edge cases", func() {
		It("should apply partial Database ResourceConfig with only CPURequest set", func() {
			customSpec := &kruizev1alpha1.KruizeSpec{
				KruizeDB: createKruizeDBConfig("0.3", "", "", ""),
			}
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, customSpec, getTestContext())

			coreResources := generator.CoreNamespacedResources()
			optimizerResources := generator.OptimizerNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)

			// Find the Kruize DB deployment
			kruizeDBDeployment := findDeployment(namespacedResources, "kruize-db-deployment")
			container := getContainer(kruizeDBDeployment, "kruize-db")
			
			// Verify custom CPU request
			Expect(container.Resources.Requests.Cpu().String()).To(Equal("300m"))
			// Verify default values for unset fields
			Expect(container.Resources.Requests.Memory().String()).To(Equal("100Mi"))
			Expect(container.Resources.Limits.Cpu().String()).To(Equal("500m"))
			Expect(container.Resources.Limits.Memory().String()).To(Equal("100Mi"))
		})

		It("should apply partial Kruize ResourceConfig with only MemoryLimit set", func() {
			customSpec := &kruizev1alpha1.KruizeSpec{
				Kruize: createKruizeAppConfig("", "", "", "2Gi"),
			}
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeMinikube, customSpec, getTestContext())

			coreResources := generator.CoreKubernetesNamespacedResources()
			optimizerResources := generator.OptimizerKubernetesNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)

			// Find the Kruize deployment
			kruizeDeployment := findDeployment(namespacedResources, "kruize")
			container := getContainer(kruizeDeployment, "kruize")
			
			// Verify minikube leaves unset fields empty while preserving explicit values
			Expect(container.Resources.Requests.Cpu().String()).To(Equal("0"))
			Expect(container.Resources.Requests.Memory().String()).To(Equal("0"))
			Expect(container.Resources.Limits.Cpu().String()).To(Equal("0"))
			// Verify custom memory limit
			Expect(container.Resources.Limits.Memory().String()).To(Equal("2Gi"))
		})

		It("should apply partial Database ResourceConfig with mixed custom and default values", func() {
			customSpec := &kruizev1alpha1.KruizeSpec{
				KruizeDB: createKruizeDBConfig("", "1.0", "256Mi", ""),
			}
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeMinikube, customSpec, getTestContext())

			coreResources := generator.CoreKubernetesNamespacedResources()
			optimizerResources := generator.OptimizerKubernetesNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)

			// Find the Kruize DB deployment
			kruizeDBDeployment := findDeployment(namespacedResources, "kruize-db-deployment")
			container := getContainer(kruizeDBDeployment, "kruize-db")
			
			// Verify minikube leaves unspecified CPU request empty
			Expect(container.Resources.Requests.Cpu().String()).To(Equal("0"))
			// Verify custom memory request
			Expect(container.Resources.Requests.Memory().String()).To(Equal("256Mi"))
			// Verify custom CPU limit
			Expect(container.Resources.Limits.Cpu().String()).To(Equal("1"))
			// Verify minikube leaves unspecified memory limit empty
			Expect(container.Resources.Limits.Memory().String()).To(Equal("0"))
		})
	})

	Context("PVC configuration", func() {
		// The operator creates the claim only - no PersistentVolume, no
		// StorageClass - so the cluster's provisioner owns the volume.
		pvcFor := func(clusterType string, spec *kruizev1alpha1.KruizeSpec) *corev1.PersistentVolumeClaim {
			generator := utils.NewKruizeResourceGenerator("test-namespace", clusterType, spec, getTestContext())
			if clusterType == constants.ClusterTypeOpenShift {
				return findPersistentVolumeClaim(generator.CoreNamespacedResources())
			}
			return findPersistentVolumeClaim(generator.CoreKubernetesNamespacedResources())
		}

		It("creates no PersistentVolume or StorageClass on either platform", func() {
			for _, tc := range []struct {
				clusterType string
				resources   func(*utils.KruizeResourceGenerator) []client.Object
			}{
				{constants.ClusterTypeOpenShift, (*utils.KruizeResourceGenerator).ClusterScopedResources},
				{constants.ClusterTypeMinikube, (*utils.KruizeResourceGenerator).KubernetesClusterScopedResources},
			} {
				generator := utils.NewKruizeResourceGenerator("test-namespace", tc.clusterType, &kruizev1alpha1.KruizeSpec{}, getTestContext())
				for _, obj := range tc.resources(generator) {
					kind := obj.GetObjectKind().GroupVersionKind().Kind
					Expect(kind).NotTo(BeElementOf("PersistentVolume", "StorageClass"),
						"%s should not be generated for %s", kind, tc.clusterType)
				}
			}
		})

		It("applies the requested size, storage class and access modes", func() {
			spec := &kruizev1alpha1.KruizeSpec{
				PersistentVolumeClaim: &kruizev1alpha1.PersistentVolumeClaimSpec{
					Name:             "custom-claim",
					StorageClassName: "custom-storage",
					AccessModes:      []kruizev1alpha1.PersistentVolumeAccessMode{kruizev1alpha1.ReadWriteMany},
					Resources: &kruizev1alpha1.PVCResourceRequirements{
						Requests: &kruizev1alpha1.StorageCapacity{Storage: "2Gi"},
					},
				},
			}

			for _, clusterType := range []string{constants.ClusterTypeOpenShift, constants.ClusterTypeMinikube} {
				pvc := pvcFor(clusterType, spec)
				Expect(pvc).NotTo(BeNil(), "PersistentVolumeClaim should exist for %s", clusterType)
				Expect(pvc.Name).To(Equal("custom-claim"))
				Expect(pvc.Spec.Resources.Requests.Storage().String()).To(Equal("2Gi"))
				Expect(*pvc.Spec.StorageClassName).To(Equal("custom-storage"))
				Expect(pvc.Spec.AccessModes).To(Equal([]corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany}))
			}
		})

		It("leaves storageClassName unset by default, so the cluster default provisions it", func() {
			for clusterType, name := range map[string]string{
				constants.ClusterTypeOpenShift: "kruize-db-pv-claim",
				constants.ClusterTypeMinikube:  "kruize-db-pvc",
			} {
				pvc := pvcFor(clusterType, &kruizev1alpha1.KruizeSpec{})
				Expect(pvc).NotTo(BeNil(), "PersistentVolumeClaim should exist for %s", clusterType)
				Expect(pvc.Name).To(Equal(name))
				Expect(pvc.Spec.StorageClassName).To(BeNil(), "an empty class must be omitted, not set to \"\"")
				Expect(pvc.Spec.Resources.Requests.Storage().String()).To(Equal("1Gi"))
				Expect(pvc.Spec.AccessModes).To(Equal([]corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}))
			}
		})

		It("writes the database onto the claim, not the container filesystem", func() {
			// PGDATA has to land inside the mounted claim. When it does not,
			// postgres writes to the container's own filesystem and the claim stays
			// empty, so the database starts blank after every restart and nothing
			// reports an error. It also has to be a subdirectory of the mount:
			// mounting a filesystem creates lost+found at its root, and postgres
			// will not initialise a non-empty directory.
			for _, tc := range []struct {
				clusterType string
				claimName   string
				resources   func(*utils.KruizeResourceGenerator) []client.Object
			}{
				{constants.ClusterTypeOpenShift, "kruize-db-pv-claim",
					(*utils.KruizeResourceGenerator).CoreNamespacedResources},
				{constants.ClusterTypeMinikube, "kruize-db-pvc",
					(*utils.KruizeResourceGenerator).CoreKubernetesNamespacedResources},
			} {
				generator := utils.NewKruizeResourceGenerator("test-namespace", tc.clusterType, &kruizev1alpha1.KruizeSpec{}, getTestContext())
				deployment := findDeployment(tc.resources(generator), "kruize-db-deployment")
				Expect(deployment).NotTo(BeNil(), "kruize-db deployment should exist for %s", tc.clusterType)

				volumes := deployment.Spec.Template.Spec.Volumes
				Expect(volumes).To(HaveLen(1), "the database pod needs exactly one volume on %s", tc.clusterType)
				Expect(volumes[0].PersistentVolumeClaim).NotTo(BeNil(),
					"the database volume must come from a claim, not the node")
				Expect(volumes[0].PersistentVolumeClaim.ClaimName).To(Equal(tc.claimName))

				container := getContainer(deployment, "kruize-db")
				mounts := container.VolumeMounts
				Expect(mounts).To(HaveLen(1))
				Expect(mounts[0].Name).To(Equal(volumes[0].Name), "the mount must reference the pod's volume")

				var pgData string
				for _, env := range container.Env {
					if env.Name == "PGDATA" {
						pgData = env.Value
					}
				}
				Expect(pgData).NotTo(BeEmpty(), "PGDATA must be set on %s", tc.clusterType)
				Expect(pgData).To(HavePrefix(mounts[0].MountPath+"/"),
					"PGDATA %q is outside the mounted claim %q on %s - postgres would write to the container filesystem and the database would not survive a restart",
					pgData, mounts[0].MountPath, tc.clusterType)
			}
		})

		It("mounts a claim renamed in the CR", func() {
			spec := &kruizev1alpha1.KruizeSpec{
				PersistentVolumeClaim: &kruizev1alpha1.PersistentVolumeClaimSpec{Name: "renamed-claim"},
			}
			for clusterType, resources := range map[string]func(*utils.KruizeResourceGenerator) []client.Object{
				constants.ClusterTypeOpenShift: (*utils.KruizeResourceGenerator).CoreNamespacedResources,
				constants.ClusterTypeMinikube:  (*utils.KruizeResourceGenerator).CoreKubernetesNamespacedResources,
			} {
				generator := utils.NewKruizeResourceGenerator("test-namespace", clusterType, spec, getTestContext())
				deployment := findDeployment(resources(generator), "kruize-db-deployment")
				Expect(deployment).NotTo(BeNil())
				Expect(deployment.Spec.Template.Spec.Volumes[0].PersistentVolumeClaim.ClaimName).
					To(Equal("renamed-claim"), "the pod must follow spec.persistentVolumeClaim.name on %s", clusterType)
			}
		})
	})

	Context("Route and service creation", func() {
		It("should generate routes for OpenShift", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, &kruizev1alpha1.KruizeSpec{}, getTestContext())
			coreResources := generator.CoreNamespacedResources()
			optimizerResources := generator.OptimizerNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)

			// Check for Route resources
			var hasKruizeRoute, hasUIRoute bool
			for _, resource := range namespacedResources {
				kind := resource.GetObjectKind().GroupVersionKind().Kind
				name := resource.GetName()

				if kind == "Route" && name == "kruize" {
					hasKruizeRoute = true
				}
				if kind == "Route" && name == "kruize-ui-nginx-service" {
					hasUIRoute = true
				}
			}

			Expect(hasKruizeRoute).To(BeTrue(), "Kruize route should be generated")
			Expect(hasUIRoute).To(BeTrue(), "Kruize UI route should be generated")
		})

		It("should generate services for all cluster types", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, &kruizev1alpha1.KruizeSpec{}, getTestContext())

			coreResources := generator.CoreNamespacedResources()
			optimizerResources := generator.OptimizerNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)

			// Check for Service resources
			var hasKruizeService, hasDBService, hasUIService bool
			for _, resource := range namespacedResources {
				kind := resource.GetObjectKind().GroupVersionKind().Kind
				name := resource.GetName()

				if kind == "Service" && name == "kruize" {
					hasKruizeService = true
				}
				if kind == "Service" && name == "kruize-db-service" {
					hasDBService = true
				}
				if kind == "Service" && name == "kruize-ui-nginx-service" {
					hasUIService = true
				}
			}

			Expect(hasKruizeService).To(BeTrue(), "Kruize service should be generated")
			Expect(hasDBService).To(BeTrue(), "Kruize DB service should be generated")
			Expect(hasUIService).To(BeTrue(), "Kruize UI service should be generated")
		})
	})

	Context("Kruize endpoints validation", func() {
		It("should generate service with correct ports for Kruize", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, &kruizev1alpha1.KruizeSpec{}, getTestContext())

			coreResources := generator.CoreNamespacedResources()
			optimizerResources := generator.OptimizerNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)

			// Find the Kruize service
			kruizeService := findTypedResource[*corev1.Service](namespacedResources, "kruize", "", "")
			Expect(kruizeService).NotTo(BeNil(), "Kruize service should exist")
			Expect(kruizeService.Spec.Ports).NotTo(BeEmpty(), "Service should have ports defined")

			// Verify the service has the expected port
			var hasKruizePort bool
			for _, port := range kruizeService.Spec.Ports {
				if port.Name == "kruize-port" {
					hasKruizePort = true
					Expect(port.Port).To(Equal(int32(8080)))
				}
			}
			Expect(hasKruizePort).To(BeTrue(), "Service should have kruize-port defined")
		})

		It("should generate service with correct ports for Kruize UI", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, &kruizev1alpha1.KruizeSpec{}, getTestContext())


			coreResources := generator.CoreNamespacedResources()
			optimizerResources := generator.OptimizerNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)

			// Find the Kruize UI service
			kruizeUIService := findTypedResource[*corev1.Service](namespacedResources, "kruize-ui-nginx-service", "", "")
			Expect(kruizeUIService).NotTo(BeNil(), "Kruize UI service should exist")
			Expect(kruizeUIService.Spec.Ports).NotTo(BeEmpty(), "Service should have ports defined")

			// Verify the service has the expected port
			var hasUIPort bool
			for _, port := range kruizeUIService.Spec.Ports {
				if port.Name == "http" {
					hasUIPort = true
					Expect(port.Port).To(Equal(int32(8080)))
				}
			}
			Expect(hasUIPort).To(BeTrue(), "Service should have kruize-ui http port defined")
		})

		It("should generate service with correct ports for Kruize DB", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, &kruizev1alpha1.KruizeSpec{}, getTestContext())


			coreResources := generator.CoreNamespacedResources()
			optimizerResources := generator.OptimizerNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)

			// Find the Kruize DB service
			kruizeDBService := findTypedResource[*corev1.Service](namespacedResources, "kruize-db-service", "", "")
			Expect(kruizeDBService).NotTo(BeNil(), "Kruize DB service should exist")
			Expect(kruizeDBService.Spec.Ports).NotTo(BeEmpty(), "Service should have ports defined")

			// Verify the service has the expected port
			var hasDBPort bool
			for _, port := range kruizeDBService.Spec.Ports {
				if port.Name == "kruize-db-port" {
					hasDBPort = true
					Expect(port.Port).To(Equal(int32(5432)))
				}
			}
			Expect(hasDBPort).To(BeTrue(), "Service should have kruize-db-port defined")
		})

		It("should generate Kruize service with NodePort type", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, &kruizev1alpha1.KruizeSpec{}, getTestContext())

			coreResources := generator.CoreNamespacedResources()
			optimizerResources := generator.OptimizerNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)

			// Find the Kruize service
			kruizeService := findTypedResource[*corev1.Service](namespacedResources, "kruize", "", "")
			Expect(kruizeService).NotTo(BeNil(), "Kruize service should exist")
			Expect(kruizeService.Spec.Type).To(Equal(corev1.ServiceTypeNodePort), "Kruize service should be NodePort type")
		})

		It("should generate Kruize UI service with NodePort type", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, &kruizev1alpha1.KruizeSpec{}, getTestContext())

			coreResources := generator.CoreNamespacedResources()
			optimizerResources := generator.OptimizerNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)

			// Find the Kruize UI service
			kruizeUIService := findTypedResource[*corev1.Service](namespacedResources, "kruize-ui-nginx-service", "", "")
			Expect(kruizeUIService).NotTo(BeNil(), "Kruize UI service should exist")
			Expect(kruizeUIService.Spec.Type).To(Equal(corev1.ServiceTypeNodePort), "Kruize UI service should be NodePort type")
		})

		It("should generate Kruize DB service with ClusterIP type", func() {
			generator := utils.NewKruizeResourceGenerator("test-namespace", constants.ClusterTypeOpenShift, &kruizev1alpha1.KruizeSpec{}, getTestContext())

			coreResources := generator.CoreNamespacedResources()
			optimizerResources := generator.OptimizerNamespacedResources()
			namespacedResources := append(coreResources, optimizerResources...)

			// Find the Kruize DB service
			kruizeDBService := findTypedResource[*corev1.Service](namespacedResources, "kruize-db-service", "", "")
			Expect(kruizeDBService).NotTo(BeNil(), "Kruize DB service should exist")
			Expect(kruizeDBService.Spec.Type).To(Equal(corev1.ServiceTypeClusterIP), "Kruize DB service should be ClusterIP type")
		})
	})

    Context("Image defaulting behavior", func() {
    	It("should use default images when not specified", func() {
    		namespace := "test-default-images"
    		clusterType := constants.ClusterTypeMinikube

    		By("creating a generator with empty image fields")
    		generator := utils.NewKruizeResourceGenerator(namespace, clusterType, &kruizev1alpha1.KruizeSpec{}, getTestContext())


    		By("verifying the generator uses the default-image helpers")
    		// This test verifies that the generator is wired to use the default-image helpers
    		Expect(generator.Autotune_image).To(Equal(constants.GetDefaultAutotuneImage()),
    			"Generator should default Autotune_image when empty")
    		Expect(generator.Autotune_ui_image).To(Equal(constants.GetDefaultUIImage()),
    			"Generator should default Autotune_ui_image when empty")

    		By("verifying the generated resources use default images")
    		coreResources := generator.CoreKubernetesNamespacedResources()
    		optimizerResources := generator.OptimizerKubernetesNamespacedResources()
    		namespacedResources := append(coreResources, optimizerResources...)

    		// Find and verify Kruize deployment using helper
    		kruizeDeployment := findTypedResource[*appsv1.Deployment](namespacedResources, "kruize", "app", "kruize")
    		Expect(kruizeDeployment).NotTo(BeNil(), "Kruize deployment should be generated")
    		Expect(kruizeDeployment.Spec.Template.Spec.Containers).NotTo(BeEmpty())
    		
    		// Find the kruize (autotune) container by name using helper
    		kruizeContainer := findContainerByName(kruizeDeployment.Spec.Template.Spec.Containers, "kruize")
    		Expect(kruizeContainer).NotTo(BeNil(), "Kruize container should exist in deployment")
    		Expect(kruizeContainer.Image).To(Equal(constants.GetDefaultAutotuneImage()),
    			"Kruize deployment should use default Autotune image")
    
    		// Find and verify UI deployment using helper
    		kruizeUIDeployment := findTypedResource[*appsv1.Deployment](namespacedResources, "kruize-ui-nginx", "app", "kruize-ui-nginx")
    		Expect(kruizeUIDeployment).NotTo(BeNil(), "Kruize UI deployment should be generated")
    		Expect(kruizeUIDeployment.Spec.Template.Spec.Containers).NotTo(BeEmpty())
    		
    		// Find the kruize-ui-nginx container by name using helper
    		uiContainer := findContainerByName(kruizeUIDeployment.Spec.Template.Spec.Containers, "kruize-ui-nginx-container")
    		Expect(uiContainer).NotTo(BeNil(), "Kruize UI container should exist in deployment")
    		Expect(uiContainer.Image).To(Equal(constants.GetDefaultUIImage()),
    			"Kruize UI deployment should use default UI image")
    	})

    	It("should run the operator's images on the Kubernetes path too", func() {
    		generator := utils.NewKruizeResourceGenerator("test-custom-images", constants.ClusterTypeMinikube, &kruizev1alpha1.KruizeSpec{}, getTestContext())

    		By("verifying the generated pod specs use the operator's images")
    		resources := append(generator.CoreKubernetesNamespacedResources(),
    			generator.OptimizerKubernetesNamespacedResources()...)
    		expectOperandImageDefaults(resources)
    	})
    })

    var _ = Describe("Metrics Auth Integration", func() {
        var client *http.Client

        BeforeEach(func() {
            // Create a client that ignores self-signed certs (standard for envtest)
            tr := &http.Transport{
                TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
            }
            client = &http.Client{Transport: tr}
        })

        Context("when accessing the metrics endpoint", func() {
            It("should reject unauthorized requests", func() {
                By("calling the metrics endpoint until it is ready")

                testMode := os.Getenv("KRUIZE_TEST_MODE")

                if testMode == "true" {
                    Eventually(func() (int, error) {
                        metricsURL := fmt.Sprintf("https://%s/metrics", utils.LocalMetricsAddr)
                        resp, err := client.Get(metricsURL)
                        if err != nil {
                            return 0, err // Return error to trigger a retry
                        }
                        defer resp.Body.Close()
                        return resp.StatusCode, nil
                    }, "10s", "1s").Should(SatisfyAny(
                        Equal(http.StatusUnauthorized),
                        Equal(http.StatusForbidden),
                        Equal(http.StatusInternalServerError),
                    ), "The metrics server should eventually be reachable and reject the unauthorized request in envtest")
                } else {
                    // In real clusters, 500 usually indicates misconfiguration, so do not accept it
                    Eventually(func() (int, error) {
                        metricsURL := fmt.Sprintf("https://%s/metrics", utils.LocalMetricsAddr)
                        resp, err := client.Get(metricsURL)
                        if err != nil {
                            return 0, err // Return error to trigger a retry
                        }
                        defer resp.Body.Close()
                        return resp.StatusCode, nil
                    }, "10s", "1s").Should(SatisfyAny(
                        Equal(http.StatusUnauthorized),
                        Equal(http.StatusForbidden),
                    ), "The metrics server should eventually be reachable and reject the unauthorized request in real-cluster mode")
                }
            })

            It("should fail when an invalid token is provided", func() {
                By("waiting for the metrics server to be ready")
                testMode := os.Getenv("KRUIZE_TEST_MODE")

                // Wait for metrics server readiness before testing invalid-token behavior
                if testMode == "true" {
                    Eventually(func() (int, error) {
                        metricsURL := fmt.Sprintf("https://%s/metrics", utils.LocalMetricsAddr)
                        resp, err := client.Get(metricsURL)
                        if err != nil {
                            return 0, err
                        }
                        defer resp.Body.Close()
                        return resp.StatusCode, nil
                    }, "10s", "1s").Should(SatisfyAny(
                        Equal(http.StatusUnauthorized),
                        Equal(http.StatusForbidden),
                        Equal(http.StatusInternalServerError),
                    ), "The metrics server should be reachable before testing invalid-token behavior")
                } else {
                    Eventually(func() (int, error) {
                        metricsURL := fmt.Sprintf("https://%s/metrics", utils.LocalMetricsAddr)
                        resp, err := client.Get(metricsURL)
                        if err != nil {
                            return 0, err
                        }
                        defer resp.Body.Close()
                        return resp.StatusCode, nil
                    }, "10s", "1s").Should(SatisfyAny(
                        Equal(http.StatusUnauthorized),
                        Equal(http.StatusForbidden),
                    ), "The metrics server should be reachable before testing invalid-token behavior")
                }

                By("executing the request with an invalid bearer token and readiness handling")
                metricsURL := fmt.Sprintf("https://%s/metrics", utils.LocalMetricsAddr)
                var resp *http.Response
                Eventually(func() error {
                    req, err := http.NewRequest("GET", metricsURL, nil)
                    if err != nil {
                        return err
                    }
                    req.Header.Set("Authorization", "Bearer invalid-token")
                    
                    resp, err = client.Do(req)
                    if err != nil {
                        return err // Retry on connection errors
                    }
                    return nil
                }, "10s", "1s").Should(Succeed(), "Should eventually connect to metrics server with invalid token")
                defer resp.Body.Close()

                By("verifying the metrics server intercepted the request")
                if os.Getenv("KRUIZE_TEST_MODE") == "true" {
                    // In envtest mode we explicitly expect the known 500 behavior,
                    // rather than treating any 500 as success.
                    Expect(resp.StatusCode).To(
                        Equal(http.StatusInternalServerError),
                        "Expected 500 from envtest when handling unauthenticated request",
                    )
                } else {
                    Expect(resp.StatusCode).To(SatisfyAny(
                        Equal(http.StatusUnauthorized),
                        Equal(http.StatusForbidden),
                    ), "Expected 401 or 403 for unauthenticated request")
                }
            })

            It("should have the metrics server running and reachable", func() {
                checkMetricsReachable := func() error {
                    metricsURL := fmt.Sprintf("https://%s/metrics", utils.LocalMetricsAddr)
                    resp, err := client.Get(metricsURL)
                    if err != nil {
                        return err
                    }
                    defer resp.Body.Close()

                    // Reachability test: getting any HTTP response proves the server is listening
                    if resp == nil {
                        return fmt.Errorf("expected non-nil response from metrics endpoint")
                    }
                    if resp.StatusCode == 0 {
                        return fmt.Errorf("expected non-zero HTTP status code from metrics endpoint")
                    }

                    return nil
                }

                By("waiting for the metrics server to become reachable on the secure port")
                Eventually(checkMetricsReachable).Should(Succeed())

                By("verifying the metrics server remains reachable on the secure port")
                Consistently(checkMetricsReachable).Should(Succeed())
            })
        })
    })

 // Finalizer Tests
 Context("Finalizer Lifecycle", func() {
 	var (
 		kruizeName      string
 		kruizeNamespace string
 		kruize          *kruizev1alpha1.Kruize
 		reconciler      *KruizeReconciler
 		timeout         time.Duration
 		interval        time.Duration
 	)

 	BeforeEach(func() {
 		kruizeName = "test-kruize-finalizer"
 		kruizeNamespace = "default"
 		reconciler = &KruizeReconciler{
 			Client:           k8sClient,
 			Scheme:           k8sClient.Scheme(),
 			OperandNamespace: kruizeNamespace,
 		}
 		timeout = time.Second * 10
 		interval = time.Millisecond * 250
 	})

 	AfterEach(func() {
			// Clean up the Kruize resource if it still exists
			err := k8sClient.Get(ctx, types.NamespacedName{Name: kruizeName, Namespace: kruizeNamespace}, kruize)
			if err == nil {
				// Remove finalizers to allow deletion
				kruize.SetFinalizers([]string{})
				_ = k8sClient.Update(ctx, kruize)
				_ = k8sClient.Delete(ctx, kruize)
			}
		})

		Describe("Finalizer Addition", func() {
			It("should add finalizer when Kruize CR is created", func() {
				By("creating a new Kruize CR")
				kruize = &kruizev1alpha1.Kruize{
					ObjectMeta: metav1.ObjectMeta{
						Name:      kruizeName,
						Namespace: kruizeNamespace,
					},
					Spec: kruizev1alpha1.KruizeSpec{
						Cluster_type: constants.ClusterTypeOpenShift,
						Namespace:    kruizeNamespace,
					},
				}
				Expect(k8sClient.Create(ctx, kruize)).To(Succeed())

				By("triggering reconciliation")
				_, err := reconciler.Reconcile(ctx, reconcile.Request{
					NamespacedName: types.NamespacedName{
						Name:      kruizeName,
						Namespace: kruizeNamespace,
					},
				})
				Expect(err).NotTo(HaveOccurred())

				By("verifying finalizer is added")
				Eventually(func() []string {
					err := k8sClient.Get(ctx, types.NamespacedName{Name: kruizeName, Namespace: kruizeNamespace}, kruize)
					if err != nil {
						return nil
					}
					return kruize.GetFinalizers()
				}, timeout, interval).Should(ContainElement(kruizev1alpha1.KruizeFinalizer))
			})

			It("should be idempotent when finalizer already exists", func() {
				By("creating a Kruize CR with finalizer already present")
				kruize = &kruizev1alpha1.Kruize{
					ObjectMeta: metav1.ObjectMeta{
						Name:       kruizeName,
						Namespace:  kruizeNamespace,
						Finalizers: []string{kruizev1alpha1.KruizeFinalizer},
					},
					Spec: kruizev1alpha1.KruizeSpec{
						Cluster_type: constants.ClusterTypeOpenShift,
						Namespace:    kruizeNamespace,
					},
				}
				Expect(k8sClient.Create(ctx, kruize)).To(Succeed())

				By("triggering reconciliation")
				_, err := reconciler.Reconcile(ctx, reconcile.Request{
					NamespacedName: types.NamespacedName{
						Name:      kruizeName,
						Namespace: kruizeNamespace,
					},
				})
				Expect(err).NotTo(HaveOccurred())

				By("verifying finalizer count remains 1")
				err = k8sClient.Get(ctx, types.NamespacedName{Name: kruizeName, Namespace: kruizeNamespace}, kruize)
				Expect(err).NotTo(HaveOccurred())
				Expect(kruize.GetFinalizers()).To(HaveLen(1))
				Expect(kruize.GetFinalizers()[0]).To(Equal(kruizev1alpha1.KruizeFinalizer))
			})
		})

		Describe("Finalizer Cleanup", func() {
			It("should prevent immediate deletion when finalizer is present", func() {
				By("creating a Kruize CR with finalizer")
				kruize = &kruizev1alpha1.Kruize{
					ObjectMeta: metav1.ObjectMeta{
						Name:       kruizeName,
						Namespace:  kruizeNamespace,
						Finalizers: []string{kruizev1alpha1.KruizeFinalizer},
					},
					Spec: kruizev1alpha1.KruizeSpec{
						Cluster_type: constants.ClusterTypeOpenShift,
						Namespace:    kruizeNamespace,
					},
				}
				Expect(k8sClient.Create(ctx, kruize)).To(Succeed())

				By("deleting the Kruize CR")
				Expect(k8sClient.Delete(ctx, kruize)).To(Succeed())

				By("verifying CR still exists with DeletionTimestamp set")
				Eventually(func() bool {
					err := k8sClient.Get(ctx, types.NamespacedName{Name: kruizeName, Namespace: kruizeNamespace}, kruize)
					if err != nil {
						return false
					}
					return kruize.GetDeletionTimestamp() != nil
				}, timeout, interval).Should(BeTrue())

				By("verifying finalizer is still present")
				Expect(kruize.GetFinalizers()).To(ContainElement(kruizev1alpha1.KruizeFinalizer))
			})

			It("should remove finalizer after successful cleanup", func() {
				By("creating a Kruize CR")
				kruize = &kruizev1alpha1.Kruize{
					ObjectMeta: metav1.ObjectMeta{
						Name:      kruizeName,
						Namespace: kruizeNamespace,
					},
					Spec: kruizev1alpha1.KruizeSpec{
						Cluster_type: constants.ClusterTypeOpenShift,
						Namespace:    kruizeNamespace,
					},
				}
				Expect(k8sClient.Create(ctx, kruize)).To(Succeed())

				By("adding finalizer through reconciliation")
				_, err := reconciler.Reconcile(ctx, reconcile.Request{
					NamespacedName: types.NamespacedName{
						Name:      kruizeName,
						Namespace: kruizeNamespace,
					},
				})
				Expect(err).NotTo(HaveOccurred())

				By("verifying finalizer is added")
				Eventually(func() []string {
					err := k8sClient.Get(ctx, types.NamespacedName{Name: kruizeName, Namespace: kruizeNamespace}, kruize)
					if err != nil {
						return nil
					}
					return kruize.GetFinalizers()
				}, timeout, interval).Should(ContainElement(kruizev1alpha1.KruizeFinalizer))

				By("deleting the Kruize CR")
				err = k8sClient.Get(ctx, types.NamespacedName{Name: kruizeName, Namespace: kruizeNamespace}, kruize)
				Expect(err).NotTo(HaveOccurred())
				Expect(k8sClient.Delete(ctx, kruize)).To(Succeed())

				By("triggering reconciliation to run cleanup")
				_, err = reconciler.Reconcile(ctx, reconcile.Request{
					NamespacedName: types.NamespacedName{
						Name:      kruizeName,
						Namespace: kruizeNamespace,
					},
				})
				Expect(err).NotTo(HaveOccurred())

				By("verifying CR is eventually deleted")
				Eventually(func() bool {
					err := k8sClient.Get(ctx, types.NamespacedName{Name: kruizeName, Namespace: kruizeNamespace}, kruize)
					return err != nil
				}, timeout, interval).Should(BeTrue())
			})
		})

		Describe("Cluster-Scoped Resource Cleanup", func() {
			It("should delete cluster-scoped resources during finalization for OpenShift", func() {
				By("creating a Kruize CR for OpenShift")
				kruize = &kruizev1alpha1.Kruize{
					ObjectMeta: metav1.ObjectMeta{
						Name:      kruizeName,
						Namespace: kruizeNamespace,
					},
					Spec: kruizev1alpha1.KruizeSpec{
						Cluster_type: constants.ClusterTypeOpenShift,
						Namespace:    kruizeNamespace,
					},
				}
				Expect(k8sClient.Create(ctx, kruize)).To(Succeed())

				By("adding finalizer")
				_, err := reconciler.Reconcile(ctx, reconcile.Request{
					NamespacedName: types.NamespacedName{
						Name:      kruizeName,
						Namespace: kruizeNamespace,
					},
				})
				Expect(err).NotTo(HaveOccurred())

				By("verifying finalizer is present")
				Eventually(func() []string {
					err := k8sClient.Get(ctx, types.NamespacedName{Name: kruizeName, Namespace: kruizeNamespace}, kruize)
					if err != nil {
						return nil
					}
					return kruize.GetFinalizers()
				}, timeout, interval).Should(ContainElement(kruizev1alpha1.KruizeFinalizer))

				By("deleting the Kruize CR to trigger cleanup")
				err = k8sClient.Get(ctx, types.NamespacedName{Name: kruizeName, Namespace: kruizeNamespace}, kruize)
				Expect(err).NotTo(HaveOccurred())
				Expect(k8sClient.Delete(ctx, kruize)).To(Succeed())

				By("triggering reconciliation to run finalization")
				_, err = reconciler.Reconcile(ctx, reconcile.Request{
					NamespacedName: types.NamespacedName{
						Name:      kruizeName,
						Namespace: kruizeNamespace,
					},
				})
				Expect(err).NotTo(HaveOccurred())

				By("verifying CR is deleted after cleanup")
				Eventually(func() bool {
					err := k8sClient.Get(ctx, types.NamespacedName{Name: kruizeName, Namespace: kruizeNamespace}, kruize)
					return err != nil
				}, timeout, interval).Should(BeTrue())
			})

			It("should delete cluster-scoped resources during finalization for Kubernetes", func() {
				By("creating a Kruize CR for Kubernetes")
				kruize = &kruizev1alpha1.Kruize{
					ObjectMeta: metav1.ObjectMeta{
						Name:      kruizeName,
						Namespace: kruizeNamespace,
					},
					Spec: kruizev1alpha1.KruizeSpec{
						Cluster_type: constants.ClusterTypeMinikube,
						Namespace:    kruizeNamespace,
					},
				}
				Expect(k8sClient.Create(ctx, kruize)).To(Succeed())

				By("adding finalizer")
				_, err := reconciler.Reconcile(ctx, reconcile.Request{
					NamespacedName: types.NamespacedName{
						Name:      kruizeName,
						Namespace: kruizeNamespace,
					},
				})
				Expect(err).NotTo(HaveOccurred())

				By("verifying finalizer is present")
				Eventually(func() []string {
					err := k8sClient.Get(ctx, types.NamespacedName{Name: kruizeName, Namespace: kruizeNamespace}, kruize)
					if err != nil {
						return nil
					}
					return kruize.GetFinalizers()
				}, timeout, interval).Should(ContainElement(kruizev1alpha1.KruizeFinalizer))

				By("deleting the Kruize CR to trigger cleanup")
				err = k8sClient.Get(ctx, types.NamespacedName{Name: kruizeName, Namespace: kruizeNamespace}, kruize)
				Expect(err).NotTo(HaveOccurred())
				Expect(k8sClient.Delete(ctx, kruize)).To(Succeed())

				By("triggering reconciliation to run finalization")
				_, err = reconciler.Reconcile(ctx, reconcile.Request{
					NamespacedName: types.NamespacedName{
						Name:      kruizeName,
						Namespace: kruizeNamespace,
					},
				})
				Expect(err).NotTo(HaveOccurred())

				By("verifying CR is deleted after cleanup")
				Eventually(func() bool {
					err := k8sClient.Get(ctx, types.NamespacedName{Name: kruizeName, Namespace: kruizeNamespace}, kruize)
					return err != nil
				}, timeout, interval).Should(BeTrue())
			})
		})

		Describe("Error Handling", func() {
			It("should handle cleanup errors gracefully", func() {
				By("creating a Kruize CR with invalid cluster type")
				kruize = &kruizev1alpha1.Kruize{
					ObjectMeta: metav1.ObjectMeta{
						Name:      kruizeName,
						Namespace: kruizeNamespace,
					},
					Spec: kruizev1alpha1.KruizeSpec{
						Cluster_type: "invalid-cluster",
						Namespace:    kruizeNamespace,
					},
				}
				Expect(k8sClient.Create(ctx, kruize)).To(Succeed())

				By("attempting reconciliation")
				_, err := reconciler.Reconcile(ctx, reconcile.Request{
					NamespacedName: types.NamespacedName{
						Name:      kruizeName,
						Namespace: kruizeNamespace,
					},
				})
				Expect(err).To(HaveOccurred())

				By("verifying finalizer was not added due to validation failure")
				err = k8sClient.Get(ctx, types.NamespacedName{Name: kruizeName, Namespace: kruizeNamespace}, kruize)
				Expect(err).NotTo(HaveOccurred())
				Expect(kruize.GetFinalizers()).To(BeEmpty())
			})

			It("should validate cluster type before adding finalizer", func() {
				By("creating a Kruize CR with valid cluster type")
				kruize = &kruizev1alpha1.Kruize{
					ObjectMeta: metav1.ObjectMeta{
						Name:      kruizeName,
						Namespace: kruizeNamespace,
					},
					Spec: kruizev1alpha1.KruizeSpec{
						Cluster_type: constants.ClusterTypeKind,
						Namespace:    kruizeNamespace,
					},
				}
				Expect(k8sClient.Create(ctx, kruize)).To(Succeed())

				By("triggering reconciliation")
				_, err := reconciler.Reconcile(ctx, reconcile.Request{
					NamespacedName: types.NamespacedName{
						Name:      kruizeName,
						Namespace: kruizeNamespace,
					},
				})
				Expect(err).NotTo(HaveOccurred())

				By("verifying finalizer is added for valid cluster type")
				Eventually(func() []string {
					err := k8sClient.Get(ctx, types.NamespacedName{Name: kruizeName, Namespace: kruizeNamespace}, kruize)
					if err != nil {
						return nil
					}
					return kruize.GetFinalizers()
				}, timeout, interval).Should(ContainElement(kruizev1alpha1.KruizeFinalizer))
			})
		})

		Describe("Finalizer with Different Cluster Types", func() {
			It("should handle finalizer for OpenShift cluster type", func() {
				testFinalizerForClusterType(constants.ClusterTypeOpenShift, kruizeName, kruizeNamespace, reconciler, timeout, interval)
			})

			It("should handle finalizer for Minikube cluster type", func() {
				testFinalizerForClusterType(constants.ClusterTypeMinikube, kruizeName+"-minikube", kruizeNamespace, reconciler, timeout, interval)
			})

			It("should handle finalizer for Kind cluster type", func() {
				testFinalizerForClusterType(constants.ClusterTypeKind, kruizeName+"-kind", kruizeNamespace, reconciler, timeout, interval)
			})
		})
	})

	Context("Finalizer timeout functionality", func() {
		It("should use default timeout when env var not set", func() {
			os.Unsetenv("FINALIZER_TIMEOUT_SECONDS")
			
			timeout := common.GetFinalizerTimeout()
			Expect(timeout).To(Equal(common.DefaultFinalizerTimeout))
		})

		It("should use custom timeout from env var", func() {
			os.Setenv("FINALIZER_TIMEOUT_SECONDS", "60")
			defer os.Unsetenv("FINALIZER_TIMEOUT_SECONDS")
			
			timeout := common.GetFinalizerTimeout()
			Expect(timeout).To(Equal(60 * time.Second))
		})

		It("should fallback to default on invalid env var", func() {
			os.Setenv("FINALIZER_TIMEOUT_SECONDS", "invalid")
			defer os.Unsetenv("FINALIZER_TIMEOUT_SECONDS")
			
			timeout := common.GetFinalizerTimeout()
			Expect(timeout).To(Equal(common.DefaultFinalizerTimeout))
		})

		It("should fallback to default on negative env var", func() {
			os.Setenv("FINALIZER_TIMEOUT_SECONDS", "-10")
			defer os.Unsetenv("FINALIZER_TIMEOUT_SECONDS")
			
			timeout := common.GetFinalizerTimeout()
			Expect(timeout).To(Equal(common.DefaultFinalizerTimeout))
		})

		It("should fallback to default on zero env var", func() {
			os.Setenv("FINALIZER_TIMEOUT_SECONDS", "0")
			defer os.Unsetenv("FINALIZER_TIMEOUT_SECONDS")
			
			timeout := common.GetFinalizerTimeout()
			Expect(timeout).To(Equal(common.DefaultFinalizerTimeout))
		})

		It("should respect timeout for finalization operations", func() {
			testCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()

			// Fast operation should complete
			fastFn := func(ctx context.Context) error {
				time.Sleep(50 * time.Millisecond)
				return nil
			}

			start := time.Now()
			err := fastFn(testCtx)
			duration := time.Since(start)

			Expect(err).NotTo(HaveOccurred())
			Expect(duration).To(BeNumerically("<", 1*time.Second))
		})

		It("should detect timeout on slow operations", func() {
			testCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
			defer cancel()

			// Slow operation should timeout
			slowFn := func(ctx context.Context) error {
				select {
				case <-time.After(2 * time.Second):
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}

			err := slowFn(testCtx)
			Expect(err).To(HaveOccurred())
			Expect(err).To(Equal(context.DeadlineExceeded))
		})

		It("should stop finalization immediately when context is cancelled", func() {
			By("creating a context with very short timeout")
			testCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
			defer cancel()

			By("simulating finalization with multiple resource deletions")
			deletionCount := 0
			maxDeletions := 10

			// Simulate the deletion loop with context checks
			for i := 0; i < maxDeletions; i++ {
				// Check if context is cancelled (preemptive check)
				select {
				case <-testCtx.Done():
					// Context cancelled, stop immediately
					By(fmt.Sprintf("Context cancelled after %d deletions", deletionCount))
					Expect(testCtx.Err()).To(Equal(context.DeadlineExceeded))
					Expect(deletionCount).To(BeNumerically("<", maxDeletions),
						"Should stop before completing all deletions")
					return
				default:
					// Context still valid, proceed with deletion
				}

				// Simulate resource deletion taking some time
				time.Sleep(20 * time.Millisecond)
				deletionCount++
			}

			// Should not reach here - context should have cancelled
			Fail("Expected context to cancel before all deletions completed")
		})

		It("should report partial progress when finalization times out", func() {
			By("simulating finalization with timeout")
			testCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
			defer cancel()

			// Track progress
			var processedResources []string

			// Simulate processing multiple resources
			resources := []string{"resource1", "resource2", "resource3", "resource4", "resource5"}

			for _, resource := range resources {
				select {
				case <-testCtx.Done():
					// Timeout occurred, verify we have partial progress
					By(fmt.Sprintf("Timeout after processing %d/%d resources",
						len(processedResources), len(resources)))
					Expect(len(processedResources)).To(BeNumerically(">", 0),
						"Should have processed at least some resources")
					Expect(len(processedResources)).To(BeNumerically("<", len(resources)),
						"Should not have processed all resources due to timeout")
					return
				default:
					// Process resource
					time.Sleep(30 * time.Millisecond)
					processedResources = append(processedResources, resource)
				}
			}

			// Should not complete all resources within timeout
			Fail("Expected timeout before processing all resources")
		})
	})
})

// Helper function to test finalizer for different cluster types
func testFinalizerForClusterType(clusterType, name, namespace string, reconciler *KruizeReconciler, timeout, interval time.Duration) {
	ctx := getTestContext()
	
	By(fmt.Sprintf("creating a Kruize CR for %s", clusterType))
	kruize := &kruizev1alpha1.Kruize{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: kruizev1alpha1.KruizeSpec{
			Cluster_type: clusterType,
			Namespace:    namespace,
		},
	}
	Expect(k8sClient.Create(ctx, kruize)).To(Succeed())

	By("adding finalizer through reconciliation")
	_, err := reconciler.Reconcile(ctx, reconcile.Request{
		NamespacedName: types.NamespacedName{
			Name:      name,
			Namespace: namespace,
		},
	})
	Expect(err).NotTo(HaveOccurred())

	By("verifying finalizer is added")
	Eventually(func() []string {
		err := k8sClient.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, kruize)
		if err != nil {
			return nil
		}
		return kruize.GetFinalizers()
	}, timeout, interval).Should(ContainElement(kruizev1alpha1.KruizeFinalizer))

	By("deleting the Kruize CR")
	err = k8sClient.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, kruize)
	Expect(err).NotTo(HaveOccurred())
	Expect(k8sClient.Delete(ctx, kruize)).To(Succeed())

	By("triggering reconciliation to run cleanup")
	_, err = reconciler.Reconcile(ctx, reconcile.Request{
		NamespacedName: types.NamespacedName{
			Name:      name,
			Namespace: namespace,
		},
	})
	Expect(err).NotTo(HaveOccurred())

	By("verifying CR is eventually deleted")
	Eventually(func() bool {
		err := k8sClient.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, kruize)
		return err != nil
	}, timeout, interval).Should(BeTrue())
}

var _ = Describe("Operand RBAC preflight", func() {
	// The bundle bakes the operand ClusterRoleBinding's subject namespace, so an
	// install in any other namespace leaves kruize-sa without its grants. The
	// preflight must turn that into a loud error instead of a silent half-install.
	newReconciler := func(allowed bool, createErr error) *KruizeReconciler {
		c := fake.NewClientBuilder().
			WithInterceptorFuncs(interceptor.Funcs{
				Create: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.CreateOption) error {
					if createErr != nil {
						return createErr
					}
					obj.(*authorizationv1.SubjectAccessReview).Status.Allowed = allowed
					return nil
				},
			}).Build()
		return &KruizeReconciler{Client: c}
	}

	It("passes when kruize-sa can write recommendations", func() {
		Expect(newReconciler(true, nil).checkOperandRBAC(context.Background(), "openshift-tuning")).To(Succeed())
	})

	It("fails, naming the namespace, when the grants are bound elsewhere", func() {
		err := newReconciler(false, nil).checkOperandRBAC(context.Background(), "other-ns")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("other-ns"))
		Expect(err.Error()).To(ContainSubstring(constants.OperandServiceAccount))
	})

	It("does not block deployment when the review itself cannot be run", func() {
		Expect(newReconciler(false, stderrors.New("forbidden")).checkOperandRBAC(context.Background(), "any")).To(Succeed())
	})
})

var _ = Describe("Duplicate Kruize CRs", func() {
	// Every CR generates the same fixed names, so a second one must not be
	// allowed to adopt the first's install or delete its shared PV/StorageClass.
	newCR := func(name string) *kruizev1alpha1.Kruize {
		return &kruizev1alpha1.Kruize{
			ObjectMeta: metav1.ObjectMeta{
				Name:       name,
				Namespace:  "default",
				Finalizers: []string{kruizev1alpha1.KruizeFinalizer},
			},
			Spec: kruizev1alpha1.KruizeSpec{
				Cluster_type: constants.ClusterTypeOpenShift,
				Namespace:    "default",
			},
		}
	}

	It("requeues the newer CR and leaves the older one in charge", func() {
		ctx := context.Background()

		// Same-second creation is the normal case in tests, so the name tie-break
		// decides: "aaa-owner" is older than "zzz-duplicate".
		owner, duplicate := newCR("aaa-owner"), newCR("zzz-duplicate")
		Expect(k8sClient.Create(ctx, owner)).To(Succeed())
		Expect(k8sClient.Create(ctx, duplicate)).To(Succeed())
		defer func() {
			_ = k8sClient.Delete(ctx, owner)
			_ = k8sClient.Delete(ctx, duplicate)
		}()

		reconciler := &KruizeReconciler{
			Client:           k8sClient,
			Scheme:           k8sClient.Scheme(),
			OperandNamespace: "default",
		}

		// Not a TerminalError: the loser keeps being re-checked so it can take
		// over if the active CR is deleted.
		result, err := reconciler.Reconcile(ctx, reconcile.Request{
			NamespacedName: types.NamespacedName{Name: duplicate.Name, Namespace: duplicate.Namespace},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.RequeueAfter).To(Equal(duplicateRequeueInterval))

		By("verifying the duplicate deployed nothing and cannot run cleanup")
		expectNoResourcesOwnedBy(ctx, duplicate, "default")
		fetched := &kruizev1alpha1.Kruize{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: duplicate.Name, Namespace: duplicate.Namespace}, fetched)).To(Succeed())
		Expect(fetched.GetFinalizers()).NotTo(ContainElement(kruizev1alpha1.KruizeFinalizer))

		By("verifying the older CR still owns the namespace")
		Expect(reconciler.activeKruize(ctx, owner)).To(BeEmpty())
	})

	It("does not let an undeployable CR lock out a valid one", func() {
		ctx := context.Background()
		reconciler := &KruizeReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), OperandNamespace: "default"}

		badType, wrongNS := newCR("aaa-bad-cluster-type"), newCR("aab-wrong-namespace")
		badType.Spec.Cluster_type = "not-a-cluster-type"
		wrongNS.Spec.Namespace = "somewhere-else"
		good := newCR("zzz-good")

		for _, cr := range []*kruizev1alpha1.Kruize{badType, wrongNS, good} {
			Expect(k8sClient.Create(ctx, cr)).To(Succeed())
			defer func(cr *kruizev1alpha1.Kruize) { _ = k8sClient.Delete(ctx, cr) }(cr)
		}

		Expect(reconciler.activeKruize(ctx, good)).To(BeEmpty())

		By("verifying the broken CRs are rejected on their own merits, not as duplicates")
		for _, cr := range []*kruizev1alpha1.Kruize{badType, wrongNS} {
			_, err := reconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: types.NamespacedName{Name: cr.Name, Namespace: cr.Namespace},
			})
			Expect(err).To(HaveOccurred())
			Expect(stderrors.Is(err, reconcile.TerminalError(nil))).To(BeTrue(), "expected a TerminalError, got %v", err)
			Expect(err.Error()).NotTo(ContainSubstring("already active"))
		}
	})

	It("deletes a losing CR without running cleanup on the shared resources", func() {
		ctx := context.Background()
		owner, duplicate := newCR("aaa-owner"), newCR("zzz-duplicate")
		duplicate.DeletionTimestamp = &metav1.Time{Time: time.Now()}

		var deleted []string
		c := fake.NewClientBuilder().
			WithObjects(owner, duplicate).
			WithInterceptorFuncs(interceptor.Funcs{
				Delete: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.DeleteOption) error {
					deleted = append(deleted, obj.GetName())
					return nil
				},
			}).Build()
		reconciler := &KruizeReconciler{Client: c, Scheme: c.Scheme(), OperandNamespace: "default"}

		_, err := reconciler.Reconcile(ctx, reconcile.Request{
			NamespacedName: types.NamespacedName{Name: duplicate.Name, Namespace: duplicate.Namespace},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(deleted).To(BeEmpty(), "finalizeKruize must not run for a CR that owns nothing")

		By("verifying the finalizer was dropped so the CR can go away")
		fetched := &kruizev1alpha1.Kruize{}
		err = c.Get(ctx, types.NamespacedName{Name: duplicate.Name, Namespace: duplicate.Namespace}, fetched)
		if err == nil {
			Expect(fetched.GetFinalizers()).NotTo(ContainElement(kruizev1alpha1.KruizeFinalizer))
		} else {
			Expect(apierrors.IsNotFound(err)).To(BeTrue())
		}
	})
})

var _ = Describe("Pending DB claim reporting", func() {
	// The operator creates the claim but not the volume, so a cluster with no
	// default StorageClass leaves it Pending and the pods never start. The only
	// other symptom is a pod-readiness timeout that names nothing.
	const ns = "default"

	pvc := func(name, phase string, class *string) *corev1.PersistentVolumeClaim {
		return &corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
			Spec:       corev1.PersistentVolumeClaimSpec{StorageClassName: class},
			Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.PersistentVolumeClaimPhase(phase)},
		}
	}

	reportFor := func(spec kruizev1alpha1.KruizeSpec, objs ...client.Object) *record.FakeRecorder {
		recorder := record.NewFakeRecorder(10)
		c := fake.NewClientBuilder().WithObjects(objs...).Build()
		r := &KruizeReconciler{Client: c, Scheme: c.Scheme(), Recorder: recorder}
		r.reportPendingDBClaim(context.Background(), &kruizev1alpha1.Kruize{
			ObjectMeta: metav1.ObjectMeta{Name: "kruize-sample", Namespace: ns},
			Spec:       spec,
		}, ns)
		return recorder
	}

	openShift := kruizev1alpha1.KruizeSpec{Cluster_type: constants.ClusterTypeOpenShift}

	report := func(objs ...client.Object) *record.FakeRecorder {
		return reportFor(openShift, objs...)
	}

	It("names the claim and blames the cluster default when no class is set", func() {
		recorder := report(pvc(utils.DefaultOpenShiftPVCName, "Pending", nil))
		var event string
		Eventually(recorder.Events).Should(Receive(&event))
		Expect(event).To(ContainSubstring("PersistentVolumeClaimPending"))
		Expect(event).To(ContainSubstring(utils.DefaultOpenShiftPVCName))
		Expect(event).To(ContainSubstring("default StorageClass"))
	})

	It("names the storage class the CR asked for", func() {
		class := "nonexistent-class"
		recorder := report(pvc(utils.DefaultOpenShiftPVCName, "Pending", &class))
		var event string
		Eventually(recorder.Events).Should(Receive(&event))
		Expect(event).To(ContainSubstring("nonexistent-class"))
	})

	It("says nothing once the claim is bound", func() {
		Expect(report(pvc(utils.DefaultOpenShiftPVCName, "Bound", nil)).Events).NotTo(Receive())
	})

	It("ignores another workload's Pending claim in the same namespace", func() {
		// Reporting it would blame Kruize for someone else's storage and leak
		// the claim name to anyone who can read the CR but not the claims.
		recorder := report(
			pvc(utils.DefaultOpenShiftPVCName, "Bound", nil),
			pvc("someone-elses-data", "Pending", nil),
		)
		Expect(recorder.Events).NotTo(Receive())
	})

	It("follows a claim renamed through the spec", func() {
		spec := kruizev1alpha1.KruizeSpec{
			Cluster_type:          constants.ClusterTypeMinikube,
			PersistentVolumeClaim: &kruizev1alpha1.PersistentVolumeClaimSpec{Name: "custom-claim"},
		}
		recorder := reportFor(spec, pvc("custom-claim", "Pending", nil))
		var event string
		Eventually(recorder.Events).Should(Receive(&event))
		Expect(event).To(ContainSubstring("custom-claim"))
	})

	It("says nothing when the claim does not exist yet", func() {
		Expect(report().Events).NotTo(Receive())
	})
})

var _ = Describe("Database claim ownership", func() {
	// Owner references drive garbage collection, and a StorageClass with the
	// usual Delete reclaim policy destroys the volume behind a deleted claim.
	// Owning the claim would make `kubectl delete kruize` discard the database.
	It("leaves the claim unowned while owning the workloads", func() {
		ctx := context.Background()
		const ns = "default"

		owner := &kruizev1alpha1.Kruize{
			ObjectMeta: metav1.ObjectMeta{Name: "claim-owner-test", Namespace: ns},
			Spec: kruizev1alpha1.KruizeSpec{
				Cluster_type: constants.ClusterTypeOpenShift,
				Namespace:    ns,
			},
		}
		Expect(k8sClient.Create(ctx, owner)).To(Succeed())
		defer func() { _ = k8sClient.Delete(ctx, owner) }()

		reconciler := &KruizeReconciler{Client: k8sClient, Scheme: k8sClient.Scheme()}

		claim := &corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "unowned-claim", Namespace: ns},
			Spec: corev1.PersistentVolumeClaimSpec{
				AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")},
				},
			},
		}
		Expect(reconciler.reconcileNamespacedResource(ctx, owner, claim)).To(Succeed())
		defer func() { _ = k8sClient.Delete(ctx, claim) }()

		fetched := &corev1.PersistentVolumeClaim{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: claim.Name, Namespace: ns}, fetched)).To(Succeed())
		Expect(fetched.OwnerReferences).To(BeEmpty(),
			"an owned claim is garbage-collected with the CR, taking the database with it")

		By("verifying other namespaced resources are still owned, so they are cleaned up")
		service := &corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Name: "owned-service", Namespace: ns},
			Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080}}},
		}
		Expect(reconciler.reconcileNamespacedResource(ctx, owner, service)).To(Succeed())
		defer func() { _ = k8sClient.Delete(ctx, service) }()

		fetchedSvc := &corev1.Service{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: service.Name, Namespace: ns}, fetchedSvc)).To(Succeed())
		Expect(fetchedSvc.OwnerReferences).NotTo(BeEmpty())
	})
})

var _ = Describe("Storage request validation", func() {
	// Format only: how large a Kruize database may grow is a cluster decision
	// (ResourceQuota), not something to hardcode in the API. What the CRD does
	// buy us is that a typo fails at apply time instead of silently falling
	// back to the default size.
	newCR := func(name, storage string) *kruizev1alpha1.Kruize {
		return &kruizev1alpha1.Kruize{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
			Spec: kruizev1alpha1.KruizeSpec{
				Cluster_type: constants.ClusterTypeOpenShift,
				Namespace:    "default",
				PersistentVolumeClaim: &kruizev1alpha1.PersistentVolumeClaimSpec{
					Resources: &kruizev1alpha1.PVCResourceRequirements{
						Requests: &kruizev1alpha1.StorageCapacity{Storage: storage},
					},
				},
			},
		}
	}

	It("rejects a malformed quantity instead of defaulting silently", func() {
		ctx := context.Background()
		for _, bad := range []string{"1 Gi", "big", "Gi", "1Gib", "-5Gi"} {
			err := k8sClient.Create(ctx, newCR("malformed", bad))
			Expect(err).To(HaveOccurred(), "storage %q should be rejected", bad)
			Expect(err.Error()).To(ContainSubstring("spec.persistentVolumeClaim.resources.requests.storage"))
		}
	})

	It("accepts any valid quantity, including sizes past a terabyte", func() {
		ctx := context.Background()
		for i, ok := range []string{"500Mi", "1Gi", "999Gi", "1000Gi", "2Ti", "500M", "1073741824"} {
			cr := newCR(fmt.Sprintf("sized-%d", i), ok)
			Expect(k8sClient.Create(ctx, cr)).To(Succeed(), "storage %q should be accepted", ok)
			Expect(k8sClient.Delete(ctx, cr)).To(Succeed())
		}
	})
})
