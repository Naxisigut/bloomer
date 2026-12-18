package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"bloomer/agent/internal/netrates"
)

func (h *Handler) surgeAlert(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		failure(w, 405, "method_not_allowed", "Method unavailable", id)
		return
	}
	if r.URL.RawQuery != "" {
		failure(w, 400, "invalid_request", "Query parameters are not supported", id)
		return
	}
	if h.networkRates == nil {
		if r.Method == http.MethodGet {
			writeJSON(w, 200, netrates.UnavailableSurgeView())
			return
		}
		failure(w, 503, "surge_alert_unavailable", "Surge alerts unavailable", id)
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, 200, h.networkRates.SurgeStatus())
		return
	}
	if r.Header.Get("Content-Type") != "application/json" {
		failure(w, 415, "invalid_request", "Use application/json", id)
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	decoder.DisallowUnknownFields()
	var body *struct {
		Enabled         *bool     `json:"enabled"`
		DurationMinutes *int      `json:"duration_minutes"`
		ResidentModels  *[]string `json:"resident_models"`
	}
	if decoder.Decode(&body) != nil || body == nil || decoder.Decode(new(any)) != io.EOF ||
		body.Enabled == nil || body.DurationMinutes == nil || body.ResidentModels == nil {
		failure(w, 400, "invalid_request", "Invalid surge alert settings", id)
		return
	}
	view, err := h.networkRates.SetSurge(netrates.SurgeConfig{Enabled: *body.Enabled, DurationMinutes: *body.DurationMinutes, ResidentModels: *body.ResidentModels})
	if errors.Is(err, netrates.ErrInvalidSurgeConfig) {
		failure(w, 400, "invalid_request", "Invalid surge alert settings", id)
		return
	}
	if err != nil {
		failure(w, 503, "surge_alert_unavailable", "Surge alerts unavailable", id)
		return
	}
	writeJSON(w, 200, view)
}
