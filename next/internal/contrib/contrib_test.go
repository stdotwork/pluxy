package contrib

import (
	"context"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

type editStep struct {
	edit  Edit
	calls int
}

func (s *editStep) ReplyEdit(context.Context, *Reply) Edit {
	s.calls++
	return s.edit
}

func text(s string) llm.Event { return llm.Event{Type: llm.EventTextDelta, Delta: s} }

func appends(suffix string) Edit {
	return func(ev llm.Event, emit func(llm.Event)) {
		if ev.Type == llm.EventTextDelta {
			ev.Delta += suffix
		}
		emit(ev)
	}
}

func run(edit Edit, in ...llm.Event) []llm.Event {
	var out []llm.Event
	for _, ev := range in {
		edit(ev, func(e llm.Event) { out = append(out, e) })
	}
	return out
}

func deltas(evs []llm.Event) []string {
	var out []string
	for _, ev := range evs {
		out = append(out, ev.Type+":"+ev.Delta)
	}
	return out
}

func TestReplyEditChainsPackagesInRegistrationOrder(t *testing.T) {
	first := &editStep{edit: appends("-first")}
	second := &editStep{edit: appends("-second")}
	third := &editStep{edit: appends("-third")}
	r := New(Steps{ReplyEdit: []ReplyEditStep{first, second, third}})
	edit := r.ReplyEdit(context.Background(), &Reply{Model: "m"})
	if edit == nil {
		t.Fatal("no edit for three edit steps")
	}
	got := deltas(run(edit, text("x"), text("y")))
	want := []string{"text.delta:x-first-second-third", "text.delta:y-first-second-third"}
	if !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	for i, s := range []*editStep{first, second, third} {
		if s.calls != 1 {
			t.Fatalf("step %d was asked for its edit %d times, want once", i, s.calls)
		}
	}
}

func TestReplyEditFeedsTheOutputOfOneEditToTheNext(t *testing.T) {
	mask := &editStep{edit: func(ev llm.Event, emit func(llm.Event)) {
		if ev.Type == llm.EventTextDelta && ev.Delta == "secret" {
			ev.Delta = "masked"
		}
		emit(ev)
	}}
	seen := []string{}
	spy := &editStep{edit: func(ev llm.Event, emit func(llm.Event)) {
		seen = append(seen, ev.Delta)
		emit(ev)
	}}
	r := New(Steps{ReplyEdit: []ReplyEditStep{mask, spy}})
	edit := r.ReplyEdit(context.Background(), &Reply{})
	run(edit, text("secret"))
	if !slices.Equal(seen, []string{"masked"}) {
		t.Fatalf("the second edit saw %v, want the first edit's output [masked]", seen)
	}
}

func TestReplyEditDropsAnEventThatAnEditEmitsNothingFor(t *testing.T) {
	dropper := &editStep{edit: func(ev llm.Event, emit func(llm.Event)) {
		if ev.Delta != "drop" {
			emit(ev)
		}
	}}
	tagger := &editStep{edit: appends("!")}
	r := New(Steps{ReplyEdit: []ReplyEditStep{dropper, tagger}})
	edit := r.ReplyEdit(context.Background(), &Reply{})
	got := deltas(run(edit, text("a"), text("drop"), text("b")))
	want := []string{"text.delta:a!", "text.delta:b!"}
	if !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

func TestReplyEditDroppingInTheLastEditAlsoDrops(t *testing.T) {
	tagger := &editStep{edit: appends("!")}
	dropper := &editStep{edit: func(llm.Event, func(llm.Event)) {}}
	r := New(Steps{ReplyEdit: []ReplyEditStep{tagger, dropper}})
	edit := r.ReplyEdit(context.Background(), &Reply{})
	if got := run(edit, text("a"), text("b")); len(got) != 0 {
		t.Fatalf("events = %v, want none", deltas(got))
	}
}

func TestReplyEditPassesEveryEventAnEditEmitsOnToTheNextEdit(t *testing.T) {
	split := &editStep{edit: func(ev llm.Event, emit func(llm.Event)) {
		emit(text(ev.Delta + "1"))
		emit(text(ev.Delta + "2"))
	}}
	tagger := &editStep{edit: appends("!")}
	r := New(Steps{ReplyEdit: []ReplyEditStep{split, tagger}})
	edit := r.ReplyEdit(context.Background(), &Reply{})
	got := deltas(run(edit, text("a")))
	want := []string{"text.delta:a1!", "text.delta:a2!"}
	if !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

func TestReplyEditSkipsAStepWithNoEditForThisReply(t *testing.T) {
	none := &editStep{}
	tagger := &editStep{edit: appends("!")}
	r := New(Steps{ReplyEdit: []ReplyEditStep{none, tagger, none}})
	edit := r.ReplyEdit(context.Background(), &Reply{})
	if edit == nil {
		t.Fatal("no edit although one step has one")
	}
	if got := deltas(run(edit, text("a"))); !slices.Equal(got, []string{"text.delta:a!"}) {
		t.Fatalf("events = %v", got)
	}
}

func TestReplyEditIsNilWhenNoStepHasAnEdit(t *testing.T) {
	steps := map[string]Steps{
		"only a tap":               {Reply: []ReplyStep{tap{}}},
		"only a body step":         {Body: []BodyStep{bodyStep{}}},
		"edit steps with no edits": {ReplyEdit: []ReplyEditStep{&editStep{}, &editStep{}}},
	}
	for name, s := range steps {
		t.Run(name, func(t *testing.T) {
			if edit := New(s).ReplyEdit(context.Background(), &Reply{}); edit != nil {
				t.Fatal("got an edit, want nil so that events pass unchanged")
			}
		})
	}
}

func TestEditStepsCountTowardAnEmptyRegistry(t *testing.T) {
	if New(Steps{}) != nil {
		t.Fatal("empty steps made a registry")
	}
	if New(Steps{ReplyEdit: []ReplyEditStep{&editStep{}}}) == nil {
		t.Fatal("a registry with only an edit step was dropped")
	}
}

func TestStepsAddKeepsRegistrationOrderAcrossPackages(t *testing.T) {
	a, b := &editStep{edit: appends("-a")}, &editStep{edit: appends("-b")}
	var s Steps
	s.Add(Steps{ReplyEdit: []ReplyEditStep{a}})
	s.Add(Steps{ReplyEdit: []ReplyEditStep{b}})
	edit := New(s).ReplyEdit(context.Background(), &Reply{})
	if got := deltas(run(edit, text("x"))); !slices.Equal(got, []string{"text.delta:x-a-b"}) {
		t.Fatalf("events = %v", got)
	}
}

type tap struct{}

func (tap) Reply(context.Context, *Reply) func(llm.Event) { return func(llm.Event) {} }

type bodyStep struct{}

func (bodyStep) Body(context.Context, *Body) *llm.Error { return nil }
