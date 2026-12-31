package boards

import udbctx "context"

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"time"

	"github.com/benwiebe/udb-plugin-library/fonts"
	"github.com/benwiebe/udb-plugin-library/types"
	"github.com/benwiebe/udb-plugin-temporal/v2/datasources"
	"github.com/benwiebe/udb-plugin-temporal/v2/helpers"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

// CountdownBoard displays the time remaining until a target date/time.
//
// Configuration fields (via JSON config):
//   - target: target timestamp string (RFC3339, "2006-01-02 15:04:05", "2006-01-02 15:04", or "2006-01-02"). Required.
//   - timezone: IANA timezone identifier for interpreting zone-less targets and current time.
//   - label: optional descriptive label displayed above the countdown digits.
//   - colour: fallback hex colour for both lines (default "#FFFFFF")
//   - countdownColour: hex colour for the countdown digits (defaults to colour)
//   - icon: a single Unicode symbol rendered using the bundled icon fonts
//   - iconPlacement: "left" or "title" (default "left")
//   - iconColour: icon colour (defaults to labelColour)
//   - labelPosition: "top" or "bottom" (default "top")
//   - labelColour: hex colour for the label line (defaults to colour)
//   - backgroundColour: hex colour for the background (default "#000000")
//   - padding: padding in pixels on all sides (default 10% of width/height)
//   - fontStyle: font style for countdown digits ("auto", "dotMatrix", "scoreboard", "condensed", "outlined", "silkscreenBold", "pixelifySansBold")
//   - fontScale: integer pixel scaling multiplier for countdown digits (default 0, automatic fit)
//   - labelFontStyle: optional font style override for the label line
//   - labelFontScale: optional integer pixel scaling multiplier for the label line
//   - fillScreen: when true, removes padding for edge-to-edge rendering (default false)
//   - horizontalAlign: horizontal text alignment ("left", "center", "right"; default "center")
//   - verticalAlign: vertical text alignment ("top", "center", "bottom"; default "center")
//   - countdownLayout: "auto" or "singleLine" (default "auto")
//   - showSeconds: whether to include seconds in countdown formatting (default true)
//   - expiredText: text to render once the countdown reaches zero (default "NOW")
//   - labelUppercase: render the label text in uppercase (default false)
//   - labelScale: relative label font scale versus countdown font (default 0.35)
//   - lineGap: gap in pixels between countdown and label lines (default 2)
type CountdownBoard struct {
	datasource       types.Datasource
	target           time.Time
	location         *time.Location
	label            string
	labelPosition    string
	icon             image.Image
	iconPlacement    string
	countdownColour  color.Color
	labelColour      color.Color
	backgroundColour color.Color
	horizontalAlign  string
	verticalAlign    string
	padding          *int
	showSeconds      bool
	countdownLayout  string
	cachedSplit      bool
	cachedHasDays    bool
	expiredText      string
	labelUppercase   bool
	labelScale       float64
	lineGap          int
	fontOptions      fontOptions
	labelFontOptions fontOptions

	cachedDims             types.BoardDimensions
	cachedCountdownFace    font.Face
	cachedLabelFace        font.Face
	cachedCountdownSrc     *image.Uniform
	cachedLabelSrc         *image.Uniform
	cachedBg               *image.Uniform
	cachedInner            image.Rectangle
	cachedLabelRect        image.Rectangle
	cachedIconRect         image.Rectangle
	cachedLabelLines       []string
	cachedCountdownAscent  int
	cachedCountdownDescent int
	cachedCountdownHeight  int
	cachedLabelAscent      int
	cachedLabelHeight      int
	cachedCombinedHeight   int
}

// NewCountdownBoard constructs an uninitialized CountdownBoard.
func NewCountdownBoard() *CountdownBoard {
	return &CountdownBoard{}
}

// GetId returns the board identifier ("countdown").
func (b *CountdownBoard) GetId() string { return "countdown" }

// GetName returns the display name ("Countdown").
func (b *CountdownBoard) GetName() string { return "Countdown" }

// GetSupportedDimensions returns supported dimensions (empty slice allows dynamic sizing).
func (b *CountdownBoard) GetSupportedDimensions() []types.BoardDimensions {
	return []types.BoardDimensions{}
}

