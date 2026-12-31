// Package boards contains unit and visual regression tests for digital-clock, date,
// clock-date, countdown, and upcoming-events boards.
package boards

import udbctx "context"

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/benwiebe/udb-plugin-library/fonts"
	"github.com/benwiebe/udb-plugin-library/types"
	"github.com/benwiebe/udb-plugin-temporal/v2/datasources"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

type testDatasource struct {
	data any
	kind string
}

func (d *testDatasource) GetId() string                               { return "test" }
func (d *testDatasource) GetName() string                             { return "Test" }
func (d *testDatasource) GetType() string                             { return d.kind }
func (d *testDatasource) Init(context.Context, json.RawMessage) error { return nil }
func (d *testDatasource) GetData() any                                { return d.data }
func (d *testDatasource) Start(context.Context) error                 { return nil }
func (d *testDatasource) DataChanged() <-chan struct{}                { return nil }

func TestUpcomingEventsTimeTransitionsAndProviderIndependence(t *testing.T) {
	now := time.Date(2030, 1, 1, 8, 0, 0, 0, time.UTC)
	ds := &testDatasource{kind: datasources.CalendarEventsType, data: datasources.CalendarEventsData{
		LastUpdated: now,
		Events:      []datasources.CalendarEvent{{ID: "meeting", Title: "Planning", Start: now.Add(time.Hour), End: now.Add(2 * time.Hour)}},
	}}
	b := NewUpcomingEventsBoard()
	if err := b.Init(udbctx.Background(), json.RawMessage(`{"timezone":"UTC"}`), ds, types.BoardDimensions{Width: 64, Height: 32}); err != nil {
		t.Fatal(err)
	}
	if lines := b.lines(now); lines[0].text != "Today 09:00" || lines[1].text != "Planning" {
		t.Fatalf("future event: %+v", lines)
	}
	now = now.Add(time.Hour)
	if lines := b.lines(now); lines[0].text != "Now - 10:00" {
		t.Fatalf("ongoing event: %+v", lines)
	}
	now = now.Add(time.Hour)
	if lines := b.lines(now); len(lines) != 1 || lines[0].text != "No events" {
		t.Fatalf("ended event should disappear without a poll: %+v", lines)
	}
	if frame := udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{Now: now})); frame.Duration != time.Second || frame.Img.Bounds() != image.Rect(0, 0, 64, 32) {
		t.Fatalf("bad frame: %+v", frame)
	}
}

func TestUpcomingEventsDistinguishesUnavailableEmptyAndStale(t *testing.T) {
	now := time.Now()
	ds := &testDatasource{kind: datasources.CalendarEventsType, data: datasources.CalendarEventsData{LastError: "offline"}}
	b := NewUpcomingEventsBoard()
	if err := b.Init(udbctx.Background(), nil, ds, types.BoardDimensions{Width: 128, Height: 64}); err != nil {
		t.Fatal(err)
	}
	if lines := b.lines(now); lines[1].text != "unavailable" {
		t.Fatalf("outage: %+v", lines)
	}
	ds.data = datasources.CalendarEventsData{LastUpdated: now}
	if lines := b.lines(now); lines[0].text != "No events" {
		t.Fatalf("empty: %+v", lines)
	}
	ds.data = datasources.CalendarEventsData{LastUpdated: now, LastError: "offline", Events: []datasources.CalendarEvent{{Title: "Last good event", Start: now.Add(time.Hour), End: now.Add(2 * time.Hour)}}}
	if lines := b.lines(now); !strings.HasPrefix(lines[0].text, "STALE") {
		t.Fatalf("stale: %+v", lines)
	}
}

func TestUpcomingEventsWrapsTitlesAndFitsList(t *testing.T) {
	now := time.Now()
	ds := &testDatasource{kind: datasources.CalendarEventsType, data: datasources.CalendarEventsData{LastUpdated: now, Events: []datasources.CalendarEvent{
		{Title: strings.Repeat("Very long event title ", 20), Start: now.Add(time.Hour), End: now.Add(2 * time.Hour)},
		{Title: "Second event", Start: now.Add(3 * time.Hour), End: now.Add(4 * time.Hour)},
	}}}
	for _, dims := range []types.BoardDimensions{{Width: 64, Height: 32}, {Width: 128, Height: 64}} {
		b := NewUpcomingEventsBoard()
		if err := b.Init(udbctx.Background(), json.RawMessage(`{"maxEvents":2,"padding":2}`), ds, dims); err != nil {
			t.Fatal(err)
		}
		lines := b.lines(now)
		capacity := (b.inner.Dy() + 1) / (b.face.Metrics().Height.Ceil() + 1)
		if len(lines) > capacity {
			t.Fatalf("%+v: %d lines exceed capacity %d", dims, len(lines), capacity)
		}
		for _, line := range lines {
			if font.MeasureString(b.face, line.text).Ceil() > b.inner.Dx() {
				t.Fatalf("line overflows: %q", line.text)
			}
		}
		if !strings.Contains(lines[len(lines)-1].text, "event") && dims.Width == 128 {
			t.Fatalf("second event missing: %+v", lines)
		}
		assertPadding(t, udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{Now: time.Now()})).Img, 2, color.Black)
	}
}

