package app

import (
	"bytes"
	"errors"
	"os/exec"
	"runtime"
	"strings"
)

const (
	jiraCredentialService = "Symphony Jira Demo"
	jiraEmailAccount      = "jira-email"
	maskedAPIToken        = "••••••••"
)

type credentials struct {
	Email    string
	APIToken string
}

type credentialStore interface {
	Load() (credentials, error)
	Save(credentials) error
}

type keychainCredentialStore struct{}

func (keychainCredentialStore) Load() (credentials, error) {
	if runtime.GOOS != "darwin" {
		return credentials{}, nil
	}

	email, _ := readGenericPassword(jiraCredentialService, jiraEmailAccount)
	token := ""
	if strings.TrimSpace(email) != "" {
		token, _ = readGenericPassword(jiraCredentialService, strings.TrimSpace(email))
	}
	if strings.TrimSpace(token) == "" {
		token, _ = readGenericPassword(jiraCredentialService, "jira-api-token")
	}

	return credentials{Email: strings.TrimSpace(email), APIToken: strings.TrimSpace(token)}, nil
}

func (keychainCredentialStore) Save(creds credentials) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	email := strings.TrimSpace(creds.Email)
	token := strings.TrimSpace(creds.APIToken)
	if email == "" || token == "" {
		return nil
	}
	if err := writeGenericPassword(jiraCredentialService, jiraEmailAccount, email); err != nil {
		return err
	}
	return writeGenericPassword(jiraCredentialService, email, token)
}

func readGenericPassword(service, account string) (string, error) {
	out, err := exec.Command("security", "find-generic-password", "-s", service, "-a", account, "-w").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func writeGenericPassword(service, account, password string) error {
	cmd := exec.Command("security", "add-generic-password", "-U", "-s", service, "-a", account, "-w", password)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return errors.New(msg)
		}
		return err
	}
	return nil
}

func isMaskedAPIToken(value string) bool {
	trimmed := strings.TrimSpace(value)
	return trimmed == maskedAPIToken || trimmed == "********"
}
