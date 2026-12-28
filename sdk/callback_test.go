package sdk_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/sdktest"
)

const signInState = "state-of-this-sign-in"

type awaited struct {
	res sdk.CallbackResult
	err error
}

func await(t *testing.T, ctx context.Context, l *sdk.CallbackListener, s *sdktest.LoginSession) (<-chan awaited, protocol.Prompt) {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan awaited, 1)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		res, err := l.Await(ctx, s, "https://login.example.test/authorize", "Open the URL and sign in to Example.")
		done <- awaited{res, err}
	}()
	t.Cleanup(func() {
		cancel()
		<-ended
	})
	return done, s.NextPrompt(t)
}

func result(t *testing.T, done <-chan awaited) awaited {
	t.Helper()
	select {
	case a := <-done:
		return a
	case <-time.After(10 * time.Second):
		t.Fatal("the sign-in did not end")
		return awaited{}
	}
}

func listen(t *testing.T, c sdk.Callback) *sdk.CallbackListener {
	t.Helper()
	if c.Path == "" {
		c.Path = "/callback"
	}
	if c.Host == "" {
		c.Host = "localhost"
	}
	c.State = signInState
	l, err := sdk.ListenCallback(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	return l
}

func browse(t *testing.T, port int, path, query string) (int, string) {
	t.Helper()
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Get("http://127.0.0.1:" + strconv.Itoa(port) + path + "?" + query)
	if err != nil {
		t.Fatalf("the browser could not reach the callback: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestCallbackCatchesTheRedirect(t *testing.T) {
	port := sdktest.FreePort(t)
	l := listen(t, sdk.Callback{Host: "localhost", Path: "/auth/callback", Ports: []int{port}})
	if want := "http://localhost:" + strconv.Itoa(port) + "/auth/callback"; l.RedirectURI() != want || !l.Listening() {
		t.Fatalf("redirect URI %q, listening %v; want %q while listening", l.RedirectURI(), l.Listening(), want)
	}
	done, p := await(t, context.Background(), l, sdktest.NewLoginSession())
	if p.Kind != protocol.PromptBrowser || p.URL != "https://login.example.test/authorize" || p.ExpiresIn != 900 {
		t.Errorf("prompt %+v, want the browser prompt for 900 seconds", p)
	}
	if p.Message != "Open the URL and sign in to Example. If the page you end on does not load, paste its address here." {
		t.Errorf("message %q", p.Message)
	}
	if len(p.Inputs) != 1 || p.Inputs[0].Name != "redirect_url" || !p.Inputs[0].Optional {
		t.Errorf("inputs %+v, want one optional redirect_url", p.Inputs)
	}

	for _, q := range []string{"code=c&state=other", "error=access_denied&state=other", "code=c"} {
		status, page := browse(t, port, "/auth/callback", q)
		if status != http.StatusBadRequest || page != "This sign-in result is not for the sign-in pluxy is waiting for.\n" {
			t.Errorf("%s: got %d %q", q, status, page)
		}
	}
	if status, page := browse(t, port, "/auth/callback", "state="+signInState); status != http.StatusBadRequest || !strings.Contains(page, "no sign-in code") {
		t.Errorf("this sign-in's result without a code: got %d %q", status, page)
	}
	if status, _ := browse(t, port, "/other", "code=c&state="+signInState); status != http.StatusNotFound {
		t.Errorf("another path got %d, want 404", status)
	}
	select {
	case a := <-done:
		t.Fatalf("the sign-in ended on a result that was not its own: %+v", a)
	default:
	}

	status, page := browse(t, port, "/auth/callback", "code=the-code&state="+signInState+"&scope=x")
	if status != http.StatusOK || page != "Sign-in received. Go back to pluxy to see how it ended.\n" {
		t.Errorf("the sign-in's result got %d %q", status, page)
	}
	a := result(t, done)
	if a.err != nil || a.res.Code != "the-code" || a.res.Error != "" || a.res.Params.Get("scope") != "x" {
		t.Errorf("result %+v, err %v", a.res, a.err)
	}
	if !sdktest.PortFree(port) {
		t.Error("the listener still holds its port after the sign-in ended")
	}
}

func TestCallbackRefusal(t *testing.T) {
	port := sdktest.FreePort(t)
	l := listen(t, sdk.Callback{Ports: []int{port}})
	done, _ := await(t, context.Background(), l, sdktest.NewLoginSession())
	status, page := browse(t, port, "/callback", "error=access_denied&state="+signInState)
	if status != http.StatusOK || page != "Sign-in was refused. You can close this window and go back to pluxy.\n" {
		t.Errorf("the refusal got %d %q", status, page)
	}
	if a := result(t, done); a.err != nil || a.res.Error != "access_denied" || a.res.Code != "" {
		t.Errorf("result %+v, err %v, want the refusal", a.res, a.err)
	}
}

func TestCallbackTakesEachPasteForm(t *testing.T) {
	q := "code=the-code&state=" + signInState
	for _, pasted := range []string{
		"http://localhost:1455/auth/callback?" + q,
		"http://localhost:1455/auth/callback#" + q,
		"http://localhost:1455/auth/callback?unrelated=1#" + q,
		"localhost:1455/auth/callback?" + q,
		q,
		"?" + q,
		"#" + q,
		"the-code#" + signInState,
		"http://localhost:54545/callback?code=the-code%23" + signInState,
		"  \"http://localhost:1455/auth/callback?" + q + "\"\n",
		"'" + q + "'",
		"`the-code#" + signInState + "`",
	} {
		l := listen(t, sdk.Callback{NoListen: true, Ports: []int{1455}})
		s := sdktest.NewLoginSession()
		done, _ := await(t, context.Background(), l, s)
		s.Send(t, map[string]string{"redirect_url": pasted})
		if a := result(t, done); a.err != nil || a.res.Code != "the-code" || a.res.Params.Get("code") != "the-code" || a.res.Params.Get("state") != signInState {
			t.Errorf("pasting %q: result %+v, err %v", pasted, a.res, a.err)
		}
	}
}

func TestCallbackAsksAgainAfterAWrongPaste(t *testing.T) {
	port := sdktest.FreePort(t)
	l := listen(t, sdk.Callback{Ports: []int{port}, ExpiresIn: 100 * time.Second})
	s := sdktest.NewLoginSession()
	done, first := await(t, context.Background(), l, s)
	if first.ExpiresIn != 100 {
		t.Fatalf("expires_in %d, want 100", first.ExpiresIn)
	}
	time.Sleep(1100 * time.Millisecond)
	for _, c := range []struct{ pasted, problem string }{
		{"http://localhost/callback?code=c&state=another", "That address is from another sign-in. "},
		{"http://localhost/callback?error=access_denied&state=another", "That address is from another sign-in. "},
		{"not-an-address", "That has no sign-in code: paste the whole address from the address bar. "},
		{"http://localhost/callback?state=" + signInState, "That has no sign-in code: paste the whole address from the address bar. "},
		{"http://localhost/callback?code=c", "That has no sign-in code: paste the whole address from the address bar. "},
	} {
		s.Send(t, map[string]string{"redirect_url": c.pasted})
		again := s.NextPrompt(t)
		if again.Message != c.problem+first.Message || again.URL != first.URL || len(again.Inputs) != 1 || !again.Inputs[0].Optional {
			t.Errorf("after pasting %q: prompt %+v", c.pasted, again)
		}
		if again.ExpiresIn < 1 || again.ExpiresIn > 99 {
			t.Errorf("after pasting %q: expires_in %d, want the time left, under 100", c.pasted, again.ExpiresIn)
		}
	}
	s.Send(t, map[string]string{"redirect_url": "  "})
	s.Send(t, map[string]string{"redirect_url": "http://localhost/callback?error=access_denied&state=" + signInState})
	if a := result(t, done); a.err != nil || a.res.Error != "access_denied" {
		t.Errorf("a pasted refusal: result %+v, err %v", a.res, a.err)
	}
	if !sdktest.PortFree(port) {
		t.Error("the listener still holds its port after a pasted result")
	}
}

func TestCallbackStopsWhenCancelled(t *testing.T) {
	port := sdktest.FreePort(t)
	l := listen(t, sdk.Callback{Ports: []int{port}})
	ctx, cancel := context.WithCancel(context.Background())
	done, _ := await(t, ctx, l, sdktest.NewLoginSession())
	cancel()
	if a := result(t, done); !errors.Is(a.err, context.Canceled) {
		t.Errorf("err %v, want the cancellation", a.err)
	}
	sdktest.WaitPortFree(t, port, "after the sign-in was cancelled")
	deadline := time.Now().Add(2 * time.Second)
	for {
		buf := make([]byte, 1<<20)
		if !strings.Contains(string(buf[:runtime.Stack(buf, true)]), "CallbackListener).Await.func") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the input reader still runs after the sign-in was cancelled")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestCallbackCloseFreesThePortBeforeItReturns(t *testing.T) {
	for range 100 {
		port := sdktest.FreePort(t)
		l := listen(t, sdk.Callback{Ports: []int{port}})
		l.Close()
		if l.Listening() {
			t.Fatal("Listening still reports true after Close returned")
		}
		if !sdktest.PortFree(port) {
			t.Fatal("the port is still held after Close returned")
		}
	}
}

func TestCallbackClosedBeforeAwaitRequiresPaste(t *testing.T) {
	l := listen(t, sdk.Callback{})
	l.Close()
	l.Close()
	s := sdktest.NewLoginSession()
	done, p := await(t, t.Context(), l, s)
	if len(p.Inputs) != 1 || p.Inputs[0].Optional || !strings.Contains(p.Message, "paste it here") {
		t.Errorf("prompt %+v, want the address required after Close", p)
	}
	s.Send(t, map[string]string{"redirect_url": "the-code#" + signInState})
	if a := result(t, done); a.err != nil || a.res.Code != "the-code" {
		t.Errorf("pasted result after Close: %+v, err %v", a.res, a.err)
	}
}

func TestCallbackFallsBackToTheNextPort(t *testing.T) {
	busy, next := sdktest.HoldPort(t), sdktest.FreePort(t)
	l := listen(t, sdk.Callback{Ports: []int{busy, next}})
	if !l.Listening() || l.Port() != next || l.RedirectURI() != "http://localhost:"+strconv.Itoa(next)+"/callback" {
		t.Errorf("listening %v on %d (%s), want %d", l.Listening(), l.Port(), l.RedirectURI(), next)
	}
	l = listen(t, sdk.Callback{Host: "127.0.0.1", Ports: []int{busy, 0}})
	if !l.Listening() || l.Port() == busy || l.Port() == 0 || l.RedirectURI() != "http://127.0.0.1:"+strconv.Itoa(l.Port())+"/callback" {
		t.Errorf("listening %v on %d (%s), want any free port", l.Listening(), l.Port(), l.RedirectURI())
	}
	if sdktest.PortFree(l.Port()) {
		t.Error("nothing listens on the port in the redirect URI")
	}
}

func portInUse(err error) bool {
	if runtime.GOOS == "windows" {
		return errors.Is(err, syscall.Errno(10048))
	}
	return errors.Is(err, syscall.EADDRINUSE)
}

func TestCallbackWithEveryPortBusy(t *testing.T) {
	one, two := sdktest.HoldPort(t), sdktest.HoldPort(t)
	for _, c := range []struct {
		ports []int
		says  string
	}{
		{[]int{one}, "pluxy could not use port " + strconv.Itoa(one) + " on its computer (another program is using it)"},
		{[]int{one, two}, "pluxy could not use port " + strconv.Itoa(one) + " or " + strconv.Itoa(two) + " on its computer (other programs are using them)"},
	} {
		l, err := sdk.ListenCallback(sdk.Callback{Host: "localhost", Path: "/callback", State: signInState, Ports: c.ports})
		var pe *sdk.CallbackPortError
		if !errors.As(err, &pe) || !portInUse(err) || l == nil || l.Listening() {
			t.Fatalf("ports %v: err %v, want a CallbackPortError for a port in use", c.ports, err)
		}
		if l.RedirectURI() != "http://localhost:"+strconv.Itoa(one)+"/callback" {
			t.Errorf("redirect URI %q, want the first port's", l.RedirectURI())
		}
		s := sdktest.NewLoginSession()
		done, p := await(t, context.Background(), l, s)
		if !strings.Contains(p.Message, c.says) || !strings.HasSuffix(p.Message, "copy the address of the page you end on and paste it here.") ||
			!strings.HasPrefix(p.Message, "Open the URL and sign in to Example. ") {
			t.Errorf("message %q, want it to say %q and ask for the address", p.Message, c.says)
		}
		if len(p.Inputs) != 1 || p.Inputs[0].Optional {
			t.Errorf("inputs %+v, want the address required", p.Inputs)
		}
		s.Send(t, map[string]string{"redirect_url": "the-code#" + signInState})
		if a := result(t, done); a.err != nil || a.res.Code != "the-code" {
			t.Errorf("result %+v, err %v", a.res, a.err)
		}
	}
}

func TestCallbackTurnedOff(t *testing.T) {
	port := sdktest.FreePort(t)
	l := listen(t, sdk.Callback{NoListen: true, Ports: []int{port}})
	if l.Listening() || !sdktest.PortFree(port) {
		t.Fatal("NoListen still listens")
	}
	_, p := await(t, context.Background(), l, sdktest.NewLoginSession())
	if !strings.Contains(p.Message, "set not to catch the browser's return") || p.Inputs[0].Optional {
		t.Errorf("prompt %+v, want the address required and the reason", p)
	}
}

func TestCallbackPorts(t *testing.T) {
	if got, err := sdk.CallbackPorts(nil, 54545, 0); err != nil || len(got) != 2 || got[0] != 54545 || got[1] != 0 {
		t.Errorf("no input: %v, %v; want the defaults", got, err)
	}
	if got, err := sdk.CallbackPorts(map[string]string{"callback_port": " 8080 "}, 54545, 0); err != nil || len(got) != 1 || got[0] != 8080 {
		t.Errorf("a chosen port: %v, %v; want it alone", got, err)
	}
	for _, bad := range []string{"0", "65536", "-1", "port", "1455.0"} {
		_, err := sdk.CallbackPorts(map[string]string{"callback_port": bad}, 54545)
		sdktest.WantError(t, err, llm.CodeInvalidRequest, false)
	}
}

func TestCallbackListensOnLoopbackOnly(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("127.0.0.2 is a loopback address on Linux only")
	}
	port := sdktest.FreePort(t)
	listen(t, sdk.Callback{Ports: []int{port}})
	client := &http.Client{Timeout: 2 * time.Second}
	if resp, err := client.Get("http://127.0.0.2:" + strconv.Itoa(port) + "/callback"); err == nil {
		resp.Body.Close()
		t.Error("the listener answers on 127.0.0.2")
	}
}

func TestCallbackPageSaysHowTheSignInEnded(t *testing.T) {
	for _, c := range []struct {
		name string
		end  *protocol.LoginEnd
		want []string
	}{
		{"signed in", &protocol.LoginEnd{State: "done"}, []string{"Signed in. You can close this window"}},
		{"already added", &protocol.LoginEnd{State: "failed", Code: "same_account", Message: `this sign-in is for account "work", which pluxy already has, so no account was added`},
			[]string{"Not added:", `account "work"`, "--update-existing", "Update its sign-in"}},
		{"failed", &protocol.LoginEnd{State: "failed", Code: "different_account", Message: "that is another account"}, []string{"did not finish", "that is another account"}},
		{"cancelled", &protocol.LoginEnd{State: "cancelled"}, []string{"cancelled"}},
		{"no outcome", nil, []string{"Sign-in received", "see how it ended"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			port := sdktest.FreePort(t)
			l := listen(t, sdk.Callback{Host: "localhost", Path: "/callback", Ports: []int{port}})
			s := sdktest.NewEndingLoginSession()
			done := make(chan awaited, 1)
			go func() {
				res, err := l.Await(context.Background(), s, "https://login.example.test/authorize", "Open the URL.")
				done <- awaited{res, err}
			}()
			s.NextPrompt(t)
			type shown struct {
				status int
				page   string
			}
			page := make(chan shown, 1)
			go func() {
				status, body := browse(t, port, "/callback", "code=c&state="+signInState)
				page <- shown{status, body}
			}()
			if a := result(t, done); a.err != nil || a.res.Code != "c" {
				t.Fatalf("result %+v, err %v", a.res, a.err)
			}
			select {
			case p := <-page:
				t.Fatalf("the page was shown before core decided: %q", p.page)
			case <-time.After(200 * time.Millisecond):
			}
			l.Close()
			if !l.Listening() || sdktest.PortFree(port) {
				t.Fatal("the listener let go of its port before the login ended")
			}
			s.End(c.end)
			select {
			case p := <-page:
				if p.status != http.StatusOK {
					t.Errorf("status %d", p.status)
				}
				for _, w := range c.want {
					if !strings.Contains(p.page, w) {
						t.Errorf("page %q lacks %q", p.page, w)
					}
				}
				if c.end != nil && c.end.State != "done" && strings.Contains(p.page, "Signed in.") {
					t.Errorf("page %q says signed in for %+v", p.page, c.end)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("no page after the login ended")
			}
			deadline := time.Now().Add(5 * time.Second)
			for !sdktest.PortFree(port) && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
			if l.Listening() || !sdktest.PortFree(port) {
				t.Error("the listener still holds its port after the login ended")
			}
		})
	}
}
