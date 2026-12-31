// Package datasources provides common calendar data structures, recurrence expansion,
// and polling machinery used by iCalendar (.ics) and CalDAV datasources.
package datasources

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/benwiebe/udb-plugin-temporal/v2/internal/sleepmode"

	"github.com/benwiebe/udb-plugin-temporal/v2/datasources/internal/windowszones"
	ical "github.com/emersion/go-ical"
	"github.com/teambition/rrule-go"
)

// CalendarEventsType is the datasource type identifier for calendar event feeds.
const CalendarEventsType = "benwiebe/udb-plugin-temporal/calendar-events"

// CalendarEvent represents a single scheduled event or recurring instance.
type CalendarEvent struct {
	ID          string    // Unique event identifier (or baseUID/occurrenceID for recurring events)
	Title       string    // Event summary / title
	Start       time.Time // Event start time
	End         time.Time // Event end time
	AllDay      bool      // True for all-day events
	Free        bool      // True when the event is transparent to free/busy searches
	Location    string    // Event location string
	Description string    // Event description text
}

// CalendarEventsData is the snapshot data returned by GetData() for calendar-events datasources.
type CalendarEventsData struct {
	Events      []CalendarEvent // Sorted list of upcoming events within the active window
	LastUpdated time.Time       // Timestamp of the last successful data fetch
	LastError   string          // Description of the most recent refresh failure, or empty on success
	Source      string          // Configured source URL, file path, or CalDAV endpoint
}

type calendarEventsPollingConfig struct {
	RefreshSeconds           *int   `json:"refreshSeconds"`
	LookBackDays             *int   `json:"lookBackDays"`
	LookAheadDays            *int   `json:"lookAheadDays"`
	MaxEvents                *int   `json:"maxEvents"`
	IncludeAllDay            *bool  `json:"includeAllDay"`
	ExcludeFree              *bool  `json:"excludeFree"`
	ExcludeFreeOnceStarted   *bool  `json:"excludeFreeOnceStarted"`
	ExcludeAllDayOnceStarted *bool  `json:"excludeAllDayOnceStarted"`
	MaxDurationSeconds       *int   `json:"maxDurationSeconds"`
	Timezone                 string `json:"timezone"`
}

// calendarEventsPollingDatasource provides thread-safe background polling, caching,
// and change notifications for calendar datasources.
type calendarEventsPollingDatasource struct {
	mode                     sleepmode.Mode
	mu                       sync.RWMutex
	data                     CalendarEventsData
	schedulingEvents         []CalendarEvent
	schedulingUntil          time.Time
	changed                  chan struct{}
	ready                    chan struct{}
	readyOnce                sync.Once
	cancel                   context.CancelFunc
	done                     chan struct{}
	refreshInterval          time.Duration
	lookBack                 time.Duration
	lookAhead                time.Duration
	maxEvents                int
	includeAllDay            bool
	excludeFree              bool
	excludeFreeOnceStarted   bool
	excludeAllDayOnceStarted bool
	maxDuration              time.Duration
	location                 *time.Location
	source                   string
	fetcher                  func(context.Context) ([]CalendarEvent, error)
	now                      func() time.Time
}

func newCalendarEventsPollingDatasource() calendarEventsPollingDatasource {
	return calendarEventsPollingDatasource{
		changed:         make(chan struct{}, 1),
		ready:           make(chan struct{}),
		refreshInterval: 5 * time.Minute,
		lookBack:        24 * time.Hour,
		lookAhead:       30 * 24 * time.Hour,
		maxEvents:       10,
		includeAllDay:   true,
		location:        time.Local,
		now:             time.Now,
	}
}

