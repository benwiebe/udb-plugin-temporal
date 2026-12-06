package datasources

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestCalendarSleepingPollAndWake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newCalendarEventsPollingDatasource()
		d.refreshInterval = time.Minute
		var count atomic.Int64
		d.fetcher = func(context.Context) ([]CalendarEvent, error) { count.Add(1); return nil, nil }
		d.SetSleeping(true)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if err := d.Start(ctx); err != nil {
			t.Fatal(err)
		}
		time.Sleep(29 * time.Minute)
		synctest.Wait()
		if count.Load() != 1 {
			t.Fatalf("got %d fetches while sleeping, want 1", count.Load())
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if count.Load() != 2 {
			t.Fatalf("got %d fetches after sleep interval, want 2", count.Load())
		}
		d.SetSleeping(false)
		synctest.Wait()
		if count.Load() != 3 {
			t.Fatalf("got %d fetches after wake, want 3", count.Load())
		}
	})
}
