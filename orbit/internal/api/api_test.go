package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/xhawk/dev-platform/orbit/internal/applications"
	"github.com/xhawk/dev-platform/orbit/internal/store"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	reg := &applications.Registry{Applications: []applications.Application{
		{Name: "orbit-frontend", Image: "ghcr.io/xhawk/orbit-frontend",
			Compose: applications.Compose{Path: "/opt/apps/orbit-frontend", Service: "orbit-frontend"},
			Domain:  "orbit.home.arpa", Internal: true},
		{Name: "test-service", Image: "ghcr.io/xhawk/test-service",
			Compose: applications.Compose{Path: "/opt/apps/test-service", Service: "test-service"},
			Domain:  "test.home.arpa"},
	}}
	st, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	for _, a := range reg.Applications {
		if err := st.UpsertApplication(store.Application{
			Name: a.Name, Image: a.Image, ComposePath: a.Compose.Path,
			ComposeService: a.Compose.Service, Domain: a.Domain, Internal: a.Internal,
		}); err != nil {
			t.Fatalf("upsert: %v", err)
		}
	}
	return New(reg, st, nil)
}

func get(t *testing.T, srv *Server, path string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	var body map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode %s: %v (body=%q)", path, err, rec.Body.String())
		}
	}
	return rec.Code, body
}

func TestHealthz(t *testing.T) {
	srv := newTestServer(t)
	code, body := get(t, srv, "/healthz")
	if code != http.StatusOK || body["status"] != "ok" {
		t.Fatalf("healthz: code=%d body=%v", code, body)
	}
}

func TestListApplications(t *testing.T) {
	srv := newTestServer(t)
	// Oletus: vain käyttäjän sovellukset (internal=true jää pois).
	code, body := get(t, srv, "/api/applications")
	if code != http.StatusOK {
		t.Fatalf("code=%d body=%v", code, body)
	}
	apps, ok := body["applications"].([]any)
	if !ok || len(apps) != 1 {
		t.Fatalf("expected 1 non-internal application, got %v", body)
	}
	m := apps[0].(map[string]any)
	if m["name"] != "test-service" {
		t.Fatalf("expected only test-service, got %v", m["name"])
	}
	if m["status"] != "unknown" {
		t.Fatalf("expected initial status unknown, got %v", m["status"])
	}

	// ?all=true palauttaa myös alustan sovellukset.
	code, body = get(t, srv, "/api/applications?all=true")
	if code != http.StatusOK {
		t.Fatalf("all=true: code=%d body=%v", code, body)
	}
	apps, ok = body["applications"].([]any)
	if !ok || len(apps) != 2 {
		t.Fatalf("expected 2 applications with all=true, got %v", body)
	}
	names := map[string]bool{}
	for _, a := range apps {
		am := a.(map[string]any)
		names[am["name"].(string)] = true
		if am["name"] == "orbit-frontend" && am["internal"] != true {
			t.Fatalf("orbit-frontend should be marked internal: %v", am)
		}
	}
	if !names["orbit-frontend"] || !names["test-service"] {
		t.Fatalf("missing expected apps: %v", names)
	}
}

func TestGetApplication(t *testing.T) {
	srv := newTestServer(t)
	code, body := get(t, srv, "/api/applications/test-service")
	if code != http.StatusOK {
		t.Fatalf("code=%d body=%v", code, body)
	}
	if body["image"] != "ghcr.io/xhawk/test-service" {
		t.Fatalf("unexpected image: %v", body["image"])
	}
	if body["domain"] != "test.home.arpa" {
		t.Fatalf("unexpected domain: %v", body["domain"])
	}

	code, body = get(t, srv, "/api/applications/no-such-app")
	if code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d body=%v", code, body)
	}
}

func TestWebhookEndpointMountedAndDeliveriesListed(t *testing.T) {
	srv := newTestServer(t)
	st, err := store.Open(t.TempDir() + "/wh.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.RecordDelivery("d-123", "test-service"); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkDeliveryProcessed("d-123"); err != nil {
		t.Fatal(err)
	}
	srv.store = st

	code, body := get(t, srv, "/api/webhooks/deliveries")
	if code != http.StatusOK {
		t.Fatalf("code=%d body=%v", code, body)
	}
	deliveries, ok := body["deliveries"].([]any)
	if !ok || len(deliveries) != 1 {
		t.Fatalf("expected 1 delivery, got %v", body)
	}
	d := deliveries[0].(map[string]any)
	if d["delivery_id"] != "d-123" || d["application"] != "test-service" || d["processed"] != true {
		t.Fatalf("delivery=%v", d)
	}

	// Webhook-reittiä ei ole mountattu (nil) -> 405/404
	req := httptest.NewRequest(http.MethodPost, "/webhooks/github", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatalf("webhook should not be mounted, got %d", rec.Code)
	}
}

func TestDashboardServed(t *testing.T) {
	srv := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("content-type=%s", ct)
	}
	body := rec.Body.String()
	for _, marker := range []string{"Orbit Dashboard", "/api/applications", "/api/deployments", "/api/webhooks/deliveries"} {
		if !strings.Contains(body, marker) {
			t.Fatalf("dashboard missing %q", marker)
		}
	}
}

func TestDeploymentsEmptyAndUnknownApp(t *testing.T) {
	srv := newTestServer(t)
	code, body := get(t, srv, "/api/deployments")
	if code != http.StatusOK {
		t.Fatalf("code=%d body=%v", code, body)
	}
	if deps, ok := body["deployments"].([]any); !ok || len(deps) != 0 {
		t.Fatalf("expected empty deployments, got %v", body)
	}

	code, _ = get(t, srv, "/api/applications/no-such-app/deployments")
	if code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown app deployments, got %d", code)
	}
}
