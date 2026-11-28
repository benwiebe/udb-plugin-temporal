// Package boards provides display board implementations for rendering temporal data,
// including digital clocks, dates, combined clock-date displays, countdown timers,
// and upcoming calendar events on dot-matrix and pixel-based displays.
package boards

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"time"

	"github.com/benwiebe/udb-plugin-library/types"
	"github.com/benwiebe/udb-plugin-temporal/datasources"
	"github.com/benwiebe/udb-plugin-temporal/helpers"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

// DigitalClockBoard displays the current time from a CurrentTimeDatasource.
//
// Configuration fields (via JSON config):
//   - format: Go time layout string (default "15:04"; e.g., "15:04:05" to show seconds, "3:04 PM" for 12-hour)
//   - colour: hex colour for digits/text (default "#FFFFFF")
//   - backgroundColour: hex colour for background (default "#000000")
//   - blinkColon: toggle colon separators off on odd seconds (default true)
//   - padding: padding in pixels on all sides (default 10% of width/height)
//   - fontStyle: pixel font style ("auto", "dotMatrix", "scoreboard", "condensed", "outlined", "silkscreenBold", "pixelifySansBold")
//   - fontScale: integer pixel scaling multiplier (default 0, automatic fit)
//   - fillScreen: when true, removes padding for edge-to-edge rendering (default false)
//   - horizontalAlign: horizontal text alignment ("left", "center", "right"; default "center")
//   - verticalAlign: vertical text alignment ("top", "center", "bottom"; default "center")
//   - timezone: IANA timezone identifier (e.g., "America/Toronto"; default system local)
type DigitalClockBoard struct {
	datasource       types.Datasource
	format           string
	colour           color.Color
	backgroundColour color.Color
	blinkColon       bool
	horizontalAlign  string
	verticalAlign    string
	location         *time.Location
	padding          *int
	fontOptions      fontOptions

	// Pre-computed in Init from the display dimensions and config.
	cachedDims    types.BoardDimensions
	cachedFace    font.Face
	cachedSrc     *image.Uniform
	cachedBg      *image.Uniform
	cachedInner   image.Rectangle
	cachedAscent  int
	cachedHeight  int
	cachedDescent int
}

// NewDigitalClockBoard constructs an uninitialized DigitalClockBoard.
func NewDigitalClockBoard() *DigitalClockBoard {
	return &DigitalClockBoard{}
}

// GetId returns the board identifier ("digital-clock").
func (b *DigitalClockBoard) GetId() string { return "digital-clock" }

// GetName returns the display name ("Digital Clock").
func (b *DigitalClockBoard) GetName() string { return "Digital Clock" }

// GetSupportedDimensions returns the supported board dimensions (empty slice allows dynamic sizing).
func (b *DigitalClockBoard) GetSupportedDimensions() []types.BoardDimensions {
	return []types.BoardDimensions{}
}

// GetType returns the board type (dynamic animation frame generation).
func (b *DigitalClockBoard) GetType() types.BoardType { return types.BoardTypeDynamic }

// GetDatasourceType returns the expected datasource type (CurrentTimeType).
func (b *DigitalClockBoard) GetDatasourceType() string { return datasources.CurrentTimeType }