func TestUpcomingEventsScrolling(t *testing.T) {
	now := time.Date(2030, 1, 1, 8, 0, 0, 0, time.UTC)
	title := "A long meeting title that should scroll to its end"
	location := "A very long location for this meeting"
	events := []datasources.CalendarEvent{
		{Title: title, Location: location, Start: now.Add(time.Hour), End: now.Add(2 * time.Hour)},
		{Title: "Second event", Start: now.Add(3 * time.Hour), End: now.Add(4 * time.Hour)},
	}
	ds := &testDatasource{kind: datasources.CalendarEventsType, data: datasources.CalendarEventsData{LastUpdated: now, Events: events}}
	b := NewUpcomingEventsBoard()
	if err := b.Init(udbctx.Background(), json.RawMessage(`{"timezone":"UTC","padding":2,"maxEvents":2,"showLocation":true,"scrollText":true,"scrollSpeed":10}`), ds, types.BoardDimensions{Width: 64, Height: 32}); err != nil {
		t.Fatal(err)
	}
	lines := b.lines(now)
	if len(lines) != 4 || lines[1].text != title || lines[3].text != "Second event" {
		t.Fatalf("scrolling should keep complete titles and leave room for both events: %+v", lines)
	}

	render := func(elapsed time.Duration) types.AnimationFrame {
		return udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{Now: now.Add(elapsed), Elapsed: elapsed}))
	}
	start := render(0)
	if start.Duration != 100*time.Millisecond {
		t.Fatalf("scroll frame duration = %v", start.Duration)
	}
	assertPadding(t, start.Img, 2, color.Black)
	if !reflect.DeepEqual(start.Img, render(500*time.Millisecond).Img) {
		t.Fatal("text moved during the initial pause")
	}
	moving := render(1500 * time.Millisecond)
	assertPadding(t, moving.Img, 2, color.Black)
	if reflect.DeepEqual(start.Img, moving.Img) {
		t.Fatal("overflowing title did not scroll")
	}
	overflow := font.MeasureString(b.face, title).Ceil() - b.inner.Dx()
	endAt := time.Second + time.Duration(overflow)*100*time.Millisecond
	end := render(endAt)
	if !reflect.DeepEqual(end.Img, render(endAt+500*time.Millisecond).Img) {
		t.Fatal("text did not pause at the end")
	}
	if !reflect.DeepEqual(start.Img, render(endAt+time.Second).Img) {
		t.Fatal("text did not return to the beginning")
	}
	if !reflect.DeepEqual(start.Img, render(0).Img) {
		t.Fatal("new board visit did not restart scrolling")
	}

	// A datasource update starts changed text at the beginning even mid-visit.
	render(3 * time.Second)
	events[0].Title = "An updated long meeting title for the calendar"
	ds.data = datasources.CalendarEventsData{LastUpdated: now, Events: events}
	updated := render(4 * time.Second)
	fresh := NewUpcomingEventsBoard()
	if err := fresh.Init(udbctx.Background(), json.RawMessage(`{"timezone":"UTC","padding":2,"maxEvents":2,"showLocation":true,"scrollText":true,"scrollSpeed":10}`), ds, types.BoardDimensions{Width: 64, Height: 32}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(updated.Img, udbRenderValue(fresh.Render(udbctx.Background(), types.RenderContext{Now: now.Add(4 * time.Second)})).Img) {
		t.Fatal("changed text did not start at the beginning")
	}
}

