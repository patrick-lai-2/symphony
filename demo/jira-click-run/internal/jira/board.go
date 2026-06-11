package jira

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type BoardTarget struct {
	Endpoint   string
	BoardID    int
	ProjectKey string
}

type Issue struct {
	ID      string
	Key     string
	Summary string
	Status  string
}

type TransitionResult struct {
	IssueKey string `json:"issueKey"`
	From     string `json:"from"`
	To       string `json:"to"`
	Skipped  bool   `json:"skipped"`
	Error    string `json:"error,omitempty"`
}

type Client struct {
	Endpoint string
	Email    string
	Token    string
	HTTP     *http.Client
}

func ParseBoardURL(raw string) (BoardTarget, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return BoardTarget{}, fmt.Errorf("enter a full Jira board URL")
	}

	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	projectKey := ""
	boardID := 0
	for i, part := range parts {
		if part == "projects" && i+1 < len(parts) {
			projectKey = parts[i+1]
		}
		if part == "boards" && i+1 < len(parts) {
			parsed, err := strconv.Atoi(parts[i+1])
			if err != nil {
				return BoardTarget{}, fmt.Errorf("board id is not a number")
			}
			boardID = parsed
		}
	}
	if boardID == 0 {
		return BoardTarget{}, fmt.Errorf("could not find /boards/<id> in Jira URL")
	}

	return BoardTarget{Endpoint: u.Scheme + "://" + u.Host, BoardID: boardID, ProjectKey: projectKey}, nil
}

func (c Client) ListBoardIssues(ctx context.Context, boardID int) ([]Issue, error) {
	if boardID <= 0 {
		return nil, errors.New("board id is required")
	}

	var all []Issue
	startAt := 0
	for {
		path := fmt.Sprintf("/rest/agile/1.0/board/%d/issue?startAt=%d&maxResults=100&fields=summary,status", boardID, startAt)
		var page struct {
			Issues     []jiraIssue `json:"issues"`
			StartAt    int         `json:"startAt"`
			MaxResults int         `json:"maxResults"`
			Total      int         `json:"total"`
			IsLast     bool        `json:"isLast"`
		}
		if err := c.do(ctx, http.MethodGet, path, nil, &page); err != nil {
			return nil, err
		}
		for _, issue := range page.Issues {
			all = append(all, issue.normalized())
		}
		if page.IsLast || len(page.Issues) == 0 || startAt+page.MaxResults >= page.Total {
			return all, nil
		}
		startAt += page.MaxResults
	}
}

