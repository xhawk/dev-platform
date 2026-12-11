// Package deployment sisältää Orbitin deployment-moottorin:
// Docker Compose -päivitys, health check ja rollback.
//
// Deploy-virta:
//
//  1. Tallenna edellinen digest
//  2. Taggaa uusi image paikallisesti (orbit-<digest12>)
//  3. Päivitä IMAGE_TAG sovelluksen .env-tiedostoon
//  4. docker compose up -d
//  5. Odota health check
//     onnistui -> current_digest = uusi, status running, deployment succeeded
//     epäonnistui -> rollback vanhaan digestiin, deployment rolled_back
package deployment

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xhawk/dev-platform/orbit/internal/shell"
	"github.com/xhawk/dev-platform/orbit/internal/store"
)

// Engine ajaa deploymentit Docker Compose -kautta.
type Engine struct {
	store          *store.Store
	runner         shell.Runner
	healthTimeout  time.Duration
	healthInterval time.Duration
}

// NewEngine luo moottorin. Health checkille annetaan timeout ja pollausväli.
func NewEngine(st *store.Store, runner shell.Runner, healthTimeout, healthInterval time.Duration) *Engine {
	if healthTimeout <= 0 {
		healthTimeout = 90 * time.Second
	}
	if healthInterval <= 0 {
		healthInterval = 2 * time.Second
	}
	return &Engine{store: st, runner: runner, healthTimeout: healthTimeout, healthInterval: healthInterval}
}

// Deploy ajaa yhden deployment-työn: compose up + health check + rollback.
// Palauttaa lopullisen statuksen ("succeeded", "rolled_back" tai "failed").
func (e *Engine) Deploy(app store.Application, job Job) (string, error) {
	digest := job.Digest
	if digest == "" {
		// Ilman digestia käytetään image-viitteen tagia (kehitys / ei GHCR-tokenia).
		digest = job.ImageRef
	}

	id, err := e.store.CreateDeployment(app.Name, digest, "running")
	if err != nil {
		return "failed", fmt.Errorf("create deployment row: %w", err)
	}

	prev := ""
	if current, err := e.store.GetApplication(app.Name); err == nil && current != nil {
		prev = current.CurrentDigest
	}

	// 2. Taggaa uusi image paikallisesti digestistä johdetulla tagilla.
	localTag := LocalTagFor(digest)
	if strings.HasPrefix(digest, "sha256:") {
		host, repo, err := splitRef(job.ImageRef)
		if err != nil {
			e.finish(id, app, "failed", prev, fmt.Errorf("parse image ref: %w", err))
			return "failed", err
		}
		if _, err := e.runner.Run("", "docker", "tag", host+"/"+repo+"@"+digest, host+"/"+repo+":"+localTag); err != nil {
			e.finish(id, app, "failed", prev, fmt.Errorf("docker tag: %w", err))
			return "failed", err
		}
	}

	// 3. Päivitä IMAGE_TAG .env-tiedostoon (säilyttää muut rivit, esim. GHCR_TOKEN).
	envPath := filepath.Join(app.ComposePath, ".env")
	if err := UpsertEnv(envPath, "IMAGE_TAG", localTag); err != nil {
		e.finish(id, app, "failed", prev, fmt.Errorf("update .env: %w", err))
		return "failed", err
	}

	// 4. Compose up.
	if err := e.composeUp(app); err != nil {
		e.finish(id, app, "failed", prev, fmt.Errorf("compose up: %w", err))
		return "failed", err
	}

	// 5. Health check.
	health := &HealthChecker{runner: e.runner, container: app.ComposeService,
		timeout: e.healthTimeout, interval: e.healthInterval}
	if err := health.WaitHealthy(); err != nil {
		log.Printf("engine: %s health check failed: %v — rollback", app.Name, err)
		return e.rollback(id, app, digest, prev, err)
	}

	// Onnistui: päivitä digestit ja status.
	if err := e.store.SetApplicationDigests(app.Name, digest, prev); err != nil {
		log.Printf("engine: set digests %s: %v", app.Name, err)
	}
	if err := e.store.SetApplicationStatus(app.Name, "running"); err != nil {
		log.Printf("engine: set status %s: %v", app.Name, err)
	}
	if err := e.store.FinishDeployment(id, "succeeded", ""); err != nil {
		log.Printf("engine: finish deployment %d: %v", id, err)
	}
	log.Printf("engine: deployment #%d %s -> %s succeeded", id, app.Name, digest)
	return "succeeded", nil
}

