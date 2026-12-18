package config

import (
	"errors"
	"fmt"
	"regexp"

	"bloomer/agent/internal/control"
)

var chipID = regexp.MustCompile(`^[A-Za-z0-9]{1,16} [A-Za-z0-9]{1,16}$`)

type NetworkRates struct {
	Enabled         bool `json:"enabled"`
	IntervalSeconds int  `json:"interval_seconds"`
	// IntervalMinutes is accepted so older configuration files still load; IntervalSeconds
	// is the only collection interval in use.
	IntervalMinutes          int      `json:"interval_minutes"`
	WindowSamples            int      `json:"window_samples"`
	AutoSwitch               bool     `json:"auto_switch"`
	SwitchMinIntervalMinutes int      `json:"switch_min_interval_minutes"`
	SwitchAdvantageRatio     float64  `json:"switch_advantage_ratio"`
	FallbackModel            string   `json:"fallback_model"`
	CohortChips              []string `json:"cohort_chips"`
	TierChips                []string `json:"tier_chips"`
	// ChipFamilies is accepted so older configuration files still load; it is ignored
	// and no longer used as a cohort filter.
	ChipFamilies []string `json:"chip_families"`
	// ChipTiers is accepted so older configuration files still load; it is ignored
	// and no longer used as a same-tier filter.
	ChipTiers []string `json:"chip_tiers"`
	// MemoryGB is accepted so older configuration files still load; it is ignored
	// and no longer used as a cohort filter.
	MemoryGB                int   `json:"memory_gb"`
	MinProviders            int   `json:"min_providers"`
	NearZeroMicroUSDPerHour int64 `json:"near_zero_micro_usd_per_hour"`
}

func DefaultNetworkRates() NetworkRates {
	return NetworkRates{
		Enabled:                  true,
		IntervalSeconds:          30,
		WindowSamples:            20,
		AutoSwitch:               false,
		SwitchMinIntervalMinutes: 30,
		SwitchAdvantageRatio:     0.2,
		FallbackModel:            "gemma-4-26b-qat-4bit",
		CohortChips:              []string{"M5 Ultra", "M5 Max", "M5 Pro", "M3 Ultra"},
		TierChips:                []string{"M5 Pro", "M3 Ultra"},
		MinProviders:             3,
		NearZeroMicroUSDPerHour:  1000,
	}
}

func (n NetworkRates) Validate() error {
	if n.IntervalSeconds < 15 || n.IntervalSeconds > 3600 {
		return errors.New("network_rates.interval_seconds must be between 15 and 3600")
	}
	if n.IntervalMinutes < 0 || n.IntervalMinutes > 60 {
		return errors.New("network_rates.interval_minutes must be between 0 and 60")
	}
	if n.WindowSamples < 2 || n.WindowSamples > 48 {
		return errors.New("network_rates.window_samples must be between 2 and 48")
	}
	if n.SwitchMinIntervalMinutes < 1 || n.SwitchMinIntervalMinutes > 1440 {
		return errors.New("network_rates.switch_min_interval_minutes must be between 1 and 1440")
	}
	if n.SwitchAdvantageRatio < 0 || n.SwitchAdvantageRatio > 10 {
		return errors.New("network_rates.switch_advantage_ratio must be between 0 and 10")
	}
	if err := validateChipIDs("cohort_chips", n.CohortChips, 1, 16); err != nil {
		return err
	}
	if err := validateChipIDs("tier_chips", n.TierChips, 0, 16); err != nil {
		return err
	}
	inCohort := map[string]bool{}
	for _, chip := range n.CohortChips {
		inCohort[chip] = true
	}
	for _, chip := range n.TierChips {
		if !inCohort[chip] {
			return fmt.Errorf("network_rates.tier_chips entry %q is not in cohort_chips", chip)
		}
	}
	if n.MemoryGB < 0 || n.MemoryGB > 1024 {
		return errors.New("network_rates.memory_gb must be between 0 and 1024")
	}
	if n.MinProviders < 1 || n.MinProviders > 1000 {
		return errors.New("network_rates.min_providers must be between 1 and 1000")
	}
	if n.NearZeroMicroUSDPerHour < 0 || n.NearZeroMicroUSDPerHour > 1_000_000_000 {
		return errors.New("network_rates.near_zero_micro_usd_per_hour must be between 0 and 1000000000")
	}
	if !control.ValidModelID(n.FallbackModel) {
		return errors.New("network_rates.fallback_model is invalid")
	}
	return nil
}

func validateChipIDs(field string, chips []string, min, max int) error {
	if len(chips) < min || len(chips) > max {
		if min <= 0 {
			return fmt.Errorf("network_rates.%s must contain at most %d entries", field, max)
		}
		return fmt.Errorf("network_rates.%s must contain %d to %d entries", field, min, max)
	}
	seen := map[string]bool{}
	for _, chip := range chips {
		if !chipID.MatchString(chip) {
			return fmt.Errorf("network_rates.%s entries must be \"<family> <tier>\" with 1 to 16 alphanumeric characters each", field)
		}
		if seen[chip] {
			return fmt.Errorf("network_rates.%s contains duplicate %q", field, chip)
		}
		seen[chip] = true
	}
	return nil
}
