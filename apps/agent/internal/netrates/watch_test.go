package netrates

import "testing"

func TestIsQwen4(t *testing.T) {
	for _, model := range []string{"qwen4-35b-a3b", "Qwen4-35B-A3B", "org/qwen4-35b-a3b", "Qwen4 35B", "qwen4_flash"} {
		if !isQwen4(model) || !isWatchModel(model) {
			t.Fatalf("expected watch model %q", model)
		}
	}
	for _, model := range []string{"Qwen3.5-9B", "qwen3.8-27b", "gemma-4-26b-qat-4bit", "not-qwen4", ""} {
		if isQwen4(model) || isWatchModel(model) {
			t.Fatalf("unexpected watch model %q", model)
		}
	}
}
