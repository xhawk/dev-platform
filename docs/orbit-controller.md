# Orbit Controller

Orbit Controller on dev-platformin (VM 120) uusi komponentti, joka vastaa
GHCR-julkaisujen aiheuttamista automaattisista deploymenteista. Se korvaa
vähitellen GitHub Actionsin SSH-deployvaiheen: Actions buildaa ja pushaa
imagen GHCR:ään, Orbit huolehtii käyttöönotosta webhookin laukaisemana.

```
git push → GitHub Actions (test, build, push GHCR)
        → GitHub webhook (package event)
        → Orbit Controller (identify app, resolve digest, pull, deploy, health check, rollback)
```

## Rakenne

```
orbit/
├── cmd/orbit-server/        pääohjelma
├── internal/
│   ├── applications/        sovellusrekisterin lataus ja haku (name / GHCR-paketti)
│   ├── store/               SQLite: applications, deployments, webhook_deliveries
│   ├── api/                 HTTP-rajapinta
│   ├── webhook/             (vaihe 2) GitHub-eventtien vastaanotto + HMAC
│   ├── registry/            (vaihe 3) GHCR-auth, tagin/digestin ratkaisu, pull
│   ├── deployment/          (vaihe 4) Docker Compose -deploy, rollback
│   └── health/              (vaihe 4) health check
└── config/applications.yaml sovellusrekisteri
```

## Vaihe 1 (toteutettu): runko

- HTTP API + SQLite + sovellusrekisteri + deployment-tietomalli.
- Orbit tuntee sovellukset `orbit-frontend` ja `test-service`.

## Vaihe 2 (toteutettu): GitHub-webhook

- `POST /webhooks/github` vastaanottaa GitHubin `package`-eventit (GHCR-julkaisut).
- HMAC-SHA256 -allekirjoitus (`X-Hub-Signature-256`) tarkistetaan salaisuudella
  `ORBIT_WEBHOOK_SECRET` (pakollinen; ilman sitä endpoint ei ole käytössä).
- Vain `action == "published"` ja `package_type == "container"` hyväksytään;
  muut palautetaan `200 {"status":"ignored"}`.
- Paketti yhdistetään sovellukseen muodostamalla image-viite
  `ghcr.io/<owner>/<package.name>[:tag]` ja hakemalla rekisteristä.
- `X-GitHub-Delivery` -tunnukset tallennetaan `webhook_deliveries`-tauluun,
  uudelleenlähetetyt duplikaatit palautetaan `200 {"status":"duplicate"}`.
- Hyväksytty tapahtuma lisätään deployment-jonoon (`internal/deployment.Queue`);
  työntekijä kirjaa sen tietokantaan tilaan `queued` (varsinainen deploy vaiheessa 4).
- Tapahtumat näkyvät: `GET /api/webhooks/deliveries`.

### Käynnistys

```sh
cd orbit
go build -o orbit-server ./cmd/orbit-server
ORBIT_CONFIG=./config/applications.yaml \
ORBIT_DB=/var/lib/orbit/orbit.db \
ORBIT_ADDR=127.0.0.1:8090 \
ORBIT_WEBHOOK_SECRET=<github-webhook-secret> \
GHCR_USER=<ghcr-user> GHCR_READ_TOKEN=<ghcr-read-token> \
./orbit-server
```

Flagit `-config`, `-db`, `-addr` toimivat myös suoraan.

### HTTP-rajapinta

| Endpoint | Kuvaus |
|---|---|
| `GET /healthz` | elossaolon tarkistus |
| `GET /api/applications` | kaikki rekisteröidyt sovellukset (digest, status) |
| `GET /api/applications/{name}` | yksittäisen sovelluksen tiedot |
| `GET /api/applications/{name}/deployments` | sovelluksen deployment-historia |
| `GET /api/deployments` | kaikkien sovellusten deployment-historia (100 viimeisintä) |
| `GET /api/webhooks/deliveries` | vastaanotetut GitHub-webhook-deliveryt |
| `POST /webhooks/github` | GitHubin package-eventit (HMAC-validoitu) |

### Tietokanta (SQLite)

- `applications` — name, image, compose_path, compose_service, domain, current_digest, previous_digest, status
- `deployments` — application, image_digest, status (running/succeeded/failed/rolled_back), started_at, finished_at, error
- `webhook_deliveries` — GitHub delivery ID:t duplikaattien estoa varten (vaihe 2)

Käynnistyksessä rekisterin sovellukset synkronoidaan tietokantaan
(`UpsertApplication` säilyttää digestit ja statuksen).

### Sovellusrekisteri

`orbit/config/applications.yaml` yhdistää GHCR-paketin Orbit-sovellukseen.
Orbit hallitsee vain deployattavaa image-versiota (digest), ei koko
Compose-konfiguraatiota — `/opt/apps/<sovellus>/compose.yaml` ja Caddy
pysyvät ennallaan.

### Testit

```sh
cd orbit && go test ./...
```

## Vaihe 3 (toteutettu): GHCR-integraatio

`internal/registry` hakee imagen lopullisen digestin GHCR:n API:sta ja vetää
imagen paikalliseen Dockeriin — ei SSH:ta, ei Actions-deployta.

- Autentikointi: `GHCR_USER` / `GHCR_READ_TOKEN` (read-only token, ei repoon).
- `ResolveDigest(imageRef)` hakee pull-tokenin (`/token?scope=repository:<repo>:pull`)
  ja lukee `Docker-Content-Digest` -headerin manifest-kutsusta (OCI + Docker
  manifest/manifest-list -Accept-headerit, toimii myös multi-arch-imageilla).
- `Pull(imageRef)`: `docker login <host> --password-stdin` + `docker pull <repo>@<digest>`
  (aina digestillä, ei muuttuvalla tagilla).
- Työntekijä ketjuttaa: webhook → resolve digest → pull → deployment-rivi
  digestillä (tila `queued`, vaihe 4 ajaa Compose-deployn). Virhe → tila `failed` + error.

## Seuraavat vaiheet

4. Deployment engine (Compose, IMAGE_REF/digest -päivitys, health check, rollback)
4. Deployment engine (Compose, IMAGE_REF/digest -päivitys, health check, rollback)
5. Tailscale Funnel eristetyllä webhook-listenerillä
6. Frontend-integraatio (deployment-status ja historia käyttöliittymään)

Ks. myös `docs/deployment.md` (nykyinen malli).
