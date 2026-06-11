package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/openai/symphony/demo/jira-click-run/internal/jira"
	"github.com/openai/symphony/demo/jira-click-run/internal/symphony"
)

type Server struct {
	jiraClientFactory func(endpoint, email, token string) jira.Client
	credentialStore   credentialStore
	runner            *symphony.Runner
	server            *http.Server
	addr              string
	token             string
	mu                sync.Mutex
	lastConfig        formConfig
	workspaceRoot     string
}

type formConfig struct {
	BoardURL        string `json:"boardUrl"`
	Email           string `json:"email"`
	APIToken        string `json:"apiToken"`
	TodoStatus      string `json:"todoStatus"`
	ActiveStatus    string `json:"activeStatus"`
	TerminalStatus  string `json:"terminalStatus"`
	ProjectRepo     string `json:"projectRepo"`
	SymphonyCommand string `json:"symphonyCommand"`
}

type response struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
	Detail  any    `json:"detail,omitempty"`
}

type recentFile struct {
	Path          string `json:"path"`
	ModifiedAt    int64  `json:"modifiedAt"`
	ModifiedAgo   string `json:"modifiedAgo"`
	WorkspaceRoot string `json:"workspaceRoot,omitempty"`
}

func New() *Server {
	return &Server{
		runner:          &symphony.Runner{},
		credentialStore: keychainCredentialStore{},
		jiraClientFactory: func(endpoint, email, token string) jira.Client {
			return jira.Client{Endpoint: endpoint, Email: email, Token: token}
		},
		lastConfig: formConfig{
			BoardURL:        "https://plai2.atlassian.net/jira/software/projects/CHK/boards/40",
			TodoStatus:      "To Do",
			ActiveStatus:    "In Progress",
			TerminalStatus:  "Done",
			SymphonyCommand: symphony.DefaultCommand(),
		},
		workspaceRoot: symphony.DefaultWorkspaceRoot("CHK"),
	}
}

func (s *Server) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	s.addr = ln.Addr().String()
	s.token = randomToken()

	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/api/config", s.withAuth(s.handleConfig))
	mux.HandleFunc("/api/open-board", s.withAuth(s.handleOpenBoard))
	mux.HandleFunc("/api/board-statuses", s.withAuth(s.handleBoardStatuses))
	mux.HandleFunc("/api/reset", s.withAuth(s.handleReset))
	mux.HandleFunc("/api/start", s.withAuth(s.handleStart))
	mux.HandleFunc("/api/stop", s.withAuth(s.handleStop))
	mux.HandleFunc("/api/status", s.withAuth(s.handleStatus))

	s.server = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	url := "http://" + s.addr + "/?token=" + s.token
	_ = openBrowser(url)

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = s.server.Shutdown(shutdownCtx)
	}()

	log.Printf("Symphony Jira Demo is running at %s", url)
	return s.server.Serve(ln)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("token") != s.token {
		http.Error(w, "missing launcher token", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = indexTemplate.Execute(w, map[string]string{"Token": s.token})
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, response{OK: false, Message: "method not allowed"})
		return
	}
	s.mu.Lock()
	cfg := s.lastConfig
	s.mu.Unlock()

	stored := s.loadCredentials()
	if strings.TrimSpace(cfg.Email) == "" {
		cfg.Email = stored.Email
	}
	if strings.TrimSpace(stored.APIToken) != "" {
		cfg.APIToken = maskedAPIToken
	} else {
		cfg.APIToken = ""
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleOpenBoard(w http.ResponseWriter, r *http.Request) {
	cfg, ok := decodeConfig(w, r)
	if !ok {
		return
	}
	if _, err := jira.ParseBoardURL(cfg.BoardURL); err != nil {
		writeJSON(w, http.StatusBadRequest, response{OK: false, Message: err.Error()})
		return
	}
	if err := openBrowser(cfg.BoardURL); err != nil {
		writeJSON(w, http.StatusInternalServerError, response{OK: false, Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, response{OK: true, Message: "Opened Jira board"})
}

func (s *Server) handleBoardStatuses(w http.ResponseWriter, r *http.Request) {
	cfg, ok := decodeConfig(w, r)
	if !ok {
		return
	}
	target, client, _, ok := s.clientFromConfig(w, cfg)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	statuses, err := client.BoardStatuses(ctx, target.BoardID)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, response{OK: false, Message: err.Error()})
		return
	}
	if len(statuses) == 0 {
		writeJSON(w, http.StatusNotFound, response{OK: false, Message: "no statuses found for this board"})
		return
	}
	writeJSON(w, http.StatusOK, response{OK: true, Message: "Loaded board statuses", Detail: statuses})
}

func (s *Server) handleReset(w http.ResponseWriter, r *http.Request) {
	cfg, ok := decodeConfig(w, r)
	if !ok {
		return
	}
	target, client, _, ok := s.clientFromConfig(w, cfg)
	if !ok {
		return
	}
	todoNames := splitStatuses(cfg.TodoStatus, []string{"To Do", "TODO"})
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	results, err := client.ResetBoard(ctx, target.BoardID, todoNames)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, response{OK: false, Message: err.Error()})
		return
	}
	failures := 0
	for _, result := range results {
		if result.Error != "" {
			failures++
		}
	}
	msg := fmt.Sprintf("Reset attempted for %d issues", len(results))
	if failures > 0 {
		msg = fmt.Sprintf("Reset attempted for %d issues. %d need a valid Jira transition to To Do.", len(results), failures)
	}
	writeJSON(w, http.StatusOK, response{OK: failures == 0, Message: msg, Detail: results})
}

