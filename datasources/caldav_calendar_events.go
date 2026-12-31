package datasources

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	webdav "github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
)

// CalDAVCalendarEventsDatasource connects to a remote CalDAV server over HTTP(S),
// auto-discovers or targets specific calendars, and queries event instances.
//
// Configuration fields (via JSON config):
//   - endpoint: CalDAV server endpoint URL (e.g. "https://cal.example.com/dav/"). Required.
//   - calendarPath: explicit CalDAV calendar collection path (e.g. "/dav/calendars/user/work/").
//   - calendarName: display name of the calendar to auto-discover if calendarPath is omitted.
//   - username: username for HTTP Basic Authentication.
//   - password: password or app token for HTTP Basic Authentication.
//   - refreshSeconds: interval in seconds between polling checks (default 300).
//   - lookBackDays: number of past days of events to include (default 1).
//   - lookAheadDays: number of upcoming days of events to query (default 30).
//   - maxEvents: maximum number of events retained in memory (default 10).
//   - includeAllDay: whether to include all-day calendar events (default true).
//   - timezone: IANA timezone identifier for formatting (default system local).
//   - maxBytes: maximum allowed response body size per request (default 8 MiB).
type CalDAVCalendarEventsDatasource struct {
	calendarEventsPollingDatasource
	client       *caldav.Client
	calendarPath string
	calendarName string
	endpoint     string
	username     string
	password     string
	maxBytes     int64
}

// NewCalDAVCalendarEventsDatasource constructs an uninitialized CalDAVCalendarEventsDatasource.
func NewCalDAVCalendarEventsDatasource() *CalDAVCalendarEventsDatasource {
	return &CalDAVCalendarEventsDatasource{
		calendarEventsPollingDatasource: newCalendarEventsPollingDatasource(),
		maxBytes:                        8 << 20,
	}
}

// GetId returns the unique datasource identifier ("benwiebe/udb-plugin-temporal/caldav-calendar-events").
func (d *CalDAVCalendarEventsDatasource) GetId() string {
	return "benwiebe/udb-plugin-temporal/caldav-calendar-events"
}

// GetName returns the human-readable display name ("CalDAV Calendar Events").
func (d *CalDAVCalendarEventsDatasource) GetName() string {
	return "CalDAV Calendar Events"
}

// GetType returns the datasource type string (CalendarEventsType).
func (d *CalDAVCalendarEventsDatasource) GetType() string {
	return CalendarEventsType
}

// Init parses configuration, validates endpoint URLs and credentials, and prepares polling parameters.
func (d *CalDAVCalendarEventsDatasource) Init(_ context.Context, cfg json.RawMessage) error {
	var parsed struct {
		Endpoint     string `json:"endpoint"`
		CalendarPath string `json:"calendarPath"`
		CalendarName string `json:"calendarName"`
		Username     string `json:"username"`
		Password     string `json:"password"`
		MaxBytes     *int64 `json:"maxBytes"`
		calendarEventsPollingConfig
	}
	if len(cfg) > 0 {
		if err := json.Unmarshal(cfg, &parsed); err != nil {
			return err
		}
	}

	if parsed.Endpoint == "" {
		return fmt.Errorf("caldav-calendar-events: endpoint is required")
	}
	u, err := url.Parse(parsed.Endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("caldav-calendar-events: endpoint must be an HTTP(S) URL")
	}
	if parsed.CalendarPath == "" && parsed.CalendarName == "" {
		return fmt.Errorf("caldav-calendar-events: calendarPath or calendarName is required")
	}

	if parsed.MaxBytes != nil {
		if *parsed.MaxBytes <= 0 || *parsed.MaxBytes == math.MaxInt64 {
			return fmt.Errorf("caldav-calendar-events: maxBytes must be between 1 and %d", math.MaxInt64-1)
		}
		d.maxBytes = *parsed.MaxBytes
	}

	if err := d.initCommon(parsed.calendarEventsPollingConfig); err != nil {
		return err
	}

	d.endpoint = parsed.Endpoint
	d.calendarPath = parsed.CalendarPath
	d.calendarName = parsed.CalendarName
	d.username = parsed.Username
	d.password = parsed.Password
	d.source = parsed.Endpoint
	d.fetcher = d.fetchEvents
	return nil
}

