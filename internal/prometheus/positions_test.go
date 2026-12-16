package prometheus

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPositionsPairsExactScrapesAndSplitsGaps(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query().Get("query")
		axis := strings.SplitN(query, "{", 2)[0]
		if r.URL.Path != "/api/v1/query" || (axis != "player_x" && axis != "player_y") ||
			!strings.Contains(query, `world="FirstLive",job="pzserver",name="Alice"`) ||
			!strings.Contains(query, "[3600000ms]") {
			t.Errorf("unexpected position query %q %q", r.URL.Path, query)
		}
		values := `[[401.001,"12"],[415.001,"15"],[420.001,"18"],[508.001,"21"]]`
		if axis == "player_y" {
			values = `[[401.001,"22"],[415.001,"25"],[420.002,"28"],[508.001,"31"]]`
		}
		fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":[
			{"metric":{"__name__":%q,"world":"FirstLive","job":"pzserver","name":"Alice","id":"1","instance":"pz"},"values":%s},
			{"metric":{"__name__":%q,"world":"servertest","job":"pzserver","name":"Alice","id":"1","instance":"pz"},"values":[[403,"900"]]},
			{"metric":{"__name__":%q,"world":"FirstLive","job":"pzserver","name":"Bob","id":"1","instance":"pz"},"values":[[403,"900"]]}
		]}}`, axis, values, axis, axis)
	}))
	defer server.Close()
	client, err := New(server.URL, "pzserver")
	if err != nil {
		t.Fatal(err)
	}
	history, err := client.Positions(context.Background(), "FirstLive", "Alice", time.Unix(400, 0), time.Unix(4000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if history.Samples != 3 || len(history.Tracks) != 2 || len(history.Tracks[0]) != 2 ||
		history.Tracks[0][0] != (Position{At: 401001, X: 12, Y: 22}) ||
		history.Tracks[1][0].At != 508001 {
		t.Fatalf("unexpected tracks %+v", history)
	}
}

func TestPositionSamplingRetainsEndpoints(t *testing.T) {
	x := axisSeries{"a": {}, "b": {}}
	y := axisSeries{"a": {}, "b": {}}
	for _, id := range []string{"a", "b"} {
		for i := int64(1); i <= 2000; i++ {
			x[id][i] = float64(i)
			y[id][i] = float64(i)
		}
	}
	raw := positionTracks(x, y)
	for _, track := range raw.Tracks {
		if len(track) != 2000 {
			t.Fatalf("recorded path retained only %d points", len(track))
		}
	}
	history := samplePositionHistory(raw)
	count := 0
	for _, track := range history.Tracks {
		count += len(track)
		if track[0].At != 1 || track[len(track)-1].At != 2000 {
			t.Fatalf("lost an endpoint: %v, %v", track[0], track[len(track)-1])
		}
	}
	if history.Samples != 4000 || len(history.Tracks) != 2 || count > maxPositionPoints {
		t.Fatalf("unexpected samples=%d tracks=%d points=%d", history.Samples, len(history.Tracks), count)
	}
}