func (d *calendarEventsPollingDatasource) initCommon(cfg calendarEventsPollingConfig) error {
	if cfg.RefreshSeconds != nil {
		if *cfg.RefreshSeconds <= 0 || int64(*cfg.RefreshSeconds) > int64((1<<63-1)/time.Second) {
			return fmt.Errorf("calendar-events: refreshSeconds must be > 0 and fit in a time.Duration")
		}
		d.refreshInterval = time.Duration(*cfg.RefreshSeconds) * time.Second
	}
	if cfg.LookBackDays != nil {
		if *cfg.LookBackDays < 0 || int64(*cfg.LookBackDays) > int64((1<<63-1)/(24*time.Hour)) {
			return fmt.Errorf("calendar-events: lookBackDays must be >= 0 and fit in a time.Duration")
		}
		d.lookBack = time.Duration(*cfg.LookBackDays) * 24 * time.Hour
	}
	if cfg.LookAheadDays != nil {
		if *cfg.LookAheadDays <= 0 || int64(*cfg.LookAheadDays) > int64((1<<63-1)/(24*time.Hour)) {
			return fmt.Errorf("calendar-events: lookAheadDays must be > 0 and fit in a time.Duration")
		}
		d.lookAhead = time.Duration(*cfg.LookAheadDays) * 24 * time.Hour
	}
	if cfg.MaxEvents != nil {
		if *cfg.MaxEvents <= 0 {
			return fmt.Errorf("calendar-events: maxEvents must be > 0")
		}
		d.maxEvents = *cfg.MaxEvents
	}
	if cfg.IncludeAllDay != nil {
		d.includeAllDay = *cfg.IncludeAllDay
	}
	if cfg.ExcludeFree != nil {
		d.excludeFree = *cfg.ExcludeFree
	}
	if cfg.ExcludeFreeOnceStarted != nil {
		d.excludeFreeOnceStarted = *cfg.ExcludeFreeOnceStarted
	}
	if cfg.ExcludeAllDayOnceStarted != nil {
		d.excludeAllDayOnceStarted = *cfg.ExcludeAllDayOnceStarted
	}
	if cfg.MaxDurationSeconds != nil {
		if *cfg.MaxDurationSeconds <= 0 || int64(*cfg.MaxDurationSeconds) > int64((1<<63-1)/time.Second) {
			return fmt.Errorf("calendar-events: maxDurationSeconds must be > 0 and fit in a time.Duration")
		}
		d.maxDuration = time.Duration(*cfg.MaxDurationSeconds) * time.Second
	}
	if cfg.Timezone != "" {
		location, err := time.LoadLocation(cfg.Timezone)
		if err != nil {
			return fmt.Errorf("calendar-events: load timezone %q: %w", cfg.Timezone, err)
		}
		d.location = location
	}
	return nil
}

func (d *calendarEventsPollingDatasource) queryWindow() (start, end time.Time) {
	now := d.now()
	if d.location != nil {
		now = now.In(d.location)
	}
	return now.Add(-d.lookBack), now.Add(d.lookAhead)
}

func (d *calendarEventsPollingDatasource) GetData() any {
	d.mu.RLock()
	defer d.mu.RUnlock()
	data := d.data
	if d.excludeFreeOnceStarted || d.excludeAllDayOnceStarted {
		data.Events = nil
		now := d.now()
		for _, event := range d.schedulingEvents {
			if d.hiddenOnceStarted(event, now) {
				continue
			}
			data.Events = append(data.Events, event)
			if len(data.Events) == d.maxEvents {
				break
			}
		}
	} else {
		data.Events = append([]CalendarEvent(nil), data.Events...)
	}
	return data
}

func (d *calendarEventsPollingDatasource) SetSleeping(sleeping bool) { d.mode.SetSleeping(sleeping) }

