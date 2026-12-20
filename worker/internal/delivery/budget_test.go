package delivery

import (
	"context"
	"testing"
	"time"
)

func TestWork(t *testing.T) {
	parent := time.Now().Add(12 * time.Second)
	ctx, cancel := context.WithDeadline(t.Context(), parent)
	defer cancel()
	for _, end := range []time.Time{parent.Add(-4 * time.Second), parent.Add(4 * time.Second)} {
		work, stop, err := Work(ctx, end)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := work.Deadline()
		stop()
		if parent.Before(end) {
			end = parent
		}
		if !ok || !got.Equal(end.Add(-4*time.Second)) {
			t.Fatalf("deadline %v", got)
		}
	}
	cancel()
	if _, _, err := Work(ctx, parent); err != context.Canceled {
		t.Fatal("ignored cancellation")
	}
}
