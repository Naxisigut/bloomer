package netrates

import "strings"

// isWatchModel reports models that should appear in network stats even when they
// only run on machines outside the configured memory and chip-tier cohort.
// Qwen4 currently needs 96GB+ Max/Ultra, so a 64GB Pro box would otherwise
// never see it. These models are observation-only: they are not recommended
// and must not be auto-switched onto this machine.
func isWatchModel(model string) bool {
	return isQwen4(model)
}

func observationOnly(c Candidate) bool {
	return c.WatchOnly || isWatchModel(c.Model)
}

func isQwen4(model string) bool {
	model = strings.TrimSpace(model)
	if i := strings.LastIndex(model, "/"); i >= 0 {
		model = model[i+1:]
	}
	model = strings.ToLower(model)
	model = strings.ReplaceAll(model, " ", "-")
	model = strings.ReplaceAll(model, "_", "-")
	return strings.HasPrefix(model, "qwen4")
}