func (s *Server) handleStart(w http.ResponseWriter, r *http.Request) {
	cfg, ok := decodeConfig(w, r)
	if !ok {
		return
	}
	target, _, resolved, ok := s.clientFromConfig(w, cfg)
	if !ok {
		return
	}
	cfg = resolved
	if strings.TrimSpace(cfg.SymphonyCommand) == "" {
		cfg.SymphonyCommand = symphony.DefaultCommand()
	}
	workspaceRoot := symphony.DefaultWorkspaceRoot(target.ProjectKey)
	workflowPath, err := s.runner.Start(context.Background(), symphony.Config{
		BoardURL:       cfg.BoardURL,
		Endpoint:       target.Endpoint,
		ProjectKey:     target.ProjectKey,
		Email:          cfg.Email,
		APIToken:       cfg.APIToken,
		ActiveStatus:   firstStatus(cfg.ActiveStatus, "In Progress"),
		TerminalStatus: firstStatus(cfg.TerminalStatus, "Done"),
		WorkspaceRoot:  workspaceRoot,
		ProjectRepo:    strings.TrimSpace(cfg.ProjectRepo),
		Command:        strings.TrimSpace(cfg.SymphonyCommand),
		Port:           4050,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, response{OK: false, Message: err.Error()})
		return
	}
	s.mu.Lock()
	s.workspaceRoot = workspaceRoot
	s.mu.Unlock()
	_ = openBrowser(cfg.BoardURL)
	writeJSON(w, http.StatusOK, response{OK: true, Message: "Started Symphony. Move Jira issues to In Progress to dispatch them.", Detail: map[string]string{"workflowPath": workflowPath, "workspaceRoot": workspaceRoot}})
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, response{OK: false, Message: "method not allowed"})
		return
	}
	if err := s.runner.Stop(); err != nil {
		writeJSON(w, http.StatusInternalServerError, response{OK: false, Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, response{OK: true, Message: "Stopped Symphony"})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	workspaceRoot := s.currentWorkspaceRoot()
	writeJSON(w, http.StatusOK, map[string]any{
		"running":       s.runner.Running(),
		"logs":          s.runner.Logs(),
		"workspaceRoot": workspaceRoot,
		"recentFiles":   recentWorkspaceFiles(workspaceRoot, time.Now(), 8),
	})
}

func (s *Server) clientFromConfig(w http.ResponseWriter, cfg formConfig) (jira.BoardTarget, jira.Client, formConfig, bool) {
	target, err := jira.ParseBoardURL(cfg.BoardURL)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, response{OK: false, Message: err.Error()})
		return jira.BoardTarget{}, jira.Client{}, formConfig{}, false
	}
	if target.ProjectKey == "" {
		writeJSON(w, http.StatusBadRequest, response{OK: false, Message: "board URL must include a project key"})
		return jira.BoardTarget{}, jira.Client{}, formConfig{}, false
	}

	resolved, err := s.resolveCredentials(cfg)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, response{OK: false, Message: err.Error()})
		return jira.BoardTarget{}, jira.Client{}, formConfig{}, false
	}
	if strings.TrimSpace(resolved.Email) == "" || strings.TrimSpace(resolved.APIToken) == "" {
		writeJSON(w, http.StatusBadRequest, response{OK: false, Message: "Jira email and API token are required"})
		return jira.BoardTarget{}, jira.Client{}, formConfig{}, false
	}

	s.mu.Lock()
	s.lastConfig = resolved
	s.lastConfig.APIToken = ""
	s.mu.Unlock()

	client := s.jiraClientFactory(target.Endpoint, strings.TrimSpace(resolved.Email), strings.TrimSpace(resolved.APIToken))
	return target, client, resolved, true
}

func (s *Server) currentWorkspaceRoot() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(s.workspaceRoot) != "" {
		return s.workspaceRoot
	}
	if target, err := jira.ParseBoardURL(s.lastConfig.BoardURL); err == nil {
		return symphony.DefaultWorkspaceRoot(target.ProjectKey)
	}
	return symphony.DefaultWorkspaceRoot()
}

