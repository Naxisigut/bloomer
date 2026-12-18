package netrates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"

	"bloomer/agent/internal/control"
	"bloomer/agent/internal/localfs"
)

const (
	DefaultSurgeDurationMinutes = 10
	MinSurgeDurationMinutes     = 1
	MaxSurgeDurationMinutes     = 240
	MaxResidentModels           = 16

	// surgeWindow is the short same-tier window each evaluation uses, independent of
	// window_samples, so a surge is seen within a couple of minutes.
	surgeWindow = 2 * time.Minute
	// surgeMinProviders keeps one machine finishing one request from looking like a surge.
	surgeMinProviders = 2
	// surgeEndMisses tolerates one noisy sample before an ongoing surge is considered over.
	surgeEndMisses   = 2
	baselineLookback = 24 * time.Hour
)

var ErrInvalidSurgeConfig = errors.New("invalid surge alert settings")

// SurgeConfig is the user-controlled part of high-value surge alerts.
type SurgeConfig struct {
	Enabled         bool     `json:"enabled"`
	DurationMinutes int      `json:"duration_minutes"`
	ResidentModels  []string `json:"resident_models"`
}

func DefaultSurgeConfig() SurgeConfig {
	return SurgeConfig{DurationMinutes: DefaultSurgeDurationMinutes, ResidentModels: []string{}}
}

func (c SurgeConfig) Validate() error {
	if c.DurationMinutes < MinSurgeDurationMinutes || c.DurationMinutes > MaxSurgeDurationMinutes {
		return ErrInvalidSurgeConfig
	}
	if len(c.ResidentModels) > MaxResidentModels {
		return ErrInvalidSurgeConfig
	}
	seen := map[string]bool{}
	for _, m := range c.ResidentModels {
		if !control.ValidModelID(m) || seen[m] {
			return ErrInvalidSurgeConfig
		}
		seen[m] = true
	}
	return nil
}

func (c SurgeConfig) clone() SurgeConfig {
	c.ResidentModels = append([]string{}, c.ResidentModels...)
	return c
}

// SurgeSettings persists SurgeConfig in the data directory.
type SurgeSettings struct {
	mu   sync.Mutex
	path string
	log  *slog.Logger
	cfg  SurgeConfig
}

func NewSurgeSettings(dataDir string, log *slog.Logger) *SurgeSettings {
	if log == nil {
		log = slog.Default()
	}
	return &SurgeSettings{path: filepath.Join(dataDir, "surge-alert.json"), log: log, cfg: DefaultSurgeConfig()}
}

func (s *SurgeSettings) Load() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = DefaultSurgeConfig()
	f, err := localfs.OpenPrivate(s.path, os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		s.log.Warn("surge alert settings unavailable", "error", "unreadable")
		return
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, 8193))
	var saved SurgeConfig
	if err != nil || len(body) > 8192 || json.Unmarshal(body, &saved) != nil {
		s.log.Warn("surge alert settings unavailable", "error", "corrupt")
		return
	}
	if saved.ResidentModels == nil {
		saved.ResidentModels = []string{}
	}
	if saved.Validate() != nil {
		s.log.Warn("surge alert settings unavailable", "error", "invalid")
		return
	}
	s.cfg = saved
}

func (s *SurgeSettings) Snapshot() SurgeConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.clone()
}

func (s *SurgeSettings) Set(c SurgeConfig) error {
	if c.ResidentModels == nil {
		c.ResidentModels = []string{}
	}
	if err := c.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := writePrivateJSON(s.path, c); err != nil {
		return err
	}
	s.cfg = c.clone()
	return nil
}

// OwnEarnings returns this device's task earnings in micro-USD since a time. ok is false
// while the device's own Provider identity is still unknown.
type OwnEarnings func(ctx context.Context, since time.Time) (total int64, ok bool, err error)

// SurgeNotifier queues one surge notification; since is when the surge was first seen.
type SurgeNotifier func(ctx context.Context, title, body string, since time.Time) error

type SurgeModelView struct {
	Model           string  `json:"model"`
	Resident        bool    `json:"resident"`
	Downloaded      bool    `json:"downloaded"`
	AvgProviders    float64 `json:"avg_providers"`
	USDPerHourMicro string  `json:"usd_per_hour_micro"`
	Above           bool    `json:"above"`
	SurgingSince    *string `json:"surging_since"`
	Alerted         bool    `json:"alerted"`
}

type SurgeView struct {
	Available               bool             `json:"available"`
	Enabled                 bool             `json:"enabled"`
	DurationMinutes         int              `json:"duration_minutes"`
	ResidentModels          []string         `json:"resident_models"`
	BarkEnabled             bool             `json:"bark_enabled"`
	WindowMinutes           int              `json:"window_minutes"`
	MinProviders            int              `json:"min_providers"`
	ChipTiers               []string         `json:"chip_tiers"`
	BaselineHours           int              `json:"baseline_hours"`
	BaselineUSDPerHourMicro *string          `json:"baseline_usd_per_hour_micro"`
	EvaluatedAt             *string          `json:"evaluated_at"`
	BlockedReason           *string          `json:"blocked_reason"`
	Models                  []SurgeModelView `json:"models"`
}