func TestUpcomingEventsScrollLocationAndStatus(t *testing.T) {
	now := time.Date(2030, 1, 1, 8, 0, 0, 0, time.UTC)
	ds := &testDatasource{kind: datasources.CalendarEventsType, data: datasources.CalendarEventsData{
		LastUpdated: now, Events: []datasources.CalendarEvent{{Title: "Meeting", Location: "A very long location for this meeting", Start: now.Add(24 * time.Hour), End: now.Add(25 * time.Hour)}},
	}}
	b := NewUpcomingEventsBoard()
	if err := b.Init(udbctx.Background(), json.RawMessage(`{"padding":2,"timezone":"UTC","showLocation":true,"scrollText":true}`), ds, types.BoardDimensions{Width: 64, Height: 32}); err != nil {
		t.Fatal(err)
	}
	lines := b.lines(now)
	if len(lines) != 3 || lines[0].text != "Tomorrow 08:00" || lines[2].text != "A very long location for this meeting" {
		t.Fatalf("date or location was shortened: %+v", lines)
	}
	first := udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{Now: now}))
	second := udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{Now: now.Add(2 * time.Second), Elapsed: 2 * time.Second}))
	if reflect.DeepEqual(first.Img, second.Img) {
		t.Fatal("long date and location did not scroll")
	}
	assertPadding(t, second.Img, 2, color.Black)

	ds.data = datasources.CalendarEventsData{LastUpdated: now}
	if err := b.Init(udbctx.Background(), json.RawMessage(`{"padding":2,"scrollText":true,"emptyText":"A very long empty calendar message"}`), ds, types.BoardDimensions{Width: 64, Height: 32}); err != nil {
		t.Fatal(err)
	}
	first = udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{Now: now}))
	second = udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{Now: now, Elapsed: 2 * time.Second}))
	if reflect.DeepEqual(first.Img, second.Img) {
		t.Fatal("long empty calendar message did not scroll")
	}
	ds.data = datasources.CalendarEventsData{LastUpdated: now}
	if err := b.Init(udbctx.Background(), json.RawMessage(`{"padding":2,"scrollText":true}`), ds, types.BoardDimensions{Width: 64, Height: 32}); err != nil {
		t.Fatal(err)
	}
	if frame := udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{Now: now})); frame.Duration != time.Second {
		t.Fatalf("fitting text should refresh once a second: %v", frame.Duration)
	}
}

func TestUpcomingEventsScrollSpeedValidation(t *testing.T) {
	ds := &testDatasource{kind: datasources.CalendarEventsType, data: datasources.CalendarEventsData{}}
	for _, cfg := range []string{`{"scrollSpeed":0}`, `{"scrollSpeed":-1}`, `{"scrollSpeed":61}`} {
		if err := NewUpcomingEventsBoard().Init(udbctx.Background(), json.RawMessage(cfg), ds, types.BoardDimensions{Width: 64, Height: 32}); err == nil {
			t.Fatalf("accepted invalid configuration %s", cfg)
		}
	}
}

func TestUpcomingAllDayAndTimezone(t *testing.T) {
	loc, _ := time.LoadLocation("America/Toronto")
	now := time.Date(2030, 1, 1, 23, 0, 0, 0, loc)
	ds := &testDatasource{kind: datasources.CalendarEventsType, data: datasources.CalendarEventsData{LastUpdated: now}}
	b := NewUpcomingEventsBoard()
	if err := b.Init(udbctx.Background(), json.RawMessage(`{"timezone":"America/Toronto"}`), ds, types.BoardDimensions{Width: 128, Height: 64}); err != nil {
		t.Fatal(err)
	}
	event := datasources.CalendarEvent{Start: time.Date(2030, 1, 2, 0, 0, 0, 0, loc), End: time.Date(2030, 1, 3, 0, 0, 0, 0, loc), AllDay: true}
	if got := b.eventWhen(event, now); got != "Tomorrow All day" {
		t.Fatal(got)
	}
	event.Start = event.Start.AddDate(0, 0, -2)
	if got := b.eventWhen(event, now); got != "Today All day" {
		t.Fatalf("ongoing multi-day event: %s", got)
	}
}

func TestBoardValidation(t *testing.T) {
	now := &testDatasource{kind: datasources.CurrentTimeType, data: time.Now()}
	calendar := &testDatasource{kind: datasources.CalendarEventsType, data: datasources.CalendarEventsData{}}
	for _, factory := range []func() types.Board{
		func() types.Board { return NewDigitalClockBoard() }, func() types.Board { return NewWorldClockBoard() }, func() types.Board { return NewDateBoard() },
		func() types.Board { return NewClockDateBoard() }, func() types.Board { return NewCountdownBoard() }, func() types.Board { return NewUpcomingEventsBoard() },
	} {
		b := factory()
		cfg := json.RawMessage(`{"target":"2030-01-01","padding":0}`)
		ds := types.Datasource(now)
		if b.GetDatasourceType() == datasources.CalendarEventsType {
			ds = calendar
		}
		if err := b.Init(udbctx.Background(), cfg, nil, types.BoardDimensions{Width: 64, Height: 32}); err == nil {
			t.Fatalf("%s accepts nil datasource", b.GetName())
		}
		if err := b.Init(udbctx.Background(), cfg, ds, types.BoardDimensions{}); err == nil {
			t.Fatalf("%s accepts invalid dimensions", b.GetName())
		}
		if err := b.Init(udbctx.Background(), json.RawMessage(`{"target":"2030-01-01","padding":100}`), ds, types.BoardDimensions{Width: 64, Height: 32}); err == nil {
			t.Fatalf("%s accepts padding that hides all text", b.GetName())
		}
	}
	wrong := &testDatasource{kind: datasources.CalendarEventsType, data: "wrong shape"}
	if err := NewUpcomingEventsBoard().Init(udbctx.Background(), nil, wrong, types.BoardDimensions{Width: 64, Height: 32}); err == nil {
		t.Fatal("accepted invalid calendar data shape")
	}
}

