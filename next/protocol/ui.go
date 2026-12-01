package protocol

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// UIMinor is the minor version that adds UI pieces: the ui.data frame on the attach connection.
const UIMinor = 43

// Frame types on the attach connection since minor version 43.
const (
	// TypeUIData asks the program for one of its pieces' data: Piece names a piece its manifest
	// declares, Params the place it is shown for (PieceParams), under an ID of core's.
	TypeUIData = "ui.data"
	// TypeUIDataResult is the program's answer to a ui.data frame, with its ID and either Result
	// (a PieceReply) or Error.
	TypeUIDataResult = "ui.data.result"
)

// Limits of ui.data calls: core waits for at most MaxPieceCallsWaiting of a program's ui.data
// calls at once, and for each call's answer at most PieceCallLimit.
const (
	MaxPieceCallsWaiting = 16
	PieceCallLimit       = 10 * time.Second
)

// EventPiecesChanged says the pieces of some slots changed: data is PiecesChanged.
const EventPiecesChanged = "pieces.changed"

// PiecesChanged is the data of a pieces.changed event.
type PiecesChanged struct {
	Slots []string `json:"slots"`
}

// Piece shapes: how the UI draws a piece's data.
const (
	ShapeStat        = "stat"
	ShapeMeters      = "meters"
	ShapeList        = "list"
	ShapeChart       = "chart"
	ShapeAnnotations = "annotations"
)

// Shapes lists every piece shape.
var Shapes = []string{ShapeStat, ShapeMeters, ShapeList, ShapeChart, ShapeAnnotations}

// ToneNeutral is a piece's tone besides the notification tones. Themes map tones to colours;
// data never carries colours.
const ToneNeutral = "neutral"

// Tones lists the tones a piece may give a value.
var Tones = []string{ToneNeutral, ToneGood, ToneWarn, ToneBad, ToneInfo}

// Chart kinds.
const (
	ChartLine = "line"
	ChartBar  = "bar"
	ChartArea = "area"
)

// Limits of a piece's data.
const (
	MaxPieceBytes  = 256 << 10
	MaxPieceItems  = 200
	MaxChartSeries = 4
	MaxChartPoints = 500
	MaxPieceLabel  = 80
	MaxPieceDetail = 300
	MaxPieceUnit   = 16
	MaxPieceBadge  = 32
	MaxPieceHref   = 512
)

// PieceParams is what a ui.data frame says about where the piece is shown: the account of an
// account.detail slot, the request of a request.detail slot. Empty in the other slots.
type PieceParams struct {
	Account string `json:"account,omitempty"`
	Request string `json:"request,omitempty"`
}

// PieceReply is a ui.data.result's Result: the piece's shape, which must be the one its manifest
// declares, and its data in that shape.
type PieceReply struct {
	Shape string          `json:"shape"`
	Data  json.RawMessage `json:"data"`
}

// PieceData is a piece's data in one of the shapes.
type PieceData interface {
	PieceShape() string
}

// Stat is one number with its label: "3 keys removed today".
type Stat struct {
	Value float64  `json:"value"`
	Unit  string   `json:"unit,omitempty"`
	Label string   `json:"label"`
	Delta *float64 `json:"delta,omitempty"`
	Tone  string   `json:"tone,omitempty"`
}

// Meters are bars that fill toward a limit, with the fields of a quota window. Each sets
// UsedPercent, or Used with Limit.
type Meters struct {
	Items []Meter `json:"items"`
}

type Meter struct {
	Label       string   `json:"label"`
	UsedPercent *float64 `json:"used_percent,omitempty"`
	Used        *float64 `json:"used,omitempty"`
	Limit       *float64 `json:"limit,omitempty"`
	Unit        string   `json:"unit,omitempty"`
	// ResetsAt is when the meter empties, in Unix seconds.
	ResetsAt int64  `json:"resets_at,omitempty"`
	Tone     string `json:"tone,omitempty"`
}

// List is a list of short entries. An Href is a place in the UI: it starts with "#/".
type List struct {
	Items []ListItem `json:"items"`
}

type ListItem struct {
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	Badge  string `json:"badge,omitempty"`
	Tone   string `json:"tone,omitempty"`
	Href   string `json:"href,omitempty"`
}

// Chart is up to MaxChartSeries series of up to MaxChartPoints points, each [t, v] with t in
// Unix seconds.
type Chart struct {
	Kind   string        `json:"kind"`
	Unit   string        `json:"unit"`
	Series []ChartSeries `json:"series"`
}