// GetDatasourceType returns the expected datasource type (CurrentTimeType).
func (b *CountdownBoard) GetDatasourceType() string { return datasources.CurrentTimeType }

// Init parses configuration, validates target date/time, binds the datasource,
// and precomputes typography for the countdown timer and optional multi-line wrapped label.
func (b *CountdownBoard) Init(_ udbctx.Context, cfg json.RawMessage, datasource types.Datasource, dimensions types.BoardDimensions) error {
	if datasource == nil || datasource.GetType() != datasources.CurrentTimeType {
		return fmt.Errorf("countdown: expected a current-time datasource, got %T", datasource)
	}

	b.datasource = datasource
	b.countdownColour = color.White
	b.labelColour = color.White
	b.backgroundColour = color.Black
	b.labelPosition = "top"
	b.icon = nil
	b.iconPlacement = "left"
	b.horizontalAlign = "center"
	b.verticalAlign = "center"
	b.showSeconds = true
	b.countdownLayout = "auto"
	b.expiredText = "NOW"
	b.labelScale = 0.35
	b.lineGap = 2

	var parsed struct {
		Target           string   `json:"target"`
		Timezone         string   `json:"timezone"`
		Label            string   `json:"label"`
		LabelPosition    string   `json:"labelPosition"`
		Icon             string   `json:"icon"`
		IconPlacement    string   `json:"iconPlacement"`
		IconColour       string   `json:"iconColour"`
		Colour           string   `json:"colour"`
		LabelColour      string   `json:"labelColour"`
		BackgroundColour string   `json:"backgroundColour"`
		Padding          *int     `json:"padding"`
		HorizontalAlign  string   `json:"horizontalAlign"`
		VerticalAlign    string   `json:"verticalAlign"`
		CountdownLayout  string   `json:"countdownLayout"`
		ShowSeconds      *bool    `json:"showSeconds"`
		ExpiredText      string   `json:"expiredText"`
		LabelUppercase   *bool    `json:"labelUppercase"`
		LabelScale       *float64 `json:"labelScale"`
		LineGap          *int     `json:"lineGap"`
		FontStyle        string   `json:"fontStyle"`
		FontScale        *int     `json:"fontScale"`
		LabelFontStyle   string   `json:"labelFontStyle"`
		LabelFontScale   *int     `json:"labelFontScale"`
		FillScreen       *bool    `json:"fillScreen"`
	}
	if len(cfg) > 0 {
		if err := json.Unmarshal(cfg, &parsed); err != nil {
			return err
		}
	}

	if parsed.Target == "" {
		return fmt.Errorf("countdown: target is required")
	}
	if parsed.Timezone != "" {
		location, err := time.LoadLocation(parsed.Timezone)
		if err != nil {
			return fmt.Errorf("countdown: load timezone %q: %w", parsed.Timezone, err)
		}
		b.location = location
	}
	target, err := parseCountdownTarget(parsed.Target, b.location)
	if err != nil {
		return err
	}
	b.target = target
	b.label = parsed.Label
	if parsed.LabelPosition != "" {
		if parsed.LabelPosition != "top" && parsed.LabelPosition != "bottom" {
			return fmt.Errorf("countdown: invalid labelPosition %q", parsed.LabelPosition)
		}
		b.labelPosition = parsed.LabelPosition
	}

	if parsed.Colour != "" {
		c, err := helpers.ParseHexColour(parsed.Colour)
		if err != nil {
			return err
		}
		b.countdownColour = c
		b.labelColour = c
	}
	if parsed.LabelColour != "" {
		c, err := helpers.ParseHexColour(parsed.LabelColour)
		if err != nil {
			return err
		}
		b.labelColour = c
	}
	if parsed.IconPlacement != "" {
		if parsed.IconPlacement != "left" && parsed.IconPlacement != "title" {
			return fmt.Errorf("countdown: invalid iconPlacement %q", parsed.IconPlacement)
		}
		b.iconPlacement = parsed.IconPlacement
	}
	if parsed.Icon != "" {
		if b.iconPlacement == "title" && b.label == "" {
			return fmt.Errorf("countdown: title icon requires a label")
		}
		iconColour := b.labelColour
		if parsed.IconColour != "" {
			c, err := helpers.ParseHexColour(parsed.IconColour)
			if err != nil {
				return err
			}
			iconColour = c
		}
		icon, err := countdownIcon(parsed.Icon, iconColour)
		if err != nil {
			return err
		}
		b.icon = icon
	}
	if parsed.BackgroundColour != "" {
		c, err := helpers.ParseHexColour(parsed.BackgroundColour)
		if err != nil {
			return err
		}
		b.backgroundColour = c
	}
	if parsed.Padding != nil {
		if *parsed.Padding < 0 {
			return fmt.Errorf("countdown: padding must be >= 0")
		}
		b.padding = parsed.Padding
	}
	fontOpts, err := parseFontOptions(parsed.FontStyle, parsed.FontScale, "countdown")
	if err != nil {
		return err
	}
	labelFontOpts, err := parseFontOptions(parsed.LabelFontStyle, parsed.LabelFontScale, "countdown label")
	if err != nil {
		return err
	}
	b.fontOptions, b.labelFontOptions = fontOpts, labelFontOpts
	if parsed.FillScreen != nil {
		setFillScreen(&b.padding, *parsed.FillScreen)
	}
	if parsed.HorizontalAlign != "" {
		if !isHorizontalAlign(parsed.HorizontalAlign) {
			return fmt.Errorf("countdown: invalid horizontalAlign %q", parsed.HorizontalAlign)
		}
		b.horizontalAlign = parsed.HorizontalAlign
	}
	if parsed.VerticalAlign != "" {
		if !isVerticalAlign(parsed.VerticalAlign) {
			return fmt.Errorf("countdown: invalid verticalAlign %q", parsed.VerticalAlign)
		}
		b.verticalAlign = parsed.VerticalAlign
	}
	if parsed.CountdownLayout != "" {
		if parsed.CountdownLayout != "auto" && parsed.CountdownLayout != "singleLine" {
			return fmt.Errorf("countdown: invalid countdownLayout %q", parsed.CountdownLayout)
		}
		b.countdownLayout = parsed.CountdownLayout
	}
	if parsed.ShowSeconds != nil {
		b.showSeconds = *parsed.ShowSeconds
	}
	if parsed.ExpiredText != "" {
		b.expiredText = parsed.ExpiredText
	}
	if parsed.LabelUppercase != nil {
		b.labelUppercase = *parsed.LabelUppercase
	}
	if parsed.LabelScale != nil {
		if *parsed.LabelScale <= 0 {
			return fmt.Errorf("countdown: labelScale must be > 0")
		}
		b.labelScale = *parsed.LabelScale
	}
	if parsed.LineGap != nil {
		if *parsed.LineGap < 0 {
			return fmt.Errorf("countdown: lineGap must be >= 0")
		}
		b.lineGap = *parsed.LineGap
	}

	if _, ok := datasource.GetData().(time.Time); !ok {
		return fmt.Errorf("datasource must return time.Time")
	}
	if err := validateBoardDimensions(dimensions, b.padding); err != nil {
		return err
	}
	return b.buildCache(dimensions)
}