func (d *calendarEventsPollingDatasource) Start(ctx context.Context) error {
	if d.fetcher == nil {
		return fmt.Errorf("calendar-events: datasource fetcher is not configured")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, d.cancel = context.WithCancel(ctx)
	d.done = make(chan struct{})
	go func() {
		defer close(d.done)
		sleeping, _ := d.mode.Snapshot()
		delay := d.refreshInterval
		maxDelay := max(d.refreshInterval, 30*time.Minute)
		failures := 0
		for {
			if err := d.refresh(ctx); err != nil {
				failures++
				if failures == 1 {
					delay = min(d.refreshInterval, 5*time.Second)
				} else {
					if delay > maxDelay/2 {
						delay = maxDelay
					} else {
						delay *= 2
					}
				}
			} else {
				failures = 0
				delay = d.refreshInterval
			}
			_, ok := d.mode.Wait(ctx, delay, sleeping)
			if !ok {
				return
			}
			sleeping, _ = d.mode.Snapshot()
		}

	}()

	return nil
}

func (d *calendarEventsPollingDatasource) DataChanged() <-chan struct{} {
	return d.changed
}

func (d *calendarEventsPollingDatasource) refresh(ctx context.Context) error {
	startedAt := d.now()
	events, err := d.fetcher(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		d.mu.Lock()
		changed := d.data.LastError != err.Error()
		d.data.LastError = err.Error()
		d.data.Source = d.source
		d.mu.Unlock()
		if changed {
			slog.Warn("calendar refresh failed; will retry", "err", err)
			d.signalChanged()
		}
		return err
	}

	events = d.filterUpcoming(events)
	sort.SliceStable(events, func(i, j int) bool {
		if events[i].Start.Equal(events[j].Start) {
			return events[i].ID < events[j].ID
		}
		return events[i].Start.Before(events[j].Start)
	})
	newData := CalendarEventsData{
		Events:      events[:min(len(events), d.maxEvents)],
		LastUpdated: d.now(),
		Source:      d.source,
	}

	// The query can begin after the refresh starts. Use its earliest
	// possible end as a conservative limit on scheduling coverage.
	freshUntil := newData.LastUpdated.Add(d.refreshInterval).Add(d.refreshInterval)
	coverageEnd := startedAt.Add(d.lookAhead)
	if coverageEnd.Before(freshUntil) {
		freshUntil = coverageEnd
	}

	d.mu.Lock()
	changed := d.data.LastUpdated.IsZero() || d.data.LastError != "" || !calendarEventsEqual(d.data.Events, newData.Events)
	d.data = newData
	d.schedulingEvents = events
	d.schedulingUntil = freshUntil
	d.mu.Unlock()
	d.readyOnce.Do(func() { close(d.ready) })

	if changed {
		d.signalChanged()
	}

	return nil
}

func (d *calendarEventsPollingDatasource) signalChanged() {
	select {
	case d.changed <- struct{}{}:
	default:
	}
}

func (d *calendarEventsPollingDatasource) hiddenOnceStarted(event CalendarEvent, now time.Time) bool {
	return !event.Start.After(now) && ((d.excludeFreeOnceStarted && event.Free) || (d.excludeAllDayOnceStarted && event.AllDay))
}

func (d *calendarEventsPollingDatasource) filterUpcoming(events []CalendarEvent) []CalendarEvent {
	now := d.now()
	if d.location != nil {
		now = now.In(d.location)
	}
	cutoff := now.Add(d.lookAhead)

	filtered := make([]CalendarEvent, 0, len(events))
	for _, event := range events {
		if event.End.IsZero() {
			event.End = event.Start
		}
		if !event.End.After(now) {
			continue
		}
		if event.Start.After(cutoff) {
			continue
		}
		if event.AllDay && !d.includeAllDay {
			continue
		}
		if d.excludeFree && event.Free {
			continue
		}
		if d.maxDuration > 0 && event.End.Sub(event.Start) > d.maxDuration {
			continue
		}
		filtered = append(filtered, event)
	}

	return filtered
}

func calendarEventsEqual(a, b []CalendarEvent) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].Start.Equal(b[i].Start) || !a[i].End.Equal(b[i].End) ||
			a[i].ID != b[i].ID || a[i].Title != b[i].Title || a[i].AllDay != b[i].AllDay || a[i].Free != b[i].Free ||
			a[i].Location != b[i].Location || a[i].Description != b[i].Description {
			return false
		}
	}
	return true
}

const maxCalendarOccurrences = 8192

var errRecurrenceLimit = errors.New("calendar recurrence exceeds safe expansion limits")

