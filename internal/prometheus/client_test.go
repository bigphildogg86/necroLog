package prometheus

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLiveFiltersWorldAndMissingSamples(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/prom/api/v1/query" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		params := r.URL.Query()
		query := params.Get("query")
		for _, part := range []string{`world="FirstLive",job="pzserver"`, `parameter="players"`, "time() - 90", "[5m]"} {
			if !strings.Contains(query, part) {
				t.Errorf("query missing %q", part)
			}
		}
		if params.Get("timeout") != "4s" || params.Get("time") != "900" {
			t.Errorf("unexpected live query parameters %v", params)
		}
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[
			{"metric":{"world":"FirstLive","metric":"players"},"value":[900,"0"]},
			{"metric":{"world":"servertest","metric":"players"},"value":[900,"10"]},
			{"metric":{"metric":"zombies"},"value":[900,"20"]},
			{"metric":{"world":"FirstLive","metric":"memory_bytes"},"value":[900,"NaN"]},
			{"metric":{"world":"FirstLive","metric":"unlisted"},"value":[900,"5"]}
		]}}`)
	}))
	defer server.Close()

	client, err := New(server.URL+"/prom/", "pzserver")
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := client.Live(context.Background(), "FirstLive", time.Unix(900, 0))
	if err != nil {
		t.Fatal(err)
	}
	points := snapshot.Series["players"]
	if !snapshot.Enabled || len(snapshot.Series) != 1 || len(points) != 1 || points[0] != (Sample{900, 0}) {
		t.Fatalf("unexpected snapshot %+v", snapshot)
	}
}

func TestHistoryIsBoundedAndPreservesGaps(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		params := r.URL.Query()
		if r.URL.Path != "/api/v1/query_range" || params.Get("start") != "3600" ||
			params.Get("end") != "7200" || params.Get("step") != "15" {
			t.Errorf("unexpected history request %s %v", r.URL.Path, params)
		}
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[
			{"metric":{"world":"servertest","metric":"players"},"values":[[3585,"9"],[3600,"1"],[3615,"+Inf"],[3630,"2"]]}
		]}}`)
	}))
	defer server.Close()
	client, err := New(server.URL, "pzserver")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(7200, 0)
	result, err := client.History(context.Background(), "servertest", "1h", now)
	if err != nil {
		t.Fatal(err)
	}
	points := result.Series["players"]
	if len(points) != 2 || points[0].At != 3600 || points[1].At != 3630 {
		t.Fatalf("unexpected history %+v", result)
	}
	if _, err := client.History(context.Background(), "servertest", "90d", now); !errors.Is(err, ErrHistoryRange) {
		t.Fatalf("invalid history range error = %v", err)
	}
}

func TestDisabledAndUnavailablePrometheus(t *testing.T) {
	client, err := New("", "pzserver")
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.Live(context.Background(), "FirstLive", time.Now())
	if err != nil || result.Enabled || len(result.Series) != 0 {
		t.Fatalf("disabled snapshot %+v, err %v", result, err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/next" {
			t.Error("followed a redirect")
			return
		}
		http.Redirect(w, r, "/next", http.StatusFound)
	}))
	defer server.Close()
	client, err = New(server.URL, "pzserver")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Live(context.Background(), "FirstLive", time.Now()); err == nil {
		t.Fatal("expected unavailable upstream error")
	}
}
