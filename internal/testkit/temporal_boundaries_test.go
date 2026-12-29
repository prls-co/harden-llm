package testkit_test

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-003 TEST-551
// ADR-HLLM-035 and ADR-HLLM-037 restrict Temporal SDK and admission imports.
import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestTemporalSDKStaysOutsideStatelessCoreAndClients(t *testing.T) {
	root := repositoryRoot(t)
	allowed := func(path string) bool {
		return strings.HasPrefix(path, "stateful/batch/") || path == "cmd/harden-llm-gateway/batch.go" || path == "internal/integrationtest/temporal.go" || path == "internal/gateway/httpapi/jobs_temporal_integration_test.go"
	}
	for _, dir := range []string{".", "cmd", "internal", "stateful", "httpclient", "api"} {
		base := filepath.Join(root, dir)
		err := filepath.WalkDir(base, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				if dir == "." && path != base {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, imp := range file.Imports {
				name, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					return err
				}
				if strings.HasPrefix(name, "go.temporal.io/") && !allowed(rel) {
					t.Errorf("Temporal SDK import outside approved durable boundary: %s", rel)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-551
func TestAdmissionPackageBoundaries(t *testing.T) {
	root := repositoryRoot(t)
	dir := filepath.Join(root, "stateful", "admission")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("stateful/admission package missing: %v", err)
	}
	files := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		files++
		path := filepath.Join(dir, entry.Name())
		parsed, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", entry.Name(), err)
		}
		for _, imp := range parsed.Imports {
			name, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote import in %s: %v", entry.Name(), err)
			}
			first, _, _ := strings.Cut(name, "/")
			if strings.Contains(first, ".") {
				t.Errorf("stateful/admission/%s imports non-stdlib package %q", entry.Name(), name)
			}
		}
	}
	if files == 0 {
		t.Fatal("stateful/admission must contain at least one non-test Go file")
	}
}
