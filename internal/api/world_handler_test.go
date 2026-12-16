package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Dmetrikx/necrolog/internal/repository"
)

func TestWorldHandlerListsConfiguredActiveWorld(t *testing.T) {
	db := harnessDB(t)
	if err := repository.ConfigureWorld(context.Background(), db, "rosewood-42", "Rosewood Build 42"); err != nil {
		t.Fatal(err)
	}
	h := NewWorldHandler(db, WorldFeatures{})
	rec := httptest.NewRecorder()
	h.List(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"id":"rosewood-42"`) ||
		!strings.Contains(body, `"name":"Rosewood Build 42"`) ||
		!strings.Contains(body, `"active":true`) {
		t.Fatalf("body = %s", body)
	}
}