func (c Client) BoardStatuses(ctx context.Context, boardID int) ([]string, error) {
	if boardID <= 0 {
		return nil, errors.New("board id is required")
	}

	path := fmt.Sprintf("/rest/agile/1.0/board/%d/configuration", boardID)
	var body struct {
		ColumnConfig struct {
			Columns []struct {
				Statuses []struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"statuses"`
			} `json:"columns"`
		} `json:"columnConfig"`
	}
	if err := c.do(ctx, http.MethodGet, path, nil, &body); err != nil {
		return nil, err
	}

	var names []string
	seen := map[string]bool{}
	missingIDs := []string{}
	for _, column := range body.ColumnConfig.Columns {
		for _, status := range column.Statuses {
			name := strings.TrimSpace(status.Name)
			if name != "" {
				key := normalizeStatus(name)
				if !seen[key] {
					seen[key] = true
					names = append(names, name)
				}
				continue
			}
			id := strings.TrimSpace(status.ID)
			if id != "" {
				missingIDs = append(missingIDs, id)
			}
		}
	}

	for _, id := range missingIDs {
		name, err := c.statusName(ctx, id)
		if err != nil {
			continue
		}
		key := normalizeStatus(name)
		if key != "" && !seen[key] {
			seen[key] = true
			names = append(names, name)
		}
	}
	return names, nil
}

func (c Client) statusName(ctx context.Context, id string) (string, error) {
	path := fmt.Sprintf("/rest/api/3/status/%s", url.PathEscape(id))
	var body struct {
		Name string `json:"name"`
	}
	if err := c.do(ctx, http.MethodGet, path, nil, &body); err != nil {
		return "", err
	}
	return strings.TrimSpace(body.Name), nil
}

func (c Client) TransitionIssue(ctx context.Context, issueKey string, targetNames []string) (string, error) {
	transitions, err := c.transitions(ctx, issueKey)
	if err != nil {
		return "", err
	}

	for _, target := range targetNames {
		for _, transition := range transitions {
			if sameStatus(transition.To.Name, target) {
				payload := map[string]any{"transition": map[string]string{"id": transition.ID}}
				path := fmt.Sprintf("/rest/api/3/issue/%s/transitions", url.PathEscape(issueKey))
				if err := c.do(ctx, http.MethodPost, path, payload, nil); err != nil {
					return "", err
				}
				return transition.To.Name, nil
			}
		}
	}

	available := make([]string, 0, len(transitions))
	for _, transition := range transitions {
		available = append(available, transition.To.Name)
	}
	return "", fmt.Errorf("no transition from %s to one of %s. Available: %s", issueKey, strings.Join(targetNames, ", "), strings.Join(available, ", "))
}

func (c Client) ResetBoard(ctx context.Context, boardID int, todoNames []string) ([]TransitionResult, error) {
	issues, err := c.ListBoardIssues(ctx, boardID)
	if err != nil {
		return nil, err
	}

	results := make([]TransitionResult, 0, len(issues))
	for _, issue := range issues {
		result := TransitionResult{IssueKey: issue.Key, From: issue.Status}
		if statusIn(issue.Status, todoNames) {
			result.To = issue.Status
			result.Skipped = true
			results = append(results, result)
			continue
		}
		to, err := c.TransitionIssue(ctx, issue.Key, todoNames)
		if err != nil {
			result.Error = err.Error()
		} else {
			result.To = to
		}
		results = append(results, result)
	}
	return results, nil
}

func (c Client) transitions(ctx context.Context, issueKey string) ([]jiraTransition, error) {
	path := fmt.Sprintf("/rest/api/3/issue/%s/transitions", url.PathEscape(issueKey))
	var body struct {
		Transitions []jiraTransition `json:"transitions"`
	}
	if err := c.do(ctx, http.MethodGet, path, nil, &body); err != nil {
		return nil, err
	}
	return body.Transitions, nil
}

func (c Client) do(ctx context.Context, method, path string, requestBody any, responseBody any) error {
	if strings.TrimSpace(c.Endpoint) == "" || strings.TrimSpace(c.Email) == "" || strings.TrimSpace(c.Token) == "" {
		return errors.New("Jira endpoint, email, and API token are required")
	}

	var reader io.Reader
	if requestBody != nil {
		encoded, err := json.Marshal(requestBody)
		if err != nil {
			return err
		}
		reader = strings.NewReader(string(encoded))
	}

	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}

	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.Endpoint, "/")+path, reader)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.Email, c.Token)
	req.Header.Set("Accept", "application/json")
	if requestBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Jira API returned %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if responseBody == nil || len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, responseBody)
}

type jiraIssue struct {
	ID     string `json:"id"`
	Key    string `json:"key"`
	Fields struct {
		Summary string `json:"summary"`
		Status  struct {
			Name string `json:"name"`
		} `json:"status"`
	} `json:"fields"`
}

func (i jiraIssue) normalized() Issue {
	return Issue{ID: i.ID, Key: i.Key, Summary: i.Fields.Summary, Status: i.Fields.Status.Name}
}

type jiraTransition struct {
	ID string `json:"id"`
	To struct {
		Name string `json:"name"`
	} `json:"to"`
}

func statusIn(status string, candidates []string) bool {
	for _, candidate := range candidates {
		if sameStatus(status, candidate) {
			return true
		}
	}
	return false
}

func sameStatus(a, b string) bool {
	return normalizeStatus(a) == normalizeStatus(b)
}

func normalizeStatus(value string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(value))), " ")
}