func TestCountdownLabelScaleAndLayout(t *testing.T) {
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	ds := &testDatasource{kind: datasources.CurrentTimeType, data: now}
	var heights []int
	for _, ratio := range []float64{0.35, 1.0} {
		b := NewCountdownBoard()
		cfg, _ := json.Marshal(map[string]any{"target": "2030-01-06T00:00:00Z", "label": "Birthday", "labelScale": ratio, "padding": 0})
		if err := b.Init(udbctx.Background(), cfg, ds, types.BoardDimensions{Width: 256, Height: 128}); err != nil {
			t.Fatal(err)
		}
		heights = append(heights, b.cachedLabelHeight)
		if b.cachedCombinedHeight > b.cachedInner.Dy() {
			t.Fatal("label overflows display")
		}
	}
	if heights[0] == heights[1] {
		t.Fatalf("labelScale had no effect: %v", heights)
	}
	b := NewCountdownBoard()
	if err := b.Init(udbctx.Background(), json.RawMessage(`{"target":"2030-01-06","label":"A very long label that must wrap and fit the panel","padding":2}`), ds, types.BoardDimensions{Width: 64, Height: 32}); err != nil {
		t.Fatal(err)
	}
	if b.cachedCombinedHeight > b.cachedInner.Dy() {
		t.Fatal("wrapped countdown overflows")
	}
	if b.cachedLabelHeight > b.cachedCountdownHeight {
		t.Fatal("default label should not be larger than the countdown")
	}
	assertPadding(t, udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{Now: time.Now()})).Img, 2, color.Black)
}

func TestCountdownRefreshesAtExpiryWithoutSeconds(t *testing.T) {
	now := time.Date(2030, 1, 1, 0, 0, 30, 0, time.UTC)
	ds := &testDatasource{kind: datasources.CurrentTimeType, data: now}
	b := NewCountdownBoard()
	if err := b.Init(udbctx.Background(), json.RawMessage(`{"target":"2030-01-01T00:00:45Z","showSeconds":false}`), ds, types.BoardDimensions{Width: 64, Height: 32}); err != nil {
		t.Fatal(err)
	}
	if frame := udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{Now: time.Now()})); frame.Duration != 15*time.Second {
		t.Fatalf("expiry would be delayed: %v", frame.Duration)
	}
	ds.data = now.Add(15 * time.Second)
	if got := formatCountdownText(b.target.Sub(ds.data.(time.Time)), false, "NOW"); got != "NOW" {
		t.Fatal(got)
	}
}

func TestDateFitsLongerDatesAndUpdatesAtMidnight(t *testing.T) {
	now := time.Date(2030, 9, 30, 23, 59, 59, 0, time.UTC)
	ds := &testDatasource{kind: datasources.CurrentTimeType, data: now}
	b := NewDateBoard()
	if err := b.Init(udbctx.Background(), json.RawMessage(`{"format":"Mon Jan 2","timezone":"UTC","padding":2}`), ds, types.BoardDimensions{Width: 64, Height: 32}); err != nil {
		t.Fatal(err)
	}
	if font.MeasureString(b.cachedFace, now.Format(b.format)).Ceil() > b.cachedInner.Dx() {
		t.Fatal("date font was sized for a shorter date")
	}
	if frame := udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{Now: time.Now()})); frame.Duration != time.Second {
		t.Fatalf("midnight refresh delayed: %v", frame.Duration)
	}
}

func TestDateFrameBeforeSkippedMidnight(t *testing.T) {
	now := time.Date(2024, 9, 8, 3, 59, 59, 0, time.UTC)
	ds := &testDatasource{kind: datasources.CurrentTimeType, data: now}
	board := NewDateBoard()
	cfg := json.RawMessage(`{"timezone":"America/Santiago"}`)
	if err := board.Init(t.Context(), cfg, ds, types.BoardDimensions{Width: 64, Height: 32}); err != nil {
		t.Fatal(err)
	}
	frame, err := board.Render(t.Context(), types.RenderContext{Now: now})
	if err != nil || frame.Duration <= 0 || frame.Duration > time.Second {
		t.Fatalf("frame before midnight transition: duration %s, err %v", frame.Duration, err)
	}
}

