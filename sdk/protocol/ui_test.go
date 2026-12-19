package protocol

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func items(n int, item string) string {
	return "[" + strings.TrimSuffix(strings.Repeat(item+",", n), ",") + "]"
}

func points(n int) string {
	p := make([]string, n)
	for i := range p {
		p[i] = fmt.Sprintf("[%d,1]", 1764000000+i)
	}
	return "[" + strings.Join(p, ",") + "]"
}

func TestCheckPieceTakesAGoodValueOfEachShape(t *testing.T) {
	for shape, data := range map[string]string{
		ShapeStat:        `{"value":3,"unit":"keys","label":"keys removed today","delta":-1.5,"tone":"good"}`,
		ShapeMeters:      `{"items":[{"label":"5 hours","used_percent":42.5,"resets_at":1764003600,"tone":"warn"},{"label":"Week","used":120,"limit":400,"unit":"req"}]}`,
		ShapeList:        `{"items":[{"title":"alpha","detail":"Signed in.","badge":"pro","tone":"info","href":"#/accounts/alpha"}]}`,
		ShapeChart:       `{"kind":"bar","unit":"keys","series":[{"label":"Keys removed","points":[[1764000000,2],[1764086400,0]]}]}`,
		ShapeAnnotations: `{"items":[{"label":"Masked","value":"2 keys","tone":"bad"}]}`,
	} {
		if err := CheckPiece(shape, json.RawMessage(data)); err != nil {
			t.Errorf("%s %s: %v", shape, data, err)
		}
	}
}

