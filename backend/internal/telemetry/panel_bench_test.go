package telemetry

import (
	"io"
	"log/slog"
	"testing"
)

func BenchmarkPanelLog(b *testing.B) {
	log, hub := NewLogger(io.Discard, new(slog.LevelVar), slog.LevelWarn)
	_, cancel := hub.Subscribe()
	defer cancel()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		log.Info("path established", "peer", "exit-1", "tunnel", "web", "seq", i)
	}
}
func BenchmarkFilteredDebug(b *testing.B) {
	log, _ := NewLogger(io.Discard, new(slog.LevelVar), slog.LevelWarn)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		log.Debug("frame received", "peer", "exit-1")
	}
}
