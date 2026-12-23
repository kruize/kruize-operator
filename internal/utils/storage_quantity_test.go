package utils

import (
	"context"
	"math/rand"
	"os"
	"regexp"
	"testing"

	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/yaml"
)

// crdPath is the generated CRD rather than the kubebuilder marker, so this also
// fails if the marker and the generated CRD drift apart.
const crdPath = "../../config/crd/bases/kruize.io_kruizes.yaml"

// storagePattern pulls the validation pattern for
// spec.persistentVolumeClaim.resources.requests.storage out of the generated CRD.
func storagePattern(t *testing.T) string {
	t.Helper()

	raw, err := os.ReadFile(crdPath)
	if err != nil {
		t.Fatalf("read %s: %v", crdPath, err)
	}
	var crd apiextv1.CustomResourceDefinition
	if err := yaml.Unmarshal(raw, &crd); err != nil {
		t.Fatalf("unmarshal %s: %v", crdPath, err)
	}
	if len(crd.Spec.Versions) == 0 {
		t.Fatalf("%s: no versions", crdPath)
	}

	// Every served version must carry the same pattern, so adding one without it
	// fails here rather than shipping an unvalidated API.
	pattern := ""
	for _, v := range crd.Spec.Versions {
		if !v.Served || v.Schema == nil {
			continue
		}
		node := v.Schema.OpenAPIV3Schema
		for _, key := range []string{"spec", "persistentVolumeClaim", "resources", "requests", "storage"} {
			next, ok := node.Properties[key]
			if !ok {
				t.Fatalf("%s: version %s has no property %q on the storage path", crdPath, v.Name, key)
			}
			node = &next
		}
		if node.Pattern == "" {
			t.Fatalf("%s: version %s has no validation pattern on storage", crdPath, v.Name)
		}
		if pattern != "" && node.Pattern != pattern {
			t.Fatalf("%s: version %s has a different storage pattern", crdPath, v.Name)
		}
		pattern = node.Pattern
	}
	if pattern == "" {
		t.Fatalf("%s: no served version carries a storage pattern", crdPath)
	}
	return pattern
}

// A size is acceptable only if Kubernetes can parse it AND it is strictly positive.
// Zero and negative claims are otherwise refused by the API server at PVC create
// time, long after the CR was admitted.
func wantAccepted(v string) bool {
	q, err := resource.ParseQuantity(v)
	return err == nil && q.Sign() > 0
}

func TestStoragePattern(t *testing.T) {
	re, err := regexp.Compile(storagePattern(t))
	if err != nil {
		t.Fatalf("storage pattern does not compile: %v", err)
	}

	cases := []struct {
		value  string
		accept bool
	}{
		{"1Gi", true}, {"+1Gi", true}, {"500Mi", true}, {"1.5e3", true},
		{"1Ei", true}, {"1e0", true}, {"100e-2", true},

		// Malformed. Each one passed the old character-class pattern and then fell
		// back to the default inside parseResourceQuantity.
		{"1.2.3Gi", false}, {"1ii", false}, {"1Gii", false}, {"1mi", false},
		{"5e", false}, {"1..", false}, {"1Gi1", false}, {"1e", false},
		{"1e+", false}, {"1K", false},
		// Decimal exponents: no quantity parses these, but a grammar that reuses the
		// mantissa for the exponent accepts them.
		{"4e19.", false}, {"1E.6", false},
		// Parseable but not strictly positive.
		{"-1Gi", false}, {"0", false}, {"0Gi", false}, {"0.0", false},
		{"", false},
	}

	for _, tc := range cases {
		t.Run(tc.value, func(t *testing.T) {
			if got := re.MatchString(tc.value); got != tc.accept {
				t.Errorf("pattern accepted=%v, want %v", got, tc.accept)
			}
			if tc.accept && !wantAccepted(tc.value) {
				t.Errorf("expected %q accepted, but ParseQuantity-and-positive rejects it", tc.value)
			}
		})
	}
}

