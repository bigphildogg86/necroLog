package server

import (
	"net/http"
	"testing"
	"time"
)

func TestNewAllowsLongRunningPreviewResponses(t *testing.T) {
	srv := New(":0", http.NewServeMux())

	const previewTimeout = 90 * time.Second
	if got := srv.httpServer.WriteTimeout; got <= previewTimeout {
		t.Fatalf("WriteTimeout = %v, must exceed preview timeout %v", got, previewTimeout)
	}
}