func (s *Server) resolveCredentials(cfg formConfig) (formConfig, error) {
	stored := s.loadCredentials()
	resolved := cfg
	resolved.Email = strings.TrimSpace(resolved.Email)
	resolved.APIToken = strings.TrimSpace(resolved.APIToken)

	if resolved.Email == "" {
		resolved.Email = stored.Email
	}
	if resolved.APIToken == "" || isMaskedAPIToken(resolved.APIToken) {
		resolved.APIToken = stored.APIToken
	}

	storedIncomplete := strings.TrimSpace(stored.Email) == "" || strings.TrimSpace(stored.APIToken) == ""
	storedMatchesResolved := strings.TrimSpace(stored.Email) == resolved.Email && strings.TrimSpace(stored.APIToken) == resolved.APIToken
	if storedIncomplete && !storedMatchesResolved && resolved.Email != "" && resolved.APIToken != "" {
		if err := s.credentialStore.Save(credentials{Email: resolved.Email, APIToken: resolved.APIToken}); err != nil {
			return formConfig{}, err
		}
	}
	return resolved, nil
}

func (s *Server) loadCredentials() credentials {
	if s.credentialStore == nil {
		return credentials{}
	}
	stored, err := s.credentialStore.Load()
	if err != nil {
		return credentials{}
	}
	stored.Email = strings.TrimSpace(stored.Email)
	stored.APIToken = strings.TrimSpace(stored.APIToken)
	return stored
}

func decodeConfig(w http.ResponseWriter, r *http.Request) (formConfig, bool) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, response{OK: false, Message: "method not allowed"})
		return formConfig{}, false
	}
	var cfg formConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeJSON(w, http.StatusBadRequest, response{OK: false, Message: "invalid request"})
		return formConfig{}, false
	}
	return cfg, true
}

func (s *Server) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Launcher-Token") != s.token {
			writeJSON(w, http.StatusForbidden, response{OK: false, Message: "missing launcher token"})
			return
		}
		next(w, r)
	}
}

func splitStatuses(value string, fallback []string) []string {
	var out []string
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	if len(out) == 0 {
		return fallback
	}
	return out
}

func firstStatus(value, fallback string) string {
	statuses := splitStatuses(value, []string{fallback})
	return statuses[0]
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func recentWorkspaceFiles(root string, now time.Time, limit int) []recentFile {
	if limit <= 0 || strings.TrimSpace(root) == "" {
		return nil
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return nil
	}

	files := make([]recentFile, 0, limit)
	visited := 0
	const maxVisited = 2500

	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if path == root {
			return nil
		}
		name := entry.Name()
		if entry.IsDir() {
			if shouldSkipRecentFileDir(name) {
				return filepath.SkipDir
			}
			return nil
		}
		visited++
		if visited > maxVisited {
			return filepath.SkipAll
		}
		if shouldSkipRecentFile(name) {
			return nil
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		files = append(files, recentFile{
			Path:          filepath.ToSlash(rel),
			ModifiedAt:    info.ModTime().UnixMilli(),
			ModifiedAgo:   formatAge(now.Sub(info.ModTime())),
			WorkspaceRoot: root,
		})
		return nil
	})

	sort.Slice(files, func(i, j int) bool {
		if files[i].ModifiedAt == files[j].ModifiedAt {
			return files[i].Path < files[j].Path
		}
		return files[i].ModifiedAt > files[j].ModifiedAt
	})
	if len(files) > limit {
		files = files[:limit]
	}
	return files
}

func shouldSkipRecentFileDir(name string) bool {
	switch name {
	case ".git", "node_modules", "dist", "build", "target", "_build", "deps", ".cache", ".next", ".venv":
		return true
	default:
		return strings.HasPrefix(name, ".") && name != ".github"
	}
}

func shouldSkipRecentFile(name string) bool {
	if strings.HasSuffix(name, "~") || strings.HasSuffix(name, ".swp") || strings.HasSuffix(name, ".tmp") {
		return true
	}
	return false
}

func formatAge(age time.Duration) string {
	if age < 0 {
		age = 0
	}
	seconds := int(age.Round(time.Second).Seconds())
	if seconds < 60 {
		return fmt.Sprintf("%ds ago", seconds)
	}
	minutes := seconds / 60
	if minutes < 60 {
		return fmt.Sprintf("%dm ago", minutes)
	}
	hours := minutes / 60
	if hours < 24 {
		return fmt.Sprintf("%dh ago", hours)
	}
	return fmt.Sprintf("%dd ago", hours/24)
}

func randomToken() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func openBrowser(rawURL string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", rawURL)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL)
	default:
		cmd = exec.Command("xdg-open", rawURL)
	}
	return cmd.Start()
}

