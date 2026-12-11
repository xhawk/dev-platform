// Orbit Server on Orbit Controllerin pääkomponentti.
//
// Käynnistys:
//
//	orbit-server -config orbit/config/applications.yaml -db /var/lib/orbit/orbit.db -addr 127.0.0.1:8090
//
// Ympäristömuuttujat:
//
//	ORBIT_CONFIG          sovellusrekisterin polku (oletus: ./config/applications.yaml)
//	ORBIT_DB              SQLite-tietokannan polku (oletus: ./orbit.db)
//	ORBIT_ADDR            kuunteluosoite (oletus: 127.0.0.1:8090)
//	ORBIT_WEBHOOK_SECRET  GitHub-webhookin HMAC-salaisuus (pakollinen)
//	GHCR_USER             GHCR read-only -käyttäjänimi
//	GHCR_READ_TOKEN       GHCR read-only -token (image pull)
package main

import (
	"flag"
	"log"
	"net/http"
	"os"

	"github.com/xhawk/dev-platform/orbit/internal/api"
	"github.com/xhawk/dev-platform/orbit/internal/applications"
	"github.com/xhawk/dev-platform/orbit/internal/deployment"
	"github.com/xhawk/dev-platform/orbit/internal/registry"
	"github.com/xhawk/dev-platform/orbit/internal/store"
	"github.com/xhawk/dev-platform/orbit/internal/webhook"
)

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	configPath := flag.String("config", envOr("ORBIT_CONFIG", "./config/applications.yaml"), "application registry YAML path")
	dbPath := flag.String("db", envOr("ORBIT_DB", "./orbit.db"), "SQLite database path")
	addr := flag.String("addr", envOr("ORBIT_ADDR", "127.0.0.1:8090"), "listen address")
	flag.Parse()

	webhookSecret := os.Getenv("ORBIT_WEBHOOK_SECRET")

	reg, err := applications.Load(*configPath)
	if err != nil {
		log.Fatalf("load registry: %v", err)
	}

	st, err := store.Open(*dbPath)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer st.Close()

	// Synkronoi rekisterin sovellukset tietokantaan (digestit ja status säilyvät).
	for _, a := range reg.Applications {
		if err := st.UpsertApplication(store.Application{
			Name:           a.Name,
			Image:          a.Image,
			ComposePath:    a.Compose.Path,
			ComposeService: a.Compose.Service,
			Domain:         a.Domain,
		}); err != nil {
			log.Fatalf("upsert application %s: %v", a.Name, err)
		}
	}

	// GHCR-asiakas (read-only token). Vaihe 3: digestin ratkaisu + image pull.
	regClient := registry.NewClient(os.Getenv("GHCR_USER"), os.Getenv("GHCR_READ_TOKEN"))
	if regClient.Token == "" {
		log.Printf("WARNING: GHCR_READ_TOKEN ei asetettu, image-pull ohitetaan")
	}

	// Deployment-jono ja työntekijä. Vaiheessa 3 työntekijä ratkaisee digestin
	// ja vetää imagen; vaihe 4 ajaa varsinaisen Compose-deployn.
	queue := deployment.NewQueue(64)
	go func() {
		for job := range queue.Jobs() {
			ref := job.ImageRef
			if regClient.Token != "" {
				digest, err := regClient.ResolveDigest(job.ImageRef)
				if err != nil {
					log.Printf("worker: resolve digest %s: %v", job.ImageRef, err)
					id, cerr := st.CreateDeployment(job.Application, job.ImageRef, "failed")
					if cerr == nil {
						_ = st.FinishDeployment(id, "failed", err.Error())
					}
					continue
				}
				job.Digest = digest
				ref = digest
				if err := regClient.Pull(job.ImageRef); err != nil {
					log.Printf("worker: pull %s: %v", job.ImageRef, err)
					id, cerr := st.CreateDeployment(job.Application, digest, "failed")
					if cerr == nil {
						_ = st.FinishDeployment(id, "failed", err.Error())
					}
					continue
				}
			}
			id, err := st.CreateDeployment(job.Application, ref, "queued")
			if err != nil {
				log.Printf("worker: create deployment for %s: %v", job.Application, err)
				continue
			}
			log.Printf("worker: queued deployment #%d %s (%s, delivery %s)", id, job.Application, ref, job.DeliveryID)
		}
	}()

	var wh http.Handler
	if webhookSecret != "" {
		h, err := webhook.NewHandler(webhookSecret, reg, st, queue)
		if err != nil {
			log.Fatalf("webhook handler: %v", err)
		}
		wh = h
	} else {
		log.Printf("WARNING: ORBIT_WEBHOOK_SECRET ei asetettu, /webhooks/github ei ole käytössä")
	}

	srv := api.New(reg, st, wh)
	log.Printf("orbit-server listening on %s (db=%s, config=%s, apps=%d, webhook=%v)",
		*addr, *dbPath, *configPath, len(reg.Applications), wh != nil)
	if err := http.ListenAndServe(*addr, srv.Handler()); err != nil {
		log.Fatalf("http server: %v", err)
	}
}
