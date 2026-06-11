package symphony

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"text/template"
	"time"
)

type Config struct {
	BoardURL       string
	Endpoint       string
	ProjectKey     string
	Email          string
	APIToken       string
	ActiveStatus   string
	TerminalStatus string
	WorkspaceRoot  string
	ProjectRepo    string
	Command        string
	Port           int
}

type Runner struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	log     bytes.Buffer
	started time.Time
}

func DefaultCommand() string {
	if bundled := BundledSymphonyPath(); bundled != "" {
		return bundled
	}
	if path, err := exec.LookPath("symphony"); err == nil {
		return path
	}
	if exe, err := os.Executable(); err == nil {
		repoCandidate := filepath.Clean(filepath.Join(filepath.Dir(exe), "..", "..", "elixir", "bin", "symphony"))
		if fileExists(repoCandidate) {
			return repoCandidate
		}
	}
	candidate := filepath.Clean(filepath.Join("..", "..", "elixir", "bin", "symphony"))
	if fileExists(candidate) {
		return candidate
	}
	return "symphony"
}

func BundledSymphonyPath() string {
	if resources := bundledResourcesDir(); resources != "" {
		candidate := filepath.Join(resources, "symphony")
		if fileExists(candidate) {
			return candidate
		}
	}
	return ""
}

func DefaultCodexPath() string {
	if path, err := exec.LookPath("codex"); err == nil {
		return path
	}
	for _, candidate := range []string{
		"/opt/homebrew/bin/codex",
		"/usr/local/bin/codex",
	} {
		if fileExists(candidate) {
			return candidate
		}
	}
	return "codex"
}

func DefaultWorkspaceRoot(slugParts ...string) string {
	base, err := os.UserHomeDir()
	if err != nil {
		base = os.TempDir()
	}
	slug := "default"
	for _, part := range slugParts {
		if candidate := workspaceSlug(part); candidate != "" {
			slug = candidate
			break
		}
	}
	return filepath.Join(base, "Symphony-demo", slug)
}

func workspaceSlug(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var out strings.Builder
	lastDash := false
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			out.WriteRune(r)
			lastDash = false
			continue
		}
		if out.Len() > 0 && !lastDash {
			out.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(out.String(), "-")
}

func (r *Runner) Start(ctx context.Context, cfg Config) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cmd != nil && r.cmd.Process != nil {
		return "", fmt.Errorf("Symphony is already running")
	}
	if strings.TrimSpace(cfg.Command) == "" || sameFile(strings.TrimSpace(cfg.Command), BundledSymphonyPath()) {
		cfg.Command = DefaultCommand()
	}
	if cfg.Port == 0 {
		cfg.Port = 4050
	}
	if strings.TrimSpace(cfg.WorkspaceRoot) == "" {
		cfg.WorkspaceRoot = DefaultWorkspaceRoot(cfg.ProjectKey)
	}

	runDir, err := os.MkdirTemp("", "symphony-jira-demo-run-")
	if err != nil {
		return "", err
	}
	workflowPath := filepath.Join(runDir, "WORKFLOW.md")
	workflow, err := RenderWorkflow(cfg)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(workflowPath, []byte(workflow), 0600); err != nil {
		return "", err
	}

	args := []string{
		"--i-understand-that-this-will-be-running-without-the-usual-guardrails",
		"--logs-root", filepath.Join(runDir, "logs"),
		"--port", fmt.Sprintf("%d", cfg.Port),
		workflowPath,
	}
	cmd := exec.CommandContext(ctx, cfg.Command, args...)
	cmd.Env = append(os.Environ(),
		"JIRA_ENDPOINT="+cfg.Endpoint,
		"JIRA_EMAIL="+cfg.Email,
		"JIRA_API_TOKEN="+cfg.APIToken,
		"PROJECT_REPO="+cfg.ProjectRepo,
		"CODEX_BIN="+DefaultCodexPath(),
	)
	cmd.Env = withBundledErlangPath(cmd.Env)
	cmd.Stdout = lockedWriter{runner: r}
	cmd.Stderr = lockedWriter{runner: r}

	if err := cmd.Start(); err != nil {
		return "", err
	}
	r.cmd = cmd
	r.started = time.Now()
	r.log.WriteString("Started Symphony with workflow " + workflowPath + "\n")

	go func() {
		err := cmd.Wait()
		r.mu.Lock()
		defer r.mu.Unlock()
		if err != nil {
			r.log.WriteString("Symphony exited: " + err.Error() + "\n")
		} else {
			r.log.WriteString("Symphony exited cleanly\n")
		}
		r.cmd = nil
	}()

	return workflowPath, nil
}