func (d *CalDAVCalendarEventsDatasource) Start(ctx context.Context) error {
	httpClient := webdav.HTTPClient(&boundedCalDAVClient{client: &http.Client{Timeout: 15 * time.Second}, maxBytes: d.maxBytes})
	if d.username != "" || d.password != "" {
		httpClient = webdav.HTTPClientWithBasicAuth(httpClient, d.username, d.password)
	}

	client, err := caldav.NewClient(httpClient, d.endpoint)
	if err != nil {
		return fmt.Errorf("caldav-calendar-events: could not create client")
	}
	d.client = client

	return d.calendarEventsPollingDatasource.Start(ctx)
}

func (d *CalDAVCalendarEventsDatasource) fetchEvents(ctx context.Context) ([]CalendarEvent, error) {
	if d.client == nil {
		return nil, fmt.Errorf("caldav-calendar-events: client is not initialized")
	}
	if d.calendarPath == "" {
		path, err := d.resolveCalendarPath(ctx)
		if err != nil {
			return nil, err
		}
		d.calendarPath = path
	}
	d.source = d.calendarPath

	start, end := d.queryWindow()
	// go-webdav formats these values with a literal Z; convert before encoding.
	start, end = start.UTC(), end.UTC()
	query := &caldav.CalendarQuery{
		CompRequest: caldav.CalendarCompRequest{
			Name:     "VCALENDAR",
			AllProps: true,
			AllComps: false,
			Expand:   &caldav.CalendarExpandRequest{Start: start, End: end},
			Comps: []caldav.CalendarCompRequest{
				{
					Name:     "VEVENT",
					AllProps: true,
					AllComps: true,
				},
			},
		},
		CompFilter: caldav.CompFilter{
			Name: "VCALENDAR",
			Comps: []caldav.CompFilter{
				{
					Name:  "VEVENT",
					Start: start,
					End:   end,
				},
			},
		},
	}

	objects, err := d.client.QueryCalendar(ctx, d.calendarPath, query)
	if err != nil {
		return nil, fmt.Errorf("caldav-calendar-events: calendar query failed")
	}

	events := make([]CalendarEvent, 0, len(objects))
	for _, object := range objects {
		if object.Data == nil {
			continue
		}
		converted, err := convertICalCalendar(object.Data, d.location, start, end)
		if err != nil {
			return nil, err
		}
		if len(events)+len(converted) > maxCalendarOccurrences {
			return nil, fmt.Errorf("caldav-calendar-events: calendar exceeds %d events in the query window", maxCalendarOccurrences)
		}
		events = append(events, converted...)
	}
	return events, nil
}

func (d *CalDAVCalendarEventsDatasource) resolveCalendarPath(ctx context.Context) (string, error) {
	principal, err := d.client.FindCurrentUserPrincipal(ctx)
	if err != nil {
		return "", fmt.Errorf("caldav-calendar-events: could not find current user principal")
	}
	homeSet, err := d.client.FindCalendarHomeSet(ctx, principal)
	if err != nil {
		return "", fmt.Errorf("caldav-calendar-events: could not find calendar home set")
	}
	calendars, err := d.client.FindCalendars(ctx, homeSet)
	if err != nil {
		return "", fmt.Errorf("caldav-calendar-events: could not list calendars")
	}

	for _, calendar := range calendars {
		if d.calendarName != "" && calendar.Name == d.calendarName && supportsEventComponent(calendar.SupportedComponentSet) {
			return calendar.Path, nil
		}
	}
	if d.calendarName != "" {
		return "", fmt.Errorf("caldav-calendar-events: named calendar not found or does not support events")
	}
	for _, calendar := range calendars {
		if supportsEventComponent(calendar.SupportedComponentSet) {
			return calendar.Path, nil
		}
	}
	return "", fmt.Errorf("caldav-calendar-events: no matching calendar found")
}

func supportsEventComponent(components []string) bool {
	if len(components) == 0 {
		return true
	}
	for _, component := range components {
		if strings.EqualFold(component, "VEVENT") {
			return true
		}
	}
	return false
}

// boundedCalDAVClient limits decompressed response bodies for both discovery
// and calendar queries, before the WebDAV client parses them.
type boundedCalDAVClient struct {
	client   *http.Client
	maxBytes int64
}

func (c *boundedCalDAVClient) Do(req *http.Request) (*http.Response, error) {
	response, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	originalBody := response.Body
	defer originalBody.Close()
	if response.ContentLength > c.maxBytes {
		return nil, calendarBodyTooLarge(c.maxBytes)
	}
	body, err := readLimited(response.Body, c.maxBytes)
	if err != nil {
		return nil, err
	}
	response.Body = io.NopCloser(bytes.NewReader(body))
	return response, nil
}
