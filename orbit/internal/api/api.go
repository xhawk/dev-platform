// Package api toteuttaa Orbit Controllerin HTTP-rajapinnan.
package api

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"

	"github.com/xhawk/dev-platform/orbit/internal/applications"
	"github.com/xhawk/dev-platform/orbit/internal/store"
)

// Server on Orbit Controllerin HTTP-palvelin.
type Server struct {
	registry *applications.Registry
	store    *store.Store
	mux      *http.ServeMux
}

// New rakentaa HTTP-palvelimen rekisterillä ja tietokannalla.
// webhookHandler (voi olla nil) mountataan osoitteeseen POST /webhooks/github.
func New(reg *applications.Registry, st *store.Store, webhookHandler http.Handler) *Server {
	s := &Server{registry: reg, store: st, mux: http.NewServeMux()}
	s.routes(webhookHandler)
	return s
}

func (s *Server) routes(webhookHandler http.Handler) {
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /api/applications", s.handleListApplications)
	s.mux.HandleFunc("GET /api/applications/{name}", s.handleGetApplication)
	s.mux.HandleFunc("GET /api/applications/{name}/deployments", s.handleListAppDeployments)
	s.mux.HandleFunc("GET /api/deployments", s.handleListDeployments)
	s.mux.HandleFunc("GET /api/webhooks/deliveries", s.handleListDeliveries)
	s.mux.Handle("GET /", Dashboard())
	if webhookHandler != nil {
		s.mux.Handle("POST /webhooks/github", webhookHandler)
	}
}

// Handler palauttaa HTTP-käsittelijän.
func (s *Server) Handler() http.Handler { return s.mux }

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleListApplications(w http.ResponseWriter, r *http.Request) {
	apps, err := s.store.ListApplications()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list applications: "+err.Error())
		return
	}
	// Oletuksena vain käyttäjän sovellukset; alustan omat (internal=true)
	// sovellukset saa mukaan parametrilla ?all=true (admin-näkymä).
	if r.URL.Query().Get("all") != "true" {
		filtered := make([]store.Application, 0, len(apps))
		for _, a := range apps {
			if !a.Internal {
				filtered = append(filtered, a)
			}
		}
		apps = filtered
	}
	if apps == nil {
		apps = []store.Application{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"applications": apps})
}

func (s *Server) handleGetApplication(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	app, err := s.store.GetApplication(name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "get application: "+err.Error())
		return
	}
	if app == nil {
		writeError(w, http.StatusNotFound, "unknown application: "+name)
		return
	}
	writeJSON(w, http.StatusOK, app)
}

func (s *Server) handleListAppDeployments(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if _, ok := s.registry.ByName(name); !ok {
		writeError(w, http.StatusNotFound, "unknown application: "+name)
		return
	}
	deps, err := s.store.ListDeploymentsForApp(name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list deployments: "+err.Error())
		return
	}
	if deps == nil {
		deps = []store.Deployment{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"deployments": deps})
}

func (s *Server) handleListDeployments(w http.ResponseWriter, r *http.Request) {
	deps, err := s.store.ListDeployments()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list deployments: "+err.Error())
		return
	}
	if deps == nil {
		deps = []store.Deployment{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"deployments": deps})
}

func (s *Server) handleListDeliveries(w http.ResponseWriter, r *http.Request) {
	deliveries, err := s.store.ListDeliveries(100)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list deliveries: "+err.Error())
		return
	}
	if deliveries == nil {
		deliveries = []store.Delivery{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"deliveries": deliveries})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("api: encode response: %v", err)
	}
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": strings.TrimSpace(msg)})
}
