package boards

import udbctx "context"

import (
	"encoding/json"
	"image"
	"image/color"
	"reflect"
	"testing"
	"time"

	"github.com/benwiebe/udb-plugin-library/types"
	"github.com/benwiebe/udb-plugin-temporal/v2/datasources"
	"golang.org/x/image/font"
)

func TestWorldClockTimezonesAndDST(t *testing.T) {
	now := time.Date(2026, 1, 15, 23, 45, 0, 0, time.UTC)
	ds := &testDatasource{kind: datasources.CurrentTimeType, data: now}
	board := NewWorldClockBoard()
	cfg := json.RawMessage(`{"timezones":["America/New_York", {"timezone":"Europe/London","label":"London office"}, {"offset":"+05:30","label":"India"}, "UTC-03:30", "Pacific/Auckland"]}`)
	if err := board.Init(udbctx.Background(), cfg, ds, types.BoardDimensions{Width: 128, Height: 64}); err != nil {
		t.Fatal(err)
	}
	wantLabels := []string{"New York", "London office", "India", "UTC-03:30", "Auckland"}
	wantTimes := []string{"18:45", "23:45", "05:15", "20:15", "12:45"}
	for i, zone := range board.zones {
		if zone.label != wantLabels[i] || now.In(zone.location).Format("15:04") != wantTimes[i] {
			t.Errorf("row %d: %s %s", i, zone.label, now.In(zone.location).Format("15:04"))
		}
	}
	summer := time.Date(2026, 7, 15, 23, 45, 0, 0, time.UTC)
	if got := summer.In(board.zones[0].location).Format("15:04"); got != "19:45" {
		t.Fatalf("New York DST: %s", got)
	}
	if got := summer.In(board.zones[2].location).Format("15:04"); got != "05:15" {
		t.Fatalf("fixed offset changed: %s", got)
	}
	first := udbRenderValue(board.Render(udbctx.Background(), types.RenderContext{})).Img
	ds.data = now.Add(time.Minute)
	if reflect.DeepEqual(first, udbRenderValue(board.Render(udbctx.Background(), types.RenderContext{})).Img) {
		t.Fatal("render did not update after the time changed")
	}
}

func TestWorldClockScrollAndClipping(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	ds := &testDatasource{kind: datasources.CurrentTimeType, data: now}
	board := NewWorldClockBoard()
	cfg := json.RawMessage(`{"timezones":["America/New_York","Europe/London","Asia/Tokyo","Australia/Sydney","Pacific/Auckland","UTC+05:30"],"padding":2,"fontStyle":"condensed","fontScale":1,"scrollSpeed":10}`)
	if err := board.Init(udbctx.Background(), cfg, ds, types.BoardDimensions{Width: 64, Height: 32}); err != nil {
		t.Fatal(err)
	}
	if overflow := len(board.zones)*board.rowHeight - 2 - board.inner.Dy(); overflow <= 0 {
		t.Fatal("test must overflow")
	}
	render := func(elapsed time.Duration) types.AnimationFrame {
		return udbRenderValue(board.Render(udbctx.Background(), types.RenderContext{Now: now, Elapsed: elapsed}))
	}
	start := render(0)
	if start.Duration != 100*time.Millisecond {
		t.Fatalf("scroll frame duration: %v", start.Duration)
	}
	if !reflect.DeepEqual(start.Img, render(time.Second).Img) {
		t.Fatal("did not pause at the start")
	}
	moving := render(1500 * time.Millisecond)
	if reflect.DeepEqual(start.Img, moving.Img) {
		t.Fatal("overflowing rows did not scroll")
	}
	assertPadding(t, moving.Img, 2, color.Black)
	overflow := len(board.zones)*board.rowHeight - 2 - board.inner.Dy()
	endAt := time.Second + time.Duration(overflow)*100*time.Millisecond
	end := render(endAt)
	if !reflect.DeepEqual(end.Img, render(endAt+500*time.Millisecond).Img) {
		t.Fatal("did not pause at the last row")
	}
	if reflect.DeepEqual(end.Img, start.Img) {
		t.Fatal("last rows were never reached")
	}
	if !reflect.DeepEqual(start.Img, render(endAt+time.Second).Img) {
		t.Fatal("scroll did not restart")
	}
	if !reflect.DeepEqual(start.Img, render(0).Img) {
		t.Fatal("new visit did not restart scroll")
	}
}

