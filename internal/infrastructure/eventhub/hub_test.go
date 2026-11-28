package eventhub

import (
	"testing"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
)

func TestHubPublishOnlyToOwner(t *testing.T) {
	h := NewHub()
	a := ddd.OwnerID("user-a")
	b := ddd.OwnerID("user-b")
	chA, cancelA := h.Subscribe(a)
	defer cancelA()
	chB, cancelB := h.Subscribe(b)
	defer cancelB()

	h.Publish(a, Event{Type: TypeJobQueued, ReportID: "r-1", JobKind: "parse"})

	select {
	case ev := <-chA:
		if ev.ReportID != "r-1" || ev.Type != TypeJobQueued {
			t.Errorf("unexpected event: %+v", ev)
		}
	default:
		t.Fatal("user-a should receive the event")
	}
	select {
	case ev := <-chB:
		t.Fatalf("user-b must not receive user-a events, got %+v", ev)
	default:
	}
}

func TestHubCancelStopsDelivery(t *testing.T) {
	h := NewHub()
	owner := ddd.OwnerID("user-a")
	ch, cancel := h.Subscribe(owner)
	cancel()

	if _, ok := <-ch; ok {
		t.Fatal("channel should be closed after cancel")
	}
	// 取消后再发布不应 panic
	h.Publish(owner, Event{Type: TypeJobDone})
}

func TestHubPublishWithoutSubscribersDoesNotBlock(t *testing.T) {
	h := NewHub()
	done := make(chan struct{})
	go func() {
		h.Publish(ddd.OwnerID("nobody"), Event{Type: TypeJobDone})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("publish blocked without subscribers")
	}
}

func TestHubPublishDoesNotBlockOnSlowSubscriber(t *testing.T) {
	h := NewHub()
	owner := ddd.OwnerID("user-slow")
	_, cancel := h.Subscribe(owner)
	defer cancel()

	done := make(chan struct{})
	go func() {
		for i := 0; i < 500; i++ {
			h.Publish(owner, Event{Type: TypeJobDone, Status: "succeeded"})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("publish blocked when subscriber buffer is full")
	}
}

func TestHubIgnoresEmptyOwnerAndSetsOccurred(t *testing.T) {
	h := NewHub()
	owner := ddd.OwnerID("user-a")
	ch, cancel := h.Subscribe(owner)
	defer cancel()

	h.Publish("", Event{Type: TypeJobDone}) // 无归属：忽略
	select {
	case ev := <-ch:
		t.Fatalf("unexpected event: %+v", ev)
	default:
	}

	h.Publish(owner, Event{Type: TypeJobStarted})
	select {
	case ev := <-ch:
		if ev.Occurred.IsZero() {
			t.Error("occurred should be filled by the hub")
		}
	default:
		t.Fatal("expected an event")
	}
}
