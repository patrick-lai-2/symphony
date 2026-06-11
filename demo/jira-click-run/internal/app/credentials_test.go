package app

import "testing"

func TestResolveCredentialsUsesStoredValuesForEmptyOrMaskedToken(t *testing.T) {
	server := New()
	store := &fakeCredentialStore{stored: credentials{Email: "stored@example.com", APIToken: "stored-token"}}
	server.credentialStore = store

	cfg, err := server.resolveCredentials(formConfig{APIToken: maskedAPIToken})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Email != "stored@example.com" {
		t.Fatalf("email = %q", cfg.Email)
	}
	if cfg.APIToken != "stored-token" {
		t.Fatalf("api token = %q", cfg.APIToken)
	}
	if store.saved != nil {
		t.Fatalf("expected no keychain write, got %#v", store.saved)
	}
}

func TestResolveCredentialsUsesStoredTokenWhenEmailIsFilledAndTokenIsMasked(t *testing.T) {
	server := New()
	store := &fakeCredentialStore{stored: credentials{APIToken: "stored-token"}}
	server.credentialStore = store

	cfg, err := server.resolveCredentials(formConfig{Email: "new@example.com", APIToken: maskedAPIToken})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Email != "new@example.com" || cfg.APIToken != "stored-token" {
		t.Fatalf("resolved config = %#v", cfg)
	}
	if store.saved == nil {
		t.Fatal("expected incomplete keychain credentials to be saved")
	}
	if *store.saved != (credentials{Email: "new@example.com", APIToken: "stored-token"}) {
		t.Fatalf("saved = %#v", *store.saved)
	}
}

func TestResolveCredentialsAllowsOverrideWithoutSavingOverStoredToken(t *testing.T) {
	server := New()
	store := &fakeCredentialStore{stored: credentials{Email: "stored@example.com", APIToken: "stored-token"}}
	server.credentialStore = store

	cfg, err := server.resolveCredentials(formConfig{Email: "override@example.com", APIToken: "override-token"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Email != "override@example.com" {
		t.Fatalf("email = %q", cfg.Email)
	}
	if cfg.APIToken != "override-token" {
		t.Fatalf("api token = %q", cfg.APIToken)
	}
	if store.saved != nil {
		t.Fatalf("expected no keychain write, got %#v", store.saved)
	}
}

func TestResolveCredentialsSavesWhenKeychainIsMissingCredentials(t *testing.T) {
	server := New()
	store := &fakeCredentialStore{}
	server.credentialStore = store

	cfg, err := server.resolveCredentials(formConfig{Email: "new@example.com", APIToken: "new-token"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Email != "new@example.com" || cfg.APIToken != "new-token" {
		t.Fatalf("resolved config = %#v", cfg)
	}
	if store.saved == nil {
		t.Fatal("expected credentials to be saved")
	}
	if *store.saved != (credentials{Email: "new@example.com", APIToken: "new-token"}) {
		t.Fatalf("saved = %#v", *store.saved)
	}
}

func TestResolveCredentialsSavesWhenTokenIsMissing(t *testing.T) {
	server := New()
	store := &fakeCredentialStore{stored: credentials{Email: "stored@example.com"}}
	server.credentialStore = store

	cfg, err := server.resolveCredentials(formConfig{APIToken: "new-token"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Email != "stored@example.com" || cfg.APIToken != "new-token" {
		t.Fatalf("resolved config = %#v", cfg)
	}
	if store.saved == nil {
		t.Fatal("expected credentials to be saved")
	}
	if *store.saved != (credentials{Email: "stored@example.com", APIToken: "new-token"}) {
		t.Fatalf("saved = %#v", *store.saved)
	}
}

func TestMaskedAPIToken(t *testing.T) {
	for _, value := range []string{maskedAPIToken, "********", "  " + maskedAPIToken + "  "} {
		if !isMaskedAPIToken(value) {
			t.Fatalf("expected %q to be masked", value)
		}
	}
	if isMaskedAPIToken("real-token") {
		t.Fatal("real token should not be treated as masked")
	}
}

type fakeCredentialStore struct {
	stored credentials
	saved  *credentials
}

func (s *fakeCredentialStore) Load() (credentials, error) {
	return s.stored, nil
}

func (s *fakeCredentialStore) Save(creds credentials) error {
	s.saved = &creds
	return nil
}
