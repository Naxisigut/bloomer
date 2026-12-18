package httpapi

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bloomer/agent/internal/config"
	"bloomer/agent/internal/netrates"
	"bloomer/agent/internal/store"
)

func TestSurgeAlertHTTP(t *testing.T) {
	s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	dir := t.TempDir()
	settings := netrates.NewSettings(dir, false, nil)
	settings.Load(time.Now())
	surge := netrates.NewSurgeSettings(dir, nil)
	surge.Load()
	notify := func(context.Context, string, string, time.Time) error { return nil }
	runner := netrates.NewRunner(config.DefaultNetworkRates(), settings, s, fakeStatsClient{}, nil, nil, time.Now, nil).
		WithSurge(surge, notify, false, nil)
	h := New(s, testToken, "test", "", nil).WithNetworkRates(runner)
	request := func(method, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/v1/device/surge-alert", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+testToken)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := request("GET", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"available":true`) || !strings.Contains(w.Body.String(), `"enabled":false`) || !strings.Contains(w.Body.String(), `"duration_minutes":10`) || !strings.Contains(w.Body.String(), `"bark_enabled":false`) {
		t.Fatal(w.Code, w.Body)
	}
	if w := request("POST", `{"enabled":true,"duration_minutes":20,"resident_models":["gpt-oss-20b","Qwen3.5-9B"]}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"enabled":true`) || !strings.Contains(w.Body.String(), `"resident_models":["gpt-oss-20b","Qwen3.5-9B"]`) {
		t.Fatal(w.Code, w.Body)
	}
	for _, body := range []string{
		`{"enabled":true,"duration_minutes":20}`,
		`{"enabled":true,"duration_minutes":0,"resident_models":[]}`,
		`{"enabled":true,"duration_minutes":20,"resident_models":["a","a"]}`,
		`{"enabled":true,"duration_minutes":20,"resident_models":[],"extra":1}`,
	} {
		if w := request("POST", body); w.Code != 400 {
			t.Fatal(body, w.Code, w.Body)
		}
	}
	if w := request("DELETE", ""); w.Code != 405 {
		t.Fatal(w.Code)
	}
	h.WithNetworkRates(nil)
	if w := request("GET", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"available":false`) {
		t.Fatal(w.Code, w.Body)
	}
	if w := request("POST", `{"enabled":true,"duration_minutes":20,"resident_models":[]}`); w.Code != 503 {
		t.Fatal(w.Code)
	}
}
