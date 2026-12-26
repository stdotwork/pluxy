package modellogtest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/wirecase/wirecasetest"
)

const Secret = "SECRET-0123456789abcdefghij"

type Suite struct {
	Name       string
	Log        *bytes.Buffer
	List       func(context.Context, sdk.ModelsCall) (*protocol.ModelList, error)
	Credential *protocol.Credential
	Success    string
}

func (s Suite) call(url string) sdk.ModelsCall {
	settings, _ := json.Marshal(map[string]string{"base_url": url})
	return sdk.ModelsCall{Account: protocol.Account{ID: "acct", Settings: settings, Credential: s.Credential}}
}

func (s Suite) FailedModelReadIsLogged(t *testing.T) {
	t.Helper()
	buf := s.Log
	var status atomic.Int32
	status.Store(401)
	srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status.Load() == 200 {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, s.Success)
			return
		}
		w.WriteHeader(int(status.Load()))
		io.WriteString(w, "denied for "+Secret)
	})))
	defer srv.Close()
	call := s.call(srv.URL)
	list := func() {
		t.Helper()
		if _, err := s.List(context.Background(), call); err != nil {
			t.Fatal(err)
		}
	}
	lines := func() int { return strings.Count(buf.String(), "\n") }

	list()
	if lines() != 1 || !strings.Contains(buf.String(), "HTTP 401") || !strings.Contains(buf.String(), "built-in list") {
		t.Fatalf("after a 401 the log is %q, want one line naming HTTP 401", buf.String())
	}
	list()
	if lines() != 1 {
		t.Errorf("the same failure again was logged again: %q", buf.String())
	}
	status.Store(500)
	list()
	if lines() != 2 || !strings.Contains(buf.String(), "HTTP 500") {
		t.Errorf("a different failure was not logged: %q", buf.String())
	}
	status.Store(200)
	list()
	if lines() != 2 {
		t.Errorf("a read that worked was logged: %q", buf.String())
	}
	status.Store(500)
	list()
	if lines() != 3 {
		t.Errorf("a failure after a read that worked was not logged: %q", buf.String())
	}
	if strings.Contains(buf.String(), Secret) || strings.Contains(buf.String(), srv.URL) {
		t.Errorf("the log holds the credential or the URL: %q", buf.String())
	}
}

func (s Suite) ModelReadLogCannotReachProvider(t *testing.T) {
	t.Helper()
	buf := s.Log
	closed := httptest.NewServer(http.NotFoundHandler())
	url := closed.URL
	closed.Close()
	call := s.call(url)
	if _, err := s.List(context.Background(), call); err != nil {
		t.Fatal(err)
	}
	want := s.Name + ": reading the model list failed (the connection failed); serving the built-in list\n"
	if got := buf.String(); got != want {
		t.Errorf("log = %q, want %q", got, want)
	}
}

func (s Suite) ModelReadLogHoldsNoReplyText(t *testing.T) {
	t.Helper()
	buf := s.Log
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan struct{})
	defer func() {
		ln.Close()
		<-served
	}()
	go func() {
		defer close(served)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.SetDeadline(time.Now().Add(5 * time.Second))
			if _, err := http.ReadRequest(bufio.NewReader(c)); err == nil {
				io.WriteString(c, "denied-for-person@example.test-acct-claim-123456\r\n\r\n")
			}
			c.Close()
		}
	}()
	call := s.call("http://" + ln.Addr().String())
	if _, err := s.List(context.Background(), call); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	if !strings.Contains(got, "the request failed") {
		t.Errorf("log = %q, want the failed request logged", got)
	}
	for _, leak := range []string{"person@example.test", "acct-claim-123456", "denied-for", "127.0.0.1"} {
		if strings.Contains(got, leak) {
			t.Errorf("log = %q, holds %q", got, leak)
		}
	}
}

func (s Suite) ModelReadCancelledIsNotLogged(t *testing.T) {
	t.Helper()
	buf := s.Log
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	call := s.call(srv.URL)
	if _, err := s.List(ctx, call); err != nil {
		t.Fatal(err)
	}
	if buf.Len() != 0 {
		t.Errorf("log = %q, want nothing", buf.String())
	}
}
