package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// The reference parser must not expand the existing supported-model routes.
func TestT197ReferenceDoesNotActivateLegacyConnector(t *testing.T) {
	c := pollConfig{Username: "admin", Password: "synthetic-only", TimeoutSeconds: 2, Pro4Preview: true}
	for _, id := range []string{"sonoffpro3pct-001122334455", "sonoffpro3pct120-001122334455"} {
		for _, model := range []string{"PRO-3PCT120", "MINI-1GSP"} {
			info := map[string]any{"id": id, "mac": "00:11:22:33:44:55", "model": model, "initial_password": true, "auth_en": true, "auth_domain": id}
			if _, _, _, err := identity(info, c); err == nil {
				t.Fatal("reference family must remain unsupported in running connector")
			}
		}
	}
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()
	c.Endpoint = srv.URL
	if _, err := rpc(context.Background(), c, srv.Client(), "EnergyMeter.GetStatus", 0, 1, "sonoffpro3pct-001122334455", time.Now()); err == nil || hits.Load() != 0 {
		t.Fatal("reference-only method unexpectedly reached transport")
	}
}
