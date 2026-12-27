package api

import (
	"testing"
	"time"
)

func TestConsoleHistory(t *testing.T) {
	f := newFixture(t)
	owner := f.login("root", ownerPassword)
	f.srv.sampleConsole(t.Context(), nil, time.Now())
	var r struct{ Ready, Samples int }
	if owner.do("GET", "/api/v1/console/history?range=1h", nil, &r) != 200 || r.Samples != 1 || r.Ready != 1 {
		t.Fatal("no readiness sample")
	}
}
