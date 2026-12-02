package boards

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/benwiebe/udb-plugin-library/render"
	"github.com/benwiebe/udb-plugin-library/types"
	"github.com/benwiebe/udb-plugin-temporal/datasources"
	"github.com/benwiebe/udb-plugin-temporal/helpers"
	"golang.org/x/image/font"
)

// WorldClockBoard displays the time in a configurable list of locations.
type WorldClockBoard struct {
	datasource                                            types.Datasource
	dimensions                                            types.BoardDimensions
	inner                                                 image.Rectangle
	zones                                                 []worldClockZone
	format                                                string
	blinkColon                                            bool
	scrollSpeed                                           int
	face                                                  font.Face
	rowHeight                                             int
	colour, timeColour, separatorColour, backgroundColour color.Color
}

type worldClockZone struct {
	label    string
	location *time.Location
}

type worldClockZoneConfig struct {
	Label    string `json:"label"`
	Timezone string `json:"timezone"`
	Offset   string `json:"offset"`
}

// NewWorldClockBoard constructs an uninitialized world clock.
func NewWorldClockBoard() *WorldClockBoard                                 { return &WorldClockBoard{} }
func (b *WorldClockBoard) GetId() string                                   { return "world-clock" }
func (b *WorldClockBoard) GetName() string                                 { return "World Clock" }
func (b *WorldClockBoard) GetSupportedDimensions() []types.BoardDimensions { return nil }
func (b *WorldClockBoard) GetType() types.BoardType                        { return types.BoardTypeDynamic }
func (b *WorldClockBoard) GetDatasourceType() string                       { return datasources.CurrentTimeType }

// Init parses the locations and prepares the row layout.
func (b *WorldClockBoard) Init(cfg json.RawMessage, ds types.Datasource, dims types.BoardDimensions) error {
	if ds == nil || ds.GetType() != datasources.CurrentTimeType {
		return fmt.Errorf("world-clock: expected a current-time datasource")
	}
	if _, ok := ds.GetData().(time.Time); !ok {
		return fmt.Errorf("world-clock: datasource must return time.Time")
	}
	var parsed struct {
		Timezones        json.RawMessage `json:"timezones"`
		Format           string          `json:"format"`
		BlinkColon       bool            `json:"blinkColon"`
		ScrollSpeed      *int            `json:"scrollSpeed"`
		Padding          *int            `json:"padding"`
		FillScreen       bool            `json:"fillScreen"`
		FontStyle        string          `json:"fontStyle"`
		FontScale        *int            `json:"fontScale"`
		Colour           string          `json:"colour"`
		TimeColour       string          `json:"timeColour"`
		SeparatorColour  string          `json:"separatorColour"`
		BackgroundColour string          `json:"backgroundColour"`
	}
	if len(cfg) > 0 {
		if err := json.Unmarshal(cfg, &parsed); err != nil {
			return fmt.Errorf("world-clock: %w", err)
		}
	}
	// Use the full display by default so small panels can show more rows.
	if parsed.Padding != nil && *parsed.Padding < 0 {
		return fmt.Errorf("world-clock: padding must be >= 0")
	}
	padding := parsed.Padding
	if padding == nil || parsed.FillScreen {
		zero := 0
		padding = &zero
	}
	if err := validateBoardDimensions(dims, padding); err != nil {
		return fmt.Errorf("world-clock: %w", err)
	}
	zoneEntries := []json.RawMessage{json.RawMessage(`"America/New_York"`), json.RawMessage(`"Europe/London"`), json.RawMessage(`"Asia/Tokyo"`)}
	if parsed.Timezones != nil {
		if err := json.Unmarshal(parsed.Timezones, &zoneEntries); err != nil {
			return fmt.Errorf("world-clock: timezones: %w", err)
		}
	}
	if len(zoneEntries) == 0 {
		return fmt.Errorf("world-clock: timezones must contain at least one entry")
	}
	zones := make([]worldClockZone, 0, len(zoneEntries))
	for i, raw := range zoneEntries {
		var zoneConfig worldClockZoneConfig
		if len(raw) > 0 && raw[0] == '"' {
			if err := json.Unmarshal(raw, &zoneConfig.Timezone); err != nil {
				return fmt.Errorf("world-clock: timezones[%d]: %w", i, err)
			}
		} else if err := json.Unmarshal(raw, &zoneConfig); err != nil {
			return fmt.Errorf("world-clock: timezones[%d]: %w", i, err)
		}
		if (zoneConfig.Timezone == "") == (zoneConfig.Offset == "") {
			return fmt.Errorf("world-clock: timezones[%d] must specify exactly one timezone or offset", i)
		}
		name := zoneConfig.Timezone
		if zoneConfig.Offset != "" {
			name = zoneConfig.Offset
			if name != "UTC" && !worldClockOffset.MatchString(name) {
				return fmt.Errorf("world-clock: timezones[%d]: invalid UTC offset %q", i, name)
			}
		}
		location, err := worldClockLocation(name)
		if err != nil {
			return fmt.Errorf("world-clock: timezones[%d]: %w", i, err)
		}
		label := strings.TrimSpace(zoneConfig.Label)
		if label == "" {
			label = name[strings.LastIndex(name, "/")+1:]
			label = strings.ReplaceAll(label, "_", " ")
		}
		zones = append(zones, worldClockZone{label: label, location: location})
	}
	format := parsed.Format
	if format == "" {
		format = "15:04"
	}
	scrollSpeed := 4
	if parsed.ScrollSpeed != nil {
		if *parsed.ScrollSpeed < 1 || *parsed.ScrollSpeed > 60 {
			return fmt.Errorf("world-clock: scrollSpeed must be between 1 and 60 pixels per second")
		}
		scrollSpeed = *parsed.ScrollSpeed
	}
	colour, timeColour, separatorColour, backgroundColour := color.Color(color.White), color.Color(color.White), color.Color(color.RGBA{R: 80, G: 80, B: 80, A: 255}), color.Color(color.Black)
	for _, setting := range []struct {
		value  string
		target *color.Color
	}{
		{parsed.Colour, &colour}, {parsed.SeparatorColour, &separatorColour}, {parsed.BackgroundColour, &backgroundColour},
	} {
		if setting.value != "" {
			c, err := helpers.ParseHexColour(setting.value)
			if err != nil {
				return fmt.Errorf("world-clock: %w", err)
			}
			*setting.target = c
		}
	}
	timeColour = colour
	if parsed.TimeColour != "" {
		c, err := helpers.ParseHexColour(parsed.TimeColour)
		if err != nil {
			return fmt.Errorf("world-clock: %w", err)
		}
		timeColour = c
	}
	options, err := parseFontOptions(parsed.FontStyle, parsed.FontScale, "world-clock")
	if err != nil {
		return err
	}
	inner := resolveInnerRect(dims, padding)
	// Size for up to four rows; additional rows scroll instead of shrinking indefinitely.
	rows := min(len(zones), 4)
	maxHeight := min(inner.Dy(), max(5, (inner.Dy()-2*(rows-1))/rows))
	if options.scale > 0 {
		maxHeight = inner.Dy()
	}
	sample := ""
	for _, zone := range zones {
		candidate := zone.label + " " + widestTimeSample(format, false, zone.location)
		if len(candidate) > len(sample) {
			sample = candidate
		}
	}
	face, err := configuredTextFace(sample, inner.Dx(), maxHeight, options)
	if err != nil {
		return fmt.Errorf("world-clock: %w", err)
	}
	if face.Metrics().Height.Ceil() > inner.Dy() {
		face.Close()
		return fmt.Errorf("world-clock: font does not fit the available height")
	}
	if b.face != nil {
		b.face.Close()
	}
	b.datasource, b.dimensions, b.inner, b.zones = ds, dims, inner, zones
	b.format, b.blinkColon, b.scrollSpeed, b.face = format, parsed.BlinkColon, scrollSpeed, face
	b.rowHeight = face.Metrics().Height.Ceil() + 2
	b.colour, b.timeColour, b.separatorColour, b.backgroundColour = colour, timeColour, separatorColour, backgroundColour
	return nil
}