type ChartSeries struct {
	Label  string       `json:"label"`
	Points [][2]float64 `json:"points"`
}

// Annotations are labelled values about one thing, such as a request.
type Annotations struct {
	Items []Annotation `json:"items"`
}

type Annotation struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Tone  string `json:"tone,omitempty"`
}

func (Stat) PieceShape() string        { return ShapeStat }
func (Meters) PieceShape() string      { return ShapeMeters }
func (List) PieceShape() string        { return ShapeList }
func (Chart) PieceShape() string       { return ShapeChart }
func (Annotations) PieceShape() string { return ShapeAnnotations }

// CheckPiece reports why data is not a piece of the shape, or nil when it is: a JSON object of
// the shape's fields and no others, within the limits above, with known tones. A field is either
// left out or of its type: null is refused anywhere. A stat needs value and label, and meters, a
// list and annotations need items, which may be empty; each chart point is exactly [t, v].
func CheckPiece(shape string, data json.RawMessage) error {
	if len(data) > MaxPieceBytes {
		return fmt.Errorf("the data is larger than %d KiB", MaxPieceBytes>>10)
	}
	switch shape {
	case ShapeStat:
		return decodePiece[Stat](data, "value")
	case ShapeMeters:
		return decodePiece[Meters](data, "items")
	case ShapeList:
		return decodePiece[List](data, "items")
	case ShapeChart:
		if err := decodePiece[Chart](data); err != nil {
			return err
		}
		return checkPointPairs(data)
	case ShapeAnnotations:
		return decodePiece[Annotations](data, "items")
	}
	return fmt.Errorf("%q is not a piece shape (%s)", shape, strings.Join(Shapes, ", "))
}

func decodePiece[T interface{ check() error }](data json.RawMessage, required ...string) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("the data is not a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var v T
	if err := dec.Decode(&v); err != nil {
		return fmt.Errorf("the data does not fit the shape: %w", err)
	}
	if dec.More() {
		return errors.New("the data has more after its JSON object")
	}
	var fields map[string]any
	if err := json.Unmarshal(trimmed, &fields); err != nil {
		return fmt.Errorf("the data does not fit the shape: %w", err)
	}
	if at := nullAt(fields, ""); at != "" {
		return fmt.Errorf("%s is null: leave a field out instead of setting it to null", at)
	}
	for _, name := range required {
		if _, ok := fields[name]; !ok {
			return fmt.Errorf("%s must be set", name)
		}
	}
	return v.check()
}

func nullAt(v any, at string) string {
	switch v := v.(type) {
	case nil:
		return cmp.Or(at, "the data")
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(v)) {
			if found := nullAt(v[k], strings.TrimPrefix(at+"."+k, ".")); found != "" {
				return found
			}
		}
	case []any:
		for i, item := range v {
			if found := nullAt(item, fmt.Sprintf("%s[%d]", at, i)); found != "" {
				return found
			}
		}
	}
	return ""
}

