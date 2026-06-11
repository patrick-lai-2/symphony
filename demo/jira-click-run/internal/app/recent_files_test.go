package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRecentWorkspaceFilesReturnsNewestFilesFirst(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 6, 11, 12, 0, 0, 0, time.UTC)

	writeFileAt(t, root, "CHK-1/README.md", now.Add(-8*time.Second))
	writeFileAt(t, root, "CHK-2/src/main.go", now.Add(-2*time.Second))
	writeFileAt(t, root, "CHK-3/notes.txt", now.Add(-5*time.Minute))
	writeFileAt(t, root, "CHK-4/node_modules/noise.js", now.Add(-1*time.Second))
	writeFileAt(t, root, "CHK-5/.git/index", now.Add(-1*time.Second))

	files := recentWorkspaceFiles(root, now, 3)
	if len(files) != 3 {
		t.Fatalf("len(files) = %d, want 3: %#v", len(files), files)
	}
	if files[0].Path != "CHK-2/src/main.go" || files[0].ModifiedAgo != "2s ago" {
		t.Fatalf("newest file = %#v", files[0])
	}
	if files[1].Path != "CHK-1/README.md" || files[1].ModifiedAgo != "8s ago" {
		t.Fatalf("second file = %#v", files[1])
	}
	if files[2].Path != "CHK-3/notes.txt" || files[2].ModifiedAgo != "5m ago" {
		t.Fatalf("third file = %#v", files[2])
	}
}

func TestRecentWorkspaceFilesHandlesMissingRoot(t *testing.T) {
	files := recentWorkspaceFiles(filepath.Join(t.TempDir(), "missing"), time.Now(), 8)
	if len(files) != 0 {
		t.Fatalf("files = %#v, want none", files)
	}
}

func writeFileAt(t *testing.T, root, rel string, modTime time.Time) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(rel), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatal(err)
	}
}
