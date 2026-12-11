// Package webhook vastaanottaa GitHubin GHCR-julkaisutapahtumat
// (package-eventit) ja validoi ne ennen deployment-jonoon siirtoa.
//
// Käsittelyjärjestys:
//  1. HMAC-SHA256 -allekirjoituksen tarkistus (X-Hub-Signature-256)
//  2. Tapahtumatyypin tarkistus (vain "package")
//  3. Vain julkaisutapahtumat (action == "published")
//  4. Paketin pitää kuulua tunnetulle Orbit-sovellukselle
//  5. Delivery ID -duplikaattien esto
//  6. Deployment-työ jonoon
package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/xhawk/dev-platform/orbit/internal/applications"
	"github.com/xhawk/dev-platform/orbit/internal/deployment"
	"github.com/xhawk/dev-platform/orbit/internal/store"
)

// maxBodyBytes rajoittaa webhook-rungon koon (1 MiB).
const maxBodyBytes = 1 << 20

// PackageEvent on GitHubin package-eventin (GHCR-julkaisu) payload.
type PackageEvent struct {
	Action  string `json:"action"` // "published" | "updated" | ...
	Package struct {
		Name           string `json:"name"`
		Namespace      string `json:"namespace"`    // esim. "xhawk"
		PackageType    string `json:"package_type"` // "CONTAINER" GHCR:lle
		HTMLURL        string `json:"html_url"`
		PackageVersion struct {
			Version           string `json:"version"` // sha256:... (jos digest-versio)
			ContainerMetadata struct {
				Tag struct {
					Name   string `json:"name"`   // esim. "9775830"
					Digest string `json:"digest"` // sha256:...
				} `json:"tag"`
				Manifest struct {
					Digest string `json:"digest"` // manifest list -digesti
				} `json:"manifest"`
			} `json:"container_metadata"`
		} `json:"package_version"`
	} `json:"package"`
	Repository struct {
		FullName string `json:"full_name"`
		Owner    struct {
			Login string `json:"login"`
		} `json:"owner"`
	} `json:"repository"`
	Registry struct {
		URL string `json:"url"` // esim. "https://ghcr.io"
	} `json:"registry"`
}

// PublicMux palauttaa julkisen webhook-listenerin HTTP-muxin.
// Se palvelee VAIN osoitetta POST /webhooks/github — hallintarajapinta
// (/api/...) ei ole tässä listenerissä lainkaan. Tailscale Funnel
// ohjaa julkisen :443-liikenteen tähän listeneriin (esim. 127.0.0.1:8081).
func PublicMux(h *Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("POST /webhooks/github", h)
	return mux
}

// Handler on GitHub-webhookin HTTP-käsittelijä.
type Handler struct {
	secret []byte
	reg    *applications.Registry
	store  *store.Store
	queue  *deployment.Queue
}

// NewHandler luo käsittelijän. secret ei saa olla tyhjä.
func NewHandler(secret string, reg *applications.Registry, st *store.Store, q *deployment.Queue) (*Handler, error) {
	if secret == "" {
		return nil, fmt.Errorf("webhook secret is empty (set ORBIT_WEBHOOK_SECRET)")
	}
	return &Handler{secret: []byte(secret), reg: reg, store: st, queue: q}, nil
}