// UnavailableSurgeView is reported when network collection is off.
func UnavailableSurgeView() SurgeView {
	cfg := DefaultSurgeConfig()
	return SurgeView{
		DurationMinutes: cfg.DurationMinutes, ResidentModels: cfg.ResidentModels,
		WindowMinutes: int(surgeWindow / time.Minute), MinProviders: surgeMinProviders,
		ChipTiers: []string{}, BaselineHours: int(baselineLookback / time.Hour), Models: []SurgeModelView{},
	}
}

type surgeEpisode struct {
	since   time.Time
	misses  int
	alerted bool
}

type surgeState struct {
	mu       sync.Mutex
	settings *SurgeSettings
	notify   SurgeNotifier
	bark     bool
	earnings OwnEarnings
	episodes map[string]*surgeEpisode
	lastData time.Time
	view     SurgeView
}

// WithSurge enables high-value surge evaluation after each collection round.
func (r *Runner) WithSurge(settings *SurgeSettings, notify SurgeNotifier, barkEnabled bool, earnings OwnEarnings) *Runner {
	cfg := settings.Snapshot()
	view := UnavailableSurgeView()
	view.Available = true
	view.Enabled, view.DurationMinutes, view.ResidentModels = cfg.Enabled, cfg.DurationMinutes, cfg.ResidentModels
	view.BarkEnabled = barkEnabled
	view.ChipTiers = append([]string{}, r.cfg.ChipTiers...)
	r.surge = &surgeState{settings: settings, notify: notify, bark: barkEnabled, earnings: earnings, episodes: map[string]*surgeEpisode{}, view: view}
	return r
}

func (r *Runner) SurgeStatus() SurgeView {
	if r.surge == nil {
		return UnavailableSurgeView()
	}
	r.surge.mu.Lock()
	defer r.surge.mu.Unlock()
	return cloneSurgeView(r.surge.view)
}

func (r *Runner) SetSurge(c SurgeConfig) (SurgeView, error) {
	if r.surge == nil {
		return SurgeView{}, errors.New("surge alerts unavailable")
	}
	s := r.surge
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.settings.Set(c); err != nil {
		return SurgeView{}, err
	}
	cfg := s.settings.Snapshot()
	resident := residentSet(cfg.ResidentModels)
	for model := range s.episodes {
		if !cfg.Enabled || resident[model] {
			delete(s.episodes, model)
		}
	}
	s.view.Enabled, s.view.DurationMinutes, s.view.ResidentModels = cfg.Enabled, cfg.DurationMinutes, cfg.ResidentModels
	for i := range s.view.Models {
		row := &s.view.Models[i]
		row.Resident = resident[row.Model]
		if s.episodes[row.Model] == nil {
			row.SurgingSince, row.Alerted = nil, false
		}
	}
	return cloneSurgeView(s.view), nil
}

func residentSet(models []string) map[string]bool {
	out := make(map[string]bool, len(models))
	for _, m := range models {
		out[m] = true
	}
	return out
}

func surgeSamples(interval time.Duration) int {
	if interval <= 0 {
		return 2
	}
	n := int(math.Ceil(float64(surgeWindow) / float64(interval)))
	if n < 2 {
		n = 2
	}
	return n
}

