package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/xhawk/dev-platform/orbit/internal/applications"
	"github.com/xhawk/dev-platform/orbit/internal/deployment"
	"github.com/xhawk/dev-platform/orbit/internal/store"
)

const testSecret = "test-webhook-secret"

func testRegistry() *applications.Registry {
	return &applications.Registry{Applications: []applications.Application{
		{Name: "test-service", Image: "ghcr.io/xhawk/test-service",
			Compose: applications.Compose{Path: "/opt/apps/test-service", Service: "test-service"},
			Domain:  "test.home.arpa"},
	}}
}

func setup(t *testing.T) (*Handler, *store.Store, *deployment.Queue) {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	q := deployment.NewQueue(8)
	h, err := NewHandler(testSecret, testRegistry(), st, q)
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}
	return h, st, q
}

// packagePayload vastaa todellista GitHubin package-eventiä (ks. GHCR-dokumentaatio):
// package_type on "CONTAINER", container_metadata.tag on objekti {name, digest}.
func packagePayload() string {
	return `{
	  "action": "published",
	  "package": {
	    "name": "test-service",
	    "namespace": "xhawk",
	    "package_type": "CONTAINER",
	    "html_url": "https://github.com/xhawk/packages/17737029",
	    "package_version": {
	      "version": "sha256:3214490484d97c32a5012b04d79fda82452dfbb98e18d63945d85cc60da54e3b",
	      "container_metadata": {
	        "tag": {"name": "9775830", "digest": "sha256:3214490484d97c32a5012b04d79fda82452dfbb98e18d63945d85cc60da54e3b"},
	        "manifest": {"digest": "sha256:3214490484d97c32a5012b04d79fda82452dfbb98e18d63945d85cc60da54e3b"}
	      }
	    },
	    "registry": {"url": "https://CONTAINER.pkg.github.com/xhawk"}
	  },
	  "repository": {"full_name": "xhawk/test-service", "owner": {"login": "xhawk"}}
	}`
}

func signedRequest(t *testing.T, event, deliveryID, body, secret string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Event", event)
	req.Header.Set("X-GitHub-Delivery", deliveryID)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	return req
}

func do(t *testing.T, h *Handler, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestNewHandlerRequiresSecret(t *testing.T) {
	st, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := NewHandler("", testRegistry(), st, deployment.NewQueue(1)); err == nil {
		t.Fatal("expected error for empty secret")
	}
}

func TestPublishedPackageAccepted(t *testing.T) {
	h, st, q := setup(t)
	rec := do(t, h, signedRequest(t, "package", "d-1", packagePayload(), testSecret))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"status":"accepted"`) {
		t.Fatalf("body=%s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"application":"test-service"`) {
		t.Fatalf("body=%s", rec.Body.String())
	}

	// Delivery tallentettu ja merkitty käsitellyksi.
	exists, _ := st.DeliveryExists("d-1")
	if !exists {
		t.Fatal("delivery not recorded")
	}
	deliveries, err := st.ListDeliveries(10)
	if err != nil || len(deliveries) != 1 || !deliveries[0].Processed || deliveries[0].Application != "test-service" {
		t.Fatalf("deliveries=%v err=%v", deliveries, err)
	}

	// Työ jonossa.
	select {
	case job := <-q.Jobs():
		if job.Application != "test-service" || job.ImageRef != "ghcr.io/xhawk/test-service:9775830" || job.DeliveryID != "d-1" || job.Digest != "sha256:3214490484d97c32a5012b04d79fda82452dfbb98e18d63945d85cc60da54e3b" {
			t.Fatalf("job=%+v", job)
		}
	default:
		t.Fatal("no job enqueued")
	}
}

