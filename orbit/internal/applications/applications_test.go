package applications

import (
	"os"
	"path/filepath"
	"testing"
)

const testYAML = `
applications:
  - name: orbit-frontend
    image: ghcr.io/xhawk/orbit-frontend
    compose:
      path: /opt/apps/orbit-frontend
      service: orbit-frontend
    domain: orbit.home.arpa
  - name: test-service
    image: ghcr.io/xhawk/test-service
    compose:
      path: /opt/apps/test-service
      service: test-service
    domain: test.home.arpa
`

func loadTest(t *testing.T) *Registry {
	t.Helper()
	p := filepath.Join(t.TempDir(), "applications.yaml")
	if err := os.WriteFile(p, []byte(testYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	reg, err := Load(p)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	return reg
}

func TestLoadAndLookup(t *testing.T) {
	reg := loadTest(t)
	if len(reg.Applications) != 2 {
		t.Fatalf("expected 2 apps, got %d", len(reg.Applications))
	}
	app, ok := reg.ByName("test-service")
	if !ok || app.Image != "ghcr.io/xhawk/test-service" || app.Compose.Path != "/opt/apps/test-service" {
		t.Fatalf("ByName: %+v ok=%v", app, ok)
	}
	if _, ok := reg.ByName("nope"); ok {
		t.Fatal("ByName should miss unknown app")
	}
}

func TestByImage(t *testing.T) {
	reg := loadTest(t)
	cases := map[string]string{
		"ghcr.io/xhawk/test-service":               "test-service",
		"ghcr.io/xhawk/test-service:latest":        "test-service",
		"ghcr.io/xhawk/test-service@sha256:abc123": "test-service",
		"ghcr.io/xhawk/orbit-frontend:9842117":     "orbit-frontend",
		"ghcr.io/xhawk/other-service:latest":       "",
		"ghcr.io/xhawk/test-service-extra:latest":  "",
	}
	for ref, want := range cases {
		app, ok := reg.ByImage(ref)
		if want == "" {
			if ok {
				t.Fatalf("ByImage(%q) should miss, got %s", ref, app.Name)
			}
			continue
		}
		if !ok || app.Name != want {
			t.Fatalf("ByImage(%q) = %v ok=%v, want %s", ref, app, ok, want)
		}
	}
}

func TestLoadErrors(t *testing.T) {
	dir := t.TempDir()
	if _, err := Load(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Fatal("expected error for missing file")
	}
	bad := filepath.Join(dir, "bad.yaml")
	os.WriteFile(bad, []byte("applications: []"), 0o600)
	if _, err := Load(bad); err == nil {
		t.Fatal("expected error for empty registry")
	}
	dup := filepath.Join(dir, "dup.yaml")
	os.WriteFile(dup, []byte(`applications:
  - {name: a, image: i, compose: {path: /p, service: s}}
  - {name: a, image: i2, compose: {path: /p, service: s}}
`), 0o600)
	if _, err := Load(dup); err == nil {
		t.Fatal("expected error for duplicate names")
	}
}
