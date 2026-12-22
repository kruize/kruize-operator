package controller

import (
	"context"

	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kruizev1alpha1 "github.com/kruize/kruize-operator/api/v1alpha1"
)

// The pattern on spec.persistentVolumeClaim.resources.requests.storage only
// protects anything if the API server actually enforces it. The unit test in
// internal/utils checks the regex; this checks it is wired up, against the real
// CRD that envtest loads from config/crd/bases.
var _ = Describe("Storage size validation", func() {
	const namespace = "default"
	ctx := context.Background()

	newKruize := func(name, storage string) *kruizev1alpha1.Kruize {
		return &kruizev1alpha1.Kruize{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
			Spec: kruizev1alpha1.KruizeSpec{
				Namespace: namespace,
				PersistentVolumeClaim: &kruizev1alpha1.PersistentVolumeClaimSpec{
					Resources: &kruizev1alpha1.PVCResourceRequirements{
						Requests: &kruizev1alpha1.StorageCapacity{Storage: storage},
					},
				},
			},
		}
	}

	DescribeTable("the API server rejects a size the operator cannot use",
		func(storage string) {
			kruize := newKruize("storage-invalid", storage)
			err := k8sClient.Create(ctx, kruize)
			Expect(err).To(HaveOccurred(), "expected %q to be rejected", storage)
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected an Invalid error, got %v", err)
		},
		// Malformed: these parse as nothing, and before the pattern was tightened
		// they were silently replaced by the default size.
		Entry("two decimal points", "1.2.3Gi"),
		Entry("doubled binary suffix", "1Gii"),
		Entry("lowercase binary suffix", "1mi"),
		Entry("bare exponent", "5e"),
		Entry("trailing junk", "1Gi1"),
		Entry("capital K alone", "1K"),
		Entry("decimal exponent", "4e19."),
		// Parseable, but a claim this size is refused by the API server at PVC
		// create time - far too late to be useful.
		Entry("zero", "0"),
		Entry("zero with suffix", "0Gi"),
		Entry("negative", "-1Gi"),
	)

	DescribeTable("the API server accepts a usable size",
		func(storage string) {
			name := fmt.Sprintf("storage-valid-%d", GinkgoRandomSeed())
			kruize := newKruize(name, storage)
			Expect(k8sClient.Create(ctx, kruize)).To(Succeed(), "expected %q to be accepted", storage)
			Expect(k8sClient.Delete(ctx, kruize)).To(Succeed())
		},
		Entry("binary suffix", "1Gi"),
		Entry("explicit plus", "+1Gi"),
		Entry("decimal mantissa", "1.5e3"),
		Entry("exponent zero", "1e0"),
		Entry("negative exponent", "100e-2"),
	)
})
