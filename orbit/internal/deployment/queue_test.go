package deployment

import (
	"errors"
	"testing"
)

func TestEnqueueAndReceive(t *testing.T) {
	q := NewQueue(2)
	if err := q.Enqueue(Job{Application: "a", ImageRef: "img:1", DeliveryID: "d1"}); err != nil {
		t.Fatal(err)
	}
	job := <-q.Jobs()
	if job.Application != "a" || job.ImageRef != "img:1" {
		t.Fatalf("job=%+v", job)
	}
}

func TestQueueFull(t *testing.T) {
	q := NewQueue(1)
	if err := q.Enqueue(Job{Application: "a"}); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(Job{Application: "b"}); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("expected ErrQueueFull, got %v", err)
	}
}
