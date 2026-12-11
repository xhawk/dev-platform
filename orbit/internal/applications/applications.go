// Package applications lataa Orbit-sovellusrekisterin YAML-tiedostosta
// ja tarjoaa haun sovelluksille sekä GHCR-paketeille.
package applications

import (
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// Compose kuvaa, missä sovelluksen Compose-projekti palvelimella sijaitsee.
type Compose struct {
	Path    string `yaml:"path"`
	Service string `yaml:"service"`
}

// Application on yksi rekisteröity Orbit-sovellus.
// Internal=true merkitsee alustan omaa sovellusta (esim. orbit-frontend),
// joka ei näy orbitin käyttäjälle näkyvässä sovelluslistassa.
type Application struct {
	Name     string  `yaml:"name"`
	Image    string  `yaml:"image"`
	Compose  Compose `yaml:"compose"`
	Domain   string  `yaml:"domain"`
	Internal bool    `yaml:"internal"`
}

// Registry on ladattu sovellusrekisteri.
type Registry struct {
	Applications []Application `yaml:"applications"`
}

// Load lukee rekisterin YAML-tiedostosta.
func Load(path string) (*Registry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read registry: %w", err)
	}
	var r Registry
	if err := yaml.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("parse registry %s: %w", path, err)
	}
	if len(r.Applications) == 0 {
		return nil, fmt.Errorf("registry %s: no applications defined", path)
	}
	seen := map[string]bool{}
	for _, a := range r.Applications {
		if a.Name == "" || a.Image == "" || a.Compose.Path == "" || a.Compose.Service == "" {
			return nil, fmt.Errorf("registry %s: application entry missing required fields: %+v", path, a)
		}
		if seen[a.Name] {
			return nil, fmt.Errorf("registry %s: duplicate application name %q", path, a.Name)
		}
		seen[a.Name] = true
	}
	return &r, nil
}

// ByName palauttaa sovelluksen nimen perusteella.
func (r *Registry) ByName(name string) (*Application, bool) {
	for i := range r.Applications {
		if r.Applications[i].Name == name {
			return &r.Applications[i], true
		}
	}
	return nil, false
}

// ByImage palauttaa sovelluksen, jonka GHCR-paketti vastaa annettua
// image-viitettä. Vertailu tehdään paketin nimelle ilman tagia/digestiä,
// esim. "ghcr.io/xhawk/test-service@sha256:..." tai "ghcr.io/xhawk/test-service:latest".
func (r *Registry) ByImage(imageRef string) (*Application, bool) {
	pkg := imageRef
	if i := strings.IndexAny(pkg, "@:"); i >= 0 {
		pkg = pkg[:i]
	}
	pkg = strings.ToLower(strings.TrimSpace(pkg))
	for i := range r.Applications {
		if strings.ToLower(r.Applications[i].Image) == pkg {
			return &r.Applications[i], true
		}
	}
	return nil, false
}
