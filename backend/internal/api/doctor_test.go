package api

import (
	"net/http"
	"testing"

	"marmot/internal/store"
)

func TestDoctorEndpoint(t *testing.T) {
	f := newFixture(t)
	f.addAdmin("viewer", "viewer-password-123", store.RoleViewer)
	viewer := f.login("viewer", "viewer-password-123")
	owner := f.login("root", ownerPassword)

	// Viewer cannot run doctor.
	if code := viewer.do(http.MethodPost, "/api/v1/node/doctor", map[string]any{}, nil); code != http.StatusForbidden {
		t.Fatalf("viewer POST /node/doctor = %d, want 403", code)
	}

	// Owner can run doctor and gets a valid report.
	var report doctorReportView
	if code := owner.do(http.MethodPost, "/api/v1/node/doctor", map[string]any{}, &report); code != http.StatusOK {
		t.Fatalf("owner POST /node/doctor = %d, want 200", code)
	}
	if report.Results == nil {
		t.Fatal("expected non-nil results slice in doctor report")
	}
}