func assertPadding(t *testing.T, img image.Image, padding int, background color.Color) {
	t.Helper()
	bg := color.RGBAModel.Convert(background)
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if x < padding || y < padding || x >= bounds.Max.X-padding || y >= bounds.Max.Y-padding {
				if color.RGBAModel.Convert(img.At(x, y)) != bg {
					t.Fatalf("text escaped padding at %d,%d", x, y)
				}
			}
		}
	}
}

func TestTimeBoardsKeepLongFormatsInsidePadding(t *testing.T) {
	now := time.Date(2030, 9, 30, 15, 4, 6, 0, time.UTC)
	ds := &testDatasource{kind: datasources.CurrentTimeType, data: now}
	for _, b := range []types.DynamicBoard{NewDigitalClockBoard(), NewDateBoard(), NewClockDateBoard()} {
		cfg := json.RawMessage(`{"format":"Monday, January 2, 2006","timeFormat":"15:04:05 MST","dateFormat":"Monday, January 2","padding":2,"timezone":"UTC"}`)
		if err := b.Init(udbctx.Background(), cfg, ds, types.BoardDimensions{Width: 64, Height: 32}); err != nil {
			t.Fatal(err)
		}
		assertPadding(t, udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{Now: time.Now()})).Img, 2, color.Black)
	}
}

func TestAllDayDateDoesNotShiftWithDisplayTimezone(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	ds := &testDatasource{kind: datasources.CalendarEventsType, data: datasources.CalendarEventsData{LastUpdated: now}}
	b := NewUpcomingEventsBoard()
	if err := b.Init(udbctx.Background(), json.RawMessage(`{"timezone":"America/Toronto"}`), ds, types.BoardDimensions{Width: 128, Height: 64}); err != nil {
		t.Fatal(err)
	}
	event := datasources.CalendarEvent{AllDay: true, Start: time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC), End: time.Date(2030, 1, 3, 0, 0, 0, 0, time.UTC)}
	if got := b.eventWhen(event, now); got != "Tomorrow All day" {
		t.Fatalf("all-day date shifted: %s", got)
	}
}

