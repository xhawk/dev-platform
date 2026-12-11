package deployment

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xhawk/dev-platform/orbit/internal/store"
)

// fakeRunner palauttaa komennon perusteella määritellyn tulosteen.
type fakeRunner struct {
	mu        sync.Mutex
	commands  []string
	responses map[string]string // substring komennossa -> output
	failOn    map[string]string // substring -> error message
}

func (f *fakeRunner) Run(stdin, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cmd := name + " " + strings.Join(args, " ")
	f.commands = append(f.commands, cmd)
	for sub, msg := range f.failOn {
		if strings.Contains(cmd, sub) {
			return "", fmt.Errorf("%s", msg)
		}
	}
	for sub, out := range f.responses {
		if strings.Contains(cmd, sub) {
			return out, nil
		}
	}
	return "", nil
}

func (f *fakeRunner) ran(sub string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.commands {
		if strings.Contains(c, sub) {
			return true
		}
	}
	return false
}

func testApp(t *testing.T) (store.Application, string) {
	t.Helper()
	dir := t.TempDir()
	app := store.Application{
		Name:           "test-service",
		Image:          "ghcr.io/xhawk/test-service",
		ComposePath:    dir,
		ComposeService: "test-service",
		Domain:         "test.home.arpa",
	}
	return app, dir
}

