package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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

func TestEventsPackageFilterIsSentToCore(t *testing.T) {
	var gotPkg, gotTypes string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPkg = r.URL.Query().Get("package")
		gotTypes = r.URL.Query().Get("types")
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte(eventsReady + packageEvent(1, `{"id":"pluxy/claude","old_state":"disabled","state":"active"}`)))
	}))
	t.Cleanup(srv.Close)

	out, _, code := runWithTerminals(srv, false, false, nil, "events", "--package", "pluxy/claude", "--type", "package.changed")
	if code != exitFailed || gotPkg != "pluxy/claude" || gotTypes != "package.changed" || !strings.Contains(out, "pluxy/claude") {
		t.Errorf("events --package: code %d, pkg %q, types %q, out %q", code, gotPkg, gotTypes, out)
	}
}

func eventFrame(typ, data string) string {
	return "id: 1\nevent: " + typ + "\ndata: {\"id\":1,\"type\":\"" + typ + "\",\"at\":\"2026-12-01T10:00:02Z\",\"data\":" + data + "}\n\n"
}

func TestEventsPrintsOneReadableLineForEachOtherType(t *testing.T) {
	until := time.Date(2026, 12, 1, 10, 5, 0, 0, time.UTC).Local().Format(time.DateTime)
	resets := time.Unix(1798797600, 0).Local().Format(time.DateTime)
	srv := eventsServer(t, eventsReady+
		eventFrame("request.started", `{"id":"20261201100000-ab","started_at":"2026-12-01T10:00:00Z","endpoint":"/v1/chat/completions","stream":true,"model":"m","key_id":"k1","label":"Zed"}`)+
		eventFrame("request.started", `{"id":"20261201100000-cd","started_at":"2026-12-01T10:00:00Z","endpoint":"/v1/messages","stream":false,"model":"m"}`)+
		eventFrame("request.finished", `{"seq":0,"timestamp":"2026-12-01T10:00:00Z","endpoint":"/v1/chat/completions","stream":false,"model":"m","served_model":"m-2","account":"a","failed":false,"status":200,"latency_ms":120,"tokens":{"input_tokens":10,"output_tokens":5}}`)+
		eventFrame("request.finished", `{"seq":0,"timestamp":"2026-12-01T10:00:00Z","endpoint":"/v1/chat/completions","stream":false,"model":"m","failed":true,"status":429,"error_code":"rate_limit","latency_ms":3,"tokens":{}}`)+
		eventFrame("account.changed", `{"id":"a","old_state":"ok","state":"cooling","until":"2026-12-01T10:05:00Z","reason":"rate limited"}`)+
		eventFrame("account.changed", `{"id":"b","old_state":"ok","state":"none"}`)+
		eventFrame("quota.updated", `{"account":"a","fetched_at":"2026-12-01T10:00:00Z","quota":{"limits":[{"id":"five_hour","label":"5 hours","used_percent":42,"resets_at":1798797600},{"id":"weekly","unlimited":true}]}}`)+
		eventFrame("config.changed", `{"revision":4,"sections":["client_keys","routing"],"reason":"management API"}`)+
		eventFrame("core.started", `{"version":"1.2.3","revision":4,"reason":"reload"}`)+
		eventFrame("pieces.changed", `{"slots":["home.card","extension.detail"]}`)+
		eventFrame("client.changed", `{"id":"claude-code","name":"Claude Code","state":"configured","connected_by_pluxy":true,"agent_tools":"on"}`)+
		eventFrame("client.changed", `{"id":"codex","name":"Codex","state":"configured","connected_by_pluxy":false,"agent_tools":"off"}`)+
		eventFrame("notification", `{"id":"n-1","package":"example/quota-alerts","package_title":"Quota alerts","title":"Running low","body":"alpha-1: 15% left.","tone":"warn","at":"2026-12-01T10:00:00Z"}`)+
		eventFrame("notification", `{"id":"n-2","package":"example/untitled","title":"Hello","tone":"info","at":"2026-12-01T10:00:00Z"}`), nil)
	out, _, _ := runWithTerminals(srv, false, false, nil, "events")
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	want := []string{
		"  request.started  m  Zed  /v1/chat/completions  20261201100000-ab",
		"  request.started  m  -  /v1/messages  20261201100000-cd",
		"  request.finished  m → m-2 a  200  120 ms  first token -  10/5 tokens  -",
		"  request.finished  m -  rate_limit  3 ms  first token -  -/- tokens  -",
		"  account.changed  a  ok → cooling until " + until + ": rate limited",
		"  account.changed  b  ok → none",
		"  quota.updated  a  5 hours 58% left, resets " + resets + "; weekly unlimited",
		"  config.changed  revision 4: client_keys, routing (management API)",
		"  core.started  1.2.3 reload revision 4",
		"  pieces.changed  home.card, extension.detail",
		"  client.changed  claude-code  configured, connected by pluxy, agent tools on",
		"  client.changed  codex  configured, not connected by pluxy, agent tools off",
		"  notification  Quota alerts  warn  Running low: alpha-1: 15% left.",
		"  notification  example/untitled  info  Hello",
	}
	if len(lines) != len(want) {
		t.Fatalf("stdout has %d lines, want %d:\n%s", len(lines), len(want), out)
	}
	for i, w := range want {
		if !strings.Contains(lines[i], w) || !strings.HasSuffix(lines[i], w[2:]) {
			t.Errorf("line %d = %q, want it to end with %q", i, lines[i], w[2:])
		}
	}
}