func TestConfigurableFontsAndFullScreenClock(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 34, 10, 0, time.UTC)
	ds := &testDatasource{kind: datasources.CurrentTimeType, data: now}
	b := NewDigitalClockBoard()
	if err := b.Init(udbctx.Background(), json.RawMessage(`{"format":"15:04","fontStyle":"outlined","fontScale":2,"fillScreen":true}`), ds, types.BoardDimensions{Width: 64, Height: 32}); err != nil {
		t.Fatal(err)
	}
	if b.cachedInner != image.Rect(0, 0, 64, 32) {
		t.Fatalf("fillScreen did not remove padding: %v", b.cachedInner)
	}
	if got := b.cachedFace.Metrics().Height.Ceil(); got != 14 {
		t.Fatalf("outlined font scale = %d pixels high, want 14", got)
	}
	first := udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{Now: time.Now()}))
	second := udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{Now: time.Now()}))
	if first.Duration != 500*time.Millisecond || !reflect.DeepEqual(first.Img, second.Img) {
		t.Fatal("outlined clock is not stable while the colon is visible")
	}
	ds.data = now.Add(time.Second)
	if reflect.DeepEqual(first.Img, udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{Now: time.Now()})).Img) {
		t.Fatal("blinking colon did not change the rendered clock")
	}

	face, err := configuredTextFace("N", 64, 32, fontOptions{style: fonts.PixelFontDotMatrix, styleSet: true, scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer face.Close()
	_, mask, _, _, ok := face.Glyph(fixed.P(0, 7), 'N')
	if !ok || mask.Bounds().Dx() != 5 || mask.Bounds().Dy() != 7 {
		t.Fatalf("dot-matrix N is not a 5x7 glyph: %v", mask.Bounds())
	}
	auto := NewDigitalClockBoard()
	if err := auto.Init(udbctx.Background(), json.RawMessage(`{"fontStyle":"dotMatrix","fillScreen":true}`), ds, types.BoardDimensions{Width: 64, Height: 32}); err != nil {
		t.Fatal(err)
	}
	if auto.cachedFace.Metrics().Height.Ceil() <= 7 {
		t.Fatal("automatic font size did not grow to use the available screen")
	}
}

func TestBoldFullTextPixelFonts(t *testing.T) {
	for _, test := range []struct {
		name  string
		style fonts.PixelFontStyle
	}{
		{name: "Silkscreen Bold", style: fonts.PixelFontSilkscreenBold},
		{name: "Pixelify Sans Bold", style: fonts.PixelFontPixelifySansBold},
	} {
		t.Run(test.name, func(t *testing.T) {
			options := fontOptions{style: test.style, styleSet: true}
			face, err := configuredTextFace("Nn8:04", 128, 64, options)
			if err != nil {
				t.Fatal(err)
			}
			defer face.Close()
			if face.Metrics().Height.Ceil() > 64 || font.MeasureString(face, "Nn8:04").Ceil() > 128 {
				t.Fatalf("automatic fit produced metrics %+v", face.Metrics())
			}
			for _, r := range []rune{'N', 'n', '8', ':'} {
				bounds, mask, _, _, ok := face.Glyph(fixed.P(0, face.Metrics().Ascent.Ceil()), r)
				if !ok || bounds.Empty() || mask == nil {
					t.Fatalf("glyph %q is missing: bounds=%v", r, bounds)
				}
			}
		})
	}
}

func TestBoldFontsOnStackedAndEventBoards(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 34, 10, 0, time.UTC)
	ds := &testDatasource{kind: datasources.CurrentTimeType, data: now}
	stacked := NewClockDateBoard()
	if err := stacked.Init(udbctx.Background(), json.RawMessage(`{"fontStyle":"silkscreenBold","fontScale":1,"dateFontStyle":"pixelifySansBold","dateFontScale":1,"fillScreen":true}`), ds, types.BoardDimensions{Width: 128, Height: 64}); err != nil {
		t.Fatal(err)
	}
	if stacked.cachedCombinedHeight > stacked.cachedInner.Dy() {
		t.Fatalf("stacked bold faces overflow the display: %d > %d", stacked.cachedCombinedHeight, stacked.cachedInner.Dy())
	}
	if udbRenderValue(stacked.Render(udbctx.Background(), types.RenderContext{Now: time.Now()})).Img.Bounds().Dx() != 128 {
		t.Fatal("stacked bold faces did not render")
	}

	calendar := &testDatasource{kind: datasources.CalendarEventsType, data: datasources.CalendarEventsData{LastUpdated: now}}
	events := NewUpcomingEventsBoard()
	if err := events.Init(udbctx.Background(), json.RawMessage(`{"fontStyle":"pixelifySansBold","fontScale":1,"fillScreen":true}`), calendar, types.BoardDimensions{Width: 128, Height: 64}); err != nil {
		t.Fatal(err)
	}
	if got := udbRenderValue(events.Render(udbctx.Background(), types.RenderContext{Now: time.Now()})).Img.Bounds(); got != image.Rect(0, 0, 128, 64) {
		t.Fatalf("event board rendered bounds %v", got)
	}
	if err := NewDigitalClockBoard().Init(udbctx.Background(), json.RawMessage(`{"fontStyle":"pixelifySansBold","fontScale":4,"fillScreen":true}`), ds, types.BoardDimensions{Width: 64, Height: 32}); err == nil {
		t.Fatal("accepted an explicit bold face scale that exceeds the display height")
	}
}

func TestStackedFontOverridesAndScaleValidation(t *testing.T) {
	ds := &testDatasource{kind: datasources.CurrentTimeType, data: time.Date(2030, 1, 1, 12, 34, 10, 0, time.UTC)}
	b := NewClockDateBoard()
	if err := b.Init(udbctx.Background(), json.RawMessage(`{"fontStyle":"outlined","fontScale":2,"dateFontStyle":"dotMatrix","dateFontScale":1,"padding":0}`), ds, types.BoardDimensions{Width: 128, Height: 64}); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.cachedTimeFace.(*outlinedFace); !ok {
		t.Fatalf("time line has face type %T, want outlined", b.cachedTimeFace)
	}
	if b.cachedTimeHeight != 14 || b.cachedDateHeight != 7 || b.cachedCombinedHeight > b.cachedInner.Dy() {
		t.Fatalf("unexpected stacked font dimensions: time=%d date=%d total=%d", b.cachedTimeHeight, b.cachedDateHeight, b.cachedCombinedHeight)
	}
	if err := NewDigitalClockBoard().Init(udbctx.Background(), json.RawMessage(`{"fontScale":5,"fillScreen":true}`), ds, types.BoardDimensions{Width: 64, Height: 32}); err == nil {
		t.Fatal("accepted a font scale that exceeds the display height")
	}
	if err := NewDateBoard().Init(udbctx.Background(), json.RawMessage(`{"fontStyle":"not-a-font"}`), ds, types.BoardDimensions{Width: 64, Height: 32}); err == nil {
		t.Fatal("accepted an unknown font style")
	}
}

