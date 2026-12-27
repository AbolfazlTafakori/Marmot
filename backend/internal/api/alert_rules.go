package api

import (
	"net/http"
	"runtime"

	"marmot/internal/alerts"
)

func alertMeasurements(p string) alerts.Values {
	values := alerts.Values{Disk: diskPercent(p)}
	if runtime.GOOS == "linux" {
		m := sampleHostMetrics()
		if m.CPUPct > 0 {
			values.CPU = &m.CPUPct
		}
		if m.MemPct > 0 {
			values.RAM = &m.MemPct
		}
	}
	return values
}
func (s *Server) alertRules(w http.ResponseWriter, r *http.Request, a *authCtx) {
	if r.Method == "PUT" {
		var settings alerts.Rules
		if !decodeJSON(w, r, &settings) {
			return
		}
		if err := s.AlertMonitor.Set(settings); err != nil {
			writeError(w, 422, "alert_rules", "check thresholds and data directory")
			return
		}
		s.audit(r, a, "alerts.rules", "local")
	}
	rules, v := s.AlertMonitor.Read()
	writeJSON(w, 200, map[string]any{"rules": rules, "values": v})
}