func (r *Runner) Stop() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cmd == nil || r.cmd.Process == nil {
		return nil
	}
	if runtime.GOOS == "windows" {
		return r.cmd.Process.Kill()
	}
	return r.cmd.Process.Signal(os.Interrupt)
}

func (r *Runner) Logs() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.log.String()
}

func (r *Runner) Running() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cmd != nil && r.cmd.Process != nil
}

type lockedWriter struct {
	runner *Runner
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.runner.mu.Lock()
	defer w.runner.mu.Unlock()
	return w.runner.log.Write(p)
}

func RenderWorkflow(cfg Config) (string, error) {
	if cfg.ActiveStatus == "" {
		cfg.ActiveStatus = "In Progress"
	}
	if cfg.TerminalStatus == "" {
		cfg.TerminalStatus = "Done"
	}
	if cfg.WorkspaceRoot == "" {
		cfg.WorkspaceRoot = DefaultWorkspaceRoot(cfg.ProjectKey)
	}
	tmpl, err := template.New("workflow").Parse(workflowTemplate)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, cfg); err != nil {
		return "", err
	}
	return out.String(), nil
}

const workflowTemplate = `---
tracker:
  kind: jira
  project_slug: "{{ .ProjectKey }}"
  endpoint: "$JIRA_ENDPOINT"
  email: "$JIRA_EMAIL"
  api_key: "$JIRA_API_TOKEN"
  active_states:
    - {{ printf "%q" .ActiveStatus }}
  terminal_states:
    - {{ printf "%q" .TerminalStatus }}

polling:
  interval_ms: 5000

workspace:
  root: {{ printf "%q" .WorkspaceRoot }}

hooks:
  after_create: |
    set -e
    ISSUE_ID="$(basename "$PWD")"
    if [ -n "${PROJECT_REPO:-}" ] && [ -d "$PROJECT_REPO/.git" ]; then
      git clone "$PROJECT_REPO" .
      git checkout -b "codex/$(echo "$ISSUE_ID" | tr '[:upper:]' '[:lower:]')"
    else
      cat > README.md <<'WORKSPACE'
    This is a Symphony Jira demo workspace.
    Add PROJECT_REPO in the launcher to clone a real repository for each issue.
    WORKSPACE
    fi

  before_remove: |
    set +e
    if [ -d .git ]; then
      git add -A
      git diff --cached --quiet || git commit -m "codex: final state"
    fi
    exit 0

agent:
  max_concurrent_agents: 1
  max_turns: 20

codex:
  command: PATH="/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH" "${CODEX_BIN:-codex}" --config shell_environment_policy.inherit=all app-server
  approval_policy: never
  thread_sandbox: workspace-write
  turn_sandbox_policy:
    type: workspaceWrite

server:
  port: {{ .Port }}
---

You are working on Jira issue {{ "{{ issue.identifier }}" }}.

Issue context:
Identifier: {{ "{{ issue.identifier }}" }}
Title: {{ "{{ issue.title }}" }}
Current status: {{ "{{ issue.state }}" }}
URL: {{ "{{ issue.url }}" }}

Description:
{{ "{{ issue.description }}" }}

Execution posture:
- Work only on this Jira issue.
- Keep the scope small.
- Run targeted validation before finishing.
- Leave a useful final note in Jira.

Status handling:
- To Do is staged work. A human moves a ticket to {{ .ActiveStatus }} to let Symphony pick it up.
- {{ .ActiveStatus }} is active work.
- {{ .TerminalStatus }} is terminal. Symphony stops watching once the issue reaches this status.
`

func withBundledErlangPath(env []string) []string {
	resources := bundledResourcesDir()
	if resources == "" {
		return env
	}
	erlangBin := filepath.Join(resources, "erlang", "bin")
	if !dirExists(erlangBin) {
		return env
	}

	pathValue := os.Getenv("PATH")
	for _, entry := range env {
		if strings.HasPrefix(entry, "PATH=") {
			pathValue = strings.TrimPrefix(entry, "PATH=")
			break
		}
	}
	newPath := erlangBin
	if pathValue != "" {
		newPath += string(os.PathListSeparator) + pathValue
	}

	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, entry := range env {
		if strings.HasPrefix(entry, "PATH=") {
			out = append(out, "PATH="+newPath)
			replaced = true
		} else {
			out = append(out, entry)
		}
	}
	if !replaced {
		out = append(out, "PATH="+newPath)
	}
	return out
}

func bundledResourcesDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	resources := filepath.Clean(filepath.Join(filepath.Dir(exe), "..", "Resources"))
	if dirExists(resources) {
		return resources
	}
	return ""
}

func sameFile(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	aInfo, aErr := os.Stat(a)
	bInfo, bErr := os.Stat(b)
	if aErr != nil || bErr != nil {
		return false
	}
	return os.SameFile(aInfo, bInfo)
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
