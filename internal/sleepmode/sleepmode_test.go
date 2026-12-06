package sleepmode

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestSleepWaitAndBroadcastWake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var m Mode
		m.SetSleeping(true)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		results := make(chan bool, 2)
		for range 2 {
			go func() {
				wake, ok := m.Wait(ctx, time.Second, true)
				if ok {
					results <- wake
				}
			}()
		}
		time.Sleep(29 * time.Minute)
		synctest.Wait()
		if len(results) != 0 {
			t.Fatal("sleeping poll occurred before the minimum interval")
		}
		m.SetSleeping(false)
		synctest.Wait()
		for range 2 {
			if !<-results {
				t.Fatal("wake did not trigger refresh")
			}
		}
		m.SetSleeping(true)
		start := time.Now()
		wake, ok := m.Wait(ctx, time.Second, true)
		if !ok || wake || time.Since(start) != Interval {
			t.Fatal("sleeping poll did not wait for the minimum interval")
		}
		m.SetSleeping(false)
		if wake, ok := m.Wait(ctx, time.Hour, true); !wake || !ok {
			t.Fatal("wake during fetch was lost")
		}
	})
}
