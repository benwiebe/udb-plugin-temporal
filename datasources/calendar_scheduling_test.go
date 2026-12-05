package datasources

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCalendarSchedulingFactsTrackEventBoundariesBeforeDisplayLimit(t *testing.T) {
	start := time.Date(2030, 6, 1, 23, 50, 0, 0, time.UTC)
	now := start
	d := newCalendarEventsPollingDatasource()
	d.now = func() time.Time { return now }
	d.refreshInterval = 15 * time.Minute
	d.maxEvents = 1
	d.fetcher = func(context.Context) ([]CalendarEvent, error) {
		return []CalendarEvent{
			{ID: "second", Start: start.Add(20 * time.Minute), End: start.Add(25 * time.Minute)},
			{ID: "first", Start: start.Add(5 * time.Minute), End: start.Add(8 * time.Minute)},
			{ID: "all-day", Start: start.Add(-23*time.Hour - 50*time.Minute), End: start.Add(10 * time.Minute), AllDay: true},
		}, nil
	}
	if facts := d.SchedulingFacts(); len(facts) != 0 {
		t.Fatalf("unloaded calendar supplied %+v", facts)
	}
	if err := d.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if events := d.GetData().(CalendarEventsData).Events; len(events) != 1 || events[0].ID != "all-day" {
		t.Fatalf("board data should obey maxEvents, got %+v", events)
	}

	for _, tc := range []struct {
		minutes       time.Duration
		next          any
		timed, allDay bool
	}{
		{0, 5.0, false, true},
		{4, 1.0, false, true},
		{5, 15.0, true, true},
		{8, 12.0, false, true},
		{10, 10.0, false, false},
		{20, nil, true, false},
		{25, nil, false, false},
	} {
		now = start.Add(tc.minutes * time.Minute)
		facts := d.SchedulingFacts()
		if facts[nextTimedEvent].Value != tc.next || facts[timedEvent].Value != tc.timed || facts[allDayEvent].Value != tc.allDay {
			t.Errorf("after %d minutes got %+v, want next %v, timed %t, all-day %t", tc.minutes, facts, tc.next, tc.timed, tc.allDay)
		}
		if tc.minutes == 0 {
			if !facts[nextTimedEvent].ValidUntil.Equal(start.Add(5*time.Minute)) ||
				!facts[timedEvent].ValidUntil.Equal(start.Add(5*time.Minute)) ||
				!facts[allDayEvent].ValidUntil.Equal(start.Add(10*time.Minute)) {
				t.Errorf("initial facts should expire at the affected events' boundaries, got %+v", facts)
			}
		}
	}
	now = start.Add(30 * time.Minute)
	if facts := d.SchedulingFacts(); len(facts) != 0 {
		t.Errorf("expired calendar supplied %+v", facts)
	}
}

func TestCalendarSchedulingFactsRespectCoverageAndRefreshFailures(t *testing.T) {
	start := time.Now()
	now := start
	d := newCalendarEventsPollingDatasource()
	d.now = func() time.Time { return now }
	d.lookAhead = 2 * time.Minute
	d.includeAllDay = false
	d.fetcher = func(context.Context) ([]CalendarEvent, error) { return nil, nil }
	if err := d.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, ok := d.SchedulingFields()[allDayEvent]; ok {
		t.Error("all-day field should be unavailable when includeAllDay is false")
	}
	facts := d.SchedulingFacts()
	if len(facts) != 1 || facts[timedEvent].Value != false || !facts[timedEvent].ValidUntil.Equal(start.Add(2*time.Minute)) {
		t.Fatalf("fresh empty calendar should report no timed event within its coverage, got %+v", facts)
	}
	now = start.Add(2 * time.Minute)
	if facts := d.SchedulingFacts(); len(facts) != 0 {
		t.Errorf("calendar outside its query coverage supplied %+v", facts)
	}

	if err := d.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	d.fetcher = func(context.Context) ([]CalendarEvent, error) { return nil, errors.New("offline") }
	if err := d.refresh(t.Context()); err == nil {
		t.Fatal("expected refresh failure")
	}
	if facts := d.SchedulingFacts(); len(facts) != 0 {
		t.Errorf("failed refresh supplied %+v", facts)
	}
}