var indexTemplate = template.Must(template.New("index").Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Symphony Jira Demo</title>
  <style>
    :root {
      color-scheme: light;
      --page: #f7f7f8;
      --page-soft: #fbfbfc;
      --page-deep: #ececf1;
      --card: rgba(255, 255, 255, 0.94);
      --card-muted: #f3f4f6;
      --ink: #202123;
      --muted: #6e6e80;
      --line: #ececf1;
      --line-strong: #d9d9e3;
      --accent: #10a37f;
      --accent-ink: #0f513f;
      --accent-soft: #e8faf4;
      --danger: #b42318;
      --danger-soft: #fef3f2;
      --terminal: #111318;
      --terminal-soft: #1b1f27;
      --terminal-text: #d8dee9;
      --terminal-muted: #8892a6;
      --shadow-sm: 0 1px 2px rgba(16, 24, 40, 0.05);
      --shadow-lg: 0 20px 50px rgba(15, 23, 42, 0.08);
    }

    * { box-sizing: border-box; }
    html { background: var(--page); }
    body {
      margin: 0;
      min-height: 100vh;
      background:
        radial-gradient(circle at top, rgba(16, 163, 127, 0.12) 0%, rgba(16, 163, 127, 0) 30%),
        linear-gradient(180deg, var(--page-soft) 0%, var(--page) 24%, #f3f4f6 100%);
      color: var(--ink);
      font-family: "Sohne", "SF Pro Text", "Helvetica Neue", "Segoe UI", sans-serif;
      line-height: 1.5;
    }

    main.app-shell {
      max-width: 1280px;
      margin: 0 auto;
      padding: 2rem 1rem 3.5rem;
    }

    .dashboard-shell { display: grid; gap: 1rem; }

    .hero-card,
    .section-card,
    .metric-card {
      background: var(--card);
      border: 1px solid rgba(217, 217, 227, 0.82);
      box-shadow: var(--shadow-sm);
      backdrop-filter: blur(18px);
    }

    .hero-card {
      border-radius: 28px;
      padding: clamp(1.25rem, 3vw, 2rem);
      box-shadow: var(--shadow-lg);
    }

    .hero-grid {
      display: grid;
      grid-template-columns: minmax(0, 1fr) auto;
      gap: 1.25rem;
      align-items: start;
    }

    .eyebrow {
      margin: 0;
      color: var(--muted);
      text-transform: uppercase;
      letter-spacing: 0.08em;
      font-size: 0.76rem;
      font-weight: 600;
    }

    .hero-title {
      margin: 0.35rem 0 0;
      font-size: clamp(2rem, 4vw, 3.25rem);
      line-height: 0.98;
      letter-spacing: -0.04em;
    }

    .hero-copy {
      margin: 0.75rem 0 0;
      max-width: 48rem;
      color: var(--muted);
      font-size: 1rem;
    }

    .status-stack {
      display: grid;
      justify-items: end;
      gap: 0.55rem;
      min-width: min(100%, 12rem);
    }

    .status-badge {
      display: inline-flex;
      align-items: center;
      gap: 0.45rem;
      min-height: 2rem;
      padding: 0.35rem 0.78rem;
      border-radius: 999px;
      border: 1px solid var(--line);
      background: var(--accent-soft);
      color: var(--accent-ink);
      font-size: 0.82rem;
      font-weight: 700;
      letter-spacing: 0.01em;
    }

    .status-badge-dot {
      width: 0.52rem;
      height: 0.52rem;
      border-radius: 999px;
      background: currentColor;
      opacity: 0.9;
    }

    .metric-grid {
      display: grid;
      gap: 0.85rem;
      grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
    }

    .metric-card {
      border-radius: 22px;
      padding: 1rem 1.05rem 1.1rem;
    }

    .metric-label {
      margin: 0;
      color: var(--muted);
      font-size: 0.82rem;
      font-weight: 600;
      letter-spacing: 0.01em;
    }

    .metric-value {
      margin: 0.35rem 0 0;
      font-size: clamp(1.45rem, 2vw, 2rem);
      line-height: 1.05;
      letter-spacing: -0.03em;
    }

    .section-grid {
      display: grid;
      grid-template-columns: minmax(320px, 0.92fr) minmax(420px, 1.25fr);
      gap: 1rem;
      align-items: start;
    }

    .section-card {
      border-radius: 24px;
      padding: 1.15rem;
    }

    .section-header {
      display: flex;
      justify-content: space-between;
      align-items: flex-start;
      gap: 1rem;
      flex-wrap: wrap;
      margin-bottom: 0.85rem;
    }

    .section-title {
      margin: 0;
      font-size: 1.08rem;
      line-height: 1.2;
      letter-spacing: -0.02em;
    }

    .section-copy {
      margin: 0.35rem 0 0;
      color: var(--muted);
      font-size: 0.94rem;
    }

    label {
      display: block;
      margin: 0.85rem 0 0.38rem;
      color: var(--ink);
      font-size: 0.83rem;
      font-weight: 650;
      letter-spacing: 0.01em;
    }

    input,
    select {
      width: 100%;
      min-height: 2.75rem;
      border: 1px solid var(--line-strong);
      border-radius: 14px;
      padding: 0.72rem 0.85rem;
      background: rgba(255, 255, 255, 0.8);
      color: var(--ink);
      font: inherit;
      box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.6);
    }

    input:focus,
    select:focus {
      outline: 2px solid rgba(16, 163, 127, 0.18);
      border-color: rgba(16, 163, 127, 0.55);
    }

    .grid {
      display: grid;
      grid-template-columns: repeat(3, minmax(0, 1fr));
      gap: 0.75rem;
    }

    .hint {
      margin-top: 0.5rem;
      color: var(--muted);
      font-size: 0.82rem;
    }

    .credential-toggle {
      width: 100%;
      display: flex;
      justify-content: space-between;
      align-items: center;
      gap: 0.75rem;
      margin-top: 1rem;
      padding: 0.78rem 0.9rem;
      border: 1px solid var(--line-strong);
      background: var(--card);
      color: var(--ink);
      border-radius: 16px;
      box-shadow: var(--shadow-sm);
      text-align: left;
    }

    .credential-toggle:hover {
      transform: none;
      box-shadow: var(--shadow-sm);
    }

    .credential-toggle-meta {
      color: var(--muted);
      font-size: 0.82rem;
      font-weight: 600;
    }

    .credential-panel[hidden] {
      display: none;
    }

    .actions {
      display: flex;
      flex-wrap: wrap;
      gap: 0.65rem;
      margin-top: 1.15rem;
    }

    button {
      appearance: none;
      border: 1px solid var(--accent);
      background: var(--accent);
      color: white;
      border-radius: 999px;
      padding: 0.72rem 1.08rem;
      cursor: pointer;
      font: inherit;
      font-weight: 650;
      letter-spacing: -0.01em;
      box-shadow: 0 8px 20px rgba(16, 163, 127, 0.18);
      transition: transform 140ms ease, box-shadow 140ms ease, background 140ms ease, border-color 140ms ease;
    }

    button:hover {
      transform: translateY(-1px);
      box-shadow: 0 12px 24px rgba(16, 163, 127, 0.22);
    }

    button.secondary {
      background: var(--card);
      color: var(--ink);
      border-color: var(--line-strong);
      box-shadow: var(--shadow-sm);
    }

    button.danger {
      background: white;
      color: var(--danger);
      border-color: #f6d3cf;
      box-shadow: var(--shadow-sm);
    }

    .state-badge {
      display: inline-flex;
      align-items: center;
      min-height: 1.85rem;
      padding: 0.3rem 0.68rem;
      border-radius: 999px;
      border: 1px solid var(--line);
      background: var(--card-muted);
      color: var(--ink);
      font-size: 0.8rem;
      font-weight: 600;
      line-height: 1;
    }

    .state-badge-active {
      background: var(--accent-soft);
      border-color: rgba(16, 163, 127, 0.18);
      color: var(--accent-ink);
    }

    .activity-card {
      border-radius: 24px;
      padding: 1.15rem;
    }

    .activity-list {
      display: grid;
      gap: 0.55rem;
      margin-top: 0.85rem;
    }

    .activity-row {
      display: grid;
      grid-template-columns: minmax(0, 1fr) auto;
      gap: 0.75rem;
      align-items: center;
      padding: 0.72rem 0.82rem;
      border: 1px solid var(--line);
      border-radius: 16px;
      background: rgba(255, 255, 255, 0.72);
      box-shadow: var(--shadow-sm);
    }

    .activity-row:first-child {
      border-color: rgba(16, 163, 127, 0.3);
      background: linear-gradient(180deg, rgba(232, 250, 244, 0.95), rgba(255, 255, 255, 0.78));
    }

    .activity-path {
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
      font-family: "Sohne Mono", "SFMono-Regular", "SF Mono", Consolas, monospace;
      font-size: 0.86rem;
      color: var(--ink);
    }

    .activity-age {
      color: var(--muted);
      font-size: 0.8rem;
      font-weight: 650;
      white-space: nowrap;
    }

    .activity-empty {
      margin: 0.85rem 0 0;
      padding: 0.78rem 0.85rem;
      border-radius: 16px;
      background: var(--card-muted);
      color: var(--muted);
      font-size: 0.9rem;
    }

    code.inline-path {
      font-family: "Sohne Mono", "SFMono-Regular", "SF Mono", Consolas, monospace;
      font-size: 0.82em;
      color: var(--accent-ink);
      overflow-wrap: anywhere;
    }

    .terminal-card {
      overflow: hidden;
      padding: 0;
    }

    .terminal-frame {
      border-radius: 24px;
      background: var(--terminal);
      border: 1px solid #242a35;
      box-shadow: 0 22px 60px rgba(15, 23, 42, 0.14);
      overflow: hidden;
    }

    .terminal-topbar {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 1rem;
      padding: 0.82rem 1rem;
      background: linear-gradient(180deg, #202631 0%, #171b23 100%);
      border-bottom: 1px solid #2c3340;
      color: var(--terminal-muted);
      font-size: 0.82rem;
    }

    .traffic-lights {
      display: inline-flex;
      gap: 0.45rem;
      align-items: center;
    }

    .traffic-lights span {
      width: 0.72rem;
      height: 0.72rem;
      border-radius: 999px;
      display: block;
    }

    .red { background: #ff5f57; }
    .yellow { background: #ffbd2e; }
    .green { background: #28c840; }

    .terminal-title {
      font-family: "Sohne Mono", "SFMono-Regular", "SF Mono", Consolas, monospace;
      color: #d8dee9;
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
    }

    pre.terminal-output {
      margin: 0;
      min-height: 440px;
      max-height: 560px;
      overflow: auto;
      padding: 1rem;
      background:
        radial-gradient(circle at top left, rgba(16, 163, 127, 0.12), transparent 34%),
        var(--terminal);
      color: var(--terminal-text);
      white-space: pre-wrap;
      word-break: break-word;
      font-family: "Sohne Mono", "SFMono-Regular", "SF Mono", Consolas, monospace;
      font-size: 0.88rem;
      line-height: 1.55;
      font-variant-numeric: tabular-nums slashed-zero;
    }

    .prompt { color: #7ee7c3; }
    .muted { color: var(--muted); }

    @media (max-width: 960px) {
      .section-grid { grid-template-columns: 1fr; }
      .hero-grid { grid-template-columns: 1fr; }
      .status-stack { justify-items: start; }
    }

    @media (max-width: 640px) {
      main.app-shell { padding: 1rem 0.85rem 2rem; }
      .grid { grid-template-columns: 1fr; }
      .hero-card, .section-card, .terminal-frame { border-radius: 20px; }
    }
  </style>
</head>
<body>
<main class="app-shell">
  <div class="dashboard-shell">
    <section class="hero-card">
      <div class="hero-grid">
        <div>
          <p class="eyebrow">Symphony Elixir control room</p>
          <h1 class="hero-title">Jira demo launcher</h1>
          <p class="hero-copy">Reset the board, start Symphony, then move Jira tickets into In Progress when you want the run to pick them up. The terminal panel shows the launcher and Symphony process output in one place.</p>
        </div>
        <div class="status-stack">
          <div class="status-badge"><span class="status-badge-dot"></span><span id="runtimeState">Ready</span></div>
          <span class="state-badge state-badge-active" id="pickupBadge">Pickup: In Progress</span>
        </div>
      </div>
    </section>

    <section class="metric-grid">
      <div class="metric-card"><p class="metric-label">Board</p><p class="metric-value" id="boardMetric">CHK / 40</p></div>
      <div class="metric-card"><p class="metric-label">Reset target</p><p class="metric-value" id="resetMetric">To Do</p></div>
      <div class="metric-card"><p class="metric-label">Terminal state</p><p class="metric-value" id="doneMetric">Done</p></div>
    </section>

    <section class="section-card activity-card">
      <div class="section-header">
        <div>
          <h2 class="section-title">Recent workspace activity</h2>
          <p class="section-copy">Latest files touched under <code class="inline-path" id="workspaceRoot">workspace root</code>. The newest edit stays on top.</p>
        </div>
        <span class="state-badge" id="activityCount">No edits yet</span>
      </div>
      <div id="recentFiles" class="activity-list"><p class="activity-empty">Waiting for Symphony to create or edit files.</p></div>
    </section>

    <section class="section-grid">
      <div class="section-card">
        <div class="section-header">
          <div>
            <h2 class="section-title">Run setup</h2>
            <p class="section-copy">Keep it boring: point at the board, reset, then start the watcher.</p>
          </div>
        </div>

        <label for="boardUrl">Jira board URL</label>
        <input id="boardUrl" autocomplete="off" oninput="refreshMetrics()" onchange="loadBoardStatuses()">

        <div class="grid">
          <div><label for="todoStatus">Reset status</label><select id="todoStatus" onchange="refreshMetrics()"></select></div>
          <div><label for="activeStatus">Pickup status</label><select id="activeStatus" onchange="refreshMetrics()"></select></div>
          <div><label for="terminalStatus">Done status</label><select id="terminalStatus" onchange="refreshMetrics()"></select></div>
        </div>
        <div class="hint">Status options are loaded from the selected Jira board when credentials are available.</div>

        <button id="credentialToggle" class="credential-toggle" type="button" onclick="toggleCredentials()" aria-expanded="false" aria-controls="credentialPanel">
          <span>Jira credentials</span>
          <span id="credentialSummary" class="credential-toggle-meta">Checking</span>
        </button>
        <div id="credentialPanel" class="credential-panel" hidden>
          <label for="email">Jira email</label>
          <input id="email" autocomplete="username" placeholder="you@example.com" onchange="loadBoardStatuses(); updateCredentialDisclosure()">

          <label for="apiToken">Jira API token</label>
          <input id="apiToken" type="password" autocomplete="off" placeholder="Paste token for this demo run" onchange="loadBoardStatuses(); updateCredentialDisclosure()">
          <div class="hint">On macOS, the launcher reads saved Jira credentials from Keychain and masks the token here. A pasted token overrides Keychain for this run. It is saved only when Keychain has no complete Jira credential yet.</div>
        </div>

        <label for="projectRepo">Optional project repo path</label>
        <input id="projectRepo" placeholder="Leave blank for a lightweight demo workspace">

        <label for="symphonyCommand">Symphony command</label>
        <input id="symphonyCommand">

        <div class="actions">
          <button onclick="openBoard()">Open board</button>
          <button class="secondary" onclick="resetBoard()">Reset board</button>
          <button onclick="startSymphony()">Start Symphony</button>
          <button class="danger" onclick="stopSymphony()">Stop</button>
        </div>
      </div>

      <div class="terminal-frame">
        <div class="terminal-topbar">
          <div class="traffic-lights"><span class="red"></span><span class="yellow"></span><span class="green"></span></div>
          <div class="terminal-title">symphony-jira-demo</div>
          <div id="terminalClock">--:--:--</div>
        </div>
        <pre id="logs" class="terminal-output"></pre>
      </div>
    </section>
  </div>
</main>
<script>
const token = "{{ .Token }}";
const ids = ["boardUrl", "email", "apiToken", "todoStatus", "activeStatus", "terminalStatus", "projectRepo", "symphonyCommand"];
let localLines = [];
let lastProcessLog = "";
let lastRecentFiles = [];
let lastWorkspaceRoot = "";
const fallbackStatuses = {
  todoStatus: "To Do",
  activeStatus: "In Progress",
  terminalStatus: "Done"
};

function value(id) { return document.getElementById(id).value; }
function now() { return new Date().toLocaleTimeString(); }
function terminalLine(text) { return "[" + now() + "] " + text; }
function setStatus(text) {
  document.getElementById("runtimeState").textContent = text;
  appendLocal(text);
}
function appendLocal(text) {
  localLines.push(terminalLine(text));
  if (localLines.length > 80) localLines = localLines.slice(localLines.length - 80);
  renderTerminal();
}
function renderRecentFiles() {
  const rootEl = document.getElementById("workspaceRoot");
  rootEl.textContent = lastWorkspaceRoot || "workspace root";
  const countEl = document.getElementById("activityCount");
  const listEl = document.getElementById("recentFiles");
  listEl.innerHTML = "";
  if (!lastRecentFiles.length) {
    countEl.textContent = "No edits yet";
    const empty = document.createElement("p");
    empty.className = "activity-empty";
    empty.textContent = "Waiting for Symphony to create or edit files.";
    listEl.appendChild(empty);
    return;
  }
  countEl.textContent = lastRecentFiles.length + " recent";
  lastRecentFiles.forEach(file => {
    const row = document.createElement("div");
    row.className = "activity-row";
    const path = document.createElement("div");
    path.className = "activity-path";
    path.textContent = file.path || "unknown file";
    path.title = file.path || "";
    const age = document.createElement("div");
    age.className = "activity-age";
    age.textContent = file.modifiedAgo || "just now";
    row.appendChild(path);
    row.appendChild(age);
    listEl.appendChild(row);
  });
}
function renderTerminal() {
  const header = [
    "Symphony Jira Demo",
    "Board: " + value("boardUrl"),
    "Reset: " + value("todoStatus") + " | Pickup: " + value("activeStatus") + " | Done: " + value("terminalStatus"),
    ""
  ].join("\n");
  const processLog = lastProcessLog ? "\n" + lastProcessLog : "\nWaiting for Symphony process output...\n";
  const content = header + localLines.join("\n") + "\n" + processLog;
  const el = document.getElementById("logs");
  el.textContent = content;
  el.scrollTop = el.scrollHeight;
}
function config() {
  return {
    boardUrl: value("boardUrl"), email: value("email"), apiToken: value("apiToken"),
    todoStatus: value("todoStatus"), activeStatus: value("activeStatus"), terminalStatus: value("terminalStatus"),
    projectRepo: value("projectRepo"), symphonyCommand: value("symphonyCommand")
  };
}
async function api(path, body) {
  appendLocal("POST " + path);
  const res = await fetch(path, {method: "POST", headers: {"Content-Type": "application/json", "X-Launcher-Token": token}, body: JSON.stringify(body || config())});
  const data = await res.json();
  if (!res.ok || !data.ok) throw new Error(data.message || "Request failed");
  return data;
}
async function loadConfig() {
  seedStatusDropdowns();
  const res = await fetch("/api/config", {headers: {"X-Launcher-Token": token}});
  const data = await res.json();
  ids.forEach(id => { if (data[id] !== undefined) setFieldValue(id, data[id]); });
  updateCredentialDisclosure();
  refreshMetrics();
  renderRecentFiles();
  appendLocal("Launcher ready. Open the board or reset it to begin.");
  await loadBoardStatuses();
}
function setFieldValue(id, fieldValue) {
  const el = document.getElementById(id);
  if (!el) return;
  if (el.tagName === "SELECT") {
    ensureOption(el, fieldValue);
  }
  el.value = fieldValue;
}
function seedStatusDropdowns() {
  Object.keys(fallbackStatuses).forEach(id => setDropdownOptions(id, [fallbackStatuses[id]], fallbackStatuses[id]));
}
function ensureOption(select, optionValue) {
  if (!optionValue) return;
  const exists = Array.from(select.options).some(option => option.value === optionValue);
  if (!exists) select.add(new Option(optionValue, optionValue));
}
function setDropdownOptions(id, options, selected) {
  const select = document.getElementById(id);
  const next = Array.from(new Set([selected, fallbackStatuses[id], ...options].filter(Boolean)));
  select.innerHTML = "";
  next.forEach(optionValue => select.add(new Option(optionValue, optionValue)));
  select.value = selected || fallbackStatuses[id] || next[0] || "";
}
function hasCompleteCredentials() {
  return Boolean(value("email") && value("apiToken"));
}
function setCredentialsExpanded(expanded) {
  const panel = document.getElementById("credentialPanel");
  const toggle = document.getElementById("credentialToggle");
  panel.hidden = !expanded;
  toggle.setAttribute("aria-expanded", expanded ? "true" : "false");
}
function updateCredentialDisclosure() {
  const complete = hasCompleteCredentials();
  setCredentialsExpanded(!complete);
  document.getElementById("credentialSummary").textContent = complete ? "Configured" : "Required";
}
function toggleCredentials() {
  const panel = document.getElementById("credentialPanel");
  setCredentialsExpanded(panel.hidden);
}
async function loadBoardStatuses() {
  if (!value("boardUrl") || !value("email") || !value("apiToken")) return;
  try {
    const data = await api("/api/board-statuses");
    const statuses = Array.isArray(data.detail) ? data.detail : [];
    if (statuses.length === 0) return;
    ["todoStatus", "activeStatus", "terminalStatus"].forEach(id => setDropdownOptions(id, statuses, value(id)));
    refreshMetrics();
    appendLocal("Loaded " + statuses.length + " statuses from the board.");
  } catch (e) {
    appendLocal("Could not load board statuses: " + e.message);
  }
}
function refreshMetrics() {
  const board = value("boardUrl");
  const match = board.match(/projects\/([^/]+)\/boards\/(\d+)/);
  document.getElementById("boardMetric").textContent = match ? match[1] + " / " + match[2] : "Board URL";
  document.getElementById("resetMetric").textContent = value("todoStatus") || "To Do";
  document.getElementById("doneMetric").textContent = value("terminalStatus") || "Done";
  document.getElementById("pickupBadge").textContent = "Pickup: " + (value("activeStatus") || "In Progress");
  renderTerminal();
}
async function openBoard() {
  try { setStatus((await api("/api/open-board")).message); } catch (e) { setStatus(e.message); }
}
async function resetBoard() {
  try {
    const data = await api("/api/reset");
    setStatus(data.message);
    if (data.detail) appendLocal("Reset results: " + JSON.stringify(data.detail, null, 2));
    await poll();
  } catch (e) { setStatus(e.message); }
}
async function startSymphony() {
  try {
    const data = await api("/api/start");
    setStatus(data.message);
    if (data.detail && data.detail.workflowPath) appendLocal("Workflow: " + data.detail.workflowPath);
    await poll();
  } catch (e) { setStatus(e.message); }
}
async function stopSymphony() {
  try { setStatus((await api("/api/stop", {})).message); await poll(); } catch (e) { setStatus(e.message); }
}
async function poll() {
  document.getElementById("terminalClock").textContent = now();
  const res = await fetch("/api/status", {headers: {"X-Launcher-Token": token}});
  const data = await res.json();
  lastProcessLog = data.logs || "";
  lastWorkspaceRoot = data.workspaceRoot || "";
  lastRecentFiles = Array.isArray(data.recentFiles) ? data.recentFiles : [];
  if (data.running) document.getElementById("runtimeState").textContent = "Running";
  renderRecentFiles();
  renderTerminal();
}
loadConfig();
setInterval(poll, 3000);
</script>
</body>
</html>`))