func testStore(t *testing.T, app store.Application, currentDigest string) *store.Store {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.UpsertApplication(app); err != nil {
		t.Fatal(err)
	}
	if currentDigest != "" {
		if err := st.SetApplicationDigests(app.Name, currentDigest, ""); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

const (
	newDigest  = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	prevDigest = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
)

func TestDeploySuccess(t *testing.T) {
	app, dir := testApp(t)
	st := testStore(t, app, prevDigest)
	runner := &fakeRunner{responses: map[string]string{"docker inspect": "healthy\n"}}
	eng := NewEngine(st, runner, 5*time.Second, time.Millisecond)

	status, err := eng.Deploy(app, Job{Application: app.Name, ImageRef: "ghcr.io/xhawk/test-service:latest", Digest: newDigest})
	if err != nil || status != "succeeded" {
		t.Fatalf("status=%s err=%v", status, err)
	}

	// Komentojärjestys: tag -> compose up -> inspect
	if !runner.ran("docker tag ghcr.io/xhawk/test-service@" + newDigest + " ghcr.io/xhawk/test-service:orbit-111111111111") {
		t.Fatalf("missing docker tag, commands=%v", runner.commands)
	}
	if !runner.ran("docker compose -f " + filepath.Join(dir, "compose.yaml") + " up -d test-service") {
		t.Fatalf("missing compose up, commands=%v", runner.commands)
	}
	if !runner.ran("docker inspect") {
		t.Fatalf("missing inspect, commands=%v", runner.commands)
	}

	// .env päivitetty (tarkistus UpsertEnv-testissä erikseen)
	envData, _ := os.ReadFile(filepath.Join(dir, ".env"))
	if !strings.Contains(string(envData), "IMAGE_TAG=orbit-111111111111") {
		t.Fatalf(".env=%q", envData)
	}

	// Kantaan digestit ja status
	got, _ := st.GetApplication(app.Name)
	if got.CurrentDigest != newDigest || got.PreviousDigest != prevDigest || got.Status != "running" {
		t.Fatalf("app=%+v", got)
	}
	deps, _ := st.ListDeploymentsForApp(app.Name)
	if len(deps) != 1 || deps[0].Status != "succeeded" || deps[0].ImageDigest != newDigest {
		t.Fatalf("deps=%+v", deps)
	}
}

func TestDeployHealthFailsRollback(t *testing.T) {
	app, dir := testApp(t)
	st := testStore(t, app, prevDigest)
	runner := &fakeRunner{responses: map[string]string{"docker inspect": "exited\n"}}
	eng := NewEngine(st, runner, 50*time.Millisecond, time.Millisecond)

	status, err := eng.Deploy(app, Job{Application: app.Name, ImageRef: "ghcr.io/xhawk/test-service:latest", Digest: newDigest})
	if status != "rolled_back" || err == nil {
		t.Fatalf("status=%s err=%v", status, err)
	}

	// Rollback: .env palautettu vanhaan ja compose up ajettu uudelleen
	envData, _ := os.ReadFile(filepath.Join(dir, ".env"))
	if !strings.Contains(string(envData), "IMAGE_TAG=orbit-222222222222") {
		t.Fatalf(".env after rollback=%q", envData)
	}
	upCount := 0
	for _, c := range runner.commands {
		if strings.Contains(c, "compose") && strings.Contains(c, "up -d") {
			upCount++
		}
	}
	if upCount != 2 {
		t.Fatalf("expected 2 compose up (deploy+rollback), got %d: %v", upCount, runner.commands)
	}

	got, _ := st.GetApplication(app.Name)
	if got.CurrentDigest != prevDigest || got.Status != "running" {
		t.Fatalf("app after rollback=%+v", got)
	}
	deps, _ := st.ListDeploymentsForApp(app.Name)
	if len(deps) != 1 || deps[0].Status != "rolled_back" || deps[0].Error == "" {
		t.Fatalf("deps=%+v", deps)
	}
}

func TestDeployFailsWithoutPrevious(t *testing.T) {
	app, _ := testApp(t)
	st := testStore(t, app, "") // ei edellistä versiota
	runner := &fakeRunner{responses: map[string]string{"docker inspect": "exited\n"}}
	eng := NewEngine(st, runner, 50*time.Millisecond, time.Millisecond)

	status, err := eng.Deploy(app, Job{Application: app.Name, ImageRef: "ghcr.io/xhawk/test-service:latest", Digest: newDigest})
	if status != "failed" || err == nil {
		t.Fatalf("status=%s err=%v", status, err)
	}
	deps, _ := st.ListDeploymentsForApp(app.Name)
	if len(deps) != 1 || deps[0].Status != "failed" {
		t.Fatalf("deps=%+v", deps)
	}
	// Ei rollback-yritystä ilman vanhaa versiota
	for _, c := range runner.commands {
		if strings.Contains(c, "up -d") && strings.Count(strings.Join(runner.commands, "\n"), "up -d") > 1 {
			t.Fatalf("unexpected rollback compose up: %v", runner.commands)
		}
	}
}

func TestDeployComposeUpFails(t *testing.T) {
	app, _ := testApp(t)
	st := testStore(t, app, prevDigest)
	runner := &fakeRunner{failOn: map[string]string{"up -d": "compose error"}}
	eng := NewEngine(st, runner, time.Second, time.Millisecond)

	status, err := eng.Deploy(app, Job{Application: app.Name, ImageRef: "ghcr.io/xhawk/test-service:latest", Digest: newDigest})
	if status != "failed" || err == nil {
		t.Fatalf("status=%s err=%v", status, err)
	}
	got, _ := st.GetApplication(app.Name)
	if got.Status != "failed" {
		t.Fatalf("app=%+v", got)
	}
}

func TestUpsertEnv(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, ".env")
	os.WriteFile(p, []byte("GHCR_TOKEN=abc\nIMAGE_TAG=old\n# kommentti\n"), 0o600)
	if err := UpsertEnv(p, "IMAGE_TAG", "orbit-111111111111"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(p)
	want := "GHCR_TOKEN=abc\nIMAGE_TAG=orbit-111111111111\n# kommentti\n"
	if string(data) != want {
		t.Fatalf("env=%q want %q", data, want)
	}
	// Uusi avain lisätään loppuun
	if err := UpsertEnv(p, "UUSI", "x"); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(p)
	if !strings.HasSuffix(string(data), "UUSI=x\n") && !strings.Contains(string(data), "UUSI=x") {
		t.Fatalf("env=%q", data)
	}
	// Oikeudet säilyvät tiukkoina
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("perm=%o", fi.Mode().Perm())
	}
	// Olematon tiedosto luodaan
	p2 := filepath.Join(dir, "uusi.env")
	if err := UpsertEnv(p2, "IMAGE_TAG", "tagi"); err != nil {
		t.Fatal(err)
	}
	d2, _ := os.ReadFile(p2)
	if strings.TrimSpace(string(d2)) != "IMAGE_TAG=tagi" {
		t.Fatalf("new env=%q", d2)
	}
}

func TestLocalTagFor(t *testing.T) {
	if got := LocalTagFor(newDigest); got != "orbit-111111111111" {
		t.Fatalf("digest tag=%s", got)
	}
	if got := LocalTagFor("ghcr.io/x/test:latest"); got != "latest" {
		t.Fatalf("ref tag=%s", got)
	}
}

func TestHealthChecker(t *testing.T) {
	runner := &fakeRunner{responses: map[string]string{"docker inspect": "running\n"}}
	h := &HealthChecker{runner: runner, container: "test-service", timeout: time.Second, interval: time.Millisecond}
	if err := h.WaitHealthy(); err != nil {
		t.Fatalf("healthy: %v", err)
	}

	runner2 := &fakeRunner{responses: map[string]string{"docker inspect": "starting\n"}}
	h2 := &HealthChecker{runner: runner2, container: "test-service", timeout: 30 * time.Millisecond, interval: time.Millisecond}
	if err := h2.WaitHealthy(); err == nil {
		t.Fatal("expected timeout error")
	}
}