func TestCheckPieceRefusals(t *testing.T) {
	long := func(n int) string { return strings.Repeat("x", n+1) }
	meter := `{"label":"m","used_percent":1}`
	for name, tc := range map[string]struct{ shape, data, want string }{
		"too large":             {ShapeStat, `{"label":"` + long(MaxPieceBytes) + `","value":1}`, "larger than 256 KiB"},
		"unknown shape":         {"table", `{}`, `"table" is not a piece shape`},
		"not an object":         {ShapeStat, `[1]`, "not a JSON object"},
		"unknown field":         {ShapeStat, `{"value":1,"label":"l","colour":"red"}`, "does not fit the shape"},
		"number out of range":   {ShapeStat, `{"value":1e400,"label":"l"}`, "does not fit the shape"},
		"more after the object": {ShapeStat, `{"value":1,"label":"l"} {}`, "more after its JSON object"},
		"stat without label":    {ShapeStat, `{"value":1}`, "label must be set"},
		"stat without value":    {ShapeStat, `{"label":"l"}`, "value must be set"},
		"stat label too long":   {ShapeStat, `{"value":1,"label":"` + long(MaxPieceLabel) + `"}`, "label is longer than 80 characters"},
		"stat label two lines":  {ShapeStat, `{"value":1,"label":"a\nb"}`, "label must be one line of text"},
		"stat unit too long":    {ShapeStat, `{"value":1,"label":"l","unit":"` + long(MaxPieceUnit) + `"}`, "unit is longer than 16 characters"},
		"stat unknown tone":     {ShapeStat, `{"value":1,"label":"l","tone":"red"}`, "tone must be one of"},
		"too many meters":       {ShapeMeters, `{"items":` + items(MaxPieceItems+1, meter) + `}`, "more than 200 entries"},
		"meter without use":     {ShapeMeters, `{"items":[{"label":"m"}]}`, "items[0].used_percent or used must be set"},
		"meter over 100%":       {ShapeMeters, `{"items":[{"label":"m","used_percent":101}]}`, "used_percent must be from 0 to 100"},
		"meter used below 0":    {ShapeMeters, `{"items":[{"label":"m","used":-1,"limit":2}]}`, "used must be a number of 0 or more"},
		"meter limit 0":         {ShapeMeters, `{"items":[{"label":"m","used":1,"limit":0}]}`, "limit must be a number above 0"},
		"meter used, no limit":  {ShapeMeters, `{"items":[{"label":"m","used":1}]}`, "used needs limit"},
		"meter resets before 0": {ShapeMeters, `{"items":[{"label":"m","used_percent":1,"resets_at":-1}]}`, "resets_at must be a time"},
		"meter without label":   {ShapeMeters, `{"items":[{"used_percent":1}]}`, "items[0].label must be set"},
		"too many list items":   {ShapeList, `{"items":` + items(MaxPieceItems+1, `{"title":"t"}`) + `}`, "more than 200 entries"},
		"list item no title":    {ShapeList, `{"items":[{"detail":"d"}]}`, "items[0].title must be set"},
		"list detail too long":  {ShapeList, `{"items":[{"title":"t","detail":"` + long(MaxPieceDetail) + `"}]}`, "detail is longer than 300 characters"},
		"list badge too long":   {ShapeList, `{"items":[{"title":"t","badge":"` + long(MaxPieceBadge) + `"}]}`, "badge is longer than 32 characters"},
		"href outside the UI":   {ShapeList, `{"items":[{"title":"t","href":"https://example.com"}]}`, "must be a place in pluxy's UI"},
		"href with a space":     {ShapeList, `{"items":[{"title":"t","href":"#/a b"}]}`, "must be a place in pluxy's UI"},
		"href too long":         {ShapeList, `{"items":[{"title":"t","href":"#/` + long(MaxPieceHref) + `"}]}`, "must be a place in pluxy's UI"},
		"chart kind":            {ShapeChart, `{"kind":"pie","unit":"","series":[{"label":"s","points":[]}]}`, "kind must be line, bar or area"},
		"chart unit too long":   {ShapeChart, `{"kind":"line","unit":"` + long(MaxPieceUnit) + `","series":[{"label":"s","points":[]}]}`, "unit is longer"},
		"chart no series":       {ShapeChart, `{"kind":"line","unit":"","series":[]}`, "series must have 1 to 4 entries"},
		"chart five series":     {ShapeChart, `{"kind":"line","unit":"","series":` + items(MaxChartSeries+1, `{"label":"s","points":[]}`) + `}`, "series must have 1 to 4 entries"},
		"series without label":  {ShapeChart, `{"kind":"line","unit":"","series":[{"points":[]}]}`, "series[0].label must be set"},
		"too many points":       {ShapeChart, `{"kind":"line","unit":"","series":[{"label":"s","points":` + points(MaxChartPoints+1) + `}]}`, "more than 500 points"},
		"point at time 0":       {ShapeChart, `{"kind":"line","unit":"","series":[{"label":"s","points":[[0,1]]}]}`, "points[0]: the time must be whole Unix seconds"},
		"point at a fraction":   {ShapeChart, `{"kind":"line","unit":"","series":[{"label":"s","points":[[1764000000.5,1]]}]}`, "the time must be whole Unix seconds"},
		"point far ahead":       {ShapeChart, `{"kind":"line","unit":"","series":[{"label":"s","points":[[1e19,1]]}]}`, "the time must be whole Unix seconds"},
		"too many annotations":  {ShapeAnnotations, `{"items":` + items(MaxPieceItems+1, `{"label":"l","value":"v"}`) + `}`, "more than 200 entries"},
		"annotation no value":   {ShapeAnnotations, `{"items":[{"label":"l"}]}`, "items[0].value must be set"},
		"annotation too long":   {ShapeAnnotations, `{"items":[{"label":"l","value":"` + long(MaxPieceDetail) + `"}]}`, "value is longer than 300 characters"},
		"annotation tone":       {ShapeAnnotations, `{"items":[{"label":"l","value":"v","tone":"loud"}]}`, "items[0].tone must be one of"},
	} {
		t.Run(name, func(t *testing.T) {
			err := CheckPiece(tc.shape, json.RawMessage(tc.data))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("CheckPiece(%s) = %v, want an error containing %q", tc.shape, err, tc.want)
			}
		})
	}
}

func TestCheckPieceAgreesWithTheSharedCases(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "pieces.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name  string          `json:"name"`
		Shape string          `json:"shape"`
		Data  json.RawMessage `json:"data"`
		OK    bool            `json:"ok"`
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("testdata/pieces.json holds no cases")
	}
	for _, tc := range cases {
		err := CheckPiece(tc.Shape, tc.Data)
		switch {
		case tc.OK && err != nil:
			t.Errorf("%s: CheckPiece(%s, %s) = %v, want it taken", tc.Name, tc.Shape, tc.Data, err)
		case !tc.OK && err == nil:
			t.Errorf("%s: CheckPiece(%s, %s) took it, want it refused", tc.Name, tc.Shape, tc.Data)
		}
	}
}

func TestEachShapeTypeNamesItsShape(t *testing.T) {
	for _, d := range []PieceData{Stat{}, Meters{}, List{}, Chart{}, Annotations{}} {
		b, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		if err := CheckPiece(d.PieceShape(), b); err != nil && strings.Contains(err.Error(), "does not fit the shape") {
			t.Errorf("%T encodes to %s, which does not decode as shape %s: %v", d, b, d.PieceShape(), err)
		}
	}
}
