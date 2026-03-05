package gitops

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"time"
)

// HTTPHandler provides HTTP endpoints for the GitOps controller.
// The API is intentionally minimal - just trigger and status.
type HTTPHandler struct {
	controller    *Controller
	webhookSecret string
	logger        *slog.Logger
	startTime     time.Time
}

// NewHTTPHandler creates a new HTTP handler.
func NewHTTPHandler(controller *Controller, webhookSecret string, logger *slog.Logger) *HTTPHandler {
	return &HTTPHandler{
		controller:    controller,
		webhookSecret: webhookSecret,
		logger:        logger,
		startTime:     time.Now(),
	}
}

// RegisterRoutes registers HTTP routes on the given mux.
func (h *HTTPHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /health", h.handleHealth)
	mux.HandleFunc("POST /api/sync", h.handleSync)
	mux.HandleFunc("POST /api/webhook", h.handleWebhook)
	mux.HandleFunc("GET /api/status", h.handleStatus)
}

// handleHealth returns health status.
func (h *HTTPHandler) handleHealth(w http.ResponseWriter, r *http.Request) {
	status := h.controller.Status()

	h.jsonResponse(w, http.StatusOK, map[string]any{
		"status":         "healthy",
		"uptime":         time.Since(h.startTime).String(),
		"hostname":       status.Hostname,
		"current_commit": status.CurrentCommit,
		"last_fetch":     status.LastFetch.Format(time.RFC3339),
	})
}

// handleSync triggers an immediate sync (manual trigger).
func (h *HTTPHandler) handleSync(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("manual sync requested", "remote_addr", r.RemoteAddr)

	h.controller.Trigger()

	h.jsonResponse(w, http.StatusAccepted, map[string]string{
		"status":  "triggered",
		"message": "sync has been triggered",
	})
}

// handleWebhook handles webhook callbacks (GitLab, GitHub, etc).
// The webhook just triggers a sync - payload content doesn't matter.
func (h *HTTPHandler) handleWebhook(w http.ResponseWriter, r *http.Request) {
	// Validate webhook secret if configured
	if h.webhookSecret != "" {
		// GitLab style
		token := r.Header.Get("X-Gitlab-Token")
		// GitHub style
		if token == "" {
			token = r.Header.Get("X-Hub-Signature-256")
		}

		if token != h.webhookSecret {
			h.logger.Warn("invalid webhook token", "remote_addr", r.RemoteAddr)
			h.jsonResponse(w, http.StatusUnauthorized, map[string]string{
				"error": "invalid webhook token",
			})
			return
		}
	}

	h.logger.Info("webhook received, triggering sync", "remote_addr", r.RemoteAddr)

	h.controller.Trigger()

	h.jsonResponse(w, http.StatusOK, map[string]string{
		"status":  "triggered",
		"message": "sync triggered by webhook",
	})
}

// handleStatus returns detailed sync status.
func (h *HTTPHandler) handleStatus(w http.ResponseWriter, r *http.Request) {
	status := h.controller.Status()

	h.jsonResponse(w, http.StatusOK, map[string]any{
		"hostname":       status.Hostname,
		"repo_url":       status.RepoURL,
		"current_commit": status.CurrentCommit,
		"last_fetch":     status.LastFetch.Format(time.RFC3339),
	})
}

func (h *HTTPHandler) jsonResponse(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}
