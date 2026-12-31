package datasources

import (
	"time"

	"github.com/benwiebe/udb-plugin-library/types"
)

const (
	nextTimedEvent = "minutes_until_next_timed_event"
	timedEvent     = "timed_event_in_progress"
	allDayEvent    = "all_day_event_active"
)

var (
	_ types.SchedulingDatasource = (*ICalCalendarEventsDatasource)(nil)
	_ types.SchedulingDatasource = (*CalDAVCalendarEventsDatasource)(nil)
)

func (d *calendarEventsPollingDatasource) SchedulingFields() map[string]types.SchedulingField {
	fields := map[string]types.SchedulingField{
		nextTimedEvent: {
			Description: "Minutes until the next timed event starts.",
			Numeric:     true,
			Unit:        "min",
		},
		timedEvent: {Description: "Whether any timed event is in progress."},
	}
	if d.includeAllDay {
		fields[allDayEvent] = types.SchedulingField{Description: "Whether any all-day event is active."}
	}
	return fields
}

func (d *calendarEventsPollingDatasource) SchedulingFacts() map[string]types.SchedulingFact {
	d.mu.RLock()
	events, updated, until, lastError := d.schedulingEvents, d.data.LastUpdated, d.schedulingUntil, d.data.LastError
	d.mu.RUnlock()

	if updated.IsZero() || lastError != "" {
		return nil
	}
	now := d.now()
	if updated.After(now) || !until.After(now) {
		return nil
	}

	// The cached events are ordered by start time and published immutably.
	var nextStart time.Time
	timed := types.SchedulingFact{Value: false, ValidUntil: until}
	allDay := timed
	for _, event := range events {
		if d.hiddenOnceStarted(event, now) {
			continue
		}
		activity := &timed
		if event.AllDay {
			activity = &allDay
		}
		if event.Start.After(now) {
			if !event.AllDay && nextStart.IsZero() {
				nextStart = event.Start
			}
			activity.ValidUntil = earlierTime(activity.ValidUntil, event.Start)
		} else if event.End.After(now) {
			activity.Value = true
			activity.ValidUntil = earlierTime(activity.ValidUntil, event.End)
		}
	}

	facts := map[string]types.SchedulingFact{timedEvent: timed}
	if d.includeAllDay {
		facts[allDayEvent] = allDay
	}
	if !nextStart.IsZero() {
		facts[nextTimedEvent] = types.SchedulingFact{
			Value: nextStart.Sub(now).Minutes(), ValidUntil: earlierTime(until, nextStart),
		}
	}
	return facts
}

func earlierTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}
