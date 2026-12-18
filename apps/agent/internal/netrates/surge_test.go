package netrates

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

type surgeHarness struct {
	t       *testing.T
	r       *Runner
	base    time.Time
	step    time.Duration
	ivs     []Interval
	mu      sync.Mutex
	notices []string
}

func newSurgeHarness(t *testing.T, cfg SurgeConfig, bark bool) *surgeHarness {
	t.Helper()
	h := &surgeHarness{t: t, base: time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC), step: 30 * time.Second}
	c := testCfg()
	c.IntervalSeconds = 30
	dir := t.TempDir()
	settings := NewSettings(dir, false, nil)
	settings.Load(h.base)
	r := NewRunner(c, settings, &memStore{}, &seqStats{}, nil, nil, func() time.Time { return h.base }, nil)
	surge := NewSurgeSettings(dir, nil)
	if err := surge.Set(cfg); err != nil {
		t.Fatal(err)
	}
	notify := func(_ context.Context, title, body string, _ time.Time) error {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.notices = append(h.notices, title+"\n"+body)
		return nil
	}
	// 24 000 micro-USD over 24 hours is a 1 000 micro-USD/h baseline.
	earnings := func(context.Context, time.Time) (int64, bool, error) { return 24_000, true, nil }
	h.r = r.WithSurge(surge, notify, bark, earnings)
	return h
}

// push appends one 30-second interval per model and evaluates. tokens are the tier delta
// over 3 machines; 300 tokens is 12 000 tokens/h per machine, 12 000 micro-USD/h at $1/M.
func (h *surgeHarness) push(tokens map[string]int64) {
	h.t.Helper()
	k := len(h.ivs) / (2 * len(tokens))
	start := h.base.Add(time.Duration(k) * h.step)
	end := start.Add(h.step)
	for model, dt := range tokens {
		for _, scope := range []string{"", ScopeTier} {
			h.ivs = append(h.ivs, Interval{StartedAt: start, EndedAt: end, Model: model, Scope: scope, Providers: 3, BusyProviders: 3, DeltaRequests: 3, DeltaTokens: dt, MaxProviderTokens: dt / 3})
		}
	}
	h.r.evaluateSurge(context.Background(), estimateState{now: end, input: EstimateInput{
		Intervals: h.ivs, Now: end, Window: 5, Prices: map[string]Price{"hot": {Output: 1_000_000}, "home": {Output: 1_000_000}},
		MinProviders: 1, TierScope: true, Downloaded: map[string]bool{"hot": true},
	}})
}

func (h *surgeHarness) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.notices)
}

func TestSurgeAlertsOnceAfterDurationAndSkipsResident(t *testing.T) {
	h := newSurgeHarness(t, SurgeConfig{Enabled: true, DurationMinutes: 2, ResidentModels: []string{"home"}}, true)
	hot := map[string]int64{"hot": 300, "home": 3000}
	for i := 0; i < 7; i++ {
		h.push(hot)
	}
	// The 2-minute window fills at the 4th interval; the surge starts there and needs 2 more minutes.
	if h.count() != 0 {
		t.Fatalf("alerted before duration: %d", h.count())
	}
	h.push(hot)
	if h.count() != 1 || !strings.Contains(h.notices[0], "高价潮 · hot") || !strings.Contains(h.notices[0], "$0.0120/h") || !strings.Contains(h.notices[0], "$0.0010/h") || !strings.Contains(h.notices[0], "已下载") {
		t.Fatalf("notices: %q", h.notices)
	}
	for i := 0; i < 5; i++ {
		h.push(hot)
	}
	if h.count() != 1 {
		t.Fatalf("repeated alert: %d", h.count())
	}
	st := h.r.SurgeStatus()
	if st.BaselineUSDPerHourMicro == nil || *st.BaselineUSDPerHourMicro != "1000" || st.BlockedReason != nil || len(st.Models) != 2 {
		t.Fatalf("status: %+v", st)
	}
	if st.Models[0].Model != "hot" || !st.Models[0].Above || !st.Models[0].Alerted || st.Models[0].SurgingSince == nil {
		t.Fatalf("hot row: %+v", st.Models[0])
	}
	if st.Models[1].Model != "home" || !st.Models[1].Resident || st.Models[1].Above || st.Models[1].SurgingSince != nil {
		t.Fatalf("resident row: %+v", st.Models[1])
	}
}

func TestSurgeEndsAndRealertsOnNextSurge(t *testing.T) {
	h := newSurgeHarness(t, SurgeConfig{Enabled: true, DurationMinutes: 1, ResidentModels: []string{}}, true)
	for i := 0; i < 6; i++ {
		h.push(map[string]int64{"hot": 300})
	}
	if h.count() != 1 {
		t.Fatalf("first surge: %d", h.count())
	}
	for i := 0; i < 8; i++ {
		h.push(map[string]int64{"hot": 0})
	}
	if st := h.r.SurgeStatus(); st.Models[0].SurgingSince != nil || st.Models[0].Above {
		t.Fatalf("surge should be over: %+v", st.Models[0])
	}
	for i := 0; i < 6; i++ {
		h.push(map[string]int64{"hot": 300})
	}
	if h.count() != 2 {
		t.Fatalf("second surge: %d", h.count())
	}
}

func TestSurgeDisabledOrNoBarkNeverNotifies(t *testing.T) {
	off := newSurgeHarness(t, SurgeConfig{Enabled: false, DurationMinutes: 1, ResidentModels: []string{}}, true)
	noBark := newSurgeHarness(t, SurgeConfig{Enabled: true, DurationMinutes: 1, ResidentModels: []string{}}, false)
	for i := 0; i < 10; i++ {
		off.push(map[string]int64{"hot": 300})
		noBark.push(map[string]int64{"hot": 300})
	}
	if off.count() != 0 || noBark.count() != 0 {
		t.Fatalf("notified: off=%d noBark=%d", off.count(), noBark.count())
	}
	if st := off.r.SurgeStatus(); st.Models[0].SurgingSince != nil || !st.Models[0].Above {
		t.Fatalf("disabled must still show rows without episodes: %+v", st.Models[0])
	}
	if st := noBark.r.SurgeStatus(); st.BlockedReason == nil || *st.BlockedReason != "bark_disabled" || st.Models[0].SurgingSince == nil {
		t.Fatalf("no bark: %+v", st)
	}
}

func TestSurgeSettingsPersistAndValidate(t *testing.T) {
	dir := t.TempDir()
	s := NewSurgeSettings(dir, nil)
	s.Load()
	if got := s.Snapshot(); got.Enabled || got.DurationMinutes != DefaultSurgeDurationMinutes || got.ResidentModels == nil {
		t.Fatalf("defaults: %+v", got)
	}
	want := SurgeConfig{Enabled: true, DurationMinutes: 15, ResidentModels: []string{"gpt-oss-20b", "Qwen3.5-9B"}}
	if err := s.Set(want); err != nil {
		t.Fatal(err)
	}
	again := NewSurgeSettings(dir, nil)
	again.Load()
	if got := again.Snapshot(); !got.Enabled || got.DurationMinutes != 15 || len(got.ResidentModels) != 2 || got.ResidentModels[1] != "Qwen3.5-9B" {
		t.Fatalf("reloaded: %+v", got)
	}
	for _, bad := range []SurgeConfig{
		{DurationMinutes: 0},
		{DurationMinutes: MaxSurgeDurationMinutes + 1},
		{DurationMinutes: 10, ResidentModels: []string{"a", "a"}},
		{DurationMinutes: 10, ResidentModels: []string{"../x"}},
	} {
		if err := s.Set(bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}
