package applications

import "testing"

// Varmistaa, että repoon toimitettu sovellusrekisteri latautuu ja
// tuntee vaiheen 1 sovellukset.
func TestRepoConfigLoads(t *testing.T) {
	reg, err := Load("../../config/applications.yaml")
	if err != nil {
		t.Fatalf("load repo config: %v", err)
	}
	for _, name := range []string{"orbit-frontend", "test-service"} {
		app, ok := reg.ByName(name)
		if !ok {
			t.Fatalf("repo config missing application %q", name)
		}
		if _, ok := reg.ByImage(app.Image + ":latest"); !ok {
			t.Fatalf("ByImage should match registered image %q with tag", app.Image)
		}
	}
	// orbit-frontend on alustan oma sovellus (internal), test-service ei ole.
	fe, _ := reg.ByName("orbit-frontend")
	if !fe.Internal {
		t.Fatalf("orbit-frontend should be marked internal in repo config")
	}
	ts, _ := reg.ByName("test-service")
	if ts.Internal {
		t.Fatalf("test-service should not be internal")
	}
}