func TestEventsEscapesTextFromCoreInTheOtherTypes(t *testing.T) {
	q := mustJSONString(t, foreignSample)
	srv := eventsServer(t, eventsReady+
		eventFrame("request.started", `{"id":`+q+`,"started_at":"2026-12-01T10:00:00Z","endpoint":`+q+`,"stream":false,"model":`+q+`,"label":`+q+`}`)+
		eventFrame("request.finished", `{"timestamp":"2026-12-01T10:00:00Z","endpoint":"/x","stream":false,"model":`+q+`,"served_model":`+mustJSONString(t, foreignSample+"x")+`,"account":`+q+`,"failed":true,"error_code":`+q+`,"latency_ms":1,"tokens":{}}`)+
		eventFrame("account.changed", `{"id":`+q+`,"old_state":`+q+`,"state":`+q+`,"reason":`+q+`}`)+
		eventFrame("quota.updated", `{"account":`+q+`,"fetched_at":"2026-12-01T10:00:00Z","quota":{"limits":[{"id":`+q+`}]}}`)+
		eventFrame("config.changed", `{"revision":1,"sections":[`+q+`],"reason":`+q+`}`)+
		eventFrame("core.started", `{"version":`+q+`,"revision":1,"reason":`+q+`}`), nil)
	for _, terminal := range []bool{true, false} {
		out, _, _ := runWithTerminalsTTY(srv, terminal, terminal, false, nil, "events")
		if terminal {
			assertNoRawControls(t, "stdout", out)
		}
		for _, want := range []string{
			"{cell}  {cell}  {cell}  {cell}\n",
			"{cell} → {cell}x {cell}  {cell}  1 ms",
			"{cell}  {cell} → {cell}: {cell}\n",
			"{cell}  {cell} no share reported\n",
			"revision 1: {cell} ({cell})\n",
			"{cell} {cell} revision 1\n",
		} {
			if want := expandForeign(want, terminal); !strings.Contains(out, want) {
				t.Errorf("terminal=%v: stdout lacks %q:\n%q", terminal, want, out)
			}
		}
	}
}

func TestNotificationsNamesEachPackageByItsTitle(t *testing.T) {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"notifications":[{"id":"n-2","package":"example/untitled","title":"Hello","tone":"info","at":"2026-12-01T10:00:00Z"},` +
			`{"id":"n-1","package":"example/quota-alerts","package_title":"Quota alerts","title":"Running low","body":"alpha-1: 15% left.","tone":"warn","at":"2026-12-01T10:00:00Z"}]}`))
	}))
	t.Cleanup(srv.Close)
	out, _, code := runWithTerminals(srv, false, false, nil, "notifications")
	local := at.Local().Format(time.DateTime)
	want := local + "  example/untitled  info  Hello\n\n" + local + "  Quota alerts  warn  Running low\nalpha-1: 15% left.\n"
	if code != 0 || out != want {
		t.Fatalf("exit %d, stdout:\n%s\nwant:\n%s", code, out, want)
	}
}

func TestEventsReadyAndLimitedProjection(t *testing.T) {
	srv := eventsServer(t, eventsReady+packageEvent(1, `{"id":"one","extra":1}`)+packageEvent(2, `{"id":"two"}`), nil)
	out, errOut, code := runWithTerminals(srv, false, false, nil, "events", "--json", "--ready", "--limit", "1", "--fields", "type,data.id,data.optional,lost")
	want := `{"id":0,"type":"ready","at":"2026-12-01T10:00:00Z"}
{"data":{"id":"one"},"type":"package.changed"}
`
	if code != exitOK || out != want || errOut != "" {
		t.Errorf("exit %d: %q, %q", code, out, errOut)
	}
}

func TestEventsFieldsOnDisconnect(t *testing.T) {
	srv := eventsServer(t, eventsReady+packageEvent(1, `{"id":9007199254740993,"extra":"private"}`), nil)
	out, _, code := runWithTerminals(srv, false, false, nil, "events", "--json", "--fields", "data.id")
	if code != exitFailed || out != `{"data":{"id":9007199254740993}}`+"\n" {
		t.Errorf("exit %d: %q", code, out)
	}
	for _, args := range [][]string{{"--limit", "-1"}, {"--ready"}, {"--json", "--fields", "model"}} {
		if _, _, code := runWithTerminals(srv, false, false, nil, append([]string{"events"}, args...)...); code != exitUsage {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}