// Render produces an animation frame displaying the current countdown value and optional label.
// Duration is 500ms when seconds are shown, or 1s otherwise.
func (b *CountdownBoard) Render(udbctx.Context, types.RenderContext) (types.AnimationFrame, error) {
	now := b.datasource.GetData().(time.Time)
	if b.location != nil {
		now = now.In(b.location)
	}

	countdownText := formatCountdownText(b.target.Sub(now), b.showSeconds, b.expiredText)
	labelText := b.renderLabel()
	hasDays := strings.Contains(countdownText, " ") && now.Before(b.target)
	if hasDays != b.cachedHasDays {
		next := *b
		next.cachedCountdownFace, next.cachedLabelFace = nil, nil
		if err := next.buildCache(b.cachedDims); err == nil {
			b.cachedCountdownFace.Close()
			if b.cachedLabelFace != nil {
				b.cachedLabelFace.Close()
			}
			*b = next
		}
	}

	img := image.NewRGBA(image.Rect(0, 0, b.cachedDims.Width, b.cachedDims.Height))
	draw.Draw(img, img.Bounds(), b.cachedBg, image.Point{}, draw.Src)

	countdownLines := []string{countdownText}
	if b.cachedSplit && hasDays {
		countdownLines = strings.SplitN(countdownText, " ", 2)
	}
	for i := range countdownLines {
		countdownLines[i] = truncateText(b.cachedCountdownFace, countdownLines[i], b.cachedInner.Dx())
	}
	countdownText = countdownLines[0]
	if b.icon != nil && b.iconPlacement == "left" {
		draw.Draw(img, b.cachedIconRect, b.icon, image.Point{}, draw.Over)
	}
	content := img.SubImage(b.cachedInner).(draw.Image)
	if labelText == "" && len(countdownLines) == 1 {
		textWidth := font.MeasureString(b.cachedCountdownFace, countdownText).Ceil()
		x := alignedX(b.cachedInner, textWidth, b.horizontalAlign)
		y := alignedBaselineY(b.cachedInner, b.cachedCountdownAscent, b.cachedCountdownHeight, b.cachedCountdownDescent, b.verticalAlign)
		drawTextLine(content, b.cachedCountdownFace, b.cachedCountdownSrc, countdownText, x, y)
	} else {
		blockTop := alignedBlockTop(b.cachedInner, b.cachedCombinedHeight, b.verticalAlign)

		countdownTop := blockTop
		labelTop := blockTop
		labelBlockHeight := len(b.cachedLabelLines) * (b.cachedLabelHeight + b.lineGap)
		if b.labelPosition == "top" {
			countdownTop += labelBlockHeight
		} else {
			labelTop += len(countdownLines) * (b.cachedCountdownHeight + b.lineGap)
		}
		for i, line := range countdownLines {
			countdownWidth := font.MeasureString(b.cachedCountdownFace, line).Ceil()
			countdownX := alignedX(b.cachedInner, countdownWidth, b.horizontalAlign)
			countdownY := countdownTop + b.cachedCountdownAscent + i*(b.cachedCountdownHeight+b.lineGap)
			drawTextLine(content, b.cachedCountdownFace, b.cachedCountdownSrc, line, countdownX, countdownY)
		}

		if b.icon != nil && b.iconPlacement == "title" && len(b.cachedLabelLines) > 0 {
			iconTop := labelTop + (b.cachedLabelHeight-8)/2
			draw.Draw(content, image.Rect(b.cachedIconRect.Min.X, iconTop, b.cachedIconRect.Max.X, iconTop+8), b.icon, image.Point{}, draw.Over)
		}
		labelY := labelTop + b.cachedLabelAscent
		for _, line := range b.cachedLabelLines {
			labelWidth := font.MeasureString(b.cachedLabelFace, line).Ceil()
			labelX := alignedX(b.cachedLabelRect, labelWidth, b.horizontalAlign)
			drawTextLine(content, b.cachedLabelFace, b.cachedLabelSrc, line, labelX, labelY)
			labelY += b.cachedLabelHeight + b.lineGap
		}
	}

	if b.showSeconds {
		delay := time.Second
		if remaining := b.target.Sub(now); remaining > 0 {
			delay = min(delay, max(time.Millisecond, remaining))
		}
		return types.AnimationFrame{Img: img, Duration: delay}, nil
	}
	remaining := b.target.Sub(now)
	delay := time.Minute
	if remaining > 0 {
		// Minute digits change relative to the target, not the wall-clock minute.
		delay = remaining % time.Minute
		if delay == 0 {
			delay = time.Millisecond
		}
	}
	return types.AnimationFrame{Img: img, Duration: delay}, nil
}

