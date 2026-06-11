package jira

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseBoardURL(t *testing.T) {
	target, err := ParseBoardURL("https://plai2.atlassian.net/jira/software/projects/CHK/boards/40")
	if err != nil {
		t.Fatal(err)
	}
	if target.Endpoint != "https://plai2.atlassian.net" {
		t.Fatalf("endpoint = %q", target.Endpoint)
	}
	if target.ProjectKey != "CHK" {
		t.Fatalf("project key = %q", target.ProjectKey)
	}
	if target.BoardID != 40 {
		t.Fatalf("board id = %d", target.BoardID)
	}
}

func TestStatusMatching(t *testing.T) {
	if !sameStatus("In Progress", "in progress") {
		t.Fatal("expected case insensitive match")
	}
	if sameStatus("In Progress", "Done") {
		t.Fatal("expected different statuses not to match")
	}
}

func TestBoardStatusesUsesBoardConfigurationNames(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/agile/1.0/board/40/configuration" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"columnConfig": {"columns": [
				{"statuses": [{"name": "To Do"}, {"name": "In Progress"}]},
				{"statuses": [{"name": "Done"}, {"name": "done"}]}
			]}
		}`))
	}))
	defer server.Close()

	statuses, err := (Client{Endpoint: server.URL, Email: "user@example.com", Token: "token", HTTP: server.Client()}).BoardStatuses(context.Background(), 40)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"To Do", "In Progress", "Done"}
	if len(statuses) != len(want) {
		t.Fatalf("statuses = %#v", statuses)
	}
	for i := range want {
		if statuses[i] != want[i] {
			t.Fatalf("statuses = %#v", statuses)
		}
	}
}

func TestBoardStatusesResolvesStatusIDsWhenNamesAreMissing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/rest/agile/1.0/board/40/configuration":
			_, _ = w.Write([]byte(`{"columnConfig":{"columns":[{"statuses":[{"id":"1"},{"id":"2"}]}]}}`))
		case "/rest/api/3/status/1":
			_, _ = w.Write([]byte(`{"name":"To Do"}`))
		case "/rest/api/3/status/2":
			_, _ = w.Write([]byte(`{"name":"Done"}`))
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	statuses, err := (Client{Endpoint: server.URL, Email: "user@example.com", Token: "token", HTTP: server.Client()}).BoardStatuses(context.Background(), 40)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"To Do", "Done"}
	if len(statuses) != len(want) {
		t.Fatalf("statuses = %#v", statuses)
	}
	for i := range want {
		if statuses[i] != want[i] {
			t.Fatalf("statuses = %#v", statuses)
		}
	}
}
