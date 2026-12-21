package wake

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestWakeOracle(t *testing.T) {
	f, err := os.Open("testdata/wake.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows := 0
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		var busy, pending, confirmed, outbox, offered, taken bool
		if _, err := fmt.Sscan(lines.Text(), &busy, &pending, &confirmed, &outbox, &offered, &taken); err != nil {
			t.Fatal(err)
		}
		s := New()
		started := make(chan struct{}, 2)
		consume := func(ctx context.Context) { started <- struct{}{}; <-ctx.Done() }
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		var stop func()
		start := func() {
			s.Offer()
			stop = s.Start(ctx, consume)
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("missing start")
			}
		}
		if busy {
			start()
		}
		if pending {
			s.Offer()
		}
		s.Commit(confirmed, outbox)
		if s.Pending() != offered {
			t.Fatalf("offer %s", lines.Text())
		}
		if !busy && offered {
			stop = s.Start(ctx, consume)
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("missing take")
			}
		}
		if s.Pending() != taken {
			t.Fatalf("take %s", lines.Text())
		}
		cancel()
		if stop != nil {
			stop()
		}
		rows++
	}
	if lines.Err() != nil || rows != 16 {
		t.Fatalf("vectors %d: %v", rows, lines.Err())
	}
}

func TestWakeLifecycle(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	joined := make(chan struct{})
	s := New()
	s.Offer()
	stop := s.Start(ctx, func(ctx context.Context) {
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			close(joined)
		}
	})
	wait := func() {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("missing wake")
		}
	}
	wait()
	for range 10000 {
		s.Offer()
	}
	release <- struct{}{}
	wait()
	if s.Pending() {
		t.Fatal("offers did not coalesce")
	}
	stop()
	select {
	case <-joined:
	default:
		t.Fatal("consumer still running")
	}
	s.Offer()
}
