package registry

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeGHCR on GHCR:n kaltainen testipalvelin.
func fakeGHCR(t *testing.T, wantUser, wantPass string, digest string, manifestStatus int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if wantUser != "" && (!ok || u != wantUser || p != wantPass) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Query().Get("scope") != "repository:xhawk/test-service:pull" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"token":"fake-bearer-token"}`)
	})
	mux.HandleFunc("/v2/xhawk/test-service/manifests/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fake-bearer-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if manifestStatus != http.StatusOK {
			w.WriteHeader(manifestStatus)
			return
		}
		if !strings.Contains(r.Header.Get("Accept"), "manifest") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Docker-Content-Digest", digest)
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, `{}`)
	})
	return httptest.NewServer(mux)
}

func testClient(baseURL string) *Client {
	c := NewClient("xhawk", "secret-token")
	c.BaseURL = baseURL
	return c
}

func TestResolveDigest(t *testing.T) {
	srv := fakeGHCR(t, "xhawk", "secret-token", "sha256:abc123", http.StatusOK)
	defer srv.Close()

	c := testClient(srv.URL)
	digest, err := c.ResolveDigest("ghcr.io/xhawk/test-service:latest")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if digest != "sha256:abc123" {
		t.Fatalf("digest=%s", digest)
	}
}

func TestResolveDigestPassthrough(t *testing.T) {
	c := NewClient("", "")
	c.BaseURL = "http://127.0.0.1:1" // ei saa kutsua verkkoa
	digest, err := c.ResolveDigest("ghcr.io/xhawk/test-service@sha256:deadbeef")
	if err != nil || digest != "sha256:deadbeef" {
		t.Fatalf("digest=%s err=%v", digest, err)
	}
}

func TestResolveDigestErrors(t *testing.T) {
	// Väärät tunnukset -> token 401
	srv := fakeGHCR(t, "xhawk", "secret-token", "sha256:x", http.StatusOK)
	c := testClient(srv.URL)
	c.Token = "wrong"
	if _, err := c.ResolveDigest("ghcr.io/xhawk/test-service:latest"); err == nil {
		t.Fatal("expected error for bad credentials")
	}
	srv.Close()

	// Manifest 404
	srv2 := fakeGHCR(t, "", "", "sha256:x", http.StatusNotFound)
	defer srv2.Close()
	c2 := NewClient("", "")
	c2.BaseURL = srv2.URL
	if _, err := c2.ResolveDigest("ghcr.io/xhawk/test-service:latest"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("expected 404 error, got %v", err)
	}

	// Virheellinen viite
	if _, err := c2.ResolveDigest(""); err == nil {
		t.Fatal("expected error for empty ref")
	}
}

func TestSplitImageRef(t *testing.T) {
	cases := []struct{ in, host, repo, ref string }{
		{"ghcr.io/xhawk/test-service:latest", "ghcr.io", "xhawk/test-service", "latest"},
		{"ghcr.io/xhawk/test-service@sha256:abc", "ghcr.io", "xhawk/test-service", "sha256:abc"},
		{"ghcr.io/xhawk/test-service", "ghcr.io", "xhawk/test-service", "latest"},
		{"localhost:5000/myimg:1.0", "localhost:5000", "myimg", "1.0"},
		{"nginx", "docker.io", "nginx", "latest"},
		{"ghcr.io/a/b/c:v1", "ghcr.io", "a/b/c", "v1"},
	}
	for _, c := range cases {
		host, repo, ref, err := SplitImageRef(c.in)
		if err != nil || host != c.host || repo != c.repo || ref != c.ref {
			t.Fatalf("SplitImageRef(%q) = %q %q %q err=%v, want %q %q %q", c.in, host, repo, ref, err, c.host, c.repo, c.ref)
		}
	}
}

// fakeRunner tallettaa ajetut komennot.
type fakeRunner struct {
	commands []string
	stdins   []string
	failOn   string
}

func (f *fakeRunner) Run(stdin, name string, args ...string) (string, error) {
	f.commands = append(f.commands, name+" "+strings.Join(args, " "))
	f.stdins = append(f.stdins, stdin)
	if f.failOn != "" && strings.Contains(f.commands[len(f.commands)-1], f.failOn) {
		return "", fmt.Errorf("simulated failure on %s", f.failOn)
	}
	return "", nil
}

func TestPullWithDigest(t *testing.T) {
	srv := fakeGHCR(t, "xhawk", "secret-token", "sha256:abc123", http.StatusOK)
	defer srv.Close()

	c := testClient(srv.URL)
	runner := &fakeRunner{}
	c.Runner = runner

	if err := c.Pull("ghcr.io/xhawk/test-service:latest"); err != nil {
		t.Fatalf("pull: %v", err)
	}
	if len(runner.commands) != 2 {
		t.Fatalf("commands=%v", runner.commands)
	}
	if runner.commands[0] != "docker login ghcr.io -u xhawk --password-stdin" {
		t.Fatalf("login=%q", runner.commands[0])
	}
	if runner.stdins[0] != "secret-token" {
		t.Fatalf("login stdin=%q", runner.stdins[0])
	}
	if runner.commands[1] != "docker pull ghcr.io/xhawk/test-service@sha256:abc123" {
		t.Fatalf("pull=%q", runner.commands[1])
	}
}

func TestPullAlreadyDigestSkipsResolve(t *testing.T) {
	c := NewClient("", "") // ei tunnuksia, ei verkkoa
	c.BaseURL = "http://127.0.0.1:1"
	runner := &fakeRunner{}
	c.Runner = runner
	if err := c.Pull("ghcr.io/xhawk/test-service@sha256:ff"); err != nil {
		t.Fatalf("pull: %v", err)
	}
	if len(runner.commands) != 1 || runner.commands[0] != "docker pull ghcr.io/xhawk/test-service@sha256:ff" {
		t.Fatalf("commands=%v", runner.commands)
	}
}

func TestPullFailure(t *testing.T) {
	srv := fakeGHCR(t, "xhawk", "secret-token", "sha256:abc", http.StatusOK)
	defer srv.Close()
	c := testClient(srv.URL)
	c.Runner = &fakeRunner{failOn: "docker pull"}
	if err := c.Pull("ghcr.io/xhawk/test-service:latest"); err == nil {
		t.Fatal("expected pull error")
	}
}