func TestUpcomingEventsExplicitFontCapacity(t *testing.T) {
	ds := &testDatasource{kind: datasources.CalendarEventsType, data: datasources.CalendarEventsData{LastUpdated: time.Now()}}
	b := NewUpcomingEventsBoard()
	if err := b.Init(udbctx.Background(), json.RawMessage(`{"fontStyle":"dotMatrix","fontScale":3,"fillScreen":true}`), ds, types.BoardDimensions{Width: 128, Height: 64}); err != nil {
		t.Fatal(err)
	}
	if (b.inner.Dy()+1)/(b.face.Metrics().Height.Ceil()+1) < 2 {
		t.Fatal("event font leaves no room for an event and title")
	}
	if err := NewUpcomingEventsBoard().Init(udbctx.Background(), json.RawMessage(`{"fontStyle":"dotMatrix","fontScale":5,"fillScreen":true}`), ds, types.BoardDimensions{Width: 128, Height: 64}); err == nil {
		t.Fatal("accepted event font without capacity for an event and title")
	}
}

func TestCountdownFontOverrides(t *testing.T) {
	ds := &testDatasource{kind: datasources.CurrentTimeType, data: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)}
	b := NewCountdownBoard()
	if err := b.Init(udbctx.Background(), json.RawMessage(`{"target":"2030-01-06T00:00:00Z","label":"Birthday","fontStyle":"outlined","fontScale":2,"labelFontStyle":"dotMatrix","labelFontScale":1,"padding":0}`), ds, types.BoardDimensions{Width: 128, Height: 64}); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.cachedCountdownFace.(*outlinedFace); !ok {
		t.Fatalf("countdown has face type %T, want outlined", b.cachedCountdownFace)
	}
	if b.cachedCountdownHeight != 14 || b.cachedLabelHeight != 7 || b.cachedCombinedHeight > b.cachedInner.Dy() {
		t.Fatalf("unexpected countdown font dimensions: countdown=%d label=%d total=%d", b.cachedCountdownHeight, b.cachedLabelHeight, b.cachedCombinedHeight)
	}
}

func TestCountdownAutomaticRows(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	ds := &testDatasource{kind: datasources.CurrentTimeType, data: now}
	dims := types.BoardDimensions{Width: 64, Height: 32}
	cfg := `{"fillScreen":true,"target":"2027-05-22","label":"Wedding","colour":"#32a852","labelColour":"#0000FF","expiredText":"TODAY"}`
	b := NewCountdownBoard()
	if err := b.Init(udbctx.Background(), json.RawMessage(cfg), ds, dims); err != nil {
		t.Fatal(err)
	}
	if !b.cachedSplit || b.cachedCountdownHeight <= 7 || b.cachedCombinedHeight > 32 {
		t.Fatalf("split=%v height=%d total=%d", b.cachedSplit, b.cachedCountdownHeight, b.cachedCombinedHeight)
	}
	udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{}))
	single := NewCountdownBoard()
	cfg = strings.TrimSuffix(cfg, "}") + `,"countdownLayout":"singleLine"}`
	if err := single.Init(udbctx.Background(), json.RawMessage(cfg), ds, dims); err != nil {
		t.Fatal(err)
	}
	if single.cachedSplit {
		t.Fatal("singleLine split the countdown")
	}
	ds.data = b.target.Add(-time.Hour)
	udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{}))
	if b.cachedSplit || b.cachedHasDays {
		t.Fatal("layout did not update on the final day")
	}
	ds.data = b.target
	udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{}))
}

func TestCountdownFinalDaySizing(t *testing.T) {
	for _, seconds := range []bool{false, true} {
		for _, label := range []string{"", "Wedding"} {
			t.Run(fmt.Sprintf("seconds=%t/label=%q", seconds, label), func(t *testing.T) {
				target := time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC)
				ds := &testDatasource{kind: datasources.CurrentTimeType, data: target.Add(-25 * time.Hour)}
				cfg, _ := json.Marshal(map[string]any{"target": target.Format(time.RFC3339), "label": label, "showSeconds": seconds, "fillScreen": true})
				b := NewCountdownBoard()
				if err := b.Init(udbctx.Background(), cfg, ds, types.BoardDimensions{Width: 64, Height: 32}); err != nil {
					t.Fatal(err)
				}
				ds.data = target.Add(-23*time.Hour - 59*time.Minute)
				udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{}))
				fresh := NewCountdownBoard()
				if err := fresh.Init(udbctx.Background(), cfg, ds, types.BoardDimensions{Width: 64, Height: 32}); err != nil {
					t.Fatal(err)
				}
				if b.cachedHasDays || b.cachedSplit || b.cachedCountdownHeight != fresh.cachedCountdownHeight {
					t.Fatalf("final-day layout differs from fresh board: days=%v split=%v height=%d fresh=%d", b.cachedHasDays, b.cachedSplit, b.cachedCountdownHeight, fresh.cachedCountdownHeight)
				}
				if b.cachedCountdownHeight <= 5 {
					t.Fatalf("final-day text is too small: height=%d", b.cachedCountdownHeight)
				}
				sample := maxCountdownSample("", false, seconds, "NOW")
				if font.MeasureString(b.cachedCountdownFace, sample).Ceil() > b.cachedInner.Dx() {
					t.Fatalf("final-day sample %q does not fit", sample)
				}
			})
		}
	}
}

