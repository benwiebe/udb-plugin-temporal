package datasources

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestCalendarReadinessAndStop(t *testing.T) {
	d := newCalendarEventsPollingDatasource()
	d.refreshInterval = time.Millisecond
	var attempts atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	d.fetcher = func(ctx context.Context) ([]CalendarEvent, error) {
		if attempts.Add(1) == 1 {
			return nil, errors.New("offline")
		}
		select {
		case <-entered:
		default:
			close(entered)
		}
		select {
		case <-release:
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("no retry")
	}
	select {
	case <-d.Ready():
		t.Fatal("failed fetch reported ready")
	default:
	}
	close(release)
	select {
	case <-d.Ready():
	case <-time.After(time.Second):
		t.Fatal("successful empty snapshot did not become ready")
	}
	if d.GetData().(CalendarEventsData).LastUpdated.IsZero() {
		t.Fatal("ready preceded publication")
	}
	if err := d.Stop(); err != nil {
		t.Fatal(err)
	}
}

func TestCalendarBackoffResetsAfterRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newCalendarEventsPollingDatasource()
		d.refreshInterval = 10 * time.Second
		var attempts []time.Time
		d.fetcher = func(context.Context) ([]CalendarEvent, error) {
			attempts = append(attempts, time.Now())
			if len(attempts) <= 2 {
				return nil, errors.New("offline")
			}
			return nil, nil
		}
		start := time.Now()
		if err := d.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		time.Sleep(40 * time.Second)
		synctest.Wait()
		want := []time.Duration{0, 10 * time.Second, 30 * time.Second, 40 * time.Second}
		if len(attempts) != len(want) {
			t.Fatalf("got %d attempts, want %d", len(attempts), len(want))
		}
		for i, at := range attempts {
			if at.Sub(start) != want[i] {
				t.Fatalf("attempt %d at %s, want %s", i, at.Sub(start), want[i])
			}
		}
		if err := d.Stop(); err != nil {
			t.Fatal(err)
		}
	})
}
