package server

import (
	"freebuff-proxy/backend/internal/admin"
	"freebuff-proxy/backend/internal/dashboard"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestAdminRoutesAllRegister pins the admin route table to the mux: every
// row must be mountable and reachable with its registered method pattern,
// and no row may be orphaned (an unmounted row would silently 404, an
// unimplemented row panics RegisterAdminRoutes). A wrong-method probe
// returns 405 exactly when the path's pattern is registered (ServeMux's
// documented behavior), without invoking the auth middlewares.
func TestAdminRoutesAllRegister(t *testing.T) {
	a := admin.NewHandlers(admin.Deps{})
	mux := http.NewServeMux()
	noop := func(h http.Handler) http.HandlerFunc { return h.ServeHTTP }
	a.RegisterAdminRoutes(mux, nil, nil, noop)

	for _, r := range dashboard.AdminRoutes {
		probe := http.MethodDelete
		if r.Method == http.MethodDelete {
			probe = http.MethodPatch
		}
		req := httptest.NewRequest(probe, r.Path, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s: wrong-method probe status = %d, want 405 (row not registered)", r.Method, r.Path, rec.Code)
		}
	}
}
