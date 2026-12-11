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
	"time"

	"github.com/xhawk/dev-platform/orbit/internal/api"
	"github.com/xhawk/dev-platform/orbit/internal/applications"
	"github.com/xhawk/dev-platform/orbit/internal/deployment"
	"github.com/xhawk/dev-platform/orbit/internal/registry"
	"github.com/xhawk/dev-platform/orbit/internal/shell"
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
	addr := flag.String("addr", envOr("ORBIT_ADDR", "127.0.0.1:8090"), "admin API listen address (vain yksityinen verkko)")
	webhookAddr := flag.String("webhook-addr", envOr("ORBIT_WEBHOOK_ADDR", "127.0.0.1:8081"), "webhook listener address (Tailscale Funnel osoittaa tähän)")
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
			Internal:       a.Internal,
		}); err != nil {
			log.Fatalf("upsert application %s: %v", a.Name, err)
		}
	}

	// GHCR-asiakas (read-only token). Vaihe 3: digestin ratkaisu + image pull.
	regClient := registry.NewClient(os.Getenv("GHCR_USER"), os.Getenv("GHCR_READ_TOKEN"))
	if regClient.Token == "" {
		log.Printf("WARNING: GHCR_READ_TOKEN ei asetettu, image-pull ohitetaan")
	}

	// Deployment-jono ja työntekijä: resolve digest → pull → compose deploy →
	// health check → rollback (vaiheet 3–4).
	engine := deployment.NewEngine(st, shell.ExecRunner{}, 90*time.Second, 2*time.Second)
	queue := deployment.NewQueue(64)
	go func() {
		for job := range queue.Jobs() {
			app, err := st.GetApplication(job.Application)
			if err != nil || app == nil {
				log.Printf("worker: unknown application %s (delivery %s)", job.Application, job.DeliveryID)
				continue
			}
			if regClient.Token != "" {
				// Payload voi sisältää digestin suoraan — silloin ei tarvita rekisterikyselyä.
				if job.Digest == "" {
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
				}
				if err := regClient.Pull(job.ImageRef); err != nil {
					log.Printf("worker: pull %s: %v", job.ImageRef, err)
					id, cerr := st.CreateDeployment(job.Application, job.Digest, "failed")
					if cerr == nil {
						_ = st.FinishDeployment(id, "failed", err.Error())
					}
					continue
				}
			}
			status, err := engine.Deploy(*app, job)
			if err != nil {
				log.Printf("worker: deploy %s: %v (status=%s)", job.Application, err, status)
			} else {
				log.Printf("worker: deploy %s finished: %s", job.Application, status)
			}
		}
	}()

	var wh *webhook.Handler
	if webhookSecret != "" {
		h, err := webhook.NewHandler(webhookSecret, reg, st, queue)
		if err != nil {
			log.Fatalf("webhook handler: %v", err)
		}
		wh = h
	} else {
		log.Printf("WARNING: ORBIT_WEBHOOK_SECRET ei asetettu, /webhooks/github ei ole käytössä")
	}

	var whI http.Handler
	if wh != nil {
		whI = wh
	}
	srv := api.New(reg, st, whI) // admin-rajapinta: myös /webhooks/github sisäverkossa

	// Julkinen webhook-listener: vain POST /webhooks/github, ei hallintarajapintaa.
	// Tailscale Funnel (vaihe 5) ohjaa julkisen :443-liikenteen tähän osoitteeseen.
	if wh != nil {
		webhookSrv := &http.Server{Addr: *webhookAddr, Handler: webhook.PublicMux(wh), ReadHeaderTimeout: 10 * time.Second}
		go func() {
			log.Printf("orbit webhook listener on %s (vain POST /webhooks/github, Tailscale Funnel -> tämä)", *webhookAddr)
			if err := webhookSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				log.Fatalf("webhook listener: %v", err)
			}
		}()
	}

	log.Printf("orbit-server admin API on %s (db=%s, config=%s, apps=%d)",
		*addr, *dbPath, *configPath, len(reg.Applications))
	if err := http.ListenAndServe(*addr, srv.Handler()); err != nil {
		log.Fatalf("http server: %v", err)
	}
}
