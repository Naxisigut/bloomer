package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultNetworkRates(t *testing.T) {
	n := DefaultNetworkRates()
	if !n.Enabled || n.IntervalSeconds != 30 || n.IntervalMinutes != 0 || n.WindowSamples != 20 || n.AutoSwitch || n.SwitchMinIntervalMinutes != 30 ||
		n.SwitchAdvantageRatio != 0.2 || n.FallbackModel != "gemma-4-26b-qat-4bit" || n.MemoryGB != 0 ||
		n.MinProviders != 3 || n.NearZeroMicroUSDPerHour != 1000 {
		t.Fatal(n)
	}
	if len(n.CohortChips) != 4 || n.CohortChips[0] != "M5 Ultra" || n.CohortChips[3] != "M3 Ultra" {
		t.Fatal(n.CohortChips)
	}
	if len(n.TierChips) != 2 || n.TierChips[0] != "M5 Pro" || n.TierChips[1] != "M3 Ultra" {
		t.Fatal(n.TierChips)
	}
	if n.ChipFamilies != nil || n.ChipTiers != nil {
		t.Fatal(n.ChipFamilies, n.ChipTiers)
	}
	noTier := n
	noTier.TierChips = []string{}
	if err := noTier.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := n.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestNetworkRatesPartialConfiguration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	os.WriteFile(path, []byte(`{"network_rates":{"interval_seconds":60,"cohort_chips":["M5 Pro","M3 Ultra"],"tier_chips":["M5 Pro"]}}`), 0600)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.NetworkRates.IntervalSeconds != 60 || c.NetworkRates.WindowSamples != 20 || !c.NetworkRates.Enabled ||
		c.NetworkRates.FallbackModel != "gemma-4-26b-qat-4bit" || len(c.NetworkRates.CohortChips) != 2 || c.NetworkRates.CohortChips[0] != "M5 Pro" ||
		len(c.NetworkRates.TierChips) != 1 || c.NetworkRates.TierChips[0] != "M5 Pro" {
		t.Fatal(c.NetworkRates)
	}
}

func TestNetworkRatesLegacyChipFieldsIgnored(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	os.WriteFile(path, []byte(`{"network_rates":{"chip_families":["M4","M5","M6"],"chip_tiers":["Pro"]}}`), 0600)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	n := c.NetworkRates
	if len(n.ChipFamilies) != 3 || n.ChipFamilies[0] != "M4" || len(n.ChipTiers) != 1 || n.ChipTiers[0] != "Pro" {
		t.Fatal(n.ChipFamilies, n.ChipTiers)
	}
	if len(n.CohortChips) != 4 || n.CohortChips[0] != "M5 Ultra" || n.CohortChips[3] != "M3 Ultra" {
		t.Fatal(n.CohortChips)
	}
	if len(n.TierChips) != 2 || n.TierChips[0] != "M5 Pro" || n.TierChips[1] != "M3 Ultra" {
		t.Fatal(n.TierChips)
	}
}

func TestNetworkRatesLegacyIntervalMinutesIgnored(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	os.WriteFile(path, []byte(`{"network_rates":{"interval_minutes":2,"window_samples":5}}`), 0600)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.NetworkRates.IntervalSeconds != 30 || c.NetworkRates.IntervalMinutes != 2 || c.NetworkRates.WindowSamples != 5 {
		t.Fatal(c.NetworkRates)
	}
}

func TestNetworkRatesLegacyMemoryGBIgnored(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	os.WriteFile(path, []byte(`{"network_rates":{"memory_gb":64}}`), 0600)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.NetworkRates.MemoryGB != 64 {
		t.Fatal(c.NetworkRates)
	}
}

func TestNetworkRatesValidation(t *testing.T) {
	n := DefaultNetworkRates()
	tooMany := make([]string, 17)
	for i := range tooMany {
		tooMany[i] = "M5 Pro"
		if i > 0 {
			tooMany[i] = "X" + string(rune('A'+i%26)) + " Pro"
		}
	}
	for _, tc := range []struct {
		mutate func(*NetworkRates)
	}{
		{func(n *NetworkRates) { n.IntervalSeconds = 14 }},
		{func(n *NetworkRates) { n.IntervalSeconds = 3601 }},
		{func(n *NetworkRates) { n.IntervalMinutes = -1 }},
		{func(n *NetworkRates) { n.WindowSamples = 1 }},
		{func(n *NetworkRates) { n.SwitchMinIntervalMinutes = 0 }},
		{func(n *NetworkRates) { n.SwitchAdvantageRatio = -0.1 }},
		{func(n *NetworkRates) { n.CohortChips = nil }},
		{func(n *NetworkRates) { n.CohortChips = []string{} }},
		{func(n *NetworkRates) { n.CohortChips = []string{"M5Pro"} }},
		{func(n *NetworkRates) { n.CohortChips = []string{"M5 Pro Extra"} }},
		{func(n *NetworkRates) { n.CohortChips = append(append([]string{}, n.CohortChips...), "M5 Pro") }},
		{func(n *NetworkRates) { n.CohortChips = tooMany }},
		{func(n *NetworkRates) { n.TierChips = []string{"M5 Pro", "M5 Pro"} }},
		{func(n *NetworkRates) { n.TierChips = []string{"bad tier"} }},
		{func(n *NetworkRates) { n.TierChips = []string{"M4 Pro"} }},
		{func(n *NetworkRates) { n.TierChips = tooMany }},
		{func(n *NetworkRates) { n.MemoryGB = -1 }},
		{func(n *NetworkRates) { n.MemoryGB = 1025 }},
		{func(n *NetworkRates) { n.MinProviders = 0 }},
		{func(n *NetworkRates) { n.NearZeroMicroUSDPerHour = -1 }},
		{func(n *NetworkRates) { n.FallbackModel = "../escape" }},
	} {
		copy := n
		tc.mutate(&copy)
		if err := copy.Validate(); err == nil {
			t.Fatal("accepted invalid network rates")
		}
	}
}
