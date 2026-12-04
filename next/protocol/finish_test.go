package protocol

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestFitFinishKeepsWhatFits(t *testing.T) {
	ev := llm.Event{Type: llm.EventFinish, Raw: []byte(`{"a":1}`),
		Sources: llm.Sources{{URL: "https://s.example/1"}}, CodeExecutions: llm.CodeExecutions{{Code: "print(1)"}}}
	if _, cut := FitFinish(&ev); cut || len(ev.Sources) != 1 || len(ev.CodeExecutions) != 1 {
		t.Fatalf("a small finish was changed: cut=%v %+v", cut, ev)
	}
}

func TestFitFinishLeavesRunsOutBeforeSources(t *testing.T) {
	ev := llm.Event{Type: llm.EventFinish, Raw: []byte(strings.Repeat("x", MaxFrame-FrameHeadroom-2<<20)),
		Sources:        llm.Sources{{URL: "https://s.example/1", Title: strings.Repeat("t", 1<<20)}},
		CodeExecutions: llm.CodeExecutions{{Code: strings.Repeat("c", 3<<20)}}}
	loss, cut := FitFinish(&ev)
	if !cut || loss.Kind != llm.LossDropped {
		t.Fatalf("cut=%v loss=%+v", cut, loss)
	}
	if len(ev.Sources) != 1 {
		t.Errorf("sources = %d, want them kept: they fit once the runs are left out", len(ev.Sources))
	}
	if len(ev.CodeExecutions) != 1 || ev.CodeExecutions[0] != (llm.CodeExecution{FilesOmitted: true}) {
		t.Errorf("runs = %+v, want the one record that says they were left out", ev.CodeExecutions)
	}
	if n := JSONSize(ev); n > MaxFrame {
		t.Errorf("finish is %d bytes, over MaxFrame", n)
	}
}

func TestFitFinishNamesWhatItLeftOutAndNothingElse(t *testing.T) {
	ev := llm.Event{Type: llm.EventFinish, Raw: []byte(strings.Repeat("x", MaxFrame-FrameHeadroom+1<<20))}
	if loss, cut := FitFinish(&ev); cut {
		t.Errorf("loss %+v for a reply with no runs and no sources", loss)
	}
	ev = llm.Event{Type: llm.EventFinish, Raw: []byte(strings.Repeat("x", MaxFrame-FrameHeadroom-1<<20)),
		CodeExecutions: llm.CodeExecutions{{Code: strings.Repeat("c", 2<<20)}}}
	loss, cut := FitFinish(&ev)
	if !cut || !strings.Contains(loss.Detail, "code execution runs") || strings.Contains(loss.Detail, "sources") {
		t.Errorf("cut=%v loss=%+v, want one that names the runs only", cut, loss)
	}
}

func TestFitFinishLeavesARawThatAloneOverflowsToRawParts(t *testing.T) {
	ev := llm.Event{Type: llm.EventFinish, Raw: []byte(strings.Repeat("x", MaxFrame+1<<20)),
		Sources: llm.Sources{{URL: "https://s.example/1"}}, CodeExecutions: llm.CodeExecutions{{Code: "print(1)"}}}
	if loss, cut := FitFinish(&ev); cut || len(ev.Sources) != 1 || len(ev.CodeExecutions) != 1 || ev.CodeExecutions[0].Code != "print(1)" {
		t.Errorf("cut=%v loss=%+v sources=%d runs=%+v; want the sources and runs kept, since leaving them out would not make the raw fit", cut, loss, len(ev.Sources), ev.CodeExecutions)
	}
}

func TestFitFinishCountsAndLeavesOutSearchQueriesWithSources(t *testing.T) {
	query := strings.Repeat("q", 2<<20)
	ev := llm.Event{Type: llm.EventFinish, Raw: []byte(strings.Repeat("x", MaxFrame-FrameHeadroom-1<<20)),
		Sources: llm.Sources{{URL: "https://s.example/1"}}, SearchQueries: []string{query}}
	loss, cut := FitFinish(&ev)
	if !cut || loss.Kind != llm.LossDropped || !strings.Contains(loss.Detail, "sources") {
		t.Fatalf("cut=%v loss=%+v, want one that names the sources", cut, loss)
	}
	if ev.Sources != nil || ev.SearchQueries != nil {
		t.Errorf("kept %d sources and %d queries, want both left out", len(ev.Sources), len(ev.SearchQueries))
	}
}

func TestFitFinishNamesTheSearchDataItLeftOut(t *testing.T) {
	sources := llm.Sources{{URL: "https://s.example/1"}}
	queries := []string{"oslo weather"}
	runs := llm.CodeExecutions{{Code: "print(1)"}}
	for _, tc := range []struct {
		name    string
		sources llm.Sources
		queries []string
		runs    llm.CodeExecutions
		want    string
	}{
		{"sources", sources, nil, nil, "sources"},
		{"queries", nil, queries, nil, "search queries"},
		{"both", sources, queries, nil, "sources and search queries"},
		{"runs and both", sources, queries, runs, "code execution runs, sources and search queries"},
	} {
		ev := llm.Event{Type: llm.EventFinish, Raw: []byte(strings.Repeat("x", MaxFrame-FrameHeadroom)),
			Sources: tc.sources, SearchQueries: tc.queries, CodeExecutions: tc.runs}
		loss, cut := FitFinish(&ev)
		want := "the reply's " + tc.want + " are left out: with the reply they would not fit one protocol frame"
		if !cut || loss.Detail != want {
			t.Errorf("%s: cut=%v detail = %q, want %q", tc.name, cut, loss.Detail, want)
		}
	}
}
