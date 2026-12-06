// Package sleepmode coordinates optional datasource polling throttling.
package sleepmode

import (
	"context"
	"sync"
	"time"
)

const Interval = 30 * time.Minute

// Mode broadcasts state changes to all polling loops. Its zero value is awake.
type Mode struct {
	mu       sync.Mutex
	sleeping bool
	changed  chan struct{}
}

func (m *Mode) SetSleeping(sleeping bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sleeping == sleeping {
		return
	}
	m.sleeping = sleeping
	if m.changed != nil {
		close(m.changed)
	}
	m.changed = make(chan struct{})
}

func (m *Mode) Snapshot() (bool, <-chan struct{}) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.changed == nil {
		m.changed = make(chan struct{})
	}
	return m.sleeping, m.changed
}

// Wait waits for a poll deadline or an awakening. Sleeping extends short delays.
// The return values indicate whether awakening triggered the wait and whether
// the context remains active. All loops observe every state transition.
func (m *Mode) Wait(ctx context.Context, delay time.Duration, wasSleeping bool) (bool, bool) {
	for {
		sleeping, changed := m.Snapshot()
		if wasSleeping && !sleeping {
			return true, true
		}
		wasSleeping = sleeping
		if sleeping {
			delay = max(delay, Interval)
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false, false
		case <-timer.C:
			return false, true
		case <-changed:
			timer.Stop()
			current, _ := m.Snapshot()
			if !current {
				return true, true
			}
		}
	}
}
