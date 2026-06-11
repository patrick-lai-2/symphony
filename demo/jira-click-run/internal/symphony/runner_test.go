package symphony

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRenderWorkflowUsesEnvForSecrets(t *testing.T) {
	workflow, err := RenderWorkflow(Config{
		Endpoint:       "https://example.atlassian.net",
		ProjectKey:     "CHK",
		Email:          "pm@example.com",
		APIToken:       "secret-token",
		ActiveStatus:   "In Progress",
		TerminalStatus: "Done",
		WorkspaceRoot:  "/tmp/symphony-workspaces",
		Port:           4050,
	})
	if err != nil {
		t.Fatal(err)
	}
	if contains(workflow, "secret-token") {
		t.Fatal("workflow must not write the API token to disk")
	}
	if !contains(workflow, "api_key: \"$JIRA_API_TOKEN\"") {
		t.Fatal("workflow should reference token through env")
	}
	if contains(workflow, "&#34;") || contains(workflow, "&lt;") {
		t.Fatalf("workflow must be plain YAML, got escaped HTML: %s", workflow)
	}
	if !contains(workflow, "    - \"In Progress\"") || !contains(workflow, "root: \"/tmp/symphony-workspaces\"") {
		t.Fatalf("workflow should quote YAML strings without escaping: %s", workflow)
	}
	if !contains(workflow, "${CODEX_BIN:-codex}") || !contains(workflow, "/opt/homebrew/bin:/usr/local/bin") {
		t.Fatalf("workflow should launch codex with a deterministic PATH: %s", workflow)
	}
}

func TestDefaultWorkspaceRootUsesHomeSymphonyDemoSlug(t *testing.T) {
	root := DefaultWorkspaceRoot("CHK")
	want := filepath.Join(os.Getenv("HOME"), "Symphony-demo", "chk")
	if root != want {
		t.Fatalf("root = %q, want %q", root, want)
	}

	root = DefaultWorkspaceRoot("Team Demo / Board 40")
	want = filepath.Join(os.Getenv("HOME"), "Symphony-demo", "team-demo-board-40")
	if root != want {
		t.Fatalf("root = %q, want %q", root, want)
	}
}

func contains(haystack, needle string) bool {
	return len(needle) == 0 || (len(haystack) >= len(needle) && index(haystack, needle) >= 0)
}

func index(haystack, needle string) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}
