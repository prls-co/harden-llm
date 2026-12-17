package testkit_test

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-539

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestGoBuilderToolchainsAgree(t *testing.T) {
	root := repositoryRoot(t)
	image := regexp.MustCompile(`golang:([^\s]+)`)
	imageVersion := regexp.MustCompile(`^([0-9]+\.[0-9]+(?:\.[0-9]+)?)-`)
	var canonical, canonicalVersion string
	for _, path := range []string{"Dockerfile", "frontend/Dockerfile.browser", "deploy/test/fake-provider.Dockerfile"} {
		body, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		match := image.FindStringSubmatch(string(body))
		if len(match) < 2 {
			t.Fatalf("%s has no Go builder", path)
		}
		builder := match[0]
		versionMatch := imageVersion.FindStringSubmatch(match[1])
		if len(versionMatch) < 2 {
			t.Fatalf("%s builder %s has no Go patch version", path, builder)
		}
		if canonical == "" {
			canonical = builder
			canonicalVersion = versionMatch[1]
		} else if builder != canonical {
			t.Errorf("%s must use the gateway's Go builder: got %s, want %s", path, builder, canonical)
		}
	}

	goModBody, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	goModMatch := regexp.MustCompile(`(?m)^go\s+([0-9]+\.[0-9]+(?:\.[0-9]+)?)\s*$`).FindStringSubmatch(string(goModBody))
	if len(goModMatch) < 2 {
		t.Fatal("go.mod has no go directive")
	}
	if goModMatch[1] != canonicalVersion {
		t.Errorf("go.mod go version = %s, want %s (matching %s)", goModMatch[1], canonicalVersion, canonical)
	}

	workflowBody, err := os.ReadFile(filepath.Join(root, ".github/workflows/test-hierarchy.yml"))
	if err != nil {
		t.Fatal(err)
	}
	workflowMatch := regexp.MustCompile(`(?m)^\s*GO_VERSION:\s*"([0-9]+\.[0-9]+(?:\.[0-9]+)?)"\s*$`).FindStringSubmatch(string(workflowBody))
	if len(workflowMatch) < 2 {
		t.Fatal(".github/workflows/test-hierarchy.yml has no GO_VERSION")
	}
	if workflowMatch[1] != canonicalVersion {
		t.Errorf(".github/workflows/test-hierarchy.yml GO_VERSION = %s, want %s (matching %s)", workflowMatch[1], canonicalVersion, canonical)
	}
}