// Init parses the board configuration, validates dimensions, binds the datasource,
// and precomputes font caching and drawing metrics.
func (b *DigitalClockBoard) Init(cfg json.RawMessage, datasource types.Datasource, dimensions types.BoardDimensions) error {
	if datasource == nil || datasource.GetType() != datasources.CurrentTimeType {
		return fmt.Errorf("digital-clock: expected a current-time datasource, got %T", datasource)
	}

	b.datasource = datasource
	b.format = "15:04"
	b.colour = color.White
	b.backgroundColour = color.Black
	b.blinkColon = true
	b.horizontalAlign = "center"
	b.verticalAlign = "center"

	if len(cfg) > 0 {
		var parsed struct {
			Format           string `json:"format"`
			Colour           string `json:"colour"`
			BackgroundColour string `json:"backgroundColour"`
			BlinkColon       *bool  `json:"blinkColon"`
			Padding          *int   `json:"padding"`
			FontStyle        string `json:"fontStyle"`
			FontScale        *int   `json:"fontScale"`
			FillScreen       *bool  `json:"fillScreen"`
			HorizontalAlign  string `json:"horizontalAlign"`
			VerticalAlign    string `json:"verticalAlign"`
			Timezone         string `json:"timezone"`
		}
		if err := json.Unmarshal(cfg, &parsed); err != nil {
			return err
		}
		if parsed.Format != "" {
			b.format = parsed.Format
		}
		if parsed.Colour != "" {
			c, err := helpers.ParseHexColour(parsed.Colour)
			if err != nil {
				return err
			}
			b.colour = c
		}
		if parsed.BackgroundColour != "" {
			c, err := helpers.ParseHexColour(parsed.BackgroundColour)
			if err != nil {
				return err
			}
			b.backgroundColour = c
		}
		if parsed.BlinkColon != nil {
			b.blinkColon = *parsed.BlinkColon
		}
		if parsed.Padding != nil {
			if *parsed.Padding < 0 {
				return fmt.Errorf("digital-clock: padding must be >= 0")
			}
			b.padding = parsed.Padding
		}
		fontOpts, err := parseFontOptions(parsed.FontStyle, parsed.FontScale, "digital-clock")
		if err != nil {
			return err
		}
		b.fontOptions = fontOpts
		if parsed.FillScreen != nil {
			setFillScreen(&b.padding, *parsed.FillScreen)
		}
		if parsed.HorizontalAlign != "" {
			if !isHorizontalAlign(parsed.HorizontalAlign) {
				return fmt.Errorf("digital-clock: invalid horizontalAlign %q", parsed.HorizontalAlign)
			}
			b.horizontalAlign = parsed.HorizontalAlign
		}
		if parsed.VerticalAlign != "" {
			if !isVerticalAlign(parsed.VerticalAlign) {
				return fmt.Errorf("digital-clock: invalid verticalAlign %q", parsed.VerticalAlign)
			}
			b.verticalAlign = parsed.VerticalAlign
		}
		if parsed.Timezone != "" {
			location, err := time.LoadLocation(parsed.Timezone)
			if err != nil {
				return fmt.Errorf("digital-clock: load timezone %q: %w", parsed.Timezone, err)
			}
			b.location = location
		}
	}

	if _, ok := datasource.GetData().(time.Time); !ok {
		return fmt.Errorf("datasource must return time.Time")
	}
	if err := validateBoardDimensions(dimensions, b.padding); err != nil {
		return err
	}
	return b.buildCache(dimensions)
}

// Render generates a single animation frame containing the rendered clock digits.
// The frame duration is set to 500ms when blinking colons or second counters are active,
// or 1s otherwise.
func (b *DigitalClockBoard) Render(types.RenderContext) types.AnimationFrame {
	t := b.datasource.GetData().(time.Time)
	if b.location != nil {
		t = t.In(b.location)
	}

	timeStr := t.Format(b.format)
	if b.blinkColon && t.Second()%2 == 1 {
		timeStr = strings.ReplaceAll(timeStr, ":", " ")
	}

	img := image.NewRGBA(image.Rect(0, 0, b.cachedDims.Width, b.cachedDims.Height))
	draw.Draw(img, img.Bounds(), b.cachedBg, image.Point{}, draw.Src)

	timeStr = truncateText(b.cachedFace, timeStr, b.cachedInner.Dx())
	textWidth := font.MeasureString(b.cachedFace, timeStr).Ceil()
	x := alignedX(b.cachedInner, textWidth, b.horizontalAlign)
	y := alignedBaselineY(b.cachedInner, b.cachedAscent, b.cachedHeight, b.cachedDescent, b.verticalAlign)

	d := font.Drawer{
		Dst:  img.SubImage(b.cachedInner).(draw.Image),
		Src:  b.cachedSrc,
		Face: b.cachedFace,
		Dot:  fixed.P(x, y),
	}
	d.DrawString(timeStr)

	// Use 500ms when blinkColon is on or when the format includes seconds — sub-second
	// precision is needed in both cases. Otherwise 1s is sufficient.
	dur := time.Second
	if b.blinkColon || strings.Contains(b.format, "05") {
		dur = 500 * time.Millisecond
	}
	return types.AnimationFrame{Img: img, Duration: dur}
}

// buildCache computes and stores the font face, baseline origin, and colour source for the
// given dimensions. Called once from Init.
func (b *DigitalClockBoard) buildCache(dimensions types.BoardDimensions) error {
	if b.cachedFace != nil {
		b.cachedFace.Close()
	}
	b.cachedDims = dimensions

	inner := resolveInnerRect(dimensions, b.padding)

	// Use the Go time reference moment so the sample string matches the exact layout
	// (same character count and structure as any real formatted time).
	ref := widestTimeSample(b.format, false, b.location)
	face, err := configuredTextFace(ref, inner.Dx(), inner.Dy(), b.fontOptions)
	if err != nil {
		return fmt.Errorf("digital-clock: %w", err)
	}
	b.cachedFace = face

	m := b.cachedFace.Metrics()
	b.cachedInner = inner
	b.cachedAscent = m.Ascent.Ceil()
	b.cachedDescent = m.Descent.Ceil()
	b.cachedHeight = (m.Ascent + m.Descent).Ceil()
	b.cachedSrc = image.NewUniform(b.colour)
	b.cachedBg = image.NewUniform(b.backgroundColour)
	return nil
}