func (b *CountdownBoard) buildCache(dimensions types.BoardDimensions) error {
	if b.cachedCountdownFace != nil {
		b.cachedCountdownFace.Close()
	}
	if b.cachedLabelFace != nil {
		b.cachedLabelFace.Close()
	}
	b.cachedLabelLines = nil
	b.cachedSplit = false
	b.cachedHasDays = b.target.Sub(b.datasource.GetData().(time.Time)) >= 24*time.Hour

	b.cachedDims = dimensions
	b.cachedInner = resolveInnerRect(dimensions, b.padding)
	b.cachedIconRect = image.Rectangle{}
	if b.icon != nil {
		if b.cachedInner.Dx() < 13 || b.cachedInner.Dy() < 8 {
			return fmt.Errorf("countdown: display is too small for an icon")
		}
		x := b.cachedInner.Min.X
		b.cachedIconRect = image.Rect(x, b.cachedInner.Min.Y+(b.cachedInner.Dy()-8)/2, x+8, b.cachedInner.Min.Y+(b.cachedInner.Dy()-8)/2+8)
		if b.iconPlacement == "left" {
			b.cachedInner.Min.X += 10
		}
	}
	b.cachedLabelRect = b.cachedInner
	if b.icon != nil && b.iconPlacement == "title" {
		b.cachedLabelRect.Min.X += 10
	}
	b.cachedBg = image.NewUniform(b.backgroundColour)
	b.cachedCountdownSrc = image.NewUniform(b.countdownColour)
	b.cachedLabelSrc = image.NewUniform(b.labelColour)

	countdownSample := maxCountdownSample(formatCountdownText(b.target.Sub(b.datasource.GetData().(time.Time)), b.showSeconds, b.expiredText), b.cachedHasDays, b.showSeconds, b.expiredText)
	labelText := b.renderLabel()
	if labelText == "" {
		face, err := configuredTextFace(countdownSample, b.cachedInner.Dx(), b.cachedInner.Dy(), b.fontOptions)
		if err != nil {
			return fmt.Errorf("countdown: %w", err)
		}
		b.cachedCountdownFace = face
		metrics := b.cachedCountdownFace.Metrics()
		b.cachedCountdownAscent = metrics.Ascent.Ceil()
		b.cachedCountdownDescent = metrics.Descent.Ceil()
		b.cachedCountdownHeight = (metrics.Ascent + metrics.Descent).Ceil()
		b.cachedCombinedHeight = b.cachedCountdownHeight
		return nil
	}

	countdownFace, labelFace, err := configuredStackedTextFaces(countdownSample, labelText, b.cachedInner.Dx(), b.cachedInner.Dy(), b.labelScale, b.lineGap, b.fontOptions, b.labelFontOptions, true)
	if err != nil {
		return fmt.Errorf("countdown: %w", err)
	}
	b.cachedCountdownFace, b.cachedLabelFace = countdownFace, labelFace
	if b.countdownLayout == "auto" && b.cachedHasDays && !hasFontOptions(b.fontOptions) && !hasFontOptions(b.labelFontOptions) {
		parts := strings.SplitN(countdownSample, " ", 2)
		if len(parts) == 2 {
			bestHeight := countdownFace.Metrics().Height.Ceil()
			for _, style := range []fonts.PixelFontStyle{fonts.PixelFontDotMatrix, fonts.PixelFontCondensed} {
				for scale := 1; scale <= b.cachedInner.Dy(); scale++ {
					top := faceAtScale(style, scale)
					bottom := faceAtScale(fonts.PixelFontDotMatrix, roundedScale(float64(scale), b.labelScale))
					th, bh := top.Metrics().Height.Ceil(), bottom.Metrics().Height.Ceil()
					if b.icon != nil && b.iconPlacement == "title" {
						bh = max(8, bh)
					}
					lines := wrapTextLines(bottom, labelText, b.cachedLabelRect.Dx())
					height := 2*th + b.lineGap + len(lines)*(bh+b.lineGap)
					if th > bestHeight && height <= b.cachedInner.Dy() && (b.labelScale >= 1 || bh <= th) && font.MeasureString(top, parts[0]).Ceil() <= b.cachedInner.Dx() && font.MeasureString(top, parts[1]).Ceil() <= b.cachedInner.Dx() {
						b.cachedCountdownFace.Close()
						b.cachedLabelFace.Close()
						b.cachedCountdownFace, b.cachedLabelFace = top, bottom
						b.cachedSplit, bestHeight = true, th
					} else {
						top.Close()
						bottom.Close()
					}
					if th > b.cachedInner.Dy() {
						break
					}
				}
			}
		}
	}

	countdownMetrics := b.cachedCountdownFace.Metrics()
	labelMetrics := b.cachedLabelFace.Metrics()
	b.cachedLabelLines = wrapTextLines(b.cachedLabelFace, labelText, b.cachedLabelRect.Dx())
	b.cachedCountdownAscent = countdownMetrics.Ascent.Ceil()
	b.cachedCountdownDescent = countdownMetrics.Descent.Ceil()
	b.cachedCountdownHeight = (countdownMetrics.Ascent + countdownMetrics.Descent).Ceil()
	b.cachedLabelAscent = labelMetrics.Ascent.Ceil()
	b.cachedLabelHeight = (labelMetrics.Ascent + labelMetrics.Descent).Ceil()
	if b.icon != nil && b.iconPlacement == "title" && b.cachedLabelHeight < 8 {
		b.cachedLabelAscent += (8 - b.cachedLabelHeight) / 2
		b.cachedLabelHeight = 8
	}

	countdownHeight := b.cachedCountdownHeight
	if b.cachedSplit {
		countdownHeight = 2*b.cachedCountdownHeight + b.lineGap
	}
	available := b.cachedInner.Dy() - countdownHeight - b.lineGap
	maxLines := max(0, (available+b.lineGap)/(b.cachedLabelHeight+b.lineGap))
	if len(b.cachedLabelLines) > maxLines {
		b.cachedLabelLines = b.cachedLabelLines[:maxLines]
		if maxLines > 0 {
			b.cachedLabelLines[maxLines-1] = truncateText(b.cachedLabelFace, b.cachedLabelLines[maxLines-1]+"...", b.cachedLabelRect.Dx())
		}
	}
	b.cachedCombinedHeight = countdownHeight
	if len(b.cachedLabelLines) > 0 {
		b.cachedCombinedHeight += b.lineGap + len(b.cachedLabelLines)*b.cachedLabelHeight + (len(b.cachedLabelLines)-1)*b.lineGap
	}
	return nil
}

