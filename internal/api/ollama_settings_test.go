package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Dmetrikx/necrolog/internal/appsettings"
)

func settingsHandler(t *testing.T) (*OllamaSettingsHandler, *appsettings.OllamaStore) {
	t.Helper()
	store, err := appsettings.NewOllamaStore(context.Background(), harnessDB(t), appsettings.OllamaConfig{
		Model: "env-model", MaxTokens: 512, Timeout: 3 * time.Minute,
		KeepAlive: "10m",
	})
	if err != nil {
		t.Fatal(err)
	}
	return NewOllamaSettingsHandler(store), store
}

func TestOllamaSettingsUpdateAndReset(t *testing.T) {
	h, store := settingsHandler(t)
	body := `{"model":"custom:latest","max_tokens":768,"timeout_seconds":240,"think":true,"keep_alive":"24h"}`
	rec := httptest.NewRecorder()
	h.Update(rec, httptest.NewRequest(http.MethodPut, "/", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("update = %d: %s", rec.Code, rec.Body.String())
	}
	got, overridden := store.Get()
	if !overridden || got.Model != "custom:latest" || got.Timeout != 4*time.Minute || !got.Think {
		t.Fatalf("stored = %+v, %v", got, overridden)
	}

	rec = httptest.NewRecorder()
	h.Reset(rec, httptest.NewRequest(http.MethodDelete, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("reset = %d: %s", rec.Code, rec.Body.String())
	}
	got, overridden = store.Get()
	if overridden || got.Model != "env-model" {
		t.Fatalf("reset = %+v, %v", got, overridden)
	}
}

func TestOllamaSettingsGetIncludesDefaults(t *testing.T) {
	h, _ := settingsHandler(t)
	rec := httptest.NewRecorder()
	h.Get(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["overridden"] != false {
		t.Fatalf("body = %v", body)
	}
	if body["effective"].(map[string]any)["model"] != "env-model" {
		t.Fatalf("body = %v", body)
	}
}

func TestOllamaSettingsRejectInvalidInput(t *testing.T) {
	h, _ := settingsHandler(t)
	rec := httptest.NewRecorder()
	h.Update(rec, httptest.NewRequest(http.MethodPut, "/", strings.NewReader(
		`{"model":"","max_tokens":1,"timeout_seconds":1,"keep_alive":"bad"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
}
