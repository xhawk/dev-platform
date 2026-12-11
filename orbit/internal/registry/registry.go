// Package registry hakee imagen digestin GHCR:stä (tai muusta OCI-rekisteristä)
// ja vetää imagen paikalliseen Dockeriin ilman SSH:ta tai Actions-deployta.
//
// Autentikointi: GHCR read-only -token (GHCR_USER / GHCR_READ_TOKEN).
// Token haetaan rekisterin token-endpointista ja käytetään Bearer-tokenina
// manifest-kutsuissa.
package registry

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultBaseURL on GHCR:n API-osoite.
const DefaultBaseURL = "https://ghcr.io"

// manifestAcceptTypes sisältää manifest- ja manifest-list -tyypit,
// jotta digest palautuu sekä single- että multi-arch-imageille.
const manifestAcceptTypes = "application/vnd.oci.image.index.v1+json, " +
	"application/vnd.docker.distribution.manifest.list.v2+json, " +
	"application/vnd.oci.image.manifest.v1+json, " +
	"application/vnd.docker.distribution.manifest.v2+json"

// CommandRunner ajaa paikallisia komentoja (docker). Testit voivat fakeata tämän.
type CommandRunner interface {
	Run(stdin, name string, args ...string) error
}

// Client on rekisteri-asiakas.
type Client struct {
	BaseURL  string // esim. https://ghcr.io
	Username string // GHCR_USER
	Token    string // GHCR_READ_TOKEN
	HTTP     *http.Client
	Runner   CommandRunner
}

// NewClient luo GHCR-asiakkaan read-only -tunnuksilla.
func NewClient(username, token string) *Client {
	return &Client{
		BaseURL:  DefaultBaseURL,
		Username: username,
		Token:    token,
		HTTP:     &http.Client{Timeout: 30 * time.Second},
		Runner:   ExecRunner{},
	}
}

// ResolveDigest palauttaa image-viitteen digestin (sha256:...).
// Jos viite on jo digest-muodossa, se palautetaan sellaisenaan.
func (c *Client) ResolveDigest(imageRef string) (string, error) {
	_, repo, ref, err := SplitImageRef(imageRef)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(ref, "sha256:") {
		return ref, nil
	}

	token, err := c.fetchToken(repo)
	if err != nil {
		return "", fmt.Errorf("fetch token: %w", err)
	}

	manifestURL := c.BaseURL + "/v2/" + repo + "/manifests/" + ref
	req, err := http.NewRequest(http.MethodGet, manifestURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", manifestAcceptTypes)
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("manifest request: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", fmt.Errorf("manifest %s: access denied (status %d) — tarkista GHCR-token ja paketin näkyvyys", repo, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("manifest %s: unexpected status %d", repo, resp.StatusCode)
	}
	digest := resp.Header.Get("Docker-Content-Digest")
	if digest == "" {
		return "", fmt.Errorf("manifest %s: response has no Docker-Content-Digest header", repo)
	}
	return digest, nil
}

// fetchToken hakee pull-scope -tokenin rekisterin token-endpointista.
func (c *Client) fetchToken(repo string) (string, error) {
	q := url.Values{}
	q.Set("service", "ghcr.io")
	q.Set("scope", "repository:"+repo+":pull")
	tokenURL := c.BaseURL + "/token?" + q.Encode()

	req, err := http.NewRequest(http.MethodGet, tokenURL, nil)
	if err != nil {
		return "", err
	}
	if c.Username != "" || c.Token != "" {
		req.SetBasicAuth(c.Username, c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token request: status %d", resp.StatusCode)
	}
	var tok struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tok); err != nil {
		return "", fmt.Errorf("decode token response: %w", err)
	}
	if tok.Token != "" {
		return tok.Token, nil
	}
	if tok.AccessToken != "" {
		return tok.AccessToken, nil
	}
	return "", fmt.Errorf("token response empty")
}

// Pull kirjaa Dockerin rekisteriin (jos tunnukset asetettu) ja vetää
// imagen digestillä paikalliseen Dockeriin.
func (c *Client) Pull(imageRef string) error {
	host, repo, ref, err := SplitImageRef(imageRef)
	if err != nil {
		return err
	}
	pinRef := imageRef
	if !strings.Contains(ref, "sha256:") {
		digest, err := c.ResolveDigest(imageRef)
		if err != nil {
			return err
		}
		pinRef = host + "/" + repo + "@" + digest
	}

	if c.Username != "" || c.Token != "" {
		if err := c.Runner.Run(c.Token, "docker", "login", host, "-u", c.Username, "--password-stdin"); err != nil {
			return fmt.Errorf("docker login %s: %w", host, err)
		}
	}
	if err := c.Runner.Run("", "docker", "pull", pinRef); err != nil {
		return fmt.Errorf("docker pull %s: %w", pinRef, err)
	}
	return nil
}

// SplitImageRef pilkkoo image-viitteen osiin:
//
//	ghcr.io/xhawk/test-service:latest        -> ghcr.io, xhawk/test-service, latest
//	ghcr.io/xhawk/test-service@sha256:abc...  -> ghcr.io, xhawk/test-service, sha256:abc...
func SplitImageRef(imageRef string) (host, repo, ref string, err error) {
	imageRef = strings.TrimSpace(imageRef)
	if imageRef == "" {
		return "", "", "", fmt.Errorf("empty image ref")
	}
	ref = "latest"
	rest := imageRef
	if i := strings.Index(rest, "@"); i >= 0 {
		ref = rest[i+1:]
		rest = rest[:i]
	} else if i := strings.LastIndex(rest, ":"); i > strings.LastIndex(rest, "/") {
		ref = rest[i+1:]
		rest = rest[:i]
	}

	parts := strings.SplitN(rest, "/", 2)
	if len(parts) == 2 && (strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost") {
		host = parts[0]
		repo = parts[1]
	} else {
		host = "docker.io"
		repo = rest
	}
	if repo == "" {
		return "", "", "", fmt.Errorf("invalid image ref %q: empty repository", imageRef)
	}
	return host, repo, ref, nil
}
