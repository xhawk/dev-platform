package deployment

import (
	"fmt"
	"strings"
	"time"

	"github.com/xhawk/dev-platform/orbit/internal/shell"
)

// HealthChecker pollaa kontin tilaa docker inspect -komennolla.
// Kontti kelpaa, kun sen health status on "healthy" tai (ilman
// healthcheck-määrittelyä) tila on "running".
type HealthChecker struct {
	runner    shell.Runner
	container string
	timeout   time.Duration
	interval  time.Duration
}

// WaitHealthy odottaa, että kontti on healthy/running ennen timeoutia.
func (h *HealthChecker) WaitHealthy() error {
	deadline := time.Now().Add(h.timeout)
	// {{if .State.Health}} -> health status, muuten pelkkä tila
	format := `{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}`
	for {
		out, err := h.runner.Run("", "docker", "inspect", "-f", format, h.container)
		if err == nil {
			state := strings.TrimSpace(out)
			if state == "healthy" || state == "running" {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("container %s not healthy within %s (last: %s, err: %v)",
				h.container, h.timeout, strings.TrimSpace(out), err)
		}
		time.Sleep(h.interval)
	}
}