// rollback palauttaa edellisen version käyttöön.
func (e *Engine) rollback(id int64, app store.Application, failedDigest, prev string, cause error) (string, error) {
	if prev == "" || !strings.HasPrefix(prev, "sha256:") {
		// Ei aiempaa versiota: merkitään vain epäonnistuneeksi.
		e.store.SetApplicationStatus(app.Name, "failed")
		_ = e.store.FinishDeployment(id, "failed", cause.Error())
		return "failed", cause
	}
	prevTag := LocalTagFor(prev)
	envPath := filepath.Join(app.ComposePath, ".env")
	if err := UpsertEnv(envPath, "IMAGE_TAG", prevTag); err != nil {
		log.Printf("engine: rollback .env %s: %v", app.Name, err)
	}
	if err := e.composeUp(app); err != nil {
		log.Printf("engine: rollback compose up %s: %v", app.Name, err)
		_ = e.store.FinishDeployment(id, "failed", cause.Error()+"; rollback failed: "+err.Error())
		return "failed", cause
	}
	_ = e.store.SetApplicationDigests(app.Name, prev, "")
	_ = e.store.SetApplicationStatus(app.Name, "running")
	_ = e.store.FinishDeployment(id, "rolled_back", cause.Error())
	log.Printf("engine: deployment #%d %s rolled back to %s", id, app.Name, prev)
	return "rolled_back", cause
}

// finish kirjaa epäonnistuneen deployn ilman rollbackia (ennen compose-upia tapahtuneet virheet).
func (e *Engine) finish(id int64, app store.Application, status, prev string, deployErr error) {
	_ = e.store.SetApplicationStatus(app.Name, "failed")
	_ = e.store.FinishDeployment(id, status, deployErr.Error())
}

// composeUp ajaa docker compose up -d sovelluksen serviceille.
func (e *Engine) composeUp(app store.Application) error {
	composeFile := filepath.Join(app.ComposePath, "compose.yaml")
	_, err := e.runner.Run("", "docker", "compose", "-f", composeFile, "up", "-d", app.ComposeService)
	return err
}

// LocalTagFor johtaa digestistä paikallisen imagen tagin: orbit-<12 merkkiä>.
// Jos syöte ei ole digest, palautetaan tag sellaisenaan.
func LocalTagFor(digestOrRef string) string {
	d := strings.TrimPrefix(digestOrRef, "sha256:")
	if d != digestOrRef && len(d) >= 12 {
		return "orbit-" + d[:12]
	}
	if i := strings.LastIndex(digestOrRef, ":"); i > strings.LastIndex(digestOrRef, "/") {
		return digestOrRef[i+1:]
	}
	return digestOrRef
}

// UpsertEnv päivittää tai lisää avain=arvo -rivin .env-tiedostossa
// säilyttäen muut rivit (esim. salaisuudet) koskemattomina.
func UpsertEnv(path, key, value string) error {
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	lines := strings.Split(string(data), "\n")
	prefix := key + "="
	found := false
	out := make([]string, 0, len(lines)+1)
	for _, ln := range lines {
		if strings.HasPrefix(ln, prefix) {
			if !found {
				out = append(out, prefix+value)
				found = true
			}
			continue
		}
		out = append(out, ln)
	}
	if !found {
		out = append(out, prefix+value)
	}
	return os.WriteFile(path, []byte(strings.Join(out, "\n")), 0o600)
}

// splitRef pilkkoo image-viitteen hostiin ja repoon (tag/digest pois).
func splitRef(imageRef string) (host, repo string, err error) {
	rest := imageRef
	if i := strings.Index(rest, "@"); i >= 0 {
		rest = rest[:i]
	} else if i := strings.LastIndex(rest, ":"); i > strings.LastIndex(rest, "/") {
		rest = rest[:i]
	}
	parts := strings.SplitN(rest, "/", 2)
	if len(parts) == 2 {
		return parts[0], parts[1], nil
	}
	return "docker.io", rest, nil
}
