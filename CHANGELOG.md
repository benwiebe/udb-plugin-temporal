# Changelog

## v1.2.1

- Use the shared horizontal scrolling helper from udb-plugin-library v0.10.0 for upcoming events.

## v1.2.0

- Add optional horizontal scrolling and configurable speed for overflowing upcoming-event text.

## v1.1.0

- Adopt the dynamic board `RenderContext` interface from udb-plugin-library v0.9.0.

## v1.0.0

- Add configurable font styles, integer scales, full-screen layouts, and independently styled secondary lines, including shared bold text faces and outlined digits.
- Add the Upcoming events board, with next-event and list layouts, all-day and ongoing labels, wrapped titles, optional locations, and unavailable/stale states.
- Preserve the parsed ICS calendar across unchanged responses so moving query windows and event limits replenish correctly.
- Handle cancelled events, single-occurrence replacements, RDATE-only recurrence, and comma-separated recurrence/exclusion dates; preserve all-day calendar durations across DST.
- Commit HTTP/file cache validators after decoding succeeds, retain last good data during outages, and retry initial failures.
- Correct CalDAV expansion placement and UTC query timestamps; require named calendars to match.
- Use plugin-library v0.8.0 for standalone bitmap-font builds.
- Apply countdown labelScale, fit wrapped labels, refresh at expiry, size date text for longer dates, and update at local midnight.
- Add config examples, rendered screenshots, a full configuration reference, regression tests, and standalone CI checks.
