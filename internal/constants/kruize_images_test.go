package constants

import "testing"

func TestResolveImage(t *testing.T) {
	const repo, tag = "quay.io/kruize/x", "1.0"

	if got := resolveImage("KRUIZE_TEST_IMAGE_UNSET", repo, tag); got != repo+":"+tag {
		t.Errorf("unset env: got %q, want %q", got, repo+":"+tag)
	}

	t.Setenv("KRUIZE_TEST_IMAGE", "")
	if got := resolveImage("KRUIZE_TEST_IMAGE", repo, tag); got != repo+":"+tag {
		t.Errorf("empty env: got %q, want %q", got, repo+":"+tag)
	}

	t.Setenv("KRUIZE_TEST_IMAGE", "my-registry.io/custom:tag")
	if got := resolveImage("KRUIZE_TEST_IMAGE", repo, tag); got != "my-registry.io/custom:tag" {
		t.Errorf("set env: got %q, want the override", got)
	}
}