func (b *CountdownBoard) renderLabel() string {
	if b.label == "" {
		return ""
	}
	if b.labelUppercase {
		return strings.ToUpper(b.label)
	}
	return b.label
}

func parseCountdownTarget(raw string, location *time.Location) (time.Time, error) {
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006-01-02",
	}

	for _, layout := range layouts {
		if strings.Contains(layout, "Z07:00") {
			if t, err := time.Parse(layout, raw); err == nil {
				return t, nil
			}
			continue
		}

		loc := location
		if loc == nil {
			loc = time.Local
		}
		if t, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return t, nil
		}
	}

	return time.Time{}, fmt.Errorf("countdown: unsupported target format %q", raw)
}

func formatCountdownText(remaining time.Duration, showSeconds bool, expiredText string) string {
	if remaining <= 0 {
		return expiredText
	}

	totalSeconds := int64(remaining / time.Second)
	days := totalSeconds / 86400
	hours := (totalSeconds % 86400) / 3600
	minutes := (totalSeconds % 3600) / 60
	seconds := totalSeconds % 60

	if days > 0 {
		if showSeconds {
			return fmt.Sprintf("%dd %02d:%02d:%02d", days, hours, minutes, seconds)
		}
		return fmt.Sprintf("%dd %02d:%02d", days, hours, minutes)
	}

	totalHours := totalSeconds / 3600
	if showSeconds {
		return fmt.Sprintf("%02d:%02d:%02d", totalHours, minutes, seconds)
	}
	return fmt.Sprintf("%02d:%02d", totalHours, minutes)
}

func maxCountdownSample(currentText string, hasDays, showSeconds bool, expiredText string) string {
	sample := "23:59"
	if showSeconds {
		sample = "23:59:59"
	}
	if hasDays {
		sample = "999d " + sample
	}
	if len(currentText) > len(sample) {
		sample = currentText
	}
	if len(expiredText) > len(sample) {
		return expiredText
	}
	return sample
}

func drawTextLine(dst draw.Image, face font.Face, src image.Image, text string, x, y int) {
	d := font.Drawer{
		Dst:  dst,
		Src:  src,
		Face: face,
		Dot:  fixed.P(x, y),
	}
	d.DrawString(text)
}