func TestWorldClockFittingRowsAndLongLabels(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 34, 0, 0, time.UTC)
	ds := &testDatasource{kind: datasources.CurrentTimeType, data: now}
	board := NewWorldClockBoard()
	cfg := json.RawMessage(`{"timezones":[{"timezone":"UTC","label":"A very long location name"}],"fontStyle":"condensed","fontScale":1,"padding":2}`)
	if err := board.Init(udbctx.Background(), cfg, ds, types.BoardDimensions{Width: 64, Height: 32}); err != nil {
		t.Fatal(err)
	}
	frame := udbRenderValue(board.Render(udbctx.Background(), types.RenderContext{Elapsed: 5 * time.Second}))
	if frame.Duration != time.Second || !reflect.DeepEqual(frame.Img, udbRenderValue(board.Render(udbctx.Background(), types.RenderContext{})).Img) {
		t.Fatal("fitting rows should not scroll")
	}
	timeWidth := font.MeasureString(board.face, "12:34").Ceil()
	timeRect := image.Rect(board.inner.Max.X-timeWidth, board.inner.Min.Y, board.inner.Max.X, board.inner.Min.Y+board.face.Metrics().Height.Ceil())
	hasTime := false
	for y := timeRect.Min.Y; y < timeRect.Max.Y; y++ {
		for x := timeRect.Min.X; x < timeRect.Max.X; x++ {
			if color.RGBAModel.Convert(frame.Img.At(x, y)) != color.RGBAModel.Convert(color.Black) {
				hasTime = true
			}
		}
	}
	if !hasTime {
		t.Fatal("long label hid the time column")
	}
	assertPadding(t, frame.Img, 2, color.Black)
}

func TestWorldClockRendersLocalTimesAndBlinking(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 34, 0, 0, time.UTC)
	ds := &testDatasource{kind: datasources.CurrentTimeType, data: now}
	makeBoard := func(zone string) *WorldClockBoard {
		t.Helper()
		cfg, _ := json.Marshal(map[string]any{"timezones": []any{map[string]string{"timezone": zone, "label": "Office"}}, "fontStyle": "condensed", "fontScale": 1})
		board := NewWorldClockBoard()
		if err := board.Init(udbctx.Background(), cfg, ds, types.BoardDimensions{Width: 64, Height: 32}); err != nil {
			t.Fatal(err)
		}
		return board
	}
	city, fixed := makeBoard("America/New_York"), makeBoard("UTC-05:00")
	if !reflect.DeepEqual(udbRenderValue(city.Render(udbctx.Background(), types.RenderContext{})).Img, udbRenderValue(fixed.Render(udbctx.Background(), types.RenderContext{})).Img) {
		t.Fatal("winter city time differs from the equivalent fixed offset")
	}
	ds.data = time.Date(2026, 7, 15, 12, 34, 0, 0, time.UTC)
	if reflect.DeepEqual(udbRenderValue(city.Render(udbctx.Background(), types.RenderContext{})).Img, udbRenderValue(fixed.Render(udbctx.Background(), types.RenderContext{})).Img) {
		t.Fatal("rendered city time did not account for daylight saving time")
	}
	blinking := NewWorldClockBoard()
	if err := blinking.Init(udbctx.Background(), json.RawMessage(`{"timezones":["UTC"],"blinkColon":true}`), ds, types.BoardDimensions{Width: 64, Height: 32}); err != nil {
		t.Fatal(err)
	}
	first := udbRenderValue(blinking.Render(udbctx.Background(), types.RenderContext{}))
	ds.data = ds.data.(time.Time).Add(time.Second)
	if first.Duration != 500*time.Millisecond || reflect.DeepEqual(first.Img, udbRenderValue(blinking.Render(udbctx.Background(), types.RenderContext{})).Img) {
		t.Fatal("blinking colon did not update")
	}
}

func TestWorldClockValidation(t *testing.T) {
	ds := &testDatasource{kind: datasources.CurrentTimeType, data: time.Now()}
	for _, cfg := range []string{
		`{"timezones":[]}`, `{"timezones":null}`, `{"timezones":[""]}`, `{"timezones":["Not/A_Zone"]}`,
		`{"timezones":["UTC+14:30"]}`, `{"timezones":["-05:60"]}`, `{"timezones":[{"timezone":"UTC","offset":"+01:00"}]}`,
		`{"timezones":[{}]}`, `{"timezones":[{"offset":"America/New_York"}]}`,
		`{"scrollSpeed":0}`, `{"scrollSpeed":61}`, `{"fontStyle":"bad"}`, `{"colour":"red"}`, `{"padding":-1,"fillScreen":true}`,
	} {
		if err := NewWorldClockBoard().Init(udbctx.Background(), json.RawMessage(cfg), ds, types.BoardDimensions{Width: 64, Height: 32}); err == nil {
			t.Errorf("accepted %s", cfg)
		}
	}
	bad := &testDatasource{kind: datasources.CurrentTimeType, data: "bad"}
	if err := NewWorldClockBoard().Init(udbctx.Background(), nil, bad, types.BoardDimensions{Width: 64, Height: 32}); err == nil {
		t.Fatal("accepted invalid datasource data")
	}
}