var worldClockOffset = regexp.MustCompile(`^(?:UTC)?([+-])(\d{1,2})(?::?(\d{2}))?$`)

func worldClockLocation(name string) (*time.Location, error) {
	if matches := worldClockOffset.FindStringSubmatch(name); matches != nil {
		hours, _ := strconv.Atoi(matches[2])
		minutes := 0
		if matches[3] != "" {
			minutes, _ = strconv.Atoi(matches[3])
		}
		if hours > 14 || minutes > 59 || hours == 14 && minutes != 0 {
			return nil, fmt.Errorf("invalid UTC offset %q", name)
		}
		seconds := (hours*60 + minutes) * 60
		if matches[1] == "-" {
			seconds = -seconds
		}
		return time.FixedZone(name, seconds), nil
	}
	location, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("invalid timezone or UTC offset %q: %w", name, err)
	}
	return location, nil
}

// Render draws aligned rows and scrolls overflowing rows from top to bottom.
func (b *WorldClockBoard) Render(ctx types.RenderContext) types.AnimationFrame {
	now := b.datasource.GetData().(time.Time)
	img := image.NewRGBA(image.Rect(0, 0, b.dimensions.Width, b.dimensions.Height))
	draw.Draw(img, img.Bounds(), image.NewUniform(b.backgroundColour), image.Point{}, draw.Src)
	content := img.SubImage(b.inner).(draw.Image)
	totalHeight := len(b.zones)*b.rowHeight - 2
	offset := 0
	duration := time.Second
	if totalHeight > b.inner.Dy() {
		scroll := render.HorizontalScroll{StepInterval: time.Second / time.Duration(b.scrollSpeed), PixelsPerStep: 1}
		offset = scroll.OverflowX(ctx.Elapsed, b.inner.Dy(), totalHeight, time.Second)
		duration = scroll.StepInterval
	}
	if b.blinkColon || strings.Contains(b.format, "05") {
		duration = min(duration, 500*time.Millisecond)
	}
	metrics := b.face.Metrics()
	for i, zone := range b.zones {
		top := b.inner.Min.Y + i*b.rowHeight + offset
		if top >= b.inner.Max.Y {
			break
		}
		if top+b.rowHeight <= b.inner.Min.Y {
			continue
		}
		text := now.In(zone.location).Format(b.format)
		if b.blinkColon && now.Second()%2 == 1 {
			text = strings.ReplaceAll(text, ":", " ")
		}
		text = truncateText(b.face, text, b.inner.Dx())
		timeWidth := font.MeasureString(b.face, text).Ceil()
		labelWidth := max(0, b.inner.Dx()-timeWidth-2)
		label := truncateText(b.face, zone.label, labelWidth)
		drawTextLine(content, b.face, image.NewUniform(b.colour), label, b.inner.Min.X, top+metrics.Ascent.Ceil())
		drawTextLine(content, b.face, image.NewUniform(b.timeColour), text, b.inner.Max.X-timeWidth, top+metrics.Ascent.Ceil())
		if i < len(b.zones)-1 {
			line := image.Rect(b.inner.Min.X, top+b.rowHeight-1, b.inner.Max.X, top+b.rowHeight).Intersect(b.inner)
			draw.Draw(content, line, image.NewUniform(b.separatorColour), image.Point{}, draw.Src)
		}
	}
	return types.AnimationFrame{Img: img, Duration: duration}
}
