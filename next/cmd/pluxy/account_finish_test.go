package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

const remoteNotice = "pluxy runs on another computer, so the page your browser ends on after you sign in will not load. Copy that page's whole address from the address bar "

func (f *fakeAccountCore) finishCommand(login string) string {
	return "pluxy account finish " + login + " --url " + f.srv.URL + ` --key "<your management key>"`
}

func (f *fakeAccountCore) redirectCommand(login string) string {
	return f.finishCommand(login) + ` --input redirect_url="<the address your browser ends on>"`
}

func (f *fakeAccountCore) runFlagged(stdin string, tty bool, args ...string) (string, string, int) {
	return f.runIn(stdin, tty, append(args, "--url", f.srv.URL, "--key", "k")...)
}

func expiresIfStuck(l *fakeAccountLogin) { l.expireAfter = 200 }

func remoteLogins(f *fakeAccountCore) {
	f.onCreate = func(l *fakeAccountLogin) { l.remote = true }
}

const goodAddress = "https://localhost:1455/auth/callback?code=ok"

func TestFollowLoginSaysThePageWillNotLoadFromAnotherComputer(t *testing.T) {
	shortLoginWait(t)
	t.Run("on a terminal", func(t *testing.T) {
		f := newFakeAccountCore(t)
		remoteLogins(f)
		out, errOut, code := f.runFlagged(goodAddress+"\n", true, "account", "add", "test/ext", "--method", "browser", "--id", "far-1")
		want := "open: https://login.example.test/authorize\n" + remoteNotice + "and paste it here.\nAddress the browser ended on: "
		if code != 0 || !strings.Contains(out, "account far-1 added") || !strings.Contains(errOut, want) {
			t.Fatalf("code=%d out=%q err=%q, want %q", code, out, errOut, want)
		}
	})
	t.Run("without a terminal", func(t *testing.T) {
		f := newFakeAccountCore(t)
		remoteLogins(f)
		_, errOut, code := f.runFlagged(goodAddress+"\n", false, "account", "add", "test/ext", "--method", "browser", "--id", "far-2")
		want := remoteNotice + "and give it on standard input, or run: " + f.redirectCommand("L1") + "\n"
		if code != 0 || !strings.Contains(errOut, want) {
			t.Fatalf("code=%d err=%q, want %q", code, errOut, want)
		}
	})
	t.Run("signing in again", func(t *testing.T) {
		f := newFakeAccountCore(t)
		remoteLogins(f)
		_, errOut, code := f.runFlagged(goodAddress+"\n", true, "account", "login", "work", "--method", "browser")
		if code != 0 || !strings.Contains(errOut, remoteNotice+"and paste it here.") {
			t.Fatalf("code=%d err=%q", code, errOut)
		}
	})
	t.Run("on core's computer nothing is added", func(t *testing.T) {
		f := newFakeAccountCore(t)
		_, errOut, code := f.runFlagged(goodAddress+"\n", true, "account", "add", "test/ext", "--method", "browser", "--id", "near-1")
		if code != 0 || strings.Contains(errOut, "another computer") {
			t.Fatalf("code=%d err=%q", code, errOut)
		}
	})
	t.Run("not said when the value is already given", func(t *testing.T) {
		f := newFakeAccountCore(t)
		remoteLogins(f)
		_, errOut, code := f.runFlagged("", true, "account", "add", "test/ext", "--method", "browser", "--id", "far-3", "--input", "redirect_url="+goodAddress)
		if code != 0 || strings.Contains(errOut, "another computer") {
			t.Fatalf("code=%d err=%q", code, errOut)
		}
	})
	t.Run("standard input ends", func(t *testing.T) {
		f := newFakeAccountCore(t)
		f.onCreate = func(l *fakeAccountLogin) { l.remote, l.doneAfter = true, 3 }
		_, errOut, code := f.runFlagged("", false, "account", "add", "test/ext", "--method", "browser_opt", "--id", "far-4")
		want := browserWaitNotice + "Finish it from another shell with: " + f.redirectCommand("L1") + "\n"
		if code != 0 || !strings.Contains(errOut, want) {
			t.Fatalf("code=%d err=%q, want %q", code, errOut, want)
		}
	})
}

