package testkit_test

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-005 TEST-201 TEST-212

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var testIDPattern = regexp.MustCompile(`\bTEST-\d{3}\b`)
var webTestIDPattern = regexp.MustCompile(`\bWEB-TEST-\d{3}\b`)

func TestTraceability(t *testing.T) {
	root := repositoryRoot(t)
	planPath := filepath.Join(root, "plans", "from_utility-llm", "harden-llm-self-hosted-implementation-plan.md")
	specPath := filepath.Join(root, "plans", "from_utility-llm", "harden-llm-self-hosted-test-spec.md")
	planIDs := uniqueIDs(backendTestIDs(string(readFile(t, planPath))))
	specText := string(readFile(t, specPath))
	defined := make(map[string]int)
	for _, line := range strings.Split(specText, "\n") {
		if strings.HasPrefix(line, "### TEST-") {
			for _, id := range backendTestIDs(line) {
				defined[id]++
			}
		}
	}
	for _, id := range planIDs {
		if defined[id] != 1 {
			t.Errorf("%s is referenced by the plan and defined %d times in the test specification", id, defined[id])
		}
	}

	var status struct {
		CompletedPhases []string `json:"completedPhases"`
	}
	statusBytes, err := os.ReadFile(filepath.Join(root, "plans", "implementation-status.json"))
	if err != nil {
		t.Fatalf("read implementation status: %v", err)
	}
	if err := json.Unmarshal(statusBytes, &status); err != nil {
		t.Fatalf("parse implementation status: %v", err)
	}

	targetIDs := collectTargetTestIDs(t, root)

	phaseIDs := map[string][]string{
		"P00": {"TEST-001", "TEST-002", "TEST-003", "TEST-004", "TEST-005"},
		"P01": {"TEST-006", "TEST-007", "TEST-008", "TEST-009", "TEST-010", "TEST-011"},
		"P02": {"TEST-012", "TEST-013", "TEST-014", "TEST-015", "TEST-016", "TEST-019"},
		"P03": {"TEST-020", "TEST-021", "TEST-022", "TEST-040"},
		"P04": {"TEST-023", "TEST-024", "TEST-025", "TEST-026", "TEST-027"},
		"P05": {"TEST-028", "TEST-029", "TEST-030", "TEST-031", "TEST-032"},
		"P06": {"TEST-033", "TEST-034"},
		"P07": {"TEST-035", "TEST-036", "TEST-037", "TEST-038", "TEST-039"},
		"P08": {"TEST-057", "TEST-058", "TEST-059", "TEST-060", "TEST-061"},
	}
	for _, phase := range status.CompletedPhases {
		for _, id := range phaseIDs[phase] {
			if !targetIDs[id] {
				t.Errorf("completed phase %s has no target test carrying %s", phase, id)
			}
		}
	}

	t.Run("prefixed checkout roots still discover active tests", func(t *testing.T) {
		parent := t.TempDir()
		for _, checkoutName := range []string{"_harden-llm", ".harden-llm", "testdata"} {
			checkoutRoot := filepath.Join(parent, checkoutName)
			activeFile := filepath.Join(checkoutRoot, "internal", "sample", "sample_test.go")
			if err := os.MkdirAll(filepath.Dir(activeFile), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(activeFile, []byte("package sample_test\n// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-005\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			for _, skippedRel := range []string{
				filepath.Join("internal", "sample", "testdata", "archived_test.go"),
				filepath.Join("_scratch", "scratch_test.go"),
				filepath.Join(".cache", "cached_test.go"),
			} {
				skippedFile := filepath.Join(checkoutRoot, skippedRel)
				if err := os.MkdirAll(filepath.Dir(skippedFile), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(skippedFile, []byte("package ignored_test\n// TEST-999 without spec tag\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			discovered := collectTargetTestIDs(t, checkoutRoot)
			if !discovered["TEST-005"] {
				t.Fatalf("checkout %q did not discover active TEST-005", checkoutName)
			}
			if discovered["TEST-999"] {
				t.Fatalf("checkout %q did not skip excluded descendant directories", checkoutName)
			}
		}
	})
}

func collectTargetTestIDs(t *testing.T, root string) map[string]bool {
	t.Helper()
	targetIDs := make(map[string]bool)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path != root && entry.IsDir() && (entry.Name() == "testdata" || strings.HasPrefix(entry.Name(), ".") || strings.HasPrefix(entry.Name(), "_")) {
			return filepath.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		contents, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Errorf("read %s: %v", path, readErr)
			return nil
		}
		text := string(contents)
		if hasCommentMarker(text, "SPEC-HARDEN-LLM-PHOENIX-LIVEVIEW-001") {
			if !strings.Contains(text, "WEB-TEST-") {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("frontend support test %s lacks a WEB-TEST ID", filepath.ToSlash(rel))
			}
			return nil
		}
		if !hasCommentMarker(text, "SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001") {
			rel, _ := filepath.Rel(root, path)
			t.Errorf("target test file %s lacks the canonical specification ID", filepath.ToSlash(rel))
		}
		for _, id := range backendTestIDs(text) {
			targetIDs[id] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return targetIDs
}

func backendTestIDs(text string) []string {
	return testIDPattern.FindAllString(webTestIDPattern.ReplaceAllString(text, ""), -1)
}

func hasCommentMarker(text, marker string) bool {
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "// "+marker) {
			return true
		}
	}
	return false
}

func uniqueIDs(ids []string) []string {
	set := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	result := make([]string, 0, len(set))
	for id := range set {
		result = append(result, id)
	}
	sort.Strings(result)
	return result
}