func checkPointPairs(data json.RawMessage) error {
	var raw struct {
		Series []struct {
			Points []json.RawMessage `json:"points"`
		} `json:"series"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("the data does not fit the shape: %w", err)
	}
	for i, s := range raw.Series {
		for j, p := range s.Points {
			var pair []json.RawMessage
			if err := json.Unmarshal(p, &pair); err != nil || len(pair) != 2 {
				return fmt.Errorf("series[%d].points[%d] must be two numbers, [t, v]", i, j)
			}
		}
	}
	return nil
}

func (s Stat) check() error {
	if err := checkNumber("value", s.Value); err != nil {
		return err
	}
	if s.Delta != nil {
		if err := checkNumber("delta", *s.Delta); err != nil {
			return err
		}
	}
	return errors.Join(checkText("label", s.Label, MaxPieceLabel, true), checkText("unit", s.Unit, MaxPieceUnit, false), checkTone("tone", s.Tone))
}

func (m Meters) check() error {
	if len(m.Items) > MaxPieceItems {
		return fmt.Errorf("items has more than %d entries", MaxPieceItems)
	}
	for i, it := range m.Items {
		at := fmt.Sprintf("items[%d].", i)
		if it.UsedPercent == nil && it.Used == nil {
			return fmt.Errorf("%sused_percent or used must be set", at)
		}
		if it.UsedPercent != nil && (math.IsNaN(*it.UsedPercent) || *it.UsedPercent < 0 || *it.UsedPercent > 100) {
			return fmt.Errorf("%sused_percent must be from 0 to 100", at)
		}
		if it.Used != nil && (math.IsInf(*it.Used, 0) || *it.Used < 0) {
			return fmt.Errorf("%sused must be a number of 0 or more", at)
		}
		if it.Limit != nil && (math.IsInf(*it.Limit, 0) || *it.Limit <= 0) {
			return fmt.Errorf("%slimit must be a number above 0", at)
		}
		if it.UsedPercent == nil && it.Limit == nil {
			return fmt.Errorf("%sused needs limit, or set used_percent", at)
		}
		if it.ResetsAt < 0 {
			return fmt.Errorf("%sresets_at must be a time in Unix seconds", at)
		}
		if err := errors.Join(checkText(at+"label", it.Label, MaxPieceLabel, true), checkText(at+"unit", it.Unit, MaxPieceUnit, false), checkTone(at+"tone", it.Tone)); err != nil {
			return err
		}
	}
	return nil
}

func (l List) check() error {
	if len(l.Items) > MaxPieceItems {
		return fmt.Errorf("items has more than %d entries", MaxPieceItems)
	}
	for i, it := range l.Items {
		at := fmt.Sprintf("items[%d].", i)
		if err := errors.Join(checkText(at+"title", it.Title, MaxPieceLabel, true), checkText(at+"detail", it.Detail, MaxPieceDetail, false),
			checkText(at+"badge", it.Badge, MaxPieceBadge, false), checkTone(at+"tone", it.Tone), checkHref(at+"href", it.Href)); err != nil {
			return err
		}
	}
	return nil
}

func (c Chart) check() error {
	if c.Kind != ChartLine && c.Kind != ChartBar && c.Kind != ChartArea {
		return fmt.Errorf("kind must be %s, %s or %s", ChartLine, ChartBar, ChartArea)
	}
	if err := checkText("unit", c.Unit, MaxPieceUnit, false); err != nil {
		return err
	}
	if len(c.Series) == 0 || len(c.Series) > MaxChartSeries {
		return fmt.Errorf("series must have 1 to %d entries", MaxChartSeries)
	}
	for i, s := range c.Series {
		at := fmt.Sprintf("series[%d].", i)
		if err := checkText(at+"label", s.Label, MaxPieceLabel, true); err != nil {
			return err
		}
		if len(s.Points) > MaxChartPoints {
			return fmt.Errorf("%spoints has more than %d points", at, MaxChartPoints)
		}
		for j, p := range s.Points {
			if p[0] <= 0 || p[0] != math.Trunc(p[0]) || p[0] > math.MaxInt64/2 {
				return fmt.Errorf("%spoints[%d]: the time must be whole Unix seconds", at, j)
			}
			if err := checkNumber(fmt.Sprintf("%spoints[%d] value", at, j), p[1]); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a Annotations) check() error {
	if len(a.Items) > MaxPieceItems {
		return fmt.Errorf("items has more than %d entries", MaxPieceItems)
	}
	for i, it := range a.Items {
		at := fmt.Sprintf("items[%d].", i)
		if err := errors.Join(checkText(at+"label", it.Label, MaxPieceLabel, true), checkText(at+"value", it.Value, MaxPieceDetail, true), checkTone(at+"tone", it.Tone)); err != nil {
			return err
		}
	}
	return nil
}

func checkNumber(field string, v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("%s must be a number", field)
	}
	return nil
}

func checkText(field, s string, limit int, required bool) error {
	switch {
	case s == "" && required:
		return fmt.Errorf("%s must be set", field)
	case !utf8.ValidString(s) || strings.ContainsFunc(s, unicode.IsControl):
		return fmt.Errorf("%s must be one line of text", field)
	case utf8.RuneCountInString(s) > limit:
		return fmt.Errorf("%s is longer than %d characters", field, limit)
	}
	return nil
}

func checkTone(field, tone string) error {
	for _, t := range Tones {
		if tone == "" || tone == t {
			return nil
		}
	}
	return fmt.Errorf("%s must be one of %s", field, strings.Join(Tones, ", "))
}

func checkHref(field, href string) error {
	if href == "" {
		return nil
	}
	if !strings.HasPrefix(href, "#/") || len(href) > MaxPieceHref || strings.ContainsFunc(href, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		return fmt.Errorf("%s must be a place in pluxy's UI starting with #/, of at most %d bytes", field, MaxPieceHref)
	}
	return nil
}