// convertICalCalendar converts parsed iCalendar components into normalized CalendarEvent structs,
// handling recurring events, timezone conversions, RECURRENCE-ID overrides, and cancellations.
func convertICalCalendar(cal *ical.Calendar, location *time.Location, windowStart, windowEnd time.Time) ([]CalendarEvent, error) {
	rawEvents := cal.Events()
	for i := range rawEvents {
		rawEvents[i] = normalizeWindowsEventZones(rawEvents[i])
	}
	// Detached RECURRENCE-ID components replace (or cancel) a single occurrence.
	overrides := make(map[string]ical.Event)
	cancelledSeries := make(map[string]bool)
	for _, raw := range rawEvents {
		uid, _ := raw.Props.Text(ical.PropUID)
		if prop := raw.Props.Get(ical.PropRecurrenceID); prop != nil {
			original, err := prop.DateTime(location)
			if err == nil {
				overrides[occurrenceID(uid, original)] = raw
			}
		} else if eventCancelled(raw) {
			cancelledSeries[uid] = true
		}
	}
	out := make([]CalendarEvent, 0, min(len(rawEvents), maxCalendarOccurrences))
	appendEvents := func(events []CalendarEvent) error {
		for _, event := range events {
			if (!windowStart.IsZero() && event.End.Before(windowStart)) ||
				(!windowEnd.IsZero() && event.Start.After(windowEnd)) {
				continue
			}
			if len(out) == maxCalendarOccurrences {
				return fmt.Errorf("calendar exceeds %d events in the query window", maxCalendarOccurrences)
			}
			out = append(out, event)
		}
		return nil
	}
	for _, rawEvent := range rawEvents {
		uid, _ := rawEvent.Props.Text(ical.PropUID)
		if rawEvent.Props.Get(ical.PropRecurrenceID) != nil || cancelledSeries[uid] {
			continue
		}
		events, err := convertICalEvent(rawEvent, location, windowStart, windowEnd)
		if errors.Is(err, errRecurrenceLimit) {
			return nil, err
		}
		if err != nil {
			slog.Warn("skipping invalid calendar event", "uid", uid, "err", err)
			continue
		}
		events = slices.DeleteFunc(events, func(event CalendarEvent) bool {
			_, overridden := overrides[occurrenceID(uid, event.Start)]
			return overridden
		})
		if err := appendEvents(events); err != nil {
			return nil, err
		}
	}
	for id, raw := range overrides {
		uid, _ := raw.Props.Text(ical.PropUID)
		if eventCancelled(raw) || cancelledSeries[uid] {
			continue
		}
		events, err := convertICalEvent(raw, location, windowStart, windowEnd)
		if errors.Is(err, errRecurrenceLimit) {
			return nil, err
		}
		if err != nil {
			slog.Warn("skipping invalid calendar override", "uid", uid, "err", err)
			continue
		}
		for i := range events {
			events[i].ID = id
		}
		if err := appendEvents(events); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Normalize before matching detached recurrence overrides and interpreting event
// spans. Copy changed properties so a refresh never modifies the cached calendar.
func normalizeWindowsEventZones(event ical.Event) ical.Event {
	var normalized ical.Props
	for _, name := range [...]string{
		ical.PropDateTimeStart, ical.PropDateTimeEnd, ical.PropRecurrenceID,
		ical.PropRecurrenceDates, ical.PropExceptionDates,
	} {
		props := event.Props[name]
		var replacement []ical.Prop
		for i, prop := range props {
			iana := windowszones.IANA(prop.Params.Get(ical.PropTimezoneID))
			if iana == "" {
				continue
			}
			if replacement == nil {
				replacement = slices.Clone(props)
			}
			prop.Params = maps.Clone(prop.Params)
			prop.Params.Set(ical.PropTimezoneID, iana)
			replacement[i] = prop
		}
		if replacement != nil {
			if normalized == nil {
				normalized = maps.Clone(event.Props)
			}
			normalized[name] = replacement
		}
	}
	if normalized != nil {
		component := *event.Component
		component.Props = normalized
		event.Component = &component
	}
	return event
}

func eventCancelled(event ical.Event) bool {
	status, _ := event.Props.Text(ical.PropStatus)
	return strings.EqualFold(status, "CANCELLED")
}

func occurrenceID(uid string, start time.Time) string {
	return uid + "/" + start.UTC().Format(time.RFC3339)
}

func convertICalEvent(rawEvent ical.Event, location *time.Location, windowStart, windowEnd time.Time) ([]CalendarEvent, error) {
	if eventCancelled(rawEvent) {
		return nil, nil
	}
	start, err := rawEvent.DateTimeStart(location)
	if err != nil || start.IsZero() {
		if err == nil {
			err = fmt.Errorf("DTSTART is required")
		}
		return nil, err
	}

	end, err := rawEvent.DateTimeEnd(location)
	if err != nil {
		return nil, err
	}
	if end.Before(start) {
		return nil, fmt.Errorf("DTEND precedes DTSTART")
	}

	title, _ := rawEvent.Props.Text(ical.PropSummary)
	if title == "" {
		title = "Untitled"
	}
	locText, _ := rawEvent.Props.Text(ical.PropLocation)
	description, _ := rawEvent.Props.Text(ical.PropDescription)
	transparency, _ := rawEvent.Props.Text("TRANSP")
	uid, _ := rawEvent.Props.Text(ical.PropUID)
	if uid == "" {
		uid = start.Format(time.RFC3339)
	}

	allDay := false
	if dtStart := rawEvent.Props.Get(ical.PropDateTimeStart); dtStart != nil && dtStart.ValueType() == ical.ValueDate {
		allDay = true
		if rawEvent.Props.Get(ical.PropDateTimeEnd) == nil && rawEvent.Props.Get(ical.PropDuration) == nil {
			end = start.AddDate(0, 0, 1)
		} else if rawEvent.Props.Get(ical.PropDateTimeEnd) == nil {
			duration, err := rawEvent.Props.Get(ical.PropDuration).Duration()
			if err != nil || duration <= 0 || duration%(24*time.Hour) != 0 {
				return nil, fmt.Errorf("all-day DURATION must be a positive whole number of days")
			}
			end = start.AddDate(0, 0, int(duration/(24*time.Hour)))
		}
	}

	event := CalendarEvent{
		ID:          uid,
		Title:       title,
		Start:       start,
		End:         end,
		AllDay:      allDay,
		Free:        strings.EqualFold(strings.TrimSpace(transparency), "TRANSPARENT"),
		Location:    locText,
		Description: description,
	}

	recurrenceSet, err := calendarRecurrenceSet(rawEvent, start, location)
	if err != nil {
		return nil, err
	}
	if recurrenceSet == nil || windowStart.IsZero() || windowEnd.IsZero() {
		return []CalendarEvent{event}, nil
	}

	duration := event.End.Sub(event.Start)
	dayCount := calendarDayCount(event.Start, event.End)
	recurrenceStart := windowStart.Add(-duration)
	if allDay {
		recurrenceStart = windowStart.AddDate(0, 0, -dayCount)
	}
	// Bound both historical iteration and the number of retained occurrences.
	const maxScanned = 100_000
	const maxOccurrences = 2048
	next := recurrenceSet.Iterator()
	var events []CalendarEvent
	for scanned := 0; ; scanned++ {
		if scanned == maxScanned {
			return nil, fmt.Errorf("%w: too many historical instances", errRecurrenceLimit)
		}
		occurrence, ok := next()
		if !ok || occurrence.After(windowEnd) {
			break
		}
		if occurrence.Before(recurrenceStart) {
			continue
		}
		if len(events) == maxOccurrences {
			return nil, fmt.Errorf("%w: too many occurrences in the query window", errRecurrenceLimit)
		}
		expanded := event
		expanded.Start = occurrence
		expanded.End = occurrence.Add(duration)
		if allDay {
			expanded.End = occurrence.AddDate(0, 0, dayCount)
		}
		expanded.ID = occurrenceID(event.ID, occurrence)
		events = append(events, expanded)
	}
	return events, nil
}

func calendarDayCount(start, end time.Time) int {
	end = end.In(start.Location())
	s := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
	e := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, time.UTC)
	return int(e.Sub(s) / (24 * time.Hour))
}

// go-ical's RecurrenceSet does not handle comma-separated date lists or RDATE
// without RRULE. Build the set explicitly while preserving DTSTART's timezone.
func calendarRecurrenceSet(event ical.Event, start time.Time, location *time.Location) (*rrule.Set, error) {
	ruleProp := event.Props.Get(ical.PropRecurrenceRule)
	if ruleProp == nil && len(event.Props[ical.PropRecurrenceDates]) == 0 && len(event.Props[ical.PropExceptionDates]) == 0 {
		return nil, nil
	}
	set := &rrule.Set{}
	set.DTStart(start)
	set.RDate(start)
	if ruleProp != nil {
		options, err := rrule.StrToROptionInLocation(ruleProp.Value, start.Location())
		if err != nil {
			return nil, err
		}
		if options.Freq == rrule.SECONDLY || options.Freq == rrule.MINUTELY {
			return nil, fmt.Errorf("%w: frequencies below hourly are unsupported", errRecurrenceLimit)
		}
		options.Dtstart = start
		rule, err := rrule.NewRRule(*options)
		if err != nil {
			return nil, err
		}
		set.RRule(rule)
	}
	for _, name := range []string{ical.PropRecurrenceDates, ical.PropExceptionDates} {
		for _, prop := range event.Props[name] {
			for _, value := range strings.Split(prop.Value, ",") {
				dateProp := prop
				dateProp.Value = value
				date, err := dateProp.DateTime(location)
				if err != nil {
					return nil, err
				}
				if name == ical.PropRecurrenceDates {
					set.RDate(date)
				} else {
					set.ExDate(date)
				}
			}
		}
	}
	return set, nil
}

func (d *calendarEventsPollingDatasource) Ready() <-chan struct{} { return d.ready }
func (d *calendarEventsPollingDatasource) Stop() error {
	if d.cancel != nil {
		d.cancel()
		<-d.done
	}
	return nil
}