func TestCountdownLabelPosition(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	ds := &testDatasource{kind: datasources.CurrentTimeType, data: now}
	for _, tc := range []struct {
		config string
		top    bool
	}{
		{`{"target":"2027-05-22","label":"Wedding","fillScreen":true,"colour":"#00ff00","labelColour":"#0000ff"}`, true},
		{`{"target":"2027-05-22","label":"Wedding","fillScreen":true,"colour":"#00ff00","labelColour":"#0000ff","labelPosition":"bottom"}`, false},
	} {
		b := NewCountdownBoard()
		if err := b.Init(udbctx.Background(), json.RawMessage(tc.config), ds, types.BoardDimensions{Width: 64, Height: 32}); err != nil {
			t.Fatal(err)
		}
		img := udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{})).Img
		greenY, blueY := 32, 32
		for y := 0; y < 32; y++ {
			for x := 0; x < 64; x++ {
				r, g, blue, _ := img.At(x, y).RGBA()
				if r == 0 && g > 0 && blue == 0 && y < greenY {
					greenY = y
				}
				if r == 0 && g == 0 && blue > 0 && y < blueY {
					blueY = y
				}
			}
		}
		if greenY == 32 || blueY == 32 || (blueY < greenY) != tc.top {
			t.Fatalf("top=%v green y=%d blue y=%d", tc.top, greenY, blueY)
		}
	}
	if err := NewCountdownBoard().Init(udbctx.Background(), json.RawMessage(`{"target":"2027-05-22","labelPosition":"middle"}`), ds, types.BoardDimensions{Width: 64, Height: 32}); err == nil {
		t.Fatal("accepted invalid labelPosition")
	}
}

func TestCountdownIcons(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	ds := &testDatasource{kind: datasources.CurrentTimeType, data: now}
	dims := types.BoardDimensions{Width: 64, Height: 32}
	for _, tc := range []struct {
		name, extra string
		left        bool
	}{
		{"left", `,"icon":"♥","iconColour":"#ff0000"`, true},
		{"title", `,"icon":"🎂","iconPlacement":"title","iconColour":"#ff0000"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := NewCountdownBoard()
			cfg := `{"target":"2027-05-22","label":"Wedding","fillScreen":true` + tc.extra + `}`
			if err := b.Init(udbctx.Background(), json.RawMessage(cfg), ds, dims); err != nil {
				t.Fatal(err)
			}
			if (b.cachedInner.Min.X > 0) != tc.left {
				t.Fatalf("text rectangle %v", b.cachedInner)
			}
			if !tc.left && b.cachedLabelRect.Min.X <= b.cachedInner.Min.X {
				t.Fatal("title icon did not reserve space")
			}
			img := udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{})).Img
			found := false
			for y := 0; y < 32; y++ {
				for x := 0; x < 8; x++ {
					r, g, blue, _ := img.At(x, y).RGBA()
					if r > 0 && g == 0 && blue == 0 {
						found = true
					}
				}
			}
			if !found {
				t.Fatal("icon was not rendered")
			}
			ds.data = b.target.Add(-time.Hour)
			udbRenderValue(b.Render(udbctx.Background(), types.RenderContext{}))
			ds.data = now
		})
	}
	for _, cfg := range []string{
		`{"target":"2027-05-22","icon":"ab"}`,
		`{"target":"2027-05-22","icon":"\udbff\udfff"}`,
		`{"target":"2027-05-22","icon":"♥","iconPlacement":"title"}`,
		`{"target":"2027-05-22","iconPlacement":"right"}`,
	} {
		if err := NewCountdownBoard().Init(udbctx.Background(), json.RawMessage(cfg), ds, dims); err == nil {
			t.Errorf("accepted %s", cfg)
		}
	}
	plain := NewCountdownBoard()
	if err := plain.Init(udbctx.Background(), json.RawMessage(`{"target":"2027-05-22","label":"Wedding","fillScreen":true}`), ds, dims); err != nil {
		t.Fatal(err)
	}
	if plain.icon != nil || plain.cachedInner.Min.X != 0 || plain.cachedLabelRect != plain.cachedInner {
		t.Fatal("no-icon layout reserves space")
	}
}

func (d *testDatasource) Ready() <-chan struct{} { return testReady }
func (d *testDatasource) Stop() error            { return nil }

var testReady = func() <-chan struct{} { ch := make(chan struct{}); close(ch); return ch }()