func TestFollowLoginWaitsPastAnEmptyLineInABrowserPrompt(t *testing.T) {
	shortLoginWait(t)
	for _, method := range []string{"browser", "browser_opt"} {
		for name, tty := range map[string]bool{"terminal": true, "pipe": false} {
			t.Run(method+" "+name, func(t *testing.T) {
				f := newFakeAccountCore(t)
				f.onCreate = expiresIfStuck
				out, errOut, code := f.runIn("\n   \n"+goodAddress+"\n", tty, "account", "add", "test/ext", "--method", method, "--id", "blank-1")
				if code != 0 || !strings.Contains(out, "account blank-1 added") {
					t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
				}
				if sent := f.sent(); len(sent) != 1 || sent[0]["redirect_url"] != goodAddress {
					t.Fatalf("core was sent %v, want only the address", sent)
				}
				if asked := strings.Count(errOut, "Address the browser ended on: "); tty && asked != 3 {
					t.Errorf("asked %d times, want again after each empty line: %q", asked, errOut)
				}
			})
		}
	}
	t.Run("the sign-in finishes by itself", func(t *testing.T) {
		f := newFakeAccountCore(t)
		f.onCreate = func(l *fakeAccountLogin) { l.doneAfter = 5 }
		stdin, held := io.Pipe()
		defer held.Close()
		go func() { _, _ = held.Write([]byte("\n")) }()
		out, errOut, code := f.runBounded(t, stdin, 5*time.Second, "account", "add", "test/ext", "--method", "browser_opt", "--id", "self-1")
		if code != 0 || !strings.Contains(out, "account self-1 added") {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
		if sent := f.sent(); len(sent) != 0 {
			t.Fatalf("core was sent %v, want nothing", sent)
		}
	})
	t.Run("standard input ends and it can still finish by itself", func(t *testing.T) {
		f := newFakeAccountCore(t)
		f.onCreate = func(l *fakeAccountLogin) { l.doneAfter = 3 }
		_, errOut, code := f.runFlagged("", false, "account", "add", "test/ext", "--method", "browser_opt", "--id", "self-2")
		want := "The sign-in still finishes by itself when your browser returns to pluxy. "
		if code != 0 || !strings.Contains(errOut, want) || !strings.Contains(errOut, "finish it from another shell with: "+f.redirectCommand("L1")+"\n") {
			t.Fatalf("code=%d err=%q", code, errOut)
		}
		if sent := f.sent(); len(sent) != 0 {
			t.Fatalf("core was sent %v, want nothing", sent)
		}
	})
	t.Run("the next output starts on its own line", func(t *testing.T) {
		f := newFakeAccountCore(t)
		f.onCreate = func(l *fakeAccountLogin) { l.doneAfter = 3 }
		stdin, held := io.Pipe()
		defer held.Close()
		var out, errOut strings.Builder
		env := func(k string) string {
			return map[string]string{"PLUXY_URL": f.srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
		}
		code := runCLIWithInput([]string{"account", "add", "test/ext", "--method", "browser_opt", "--id", "self-3"}, stdin, &out, &errOut, env, true)
		if code != 0 || !strings.HasSuffix(errOut.String(), "Address the browser ended on: \n") {
			t.Fatalf("code=%d err=%q", code, errOut.String())
		}
	})
}

func TestFollowLoginAsksAgainAfterAWrongPaste(t *testing.T) {
	shortLoginWait(t)
	f := newFakeAccountCore(t)
	out, errOut, code := f.runIn("nonsense\n"+goodAddress+"\n", true, "account", "add", "test/ext", "--method", "browser", "--id", "again-2")
	if code != 0 || !strings.Contains(out, "account again-2 added") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	_, after, found := strings.Cut(errOut, "That address holds no sign-in code.\n")
	if !found || !strings.Contains(after, "Address the browser ended on: ") {
		t.Fatalf("the new message was not shown and asked again: %q", errOut)
	}
}

func TestCLIAccountAddTakesABrowserMethodsOptionalInputsOnlyFromFlags(t *testing.T) {
	shortLoginWait(t)
	f := newFakeAccountCore(t)
	f.onCreate = expiresIfStuck
	out, errOut, code := f.runIn(goodAddress+"\n", false, "account", "add", "test/ext", "--method", "browser_port", "--id", "port-1")
	if code != 0 || !strings.Contains(out, "account port-1 added") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if starts, _ := f.start(); len(starts) != 1 || len(fakeInput(starts[0])) != 0 {
		t.Fatalf("the sign-in was started with %v, want no input", starts)
	}
	if sent := f.sent(); len(sent) != 1 || sent[0]["redirect_url"] != goodAddress {
		t.Fatalf("core was sent %v, want the piped line as the address", sent)
	}
	f = newFakeAccountCore(t)
	_, errOut, code = f.runIn("", true, "account", "login", "work", "--method", "browser_port", "--no-wait", "--input", "callback_port=9999")
	f.mu.Lock()
	relogins := f.relogins
	f.mu.Unlock()
	if code != 7 || len(relogins) != 1 || fakeInput(relogins[0])["callback_port"] != "9999" || strings.Contains(errOut, "Callback port") {
		t.Fatalf("code=%d err=%q sent=%v", code, errOut, relogins)
	}
}

func TestCLIAccountNoWaitSaysHowToFinish(t *testing.T) {
	t.Run("browser", func(t *testing.T) {
		f := newFakeAccountCore(t)
		_, errOut, code := f.runFlagged("", false, "account", "add", "test/ext", "--method", "browser", "--id", "nw-1", "--no-wait")
		want := "sign-in: L1 (core gives up on it 15 minutes after it started)\nfinish it with: " + f.redirectCommand("L1") + "\npluxy: waiting"
		if code != 7 || !strings.Contains(errOut, want) {
			t.Fatalf("code=%d err=%q, want 7 and %q", code, errOut, want)
		}
	})
	t.Run("browser that can finish by itself, signing in again", func(t *testing.T) {
		f := newFakeAccountCore(t)
		_, errOut, code := f.runFlagged("", false, "account", "login", "work", "--method", "browser_opt", "--no-wait")
		want := "finish it with: " + f.redirectCommand("L1") + "\nor, once your browser shows that you are signed in, check on it with: " + f.finishCommand("L1") + "\n"
		if code != 7 || !strings.Contains(errOut, want) {
			t.Fatalf("code=%d err=%q, want 7 and %q", code, errOut, want)
		}
	})
	t.Run("browser from another computer", func(t *testing.T) {
		f := newFakeAccountCore(t)
		remoteLogins(f)
		_, errOut, code := f.runFlagged("", true, "account", "add", "test/ext", "--method", "browser", "--id", "nw-2", "--no-wait")
		if code != 7 || !strings.Contains(errOut, remoteNotice+"and put it in the command below.\n") {
			t.Fatalf("code=%d err=%q", code, errOut)
		}
	})
	t.Run("device", func(t *testing.T) {
		f := newFakeAccountCore(t)
		_, errOut, code := f.run("account", "add", "test/ext", "--method", "device", "--id", "nw-3", "--no-wait")
		if code != 7 || !strings.Contains(errOut, "check on it with: pluxy account finish L1\n") {
			t.Fatalf("code=%d err=%q", code, errOut)
		}
	})
	t.Run("json", func(t *testing.T) {
		f := newFakeAccountCore(t)
		out, errOut, code := f.run("account", "add", "test/ext", "--method", "browser", "--id", "nw-4", "--no-wait", "--json")
		var reply struct{ Login struct{ ID string } }
		if err := json.Unmarshal([]byte(out), &reply); err != nil || code != 7 || reply.Login.ID != "L1" {
			t.Fatalf("code=%d out=%q err=%q: %v", code, out, errOut, err)
		}
	})
}

func startedSignIn(t *testing.T, method string, args ...string) *fakeAccountCore {
	t.Helper()
	shortLoginWait(t)
	f := newFakeAccountCore(t)
	args = append([]string{"account", "add", "test/ext", "--method", method, "--id", "later-1", "--no-wait"}, args...)
	if _, errOut, code := f.run(args...); code != 7 {
		t.Fatalf("starting: code=%d err=%q", code, errOut)
	}
	return f
}

func (f *fakeAccountCore) login(id string, change func(*fakeAccountLogin)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f.logins[id])
}

func TestCLIAccountFinish(t *testing.T) {
	t.Run("with the address", func(t *testing.T) {
		f := startedSignIn(t, "browser")
		out, errOut, code := f.runBounded(t, strings.NewReader(""), 5*time.Second, "account", "finish", "L1", "--input", "redirect_url="+goodAddress)
		if code != 0 || out != "account later-1 added\n" || errOut != "" {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
		if sent := f.sent(); len(sent) != 1 || sent[0]["redirect_url"] != goodAddress {
			t.Fatalf("core was sent %v", sent)
		}
	})
	t.Run("a sign-in to an account core has", func(t *testing.T) {
		shortLoginWait(t)
		f := newFakeAccountCore(t)
		if _, errOut, code := f.run("account", "login", "work", "--method", "browser", "--no-wait"); code != 7 {
			t.Fatalf("starting: code=%d err=%q", code, errOut)
		}
		out, errOut, code := f.run("account", "finish", "L1", "--input", "redirect_url="+goodAddress)
		if code != 0 || out != "account work signed in again\n" {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
	})
	t.Run("reads the address from standard input", func(t *testing.T) {
		f := startedSignIn(t, "browser")
		f.login("L1", func(l *fakeAccountLogin) { l.remote = true })
		out, errOut, code := f.runIn(goodAddress+"\n", false, "account", "finish", "L1")
		if code != 0 || out != "account later-1 added\n" || !strings.Contains(errOut, "open: https://login.example.test/authorize") || !strings.Contains(errOut, "another computer") {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
	})
	t.Run("a wrong address shows what core says and asks again", func(t *testing.T) {
		f := startedSignIn(t, "browser")
		out, errOut, code := f.runIn(goodAddress+"\n", true, "account", "finish", "L1", "--input", "redirect_url=nonsense")
		if code != 0 || out != "account later-1 added\n" || !strings.Contains(errOut, "That address holds no sign-in code.") {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
		if sent := f.sent(); len(sent) != 2 {
			t.Fatalf("core was sent %v", sent)
		}
	})
	t.Run("a value the prompt still shows is not asked for at once", func(t *testing.T) {
		f := startedSignIn(t, "browser")
		f.login("L1", func(l *fakeAccountLogin) {
			l.onInput = func(l *fakeAccountLogin, _ map[string]string) bool {
				l.doneAfter = l.polls + 3
				return true
			}
		})
		out, errOut, code := f.runBounded(t, strings.NewReader(""), 5*time.Second, "account", "finish", "L1", "--input", "redirect_url="+goodAddress)
		if code != 0 || out != "account later-1 added\n" || strings.Contains(errOut, "open: ") {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
	})
	t.Run("a value refused with the same words says how to try again", func(t *testing.T) {
		f := startedSignIn(t, "browser")
		f.login("L1", func(l *fakeAccountLogin) {
			l.onInput = func(*fakeAccountLogin, map[string]string) bool { return true }
			l.expireAfter = 4
		})
		_, errOut, code := f.runBounded(t, strings.NewReader(""), 5*time.Second, "account", "finish", "L1", "--input", "redirect_url=nonsense")
		if code != 1 || !strings.Contains(errOut, browserWaitNotice+`Finish it from another shell with: pluxy account finish L1 --input redirect_url="`) {
			t.Fatalf("code=%d err=%q", code, errOut)
		}
	})
	t.Run("a failed sign-in", func(t *testing.T) {
		f := startedSignIn(t, "browser")
		_, errOut, code := f.run("account", "finish", "L1", "--input", "redirect_url=https://localhost/?code=bad")
		if code != 1 || !strings.Contains(errOut, fakeRefusal) {
			t.Fatalf("code=%d err=%q", code, errOut)
		}
	})
	t.Run("an unknown sign-in", func(t *testing.T) {
		f := newFakeAccountCore(t)
		for _, args := range [][]string{{"account", "finish", "L9"}, {"account", "finish", "L9", "--no-wait"}} {
			_, errOut, code := f.run(args...)
			if code != 5 || !strings.Contains(errOut, `no such sign-in "L9"`) {
				t.Fatalf("%v: code=%d err=%q", args, code, errOut)
			}
		}
	})
	for status, want := range map[int]int{http.StatusConflict: 6, http.StatusBadRequest: 2} {
		for _, extra := range [][]string{nil, {"--no-wait"}} {
			t.Run("core refuses the value "+http.StatusText(status)+strings.Join(extra, ""), func(t *testing.T) {
				f := startedSignIn(t, "browser")
				f.login("L1", func(l *fakeAccountLogin) { l.failInputs, l.failStatus = 1, status })
				_, errOut, code := f.run(append([]string{"account", "finish", "L1", "--input", "redirect_url=" + goodAddress}, extra...)...)
				if code != want || !strings.Contains(errOut, "the test core did not take that value") {
					t.Fatalf("code=%d err=%q, want %d", code, errOut, want)
				}
				if _, cancelled := f.start(); len(cancelled) != 0 {
					t.Errorf("the sign-in was cancelled: %v", cancelled)
				}
			})
		}
	}
	t.Run("a secret from a flag", func(t *testing.T) {
		f := startedSignIn(t, "browser")
		f.login("L1", func(l *fakeAccountLogin) { l.prompt = fakeSwitchPrompt() })
		_, errOut, code := f.run("account", "finish", "L1", "--input", "api_key=fake-secret-1")
		if code != 2 || !strings.Contains(errOut, "never from --input") || strings.Contains(errOut, "fake-secret-1") {
			t.Fatalf("code=%d err=%q", code, errOut)
		}
		if sent := f.sent(); len(sent) != 0 {
			t.Fatalf("core was sent %v", sent)
		}
	})
	t.Run("a name the sign-in does not ask for", func(t *testing.T) {
		f := startedSignIn(t, "browser")
		_, errOut, code := f.run("account", "finish", "L1", "--input", "https://localhost/?code=fake-secret-2")
		if code != 2 || !strings.Contains(errOut, "redirect_url") || strings.Contains(errOut, "fake-secret-2") {
			t.Fatalf("code=%d err=%q", code, errOut)
		}
		if sent := f.sent(); len(sent) != 0 {
			t.Fatalf("core was sent %v", sent)
		}
	})
	t.Run("already ended", func(t *testing.T) {
		f := startedSignIn(t, "browser")
		f.login("L1", func(l *fakeAccountLogin) { l.state, l.prompt = "done", nil })
		out, errOut, code := f.run("account", "finish", "L1", "--input", "redirect_url="+goodAddress)
		if code != 0 || out != "account later-1 signed in\n" || !strings.Contains(errOut, "nothing was sent") || len(f.sent()) != 0 {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
	})
}

func TestCLIAccountFinishJSONOnTerminalLeavesTheSignInRunning(t *testing.T) {
	f := startedSignIn(t, "browser")
	out, errOut, code := f.runIn("", true, "account", "finish", "L1", "--json")
	if code != 2 || out != "" || !strings.Contains(errOut, "--json") {
		t.Fatalf("code=%d out=%q err=%q, want 2 and why", code, out, errOut)
	}
	if _, cancelled := f.start(); len(cancelled) != 0 {
		t.Errorf("the sign-in was cancelled: %v", cancelled)
	}
	if strings.Contains(errOut, "not cancelled") {
		t.Errorf("err=%q", errOut)
	}
}

func TestCLIAccountFinishNoWait(t *testing.T) {
	t.Run("done", func(t *testing.T) {
		f := startedSignIn(t, "browser")
		out, errOut, code := f.run("account", "finish", "L1", "--no-wait", "--input", "redirect_url="+goodAddress)
		if code != 0 || out != "account later-1 added\n" {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
	})
	t.Run("still waiting", func(t *testing.T) {
		f := startedSignIn(t, "browser")
		out, errOut, code := f.run("account", "finish", "L1", "--no-wait")
		if code != 7 || out != "" || !strings.Contains(errOut, "open: https://login.example.test/authorize") ||
			!strings.Contains(errOut, `finish it with: pluxy account finish L1 --input redirect_url="<the address your browser ends on>"`) {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
		if _, cancelled := f.start(); len(cancelled) != 0 || len(f.sent()) != 0 {
			t.Errorf("cancelled %v, sent %v", cancelled, f.sent())
		}
	})
	t.Run("sent but not finished with", func(t *testing.T) {
		f := startedSignIn(t, "browser")
		f.login("L1", func(l *fakeAccountLogin) {
			l.onInput = func(*fakeAccountLogin, map[string]string) bool { return true }
		})
		_, errOut, code := f.run("account", "finish", "L1", "--no-wait", "--input", "redirect_url="+goodAddress)
		if code != 7 || !strings.Contains(errOut, "the value was sent") || !strings.Contains(errOut, "read it again with: pluxy account finish L1 --no-wait\n") {
			t.Fatalf("code=%d err=%q", code, errOut)
		}
	})
	t.Run("the value was not what it asks for", func(t *testing.T) {
		f := startedSignIn(t, "browser")
		out, errOut, code := f.run("account", "finish", "L1", "--no-wait", "--json", "--input", "redirect_url=nonsense")
		if code != 7 || !strings.Contains(errOut, "That address holds no sign-in code.") || !json.Valid([]byte(out)) {
			t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
		}
	})
	t.Run("failed", func(t *testing.T) {
		f := startedSignIn(t, "browser")
		_, errOut, code := f.run("account", "finish", "L1", "--no-wait", "--input", "redirect_url=https://localhost/?code=bad")
		if code != 1 || !strings.Contains(errOut, fakeRefusal) {
			t.Fatalf("code=%d err=%q", code, errOut)
		}
	})
}
