# UDB Temporal

Time, date, countdown, and calendar boards and datasources for [UDB (Universal Display Board)](https://github.com/benwiebe/udb-core), a modular runtime for Raspberry Pi LED matrix displays.

Boards render with crisp bitmap pixel fonts and optional bold text faces, supporting both hardware LED panels and UDB's built-in HTTP virtual display preview.

Calendar datasources poll no more often than every 30 minutes during scheduled display sleep, then refresh when normal activity resumes. Current-time datasources do not poll.

## Features

- **Digital Clock**: Configurable 12/24-hour time layouts, timezone selection, blinking colons, custom colours, and pixel font styles.
- **World Clock**: City and fixed-offset clocks in aligned rows, with automatic vertical scrolling for longer lists.
- **Date Display**: Formatted dates with optional uppercase rendering, custom colours, and midnight rollover transitions.
- **Stacked Clock & Date**: Compact two-line display with independent font sizing, per-line colours, and custom line gaps.
- **Countdown Timer**: Target date countdown with auto-wrapping labels, optional seconds, customizable expiration text, and sub-second expiry updates.
- **Upcoming Events**: Calendar display with single-event or multi-line list layouts, optional horizontal text scrolling, relative date tags ("Today", "Tomorrow"), all-day event support, and outage resilience.
- **Flexible Calendar Providers**: iCalendar (.ics files or HTTP/webcal URLs with ETag/Last-Modified caching) and CalDAV with auto-discovery and server-side recurrence expansion.

## Boards and Datasources

| Board ID | Purpose | Compatible Datasources |
|---|---|---|
| `digital-clock` | Clock with configurable layout, timezone, and colon blinking | `current-time` |
| `world-clock` | Current times for configurable cities and UTC offsets | `current-time` |
| `date` | Current date display | `current-time` |
| `clock-date` | Stacked two-line clock and date | `current-time` |
| `countdown` | Time remaining until target timestamp with optional label | `current-time` |
| `upcoming-events` | Next calendar event or multi-event list | `ical-calendar-events`, `caldav-calendar-events` |

| Datasource ID | Type | Description |
|---|---|---|
| `current-time` | Instantaneous | Provides system/local timestamps synchronously on render. |
| `ical-calendar-events` | Polling / Cache | Fetches local `.ics` files or remote HTTP(S)/webcal iCalendar feeds. |
| `caldav-calendar-events` | Polling / Cache | Connects to remote CalDAV servers with calendar discovery and expansion. |

Calendar feeds support Windows timezone names using their primary IANA
locations. Hourly and coarser recurrence rules are expanded within bounded
scan and occurrence limits. If a rule exceeds those limits, the refresh
reports an error and keeps the last usable snapshot. Each snapshot is
limited to 8192 occurrences in its query window. CalDAV requests limit
responses to 8 MiB by default. Set datasource `maxBytes` to adjust that limit.

## Using with UDB

Release `v2.0.0-rc.1` targets UDB Core `v1.0.0-rc.1` and
`udb-plugin-library v1.0.0-rc.1`. Use these versions together when testing
the prerelease. Go builds import `github.com/benwiebe/udb-plugin-temporal/v2`.
Keep `udb-plugin-temporal` as the plugin ID in UDB configuration.

UDB plugins are compiled directly into the binary. Every temporal board and datasource references the plugin identifier `udb-plugin-temporal`.

### 1. Include the Plugin in UDB

Add a blank import to `plugin_imports.go` in your UDB build:

```go
import _ "github.com/benwiebe/udb-plugin-temporal/v2"
```

Or build UDB using the `PLUGINS` build argument:

```sh
temporal_version=$(GOWORK=off go list -m -f '{{.Version}}' github.com/benwiebe/udb-plugin-temporal/v2)
make build PLUGINS="github.com/benwiebe/udb-plugin-temporal/v2@$temporal_version"
```

### 2. Configure Datasources and Boards

Declare datasource instances in the `datasources` section of your UDB `config.json`, then reference them in your `boards` entries:

```json
{
  "display": { "type": "http", "width": 64, "height": 32, "scale": 8 },
  "datasources": [
    {
      "id": "clock",
      "plugin": "udb-plugin-temporal",
      "datasourceId": "current-time"
    },
    {
      "id": "calendar",
      "plugin": "udb-plugin-temporal",
      "datasourceId": "ical-calendar-events",
      "config": {
        "url": "https://example.com/calendar.ics",
        "timezone": "America/Toronto",
        "refreshSeconds": 300,
        "maxEvents": 10
      }
    }
  ],
  "boards": [
    {
      "plugin": "udb-plugin-temporal",
      "boardId": "digital-clock",
      "datasource": "clock",
      "durationSeconds": 8,
      "config": { "timezone": "America/Toronto", "colour": "#64B4FF" }
    },
    {
      "plugin": "udb-plugin-temporal",
      "boardId": "world-clock",
      "datasource": "clock",
      "durationSeconds": 20,
      "config": { "timezones": ["America/New_York", "Europe/London", "Asia/Tokyo", { "label": "India", "offset": "+05:30" }] }
    },
    {
      "plugin": "udb-plugin-temporal",
      "boardId": "upcoming-events",
      "datasource": "calendar",
      "durationSeconds": 8,
      "config": { "timezone": "America/Toronto", "padding": 2 }
    }
  ]
}
```

For complete configuration options, default values, and recurrence details, see the [Configuration Reference](docs/CONFIGURATION.md).

## Quickstart / Local Demo

To preview the plugin locally without LED hardware:

1. Clone `udb-core`, `udb-plugin-library`, and `udb-plugin-temporal` side by side.
2. In `udb-core`, initialize the workspace: `go work init . ../udb-plugin-library ../udb-plugin-temporal`.
3. In `udb-core/cmd/udb-core/plugin_imports.go`, ensure `import _ "github.com/benwiebe/udb-plugin-temporal/v2"` is present.
4. Build UDB: `cd ../udb-core && make build`.
5. Run UDB from `udb-plugin-temporal`:
   ```sh
   cd ../udb-plugin-temporal
   ../udb-core/udb -config examples/config.json
   ```
6. Open <http://localhost:8080> in your browser to view the rotating demo boards.

Example configurations are available in `examples/`:
- [`examples/config.json`](examples/config.json): All 6 boards rotating with a local sample `.ics` file.
- [`examples/ical-http.json`](examples/ical-http.json): Remote iCalendar / webcal HTTP feed.
- [`examples/caldav.json`](examples/caldav.json): CalDAV integration with an event list on a 128×64 display.

## Rendered Examples

Scaled pixel-accurate renderings generated from the plugin's actual rendering pipeline:

| Digital Clock | Date |
|---|---|
| ![Digital clock](docs/screenshots/digital-clock.png) | ![Date](docs/screenshots/date.png) |

| World Clock |
|---|
| ![World clock](docs/screenshots/world-clock.png) |

| Clock and Date | Countdown |
|---|---|
| ![Clock and date](docs/screenshots/clock-date.png) | ![Countdown](docs/screenshots/countdown.png) |

| Next Event (64×32) | Event List (128×64) |
|---|---|
| ![Next event](docs/screenshots/upcoming-events.png) | ![Event list](docs/screenshots/upcoming-events-list.png) |

## Development & Contributing

We welcome contributions! Please see [CONTRIBUTING.md](docs/CONTRIBUTING.md) for architecture details, testing guidelines, and submission instructions.

### Common Development Commands

```sh
make check       # Run build, unit tests, and go vet
make race        # Run tests with Go race detector
make tidy        # Clean up and verify go.mod
make screenshots # Regenerate preview screenshots in docs/screenshots/
```

To run checks against published modules rather than local workspace directories:

```sh
GOWORK=off make check
GOWORK=off make race
```

## License

GPL-3.0; see [LICENSE](LICENSE).