// ServeHTTP käsittelee POST /webhooks/github -pyynnön.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	deliveryID := r.Header.Get("X-GitHub-Delivery")
	if deliveryID == "" {
		writeError(w, http.StatusBadRequest, "missing X-GitHub-Delivery header")
		return
	}

	// 2. Tapahtumatyyppi: vain package-eventit käsitellään, muut (esim. ping)
	// hyväksytään 200:lla, jotta GitHub ei merkitse deliveryä epäonnistuneeksi.
	if ev := r.Header.Get("X-GitHub-Event"); ev != "package" {
		log.Printf("webhook: ohitetaan event-tyyppi %q (delivery %s)", ev, deliveryID)
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored", "reason": "event=" + ev})
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		writeError(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}

	// 1. HMAC-SHA256 -allekirjoitus.
	if !h.verifySignature(r.Header.Get("X-Hub-Signature-256"), body) {
		writeError(w, http.StatusUnauthorized, "invalid signature")
		return
	}

	var event PackageEvent
	if err := json.Unmarshal(body, &event); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload: "+err.Error())
		return
	}

	// 3. Vain julkaisutapahtumat ja vain container-paketit (GHCR).
	if event.Action != "published" {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored", "reason": "action=" + event.Action})
		return
	}
	if event.Package.PackageType != "" && !strings.EqualFold(event.Package.PackageType, "container") {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored", "reason": "package_type=" + event.Package.PackageType})
		return
	}

	// 4. Paketin yhdistäminen tunnetulle sovellukselle.
	app, imageRef, digest := h.matchApplication(&event)
	if app == nil {
		writeError(w, http.StatusNotFound, "package does not belong to any known application: "+event.Package.Name)
		return
	}

	// 5. Duplikaattien esto delivery ID:llä.
	exists, err := h.store.DeliveryExists(deliveryID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "check delivery: "+err.Error())
		return
	}
	if exists {
		writeJSON(w, http.StatusOK, map[string]string{"status": "duplicate", "delivery_id": deliveryID})
		return
	}
	if err := h.store.RecordDelivery(deliveryID, app.Name); err != nil {
		writeError(w, http.StatusInternalServerError, "record delivery: "+err.Error())
		return
	}

	// 6. Deployment-työ jonoon. Digest tulee suoraan payloadista, jos siellä on.
	job := deployment.Job{
		Application: app.Name,
		ImageRef:    imageRef,
		Digest:      digest,
		DeliveryID:  deliveryID,
	}
	if err := h.queue.Enqueue(job); err != nil {
		writeError(w, http.StatusServiceUnavailable, "deployment queue full")
		return
	}
	if err := h.store.MarkDeliveryProcessed(deliveryID); err != nil {
		log.Printf("webhook: mark delivery %s processed: %v", deliveryID, err)
	}

	log.Printf("webhook: accepted delivery %s: %s -> %s", deliveryID, imageRef, app.Name)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":      "accepted",
		"delivery_id": deliveryID,
		"application": app.Name,
		"image":       imageRef,
	})
}

// verifySignature tarkistaa X-Hub-Signature-256 -headerin (muoto "sha256=<hex>").
func (h *Handler) verifySignature(header string, body []byte) bool {
	if !strings.HasPrefix(header, "sha256=") {
		return false
	}
	got, err := hex.DecodeString(strings.TrimPrefix(header, "sha256="))
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, h.secret)
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

// matchApplication yrittää yhdistää paketin rekisteröityyn sovellukseen.
// Palauttaa sovelluksen, image-viitteen (tagilla) ja digestin, jos payloadissa on.
func (h *Handler) matchApplication(ev *PackageEvent) (*applications.Application, string, string) {
	owner := strings.ToLower(ev.Package.Namespace)
	if owner == "" {
		owner = strings.ToLower(ev.Repository.Owner.Login)
	}
	name := strings.ToLower(ev.Package.Name)

	cm := ev.Package.PackageVersion.ContainerMetadata
	tag := cm.Tag.Name
	digest := cm.Tag.Digest
	if digest == "" {
		digest = cm.Manifest.Digest
	}
	if digest == "" && strings.HasPrefix(ev.Package.PackageVersion.Version, "sha256:") {
		digest = ev.Package.PackageVersion.Version
	}

	var candidates []string
	if owner != "" && name != "" {
		candidates = append(candidates, "ghcr.io/"+owner+"/"+name)
	}
	for _, c := range candidates {
		ref := c
		if tag != "" {
			ref = c + ":" + tag
		}
		if app, ok := h.reg.ByImage(ref); ok {
			return app, ref, digest
		}
		if app, ok := h.reg.ByImage(c); ok {
			return app, c, digest
		}
	}
	return nil, "", ""
}

// registryHost palauttaa rekisterin URL:n host-osan ilman skeemaa.
func registryHost(url string) string {
	url = strings.TrimPrefix(url, "https://")
	url = strings.TrimPrefix(url, "http://")
	return strings.TrimSuffix(url, "/")
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
