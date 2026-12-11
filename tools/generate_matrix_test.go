package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListPackagesFromEnv(t *testing.T) {
	t.Run("returns nil for NONE", func(t *testing.T) {
		t.Setenv("GO_TEST_PACKAGES", "NONE")
		pkgs, err := listPackages()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(pkgs) != 0 {
			t.Fatalf("expected empty list, got %v", pkgs)
		}
	})

	t.Run("returns nil for blank env", func(t *testing.T) {
		t.Setenv("GO_TEST_PACKAGES", "   ")
		pkgs, err := listPackages()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(pkgs) != 0 {
			t.Fatalf("expected empty list, got %v", pkgs)
		}
	})

	t.Run("filters vendor and gen packages", func(t *testing.T) {
		t.Setenv("GO_TEST_PACKAGES", "example.com/a example.com/vendor/x example.com/gen/pb example.com/b")
		pkgs, err := listPackages()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(pkgs) != 2 || pkgs[0] != "example.com/a" || pkgs[1] != "example.com/b" {
			t.Fatalf("unexpected packages: %v", pkgs)
		}
	})
}

func TestBuildMatrix(t *testing.T) {
	t.Run("returns single none group when empty", func(t *testing.T) {
		m := buildMatrix(nil)
		if len(m.Include) != 1 || m.Include[0].Name != "none" || len(m.Include[0].Packages) != 0 {
			t.Fatalf("unexpected empty matrix: %+v", m)
		}
	})

	t.Run("distributes packages round-robin across up to 4 groups", func(t *testing.T) {
		m := buildMatrix([]string{"p1", "p2", "p3", "p4", "p5"})
		if len(m.Include) != 4 {
			t.Fatalf("expected 4 groups, got %d", len(m.Include))
		}
		if len(m.Include[0].Packages) != 2 {
			t.Fatalf("expected group-1 to have 2 packages, got %v", m.Include[0].Packages)
		}
	})

	t.Run("omits empty groups when fewer than 4 packages", func(t *testing.T) {
		m := buildMatrix([]string{"p1", "p2"})
		if len(m.Include) != 2 {
			t.Fatalf("expected 2 groups, got %d", len(m.Include))
		}
	})
}

func TestWriteOutputToFile(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "github_output")
	t.Setenv("GITHUB_OUTPUT", tmp)

	if err := writeOutput([]byte(`{"include":[]}`)); err != nil {
		t.Fatalf("unexpected writeOutput error: %v", err)
	}

	got, err := os.ReadFile(tmp)
	if err != nil {
		t.Fatalf("read output file: %v", err)
	}
	if string(got) != "matrix={\"include\":[]}\n" {
		t.Fatalf("unexpected output file content: %q", string(got))
	}
}
