// Package deployment sisältää deployment-työt ja -jonon.
// Vaiheessa 2 jono ottaa vastaan webhook-töitä; vaihe 4 lisää tänne
// varsinaisen Compose-deploymoottorin.
package deployment

import (
	"errors"
	"time"
)

// ErrQueueFull palautetaan, kun jono on täynnä.
var ErrQueueFull = errors.New("deployment queue is full")

// Job on yksittäinen deployment-tehtävä.
type Job struct {
	Application string // Orbit-sovelluksen nimi
	ImageRef    string // esim. ghcr.io/xhawk/test-service:latest
	Digest      string // sha256:... — täytetään registry-vaiheessa (vaihe 3)
	DeliveryID  string // GitHub webhook delivery ID
	ReceivedAt  time.Time
}

// Queue on yksinkertainen kanavapohjainen työjono.
type Queue struct {
	ch chan Job
}

// NewQueue luo jonon annetulla puskurikoolla.
func NewQueue(size int) *Queue {
	if size < 1 {
		size = 1
	}
	return &Queue{ch: make(chan Job, size)}
}

// Enqueue lisää työn jonoon. Palauttaa ErrQueueFull, jos jono on täynnä.
func (q *Queue) Enqueue(j Job) error {
	select {
	case q.ch <- j:
		return nil
	default:
		return ErrQueueFull
	}
}

// Jobs palauttaa jonon vastaanottokanavan työntekijälle.
func (q *Queue) Jobs() <-chan Job { return q.ch }

// Close sulkee jonon.
func (q *Queue) Close() { close(q.ch) }
