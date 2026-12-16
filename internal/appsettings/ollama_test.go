package appsettings

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/Dmetrikx/necrolog/internal/repository"
)

func testStore(t *testing.T) *OllamaStore {
	t.Helper()
	db, err := repository.Open(filepath.Join(t.TempDir(), "settings.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := repository.Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	store, err := NewOllamaStore(context.Background(), db, OllamaConfig{
		Model: "env-model", MaxTokens: 512, Timeout: 3 * time.Minute,
		Think: false, KeepAlive: "10m",
	})
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestOllamaStorePersistsOverridesAndResetsToDefaults(t *testing.T) {
	store := testStore(t)
	want := OllamaConfig{
		Model: "custom-model:latest", MaxTokens: 768, Timeout: 5 * time.Minute,
		Think: true, KeepAlive: "24h",
	}
	if err := store.Update(context.Background(), want); err != nil {
		t.Fatal(err)
	}
	if got, overridden := store.Get(); !overridden || got != want {
		t.Fatalf("Get = %+v, %v; want %+v, true", got, overridden, want)
	}
	if err := store.Reset(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, overridden := store.Get()
	if overridden || got.Model != "env-model" || got.MaxTokens != 512 {
		t.Fatalf("reset Get = %+v, %v", got, overridden)
	}
}

func TestOllamaStoreRejectsInvalidSettings(t *testing.T) {
	store := testStore(t)
	bad := OllamaConfig{Model: "", MaxTokens: 1, Timeout: time.Second, KeepAlive: "nope"}
	if err := store.Update(context.Background(), bad); err == nil {
		t.Fatal("Update accepted invalid settings")
	}
}

func TestOllamaStoreAllowsLegacyInvalidEnvironmentDefaults(t *testing.T) {
	db, err := repository.Open(filepath.Join(t.TempDir(), "settings.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := repository.Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	defaults := OllamaConfig{Model: "", MaxTokens: 0, Timeout: time.Second, KeepAlive: "legacy"}
	store, err := NewOllamaStore(context.Background(), db, defaults)
	if err != nil {
		t.Fatalf("NewOllamaStore rejected legacy defaults: %v", err)
	}
	if got, overridden := store.Get(); overridden || got != defaults {
		t.Fatalf("Get = %+v, %v; want %+v, false", got, overridden, defaults)
	}
}

func TestOllamaStoreRejectsTimeoutBeyondPreviewBudget(t *testing.T) {
	store := testStore(t)
	settings := OllamaConfig{
		Model: "model", MaxTokens: 512, Timeout: MaxOllamaTimeout + time.Second,
		KeepAlive: "10m",
	}
	if err := store.Update(context.Background(), settings); err == nil {
		t.Fatal("Update accepted a timeout beyond the preview budget")
	}
}
