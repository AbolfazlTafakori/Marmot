package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"marmot/internal/alerts"
	"marmot/internal/config"
)

// alertsView never carries the bot token back to the browser.
type alertsView struct {
	TelegramToken    string `json:"telegramToken,omitempty"` // write only; empty keeps the saved one
	TelegramTokenSet bool   `json:"telegramTokenSet"`
	TelegramChatID   int64  `json:"telegramChatId"` // 0 turns Telegram off
	TelegramAPI      string `json:"telegramApi,omitempty"`
	TelegramCommands bool   `json:"telegramCommands"`
	WebhookURL       string `json:"webhookUrl,omitempty"`
	Proxy            string `json:"proxy,omitempty"`
	AfterSeconds     int    `json:"afterSeconds"`
}

func alertsFrom(c *config.Config) alertsView {
	a := c.Alerts
	return alertsView{
		TelegramTokenSet: a.TelegramTokenFile != "", TelegramChatID: a.TelegramChatID, TelegramAPI: a.TelegramAPI,
		TelegramCommands: a.TelegramCommands, WebhookURL: a.WebhookURL, Proxy: a.Proxy,
		AfterSeconds: int(a.After.D() / time.Second),
	}
}

func (s *Server) handleAlertsGet(w http.ResponseWriter, _ *http.Request, _ *authCtx) {
	writeJSON(w, http.StatusOK, alertsFrom(s.cfg.Node.Config()))
}

func (s *Server) handleAlertsPut(w http.ResponseWriter, r *http.Request, a *authCtx) {
	var req alertsView
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.TelegramToken != "" && !alerts.ValidToken(req.TelegramToken) {
		s.writeConfigError(w, invalidField("telegramToken", "not a Telegram bot token"))
		return
	}
	if req.AfterSeconds < 0 || req.AfterSeconds > 86400 {
		s.writeConfigError(w, invalidField("afterSeconds", "must be 0..86400"))
		return
	}
	old := ""
	loaded, _, err := s.mutateConfig(func(c *config.Config) error {
		file := c.Alerts.TelegramTokenFile
		old = file
		if req.TelegramToken != "" {
			// A new file each time: running senders reread it because the
			// configuration changes, and a failed apply leaves the old one.
			next := filepath.Join(c.API.DataDir, "telegram-"+time.Now().UTC().Format("20060102150405.000")+".token")
			if err := writeFileAtomic(next, []byte(req.TelegramToken+"\n")); err != nil {
				return err
			}
			file = next
		}
		if req.TelegramChatID == 0 {
			file = ""
		}
		c.Alerts = config.Alerts{
			TelegramTokenFile: filepath.ToSlash(file), TelegramChatID: req.TelegramChatID, TelegramAPI: req.TelegramAPI,
			TelegramCommands: req.TelegramCommands, WebhookURL: req.WebhookURL, Proxy: req.Proxy,
			After: config.Duration(time.Duration(req.AfterSeconds) * time.Second),
		}
		return nil
	})
	if err != nil {
		s.writeConfigError(w, err)
		return
	}
	// Only files this handler made; the operator may keep one elsewhere.
	if name := filepath.Base(old); old != loaded.Config.Alerts.TelegramTokenFile && strings.HasPrefix(name, "telegram-") && strings.HasSuffix(name, ".token") {
		_ = os.Remove(old)
	}
	s.audit(r, a, "alerts.update", "")
	writeJSON(w, http.StatusOK, alertsFrom(loaded.Config))
}

// handleAlertsTest sends a test message with the saved settings.
func (s *Server) handleAlertsTest(w http.ResponseWriter, r *http.Request, a *authCtx) {
	c := s.cfg.Node.Config()
	if !c.Alerts.Enabled() {
		writeError(w, http.StatusConflict, "alerts_off", "save a Telegram chat or a webhook first")
		return
	}
	s.audit(r, a, "alerts.test", "")
	if err := alerts.Test(r.Context(), c.Alerts, c.Node.ID); err != nil {
		writeError(w, http.StatusBadGateway, "alert_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
