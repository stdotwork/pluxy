package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func eventsServer(t *testing.T, frames string, gotTypes *string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gotTypes != nil {
			*gotTypes = r.URL.Query().Get("types")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte(frames))
	}))
	t.Cleanup(srv.Close)
	return srv
}

const eventsReady = "id: 0\nevent: ready\ndata: {\"id\":0,\"type\":\"ready\",\"at\":\"2026-12-01T10:00:00Z\"}\n\n"

func packageEvent(id int, data string) string {
	return "id: 1\nevent: package.changed\ndata: {\"id\":" + string(rune('0'+id)) + ",\"type\":\"package.changed\",\"at\":\"2026-12-01T10:00:02Z\",\"data\":" + data + "}\n\n"
}

func TestEventsPrintsOneLinePerEventAndSaysWhenCoreEndsTheStream(t *testing.T) {
	var types string
	srv := eventsServer(t, eventsReady+
		packageEvent(1, `{"id":"acme/sunset","version":"1.0.0","old_state":"not_installed","state":"active"}`)+
		packageEvent(2, `{"id":"acme/sunset","version":"1.0.0","old_state":"active","state":"failed","error":"it broke"}`)+
		"data: {\"id\":3,\"type\":\"other.thing\",\"at\":\"2026-12-01T10:00:03Z\",\"lost\":4,\"data\":{\"n\":1}}\n\n",
		&types)

	out, errOut, code := runWithTerminals(srv, false, false, nil, "events", "--type", "package.changed,other.thing", "--type", "x")
	if code != exitFailed {
		t.Fatalf("exit %d, want %d once core ends the stream (out %q, err %q)", code, exitFailed, out, errOut)
	}
	if types != "package.changed,other.thing,x" {
		t.Errorf("types sent = %q", types)
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("stdout has %d lines, want 3:\n%s", len(lines), out)
	}
	for i, want := range []string{
		"  package.changed  acme/sunset 1.0.0  not_installed → active",
		"  package.changed  acme/sunset 1.0.0  active → failed: it broke",
		"  other.thing  {\"n\":1}",
	} {
		if !strings.Contains(lines[i], want) {
			t.Errorf("line %d = %q, want it to contain %q", i, lines[i], want)
		}
	}
	for _, want := range []string{"listening for events; Ctrl-C stops", "4 events were dropped", "core ended the event stream"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut)
		}
	}
}

func TestEventsJSONPrintsEachEnvelopeAndNoReadyLine(t *testing.T) {
	srv := eventsServer(t, eventsReady+packageEvent(1, `{"id":"acme/sunset","old_state":"active","state":"disabled"}`), nil)
	out, errOut, code := runWithTerminals(srv, false, false, nil, "events", "--json")
	if code != exitFailed {
		t.Fatalf("exit %d, want %d (err %q)", code, exitFailed, errOut)
	}
	want := `{"id":1,"type":"package.changed","at":"2026-12-01T10:00:02Z","data":{"id":"acme/sunset","old_state":"active","state":"disabled"}}` + "\n"
	if out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
	if strings.Contains(errOut, "listening") {
		t.Errorf("stderr has the listening line in --json mode: %q", errOut)
	}
}

func TestEventsEscapesTextFromCoreOnATerminal(t *testing.T) {
	q := mustJSONString(t, foreignSample)
	srv := eventsServer(t, eventsReady+packageEvent(1, `{"id":`+q+`,"version":`+q+`,"old_state":`+q+`,"state":`+q+`,"error":`+q+`}`), nil)
	for _, terminal := range []bool{true, false} {
		out, _, _ := runWithTerminalsTTY(srv, terminal, terminal, false, nil, "events")
		if terminal {
			assertNoRawControls(t, "stdout", out)
		}
		want := expandForeign("{cell} {cell}  {cell} → {cell}: {cell}\n", terminal)
		if !strings.Contains(out, want) {
			t.Errorf("terminal=%v: stdout lacks %q:\n%q", terminal, want, out)
		}
	}
}

func TestEventsRefusesAnEmptyType(t *testing.T) {
	srv := eventsServer(t, "", nil)
	if _, _, code := runWithTerminals(srv, false, false, nil, "events", "--type", ""); code != exitUsage {
		t.Errorf("exit %d, want %d", code, exitUsage)
	}
}
