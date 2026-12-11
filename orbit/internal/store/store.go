// Package store vastaa Orbitin pysyvästä SQLite-tietokannasta:
// sovellukset, deployment-historia ja webhook-deliveryt.
package store

import (
	"database/sql"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

// Application on tietokannan applications-taulun rivi.
type Application struct {
	Name           string `json:"name"`
	Image          string `json:"image"`
	ComposePath    string `json:"compose_path"`
	ComposeService string `json:"compose_service"`
	Domain         string `json:"domain"`
	Internal       bool   `json:"internal"`
	CurrentDigest  string `json:"current_digest"`
	PreviousDigest string `json:"previous_digest"`
	Status         string `json:"status"`
}

// Deployment on yksittäinen deployment-tapahtuma.
type Deployment struct {
	ID          int64      `json:"id"`
	Application string     `json:"application"`
	ImageDigest string     `json:"image_digest"`
	Status      string     `json:"status"`
	StartedAt   time.Time  `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	Error       string     `json:"error"`
}

// Delivery on vastaanotettu webhook-tapahtuma duplikaattien estoa varten.
type Delivery struct {
	DeliveryID  string    `json:"delivery_id"`
	ReceivedAt  time.Time `json:"received_at"`
	Application string    `json:"application"`
	Processed   bool      `json:"processed"`
}

const schema = `
CREATE TABLE IF NOT EXISTS applications (
    name            TEXT PRIMARY KEY,
    image           TEXT NOT NULL,
    compose_path    TEXT NOT NULL,
    compose_service TEXT NOT NULL,
    domain          TEXT NOT NULL,
    internal        INTEGER NOT NULL DEFAULT 0,
    current_digest  TEXT NOT NULL DEFAULT '',
    previous_digest TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'unknown'
);

CREATE TABLE IF NOT EXISTS deployments (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    application   TEXT NOT NULL REFERENCES applications(name),
    image_digest  TEXT NOT NULL,
    status        TEXT NOT NULL,
    started_at    TEXT NOT NULL,
    finished_at   TEXT,
    error         TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_deployments_app ON deployments(application, started_at DESC);

CREATE TABLE IF NOT EXISTS webhook_deliveries (
    delivery_id  TEXT PRIMARY KEY,
    received_at  TEXT NOT NULL,
    application  TEXT NOT NULL DEFAULT '',
    processed    INTEGER NOT NULL DEFAULT 0
);
`

// Store käärii SQLite-tietokannan.
type Store struct {
	db *sql.DB
}

// Open avaa (tai luo) SQLite-tietokannan ja ajaa skeeman.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", path, err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping sqlite %s: %w", path, err)
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	// Migraatio: lisää internal-sarake vanhoihin tietokantoihin.
	var hasInternal int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('applications') WHERE name = 'internal'`).Scan(&hasInternal); err != nil {
		db.Close()
		return nil, fmt.Errorf("check applications.internal: %w", err)
	}
	if hasInternal == 0 {
		if _, err := db.Exec(`ALTER TABLE applications ADD COLUMN internal INTEGER NOT NULL DEFAULT 0`); err != nil {
			db.Close()
			return nil, fmt.Errorf("migrate applications.internal: %w", err)
		}
	}
	return &Store{db: db}, nil
}

// Close sulkee tietokannan.
func (s *Store) Close() error { return s.db.Close() }

// UpsertApplication tallentaa sovelluksen rekisteristä (tai päivittää
// muuttuvat kentät säilyttäen digestit ja statuksen).
func (s *Store) UpsertApplication(a Application) error {
	_, err := s.db.Exec(`
		INSERT INTO applications (name, image, compose_path, compose_service, domain, internal, status)
		VALUES (?, ?, ?, ?, ?, ?, 'unknown')
		ON CONFLICT(name) DO UPDATE SET
			image = excluded.image,
			compose_path = excluded.compose_path,
			compose_service = excluded.compose_service,
			domain = excluded.domain,
			internal = excluded.internal`,
		a.Name, a.Image, a.ComposePath, a.ComposeService, a.Domain, boolToInt(a.Internal))
	return err
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ListApplications palauttaa kaikki sovellukset.
func (s *Store) ListApplications() ([]Application, error) {
	rows, err := s.db.Query(`SELECT name, image, compose_path, compose_service, domain, internal,
		current_digest, previous_digest, status FROM applications ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Application
	for rows.Next() {
		var a Application
		var internal int
		if err := rows.Scan(&a.Name, &a.Image, &a.ComposePath, &a.ComposeService, &a.Domain, &internal,
			&a.CurrentDigest, &a.PreviousDigest, &a.Status); err != nil {
			return nil, err
		}
		a.Internal = internal == 1
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetApplication palauttaa yksittäisen sovelluksen.
func (s *Store) GetApplication(name string) (*Application, error) {
	var a Application
	var internal int
	err := s.db.QueryRow(`SELECT name, image, compose_path, compose_service, domain, internal,
		current_digest, previous_digest, status FROM applications WHERE name = ?`, name).
		Scan(&a.Name, &a.Image, &a.ComposePath, &a.ComposeService, &a.Domain, &internal,
			&a.CurrentDigest, &a.PreviousDigest, &a.Status)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a.Internal = internal == 1
	return &a, nil
}

// SetApplicationDigests päivittää käynnissä olevan ja edellisen digestin.
func (s *Store) SetApplicationDigests(name, current, previous string) error {
	_, err := s.db.Exec(`UPDATE applications SET current_digest = ?, previous_digest = ? WHERE name = ?`,
		current, previous, name)
	return err
}

// SetApplicationStatus päivittää sovelluksen statuksen.
func (s *Store) SetApplicationStatus(name, status string) error {
	_, err := s.db.Exec(`UPDATE applications SET status = ? WHERE name = ?`, status, name)
	return err
}

// CreateDeployment lisää uuden deployment-rivin ja palauttaa sen ID:n.
func (s *Store) CreateDeployment(app, digest, status string) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO deployments (application, image_digest, status, started_at)
		VALUES (?, ?, ?, ?)`, app, digest, status, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// FinishDeployment merkitsee deploymentin päättyneeksi.
func (s *Store) FinishDeployment(id int64, status, errMsg string) error {
	_, err := s.db.Exec(`UPDATE deployments SET status = ?, finished_at = ?, error = ? WHERE id = ?`,
		status, time.Now().UTC().Format(time.RFC3339), errMsg, id)
	return err
}

// ListDeployments palauttaa deployment-historian uusimmasta vanhimpaan.
// Rajoitetaan 100 viimeisimpään.
func (s *Store) ListDeployments() ([]Deployment, error) {
	rows, err := s.db.Query(`SELECT id, application, image_digest, status, started_at, finished_at, error
		FROM deployments ORDER BY started_at DESC, id DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Deployment
	for rows.Next() {
		var d Deployment
		var started, finished sql.NullString
		if err := rows.Scan(&d.ID, &d.Application, &d.ImageDigest, &d.Status, &started, &finished, &d.Error); err != nil {
			return nil, err
		}
		d.StartedAt = parseTime(started)
		if finished.Valid {
			t := parseTime(finished)
			d.FinishedAt = &t
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ListDeploymentsForApp palauttaa yhden sovelluksen deployment-historian.
func (s *Store) ListDeploymentsForApp(app string) ([]Deployment, error) {
	rows, err := s.db.Query(`SELECT id, application, image_digest, status, started_at, finished_at, error
		FROM deployments WHERE application = ? ORDER BY started_at DESC, id DESC LIMIT 100`, app)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Deployment
	for rows.Next() {
		var d Deployment
		var started, finished sql.NullString
		if err := rows.Scan(&d.ID, &d.Application, &d.ImageDigest, &d.Status, &started, &finished, &d.Error); err != nil {
			return nil, err
		}
		d.StartedAt = parseTime(started)
		if finished.Valid {
			t := parseTime(finished)
			d.FinishedAt = &t
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DeliveryExists tarkistaa, onko webhook-delivery jo vastaanotettu.
func (s *Store) DeliveryExists(deliveryID string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM webhook_deliveries WHERE delivery_id = ?`, deliveryID).Scan(&n)
	return n > 0, err
}

// RecordDelivery tallentaa webhook-deliveryn duplikaattien estoa varten.
func (s *Store) RecordDelivery(deliveryID, app string) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO webhook_deliveries (delivery_id, received_at, application, processed)
		VALUES (?, ?, ?, 0)`, deliveryID, time.Now().UTC().Format(time.RFC3339), app)
	return err
}

// MarkDeliveryProcessed merkitsee deliveryn käsitellyksi jonoonviennin jälkeen.
func (s *Store) MarkDeliveryProcessed(deliveryID string) error {
	_, err := s.db.Exec(`UPDATE webhook_deliveries SET processed = 1 WHERE delivery_id = ?`, deliveryID)
	return err
}

// ListDeliveries palauttaa vastaanotetut webhook-deliveryt uusimmasta vanhimpaan.
func (s *Store) ListDeliveries(limit int) ([]Delivery, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.Query(`SELECT delivery_id, received_at, application, processed
		FROM webhook_deliveries ORDER BY received_at DESC, delivery_id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Delivery
	for rows.Next() {
		var d Delivery
		var received sql.NullString
		var processed int
		if err := rows.Scan(&d.DeliveryID, &received, &d.Application, &processed); err != nil {
			return nil, err
		}
		d.ReceivedAt = parseTime(received)
		d.Processed = processed == 1
		out = append(out, d)
	}
	return out, rows.Err()
}

func parseTime(ns sql.NullString) time.Time {
	if !ns.Valid {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, ns.String)
	if err != nil {
		return time.Time{}
	}
	return t
}
