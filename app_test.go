package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func newTestHandler(t *testing.T, config Config) (*Store, http.Handler) {
	t.Helper()
	store, err := NewStore(filepath.Join(t.TempDir(), "accounts.json"))
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	NewApp(store, config).RegisterRoutes(mux)
	return store, mux
}

func requestJSON(t *testing.T, handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	return recorder
}

func TestImportListAndExport(t *testing.T) {
	_, handler := newTestHandler(t, Config{})
	content := "first@example.com----mail-pass----client-secret----refresh-secret\ninvalid line"
	payload, _ := json.Marshal(map[string]string{"content": content, "delimiter": "----"})
	response := requestJSON(t, handler, http.MethodPost, "/api/accounts/import", string(payload))
	if response.Code != http.StatusOK {
		t.Fatalf("import status=%d body=%s", response.Code, response.Body.String())
	}

	response = requestJSON(t, handler, http.MethodGet, "/api/accounts", "")
	if response.Code != http.StatusOK {
		t.Fatalf("list status=%d", response.Code)
	}
	body := response.Body.String()
	for _, secret := range []string{"mail-pass", "client-secret", "refresh-secret"} {
		if strings.Contains(body, secret) {
			t.Fatalf("account list leaked %q: %s", secret, body)
		}
	}

	response = requestJSON(t, handler, http.MethodPost, "/api/accounts/export", `{"ids":[],"delimiter":"----"}`)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "first@example.com----mail-pass----client-secret----refresh-secret") {
		t.Fatalf("unexpected export: status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestBatchFetchAndRefreshTokenRenewal(t *testing.T) {
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/mail-all" || r.Method != http.MethodPost {
			t.Fatalf("unexpected upstream request %s %s", r.Method, r.URL.Path)
		}
		var payload map[string]string
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if payload["email"] != "mail@example.com" || payload["mailbox"] != "INBOX" || payload["password"] != "api-pass" {
			t.Fatalf("unexpected payload: %#v", payload)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"subject":"code 123456","date":"2026-01-01T00:00:00Z"}],"new_refresh_token":"renewed-token"}`)
	})
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		recorder := httptest.NewRecorder()
		upstream.ServeHTTP(recorder, r)
		return recorder.Result(), nil
	})}

	store, handler := newTestHandler(t, Config{BaseURL: "https://upstream.invalid", APIPassword: "api-pass", HTTPClient: client})
	_, _, err := store.UpsertMany([]Account{{Email: "mail@example.com", Password: "mail-pass", ClientID: "client-id", RefreshToken: "old-token"}})
	if err != nil {
		t.Fatal(err)
	}
	id := store.List()[0].ID
	body := `{"ids":["` + id + `"],"mailbox":"INBOX","mode":"all","concurrency":2,"api_password":""}`
	response := requestJSON(t, handler, http.MethodPost, "/api/fetch", body)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"ok":true`) {
		t.Fatalf("fetch status=%d body=%s", response.Code, response.Body.String())
	}
	account, ok := store.Get(id)
	if !ok || account.RefreshToken != "renewed-token" {
		t.Fatalf("refresh token was not renewed: %#v", account)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestImportUpdatesDuplicateEmail(t *testing.T) {
	store, handler := newTestHandler(t, Config{})
	for _, content := range []string{
		"same@example.com----pass1----client1----token1",
		"same@example.com----pass2----client2----token2",
	} {
		payload, _ := json.Marshal(map[string]string{"content": content, "delimiter": "----"})
		response := requestJSON(t, handler, http.MethodPost, "/api/accounts/import", string(payload))
		if response.Code != http.StatusOK {
			t.Fatal(response.Body.String())
		}
	}
	if len(store.List()) != 1 {
		t.Fatalf("expected one account, got %d", len(store.List()))
	}
	account, _ := store.Get(store.List()[0].ID)
	if account.Password != "pass2" || account.ClientID != "client2" || account.RefreshToken != "token2" {
		t.Fatalf("duplicate was not updated: %#v", account)
	}
}