// Catches the class of bug the old pattern had: a disagreement nobody thought to
// list in the table above.
func TestStoragePatternAgreesWithParseQuantity(t *testing.T) {
	re := regexp.MustCompile(storagePattern(t))

	mantissas := []string{"0", "1", "9", "10", "00", "01", "0.0", "0.5", "1.5", "1.", ".5", ".0",
		"123", "1.25", "0.001", "", ".", "1.2.3", "-1", "+1"}
	suffixes := []string{"", "Ki", "Mi", "Gi", "Ti", "Pi", "Ei", "n", "u", "m", "k", "M", "G", "T", "P", "E",
		"K", "ki", "mi", "ii", "e3", "E3", "e-3", "e+3", "e", "e.", "e1.", "E.5", "Gi1", "i", "x"}

	for _, m := range mantissas {
		for _, s := range suffixes {
			v := m + s
			if got, want := re.MatchString(v), wantAccepted(v); got != want {
				t.Errorf("%q: pattern accepted=%v, ParseQuantity-and-positive=%v", v, got, want)
			}
		}
	}
}

// parseResourceQuantity is the fallback the CRD pattern exists to keep unreachable
// for storage: anything the pattern lets through must parse here, or the size is
// silently replaced by the default.
func TestParseResourceQuantityFallback(t *testing.T) {
	g := &KruizeResourceGenerator{Ctx: context.Background()}

	t.Run("parseable values are returned unchanged", func(t *testing.T) {
		for _, v := range []string{"1Gi", "500Mi", "+1Gi", "1.5e3", "100e-2"} {
			got := g.parseResourceQuantity(v, "1Gi")
			if want := resource.MustParse(v); got.Cmp(want) != 0 {
				t.Errorf("parseResourceQuantity(%q) = %v, want %v", v, got.String(), want.String())
			}
		}
	})

	t.Run("unparseable values fall back to the default", func(t *testing.T) {
		for _, v := range []string{"1.2.3Gi", "1Gii", "5e", "1..", "banana", ""} {
			got := g.parseResourceQuantity(v, "2Gi")
			if want := resource.MustParse("2Gi"); got.Cmp(want) != 0 {
				t.Errorf("parseResourceQuantity(%q) = %v, want the default %v", v, got.String(), want.String())
			}
		}
	})

	// The silent fallback is why the CRD has to reject these: a zero or negative
	// size parses, so it is passed straight through to the claim.
	t.Run("zero and negative parse and are passed through", func(t *testing.T) {
		for _, v := range []string{"0", "0Gi", "-1Gi"} {
			got := g.parseResourceQuantity(v, "1Gi")
			// Exactly the input, not the default: the fallback never fires, which
			// is why the CRD pattern has to reject these before they get here.
			if want := resource.MustParse(v); got.Cmp(want) != 0 {
				t.Errorf("parseResourceQuantity(%q) = %v, want it passed through as %v", v, got.String(), want.String())
			}
			if got.Sign() > 0 {
				t.Errorf("parseResourceQuantity(%q) = %v, expected non-positive", v, got.String())
			}
		}
	})
}

// The fixed shapes above are a list someone wrote down; this is not. A seeded
// sweep over arbitrary strings is what caught the decimal-exponent case that the
// hand-written table missed, so it stays.
func TestStoragePatternAgreesOnRandomInput(t *testing.T) {
	re := regexp.MustCompile(storagePattern(t))
	alphabet := []rune("0123456789.+-eEiKMGTPnumk ")
	rng := rand.New(rand.NewSource(1)) // fixed seed: reproducible, never flaky

	for i := 0; i < 200000; i++ {
		b := make([]rune, 1+rng.Intn(7))
		for j := range b {
			b[j] = alphabet[rng.Intn(len(alphabet))]
		}
		v := string(b)
		if got, want := re.MatchString(v), wantAccepted(v); got != want {
			t.Fatalf("%q: pattern accepted=%v, ParseQuantity-and-positive=%v", v, got, want)
		}
	}
}
