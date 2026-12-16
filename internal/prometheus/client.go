// Package prometheus reads an allowlist of world-labeled game telemetry.
package prometheus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	base url.URL
	job  string
	http http.Client
}

type Sample struct {
	At    int64   `json:"at"`
	Value float64 `json:"value"`
}

type Snapshot struct {
	Enabled bool                `json:"enabled"`
	WorldID string              `json:"world_id"`
	Start   int64               `json:"start,omitempty"`
	End     int64               `json:"end,omitempty"`
	Step    int64               `json:"step,omitempty"`
	Series  map[string][]Sample `json:"series"`
}

func New(baseURL, job string) (*Client, error) {
	if baseURL == "" {
		return nil, nil
	}
	base, err := url.Parse(baseURL)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") ||
		base.Hostname() == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return nil, errors.New("PROMETHEUS_URL must be an absolute HTTP(S) URL without credentials, query, or fragment")
	}
	return &Client{
		base: *base,
		job:  job,
		http: http.Client{
			Timeout: 5 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

type metric struct {
	id         string
	expression string
}

var metrics = []metric{
	{"scrape_up", "up{%s}"},
	{"players", `game{%s,parameter="players"}`},
	{"zombies", `game{%s,parameter="zombies-loaded"}`},
	{"memory_bytes", "process_resident_memory_bytes{%s}"},
	{"cpu_cores", "rate(process_cpu_seconds_total{%s}[5m])"},
}

func (c *Client) expression(world string) string {
	filter := "world=" + strconv.Quote(world) + ",job=" + strconv.Quote(c.job)
	up := "up{" + filter + "}"
	// Prometheus's normal lookback may return a sample after scraping stopped.
	fresh := "(timestamp(" + up + ") > time() - 90)"
	online := "(" + up + " == 1 and " + fresh + ")"
	parts := make([]string, 0, len(metrics))
	for _, m := range metrics {
		guard := online
		if m.id == "scrape_up" {
			guard = fresh
		}
		value := fmt.Sprintf(m.expression, filter)
		parts = append(parts, fmt.Sprintf(
			`label_replace(max by (world) (%s and on (world, job, instance) %s), "metric", %q, "", "")`,
			value, guard, m.id,
		))
	}
	return strings.Join(parts, " or ")
}

func (c *Client) Live(ctx context.Context, world string, now time.Time) (Snapshot, error) {
	result := Snapshot{WorldID: world, Series: make(map[string][]Sample)}
	if c == nil {
		return result, nil
	}
	result.Enabled, result.End = true, now.Unix()
	err := c.query(ctx, &result, "/api/v1/query", "vector", url.Values{
		"time": {strconv.FormatInt(result.End, 10)},
	})
	return result, err
}

var ErrHistoryRange = errors.New("range must be 1h, 24h, or 7d")

func (c *Client) History(ctx context.Context, world, period string, now time.Time) (Snapshot, error) {
	var hours, step int64
	switch period {
	case "1h":
		hours, step = 1, 15
	case "", "24h":
		hours, step = 24, 120
	case "7d":
		hours, step = 168, 600
	default:
		return Snapshot{}, ErrHistoryRange
	}
	result := Snapshot{WorldID: world, Series: make(map[string][]Sample)}
	if c == nil {
		return result, nil
	}
	result.Enabled, result.End, result.Step = true, now.Unix(), step
	result.Start = result.End - hours*3600
	err := c.query(ctx, &result, "/api/v1/query_range", "matrix", url.Values{
		"start": {strconv.FormatInt(result.Start, 10)},
		"end":   {strconv.FormatInt(result.End, 10)},
		"step":  {strconv.FormatInt(result.Step, 10)},
	})
	return result, err
}

type promResponse struct {
	Status string
	Data   struct {
		ResultType string
		Result     []struct {
			Metric map[string]string
			Value  []json.RawMessage
			Values [][]json.RawMessage
		}
	}
}

func (c *Client) query(ctx context.Context, result *Snapshot, path, kind string, params url.Values) error {
	params.Set("query", c.expression(result.WorldID))
	body, err := c.readQuery(ctx, path, kind, params, 2<<20)
	if err != nil {
		return err
	}
	for _, series := range body.Data.Result {
		id := series.Metric["metric"]
		if series.Metric["world"] != result.WorldID || !knownMetric(id) {
			continue
		}
		values := series.Values
		if kind == "vector" {
			values = [][]json.RawMessage{series.Value}
		}
		for _, pair := range values {
			sample, ok := parseSample(pair)
			if ok && sample.At >= result.Start && sample.At <= result.End {
				result.Series[id] = append(result.Series[id], sample)
			}
		}
	}
	return nil
}

func (c *Client) readQuery(ctx context.Context, path, kind string, params url.Values, bytes int64) (promResponse, error) {
	var body promResponse
	params.Set("timeout", "4s")
	u := c.base
	u.Path = strings.TrimRight(u.Path, "/") + path
	u.RawPath = ""
	u.RawQuery = params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return body, err
	}
	response, err := c.http.Do(req)
	if err != nil {
		return body, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return body, fmt.Errorf("Prometheus returned HTTP %d", response.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, bytes)).Decode(&body); err != nil {
		return body, err
	}
	if body.Status != "success" || body.Data.ResultType != kind {
		return body, errors.New("unexpected Prometheus query response")
	}
	return body, nil
}

func knownMetric(id string) bool {
	for _, m := range metrics {
		if m.id == id {
			return true
		}
	}
	return false
}

func parseSample(pair []json.RawMessage) (Sample, bool) {
	at, value, ok := sampleValues(pair)
	return Sample{At: int64(at), Value: value}, ok
}

func sampleValues(pair []json.RawMessage) (float64, float64, bool) {
	var at float64
	var raw string
	if len(pair) != 2 || json.Unmarshal(pair[0], &at) != nil || json.Unmarshal(pair[1], &raw) != nil {
		return 0, 0, false
	}
	value, err := strconv.ParseFloat(raw, 64)
	if at <= 0 || at > 1e12 || err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, 0, false
	}
	return at, value, true
}