func TestDuplicateDelivery(t *testing.T) {
	h, _, _ := setup(t)
	body := packagePayload()
	if rec := do(t, h, signedRequest(t, "package", "d-dup", body, testSecret)); rec.Code != http.StatusOK {
		t.Fatalf("first: code=%d", rec.Code)
	}
	rec := do(t, h, signedRequest(t, "package", "d-dup", body, testSecret))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"duplicate"`) {
		t.Fatalf("second: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestInvalidSignature(t *testing.T) {
	h, _, q := setup(t)
	rec := do(t, h, signedRequest(t, "package", "d-bad", packagePayload(), "wrong-secret"))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	// Allekirjoitukseton pyyntö hylätään samoin.
	req := httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader(packagePayload()))
	req.Header.Set("X-GitHub-Event", "package")
	req.Header.Set("X-GitHub-Delivery", "d-nosig")
	if rec := do(t, h, req); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned: code=%d", rec.Code)
	}
	select {
	case <-q.Jobs():
		t.Fatal("no job should be enqueued on bad signature")
	default:
	}
}

func TestWrongEventTypeIgnored(t *testing.T) {
	h, st, q := setup(t)
	// ping (webhookin luonnin yhteydessä) ja muut eventit -> 200 ignored
	for _, ev := range []string{"ping", "push"} {
		rec := do(t, h, signedRequest(t, ev, "d-"+ev, packagePayload(), testSecret))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"ignored"`) {
			t.Fatalf("%s: code=%d body=%s", ev, rec.Code, rec.Body.String())
		}
	}
	exists, _ := st.DeliveryExists("d-ping")
	if exists {
		t.Fatal("ignored event should not record delivery")
	}
	select {
	case <-q.Jobs():
		t.Fatal("ignored event should not enqueue")
	default:
	}
}

func TestMissingDeliveryID(t *testing.T) {
	h, _, _ := setup(t)
	req := signedRequest(t, "package", "", packagePayload(), testSecret)
	req.Header.Del("X-GitHub-Delivery")
	if rec := do(t, h, req); rec.Code != http.StatusBadRequest {
		t.Fatalf("code=%d", rec.Code)
	}
}

func TestNonPublishedActionIgnored(t *testing.T) {
	h, st, q := setup(t)
	body := strings.Replace(packagePayload(), `"published"`, `"updated"`, 1)
	rec := do(t, h, signedRequest(t, "package", "d-upd", body, testSecret))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"ignored"`) {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	exists, _ := st.DeliveryExists("d-upd")
	if exists {
		t.Fatal("ignored action should not record delivery")
	}
	select {
	case <-q.Jobs():
		t.Fatal("ignored action should not enqueue")
	default:
	}
}

func TestUnknownPackage(t *testing.T) {
	h, _, _ := setup(t)
	body := strings.Replace(packagePayload(), `"name": "test-service"`, `"name": "unknown-thing"`, 1)
	rec := do(t, h, signedRequest(t, "package", "d-unk", body, testSecret))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestInvalidJSON(t *testing.T) {
	h, _, _ := setup(t)
	rec := do(t, h, signedRequest(t, "package", "d-json", "{not json", testSecret))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestImageMatchingVariants(t *testing.T) {
	h, _, q := setup(t)
	cases := []struct{ owner, name, tag string }{
		{"xhawk", "test-service", "abc1234"},
		{"Xhawk", "Test-Service", "latest"},
	}
	for i, c := range cases {
		body := fmt.Sprintf(`{"action":"published",
			"package":{"name":%q,"namespace":"xhawk","package_type":"CONTAINER","package_version":{"container_metadata":{"tag":{"name":%q,"digest":"sha256:deadbeef"}}}},
			"repository":{"owner":{"login":%q}},"registry":{"url":"https://ghcr.io"}}`,
			c.name, c.tag, c.owner)
		rec := do(t, h, signedRequest(t, "package", fmt.Sprintf("d-m%d", i), body, testSecret))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"accepted"`) {
			t.Fatalf("case %d: code=%d body=%s", i, rec.Code, rec.Body.String())
		}
		job := <-q.Jobs()
		if job.Application != "test-service" {
			t.Fatalf("case %d: job=%+v", i, job)
		}
	}
}

func TestPublicMuxOnlyExposesWebhook(t *testing.T) {
	h, _, _ := setup(t)
	mux := PublicMux(h)

	// Hallintapolut eivät ole julkisessa listenerissä
	for _, path := range []string{"/", "/api/applications", "/api/deployments", "/healthz", "/webhooks/github"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			t.Fatalf("GET %s should not be served publicly, got 200", path)
		}
	}

	// Webhook toimii myös julkisen muxin kautta
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, signedRequest(t, "package", "d-pub", packagePayload(), testSecret))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"accepted"`) {
		t.Fatalf("public webhook: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestQueueFull(t *testing.T) {
	h, _, q := setup(t)
	full := deployment.NewQueue(1)
	h.queue = full
	_ = q
	body := packagePayload()
	if rec := do(t, h, signedRequest(t, "package", "d-f1", body, testSecret)); rec.Code != http.StatusOK {
		t.Fatalf("first: code=%d", rec.Code)
	}
	// Toinen eri delivery ID täyttää jonon -> 503
	rec := do(t, h, signedRequest(t, "package", "d-f2", body, testSecret))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d body=%s", rec.Code, rec.Body.String())
	}
}