// evaluateSurge runs once per collection round. Episodes only advance when a new upstream
// interval arrived, so a repeated snapshot cannot stretch a surge.
func (r *Runner) evaluateSurge(ctx context.Context, st estimateState) {
	s := r.surge
	if s == nil {
		return
	}
	cfg := s.settings.Snapshot()
	resident := residentSet(cfg.ResidentModels)
	window := surgeSamples(r.interval)
	latest := latestTierEnd(st.input.Intervals)

	var baseline *int64
	if s.earnings != nil {
		total, ok, err := s.earnings(ctx, st.now.Add(-baselineLookback))
		if err != nil {
			r.log.Warn("surge baseline unavailable", "error", err)
		} else if ok {
			v := int64(math.Round(float64(total) / baselineLookback.Hours()))
			baseline = &v
		}
	}

	var cands []Candidate
	samples := 0
	tierScope := len(r.cfg.ChipTiers) > 0
	if tierScope {
		in := st.input
		in.Window = window
		in.TierScope = true
		cands, samples = Estimate(in)
	}

	reason := ""
	fresh := !latest.IsZero() && st.now.Sub(latest) <= 3*r.interval+r.interval/2
	switch {
	case !tierScope:
		reason = "tier_unavailable"
	case samples < window:
		reason = "insufficient_samples"
	case !fresh:
		reason = "stale_data"
	case baseline == nil:
		reason = "baseline_unavailable"
	case !s.bark:
		reason = "bark_disabled"
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	advance := cfg.Enabled && fresh && tierScope && samples >= window && baseline != nil && latest.After(s.lastData)
	if !cfg.Enabled || !fresh || !tierScope || baseline == nil {
		s.episodes = map[string]*surgeEpisode{}
	}
	rows := make([]SurgeModelView, 0, len(cands))
	seen := map[string]bool{}
	type pending struct {
		model     string
		since     time.Time
		usd       int64
		providers float64
		download  bool
	}
	var due []pending
	for _, c := range cands {
		if c.WatchOnly || c.Tier == nil {
			continue
		}
		tier := c.Tier
		above := baseline != nil && tier.AvgProviders >= surgeMinProviders && tier.USDPerHourMicro > *baseline
		row := SurgeModelView{
			Model: c.Model, Resident: resident[c.Model], Downloaded: c.Downloaded,
			AvgProviders: tier.AvgProviders, USDPerHourMicro: strconv.FormatInt(tier.USDPerHourMicro, 10),
			Above: above && !resident[c.Model],
		}
		seen[c.Model] = true
		if advance && !resident[c.Model] {
			ep := s.episodes[c.Model]
			if above {
				if ep == nil {
					ep = &surgeEpisode{since: latest}
					s.episodes[c.Model] = ep
				}
				ep.misses = 0
				if !ep.alerted && latest.Sub(ep.since) >= time.Duration(cfg.DurationMinutes)*time.Minute && s.bark {
					due = append(due, pending{c.Model, ep.since, tier.USDPerHourMicro, tier.AvgProviders, c.Downloaded})
				}
			} else if ep != nil {
				ep.misses++
				if ep.misses >= surgeEndMisses {
					delete(s.episodes, c.Model)
				}
			}
		}
		if ep := s.episodes[c.Model]; ep != nil {
			row.SurgingSince = formatTime(ep.since)
			row.Alerted = ep.alerted
		}
		rows = append(rows, row)
	}
	if advance {
		for model, ep := range s.episodes {
			if seen[model] {
				continue
			}
			ep.misses++
			if ep.misses >= surgeEndMisses {
				delete(s.episodes, model)
			}
		}
		s.lastData = latest
	}
	for _, p := range due {
		title := "高价潮 · " + p.model
		body := surgeBody(p.model, p.usd, p.providers, *baseline, latest.Sub(p.since), p.download, int(surgeWindow/time.Minute))
		if err := s.notify(ctx, title, body, p.since); err != nil {
			r.log.Warn("surge alert not queued", "model", p.model, "error", err)
			continue
		}
		s.episodes[p.model].alerted = true
		r.log.Info("surge alert queued", "model", p.model)
		for i := range rows {
			if rows[i].Model == p.model {
				rows[i].Alerted = true
			}
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Above != rows[j].Above {
			return rows[i].Above
		}
		a, _ := strconv.ParseInt(rows[i].USDPerHourMicro, 10, 64)
		b, _ := strconv.ParseInt(rows[j].USDPerHourMicro, 10, 64)
		if a != b {
			return a > b
		}
		return rows[i].Model < rows[j].Model
	})
	s.view.Enabled, s.view.DurationMinutes, s.view.ResidentModels = cfg.Enabled, cfg.DurationMinutes, cfg.ResidentModels
	s.view.ChipTiers = append([]string{}, r.cfg.ChipTiers...)
	s.view.BaselineUSDPerHourMicro = nil
	if baseline != nil {
		v := strconv.FormatInt(*baseline, 10)
		s.view.BaselineUSDPerHourMicro = &v
	}
	s.view.EvaluatedAt = formatTime(latest)
	s.view.BlockedReason = optionalString(reason, reason != "")
	s.view.Models = rows
}

func latestTierEnd(intervals []Interval) time.Time {
	var latest time.Time
	for _, iv := range intervals {
		if iv.Scope == ScopeTier && iv.EndedAt.After(latest) {
			latest = iv.EndedAt
		}
	}
	return latest
}

func surgeBody(model string, usd int64, providers float64, baseline int64, lasted time.Duration, downloaded bool, windowMinutes int) string {
	local := "未下载"
	if downloaded {
		local = "已下载"
	}
	return fmt.Sprintf("模型：%s\n同档平均收益：%s/h（近 %d 分钟，约 %.1f 台同档机器）\n本机常态收益：%s/h（近 24 小时实收）\n已持续：%d 分钟\n本机模型：%s",
		model, usdText(usd), windowMinutes, providers, usdText(baseline), int(lasted/time.Minute), local)
}

func usdText(micro int64) string {
	return fmt.Sprintf("$%.4f", float64(micro)/1e6)
}

func cloneSurgeView(v SurgeView) SurgeView {
	cp := v
	cp.ResidentModels = append([]string{}, v.ResidentModels...)
	cp.ChipTiers = append([]string{}, v.ChipTiers...)
	cp.Models = append([]SurgeModelView{}, v.Models...)
	return cp
}
