package store

import (
	"testing"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	st, err := Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestApplicationLifecycle(t *testing.T) {
	st := openTest(t)
	a := Application{Name: "test-service", Image: "ghcr.io/xhawk/test-service",
		ComposePath: "/opt/apps/test-service", ComposeService: "test-service", Domain: "test.home.arpa"}
	if err := st.UpsertApplication(a); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	// Uudelleen-upsert ei saa nollata digestejä/statusta.
	if err := st.SetApplicationDigests("test-service", "sha256:aaa", "sha256:bbb"); err != nil {
		t.Fatalf("set digests: %v", err)
	}
	if err := st.SetApplicationStatus("test-service", "running"); err != nil {
		t.Fatalf("set status: %v", err)
	}
	if err := st.UpsertApplication(a); err != nil {
		t.Fatalf("re-upsert: %v", err)
	}

	got, err := st.GetApplication("test-service")
	if err != nil || got == nil {
		t.Fatalf("get: %v %v", got, err)
	}
	if got.CurrentDigest != "sha256:aaa" || got.PreviousDigest != "sha256:bbb" || got.Status != "running" {
		t.Fatalf("digests/status lost on re-upsert: %+v", got)
	}

	apps, err := st.ListApplications()
	if err != nil || len(apps) != 1 {
		t.Fatalf("list: %v %d", err, len(apps))
	}

	missing, err := st.GetApplication("nope")
	if err != nil || missing != nil {
		t.Fatalf("expected nil for unknown app, got %v %v", missing, err)
	}
}

func TestDeploymentLifecycle(t *testing.T) {
	st := openTest(t)
	if err := st.UpsertApplication(Application{Name: "test-service", Image: "ghcr.io/xhawk/test-service",
		ComposePath: "/opt/apps/test-service", ComposeService: "test-service"}); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	id, err := st.CreateDeployment("test-service", "sha256:ccc", "running")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := st.FinishDeployment(id, "succeeded", ""); err != nil {
		t.Fatalf("finish: %v", err)
	}

	deps, err := st.ListDeploymentsForApp("test-service")
	if err != nil || len(deps) != 1 {
		t.Fatalf("list app deps: %v %d", err, len(deps))
	}
	d := deps[0]
	if d.Status != "succeeded" || d.ImageDigest != "sha256:ccc" || d.FinishedAt == nil {
		t.Fatalf("unexpected deployment: %+v", d)
	}

	all, err := st.ListDeployments()
	if err != nil || len(all) != 1 {
		t.Fatalf("list all: %v %d", err, len(all))
	}
}

func TestDeliveryDedup(t *testing.T) {
	st := openTest(t)
	exists, err := st.DeliveryExists("delivery-1")
	if err != nil || exists {
		t.Fatalf("expected not exists: %v %v", exists, err)
	}
	if err := st.RecordDelivery("delivery-1", "test-service"); err != nil {
		t.Fatalf("record: %v", err)
	}
	if err := st.RecordDelivery("delivery-1", "test-service"); err != nil {
		t.Fatalf("duplicate record should be ignored: %v", err)
	}
	exists, err = st.DeliveryExists("delivery-1")
	if err != nil || !exists {
		t.Fatalf("expected exists: %v %v", exists, err)
	}
}
