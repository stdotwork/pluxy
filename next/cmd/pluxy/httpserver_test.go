package main

import (
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math/big"
	"mime/multipart"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func startTestHTTPServer(t *testing.T, handler http.Handler) net.Listener {
	t.Helper()
	srv := newHTTPServer(handler)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() {
		srv.Close()
		ln.Close()
	})
	return ln
}

func withShortBodyStall(t *testing.T, d time.Duration) {
	t.Helper()
	old := bodyStall
	bodyStall = d
	t.Cleanup(func() { bodyStall = old })
}

func TestServerClosesAnIdleKeepAliveConnection(t *testing.T) {
	old := serverIdleTimeout
	serverIdleTimeout = 200 * time.Millisecond
	t.Cleanup(func() { serverIdleTimeout = old })

	ln := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok")
	}))

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: pluxy.test\r\nConnection: keep-alive\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(conn)
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "ok" || resp.Close {
		t.Fatalf("reply: status %d, body %q, close %v; want 200, \"ok\", kept open", resp.StatusCode, body, resp.Close)
	}

	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if n, err := r.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("idle connection: read %d bytes, error %v; want the server to close it (io.EOF)", n, err)
	}
}

func TestServerCutsOffStalledRequestBody(t *testing.T) {
	const stall = 150 * time.Millisecond
	withShortBodyStall(t, stall)

	readErr := make(chan error, 1)
	ln := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		readErr <- err
	}))

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	start := time.Now()
	if _, err := io.WriteString(conn, "POST / HTTP/1.1\r\nHost: pluxy.test\r\nContent-Length: 100\r\n\r\n"+strings.Repeat("a", 50)); err != nil {
		t.Fatal(err)
	}

	limit := 6 * stall
	select {
	case err := <-readErr:
		if err == nil {
			t.Fatal("handler read succeeded on half a body; want stall error")
		}
		if elapsed := time.Since(start); elapsed > limit {
			t.Fatalf("handler read failed after %s; want within %s", elapsed, limit)
		}
	case <-time.After(limit):
		t.Fatalf("handler read still blocked after %s; want stall cutoff within %s", limit, limit)
	}

	conn.SetReadDeadline(start.Add(limit))
	if _, err := io.Copy(io.Discard, conn); err != nil {
		t.Fatalf("client connection not closed within %s: %v", limit, err)
	}
}

func TestServerAllowsSlowRequestBody(t *testing.T) {
	const stall = 150 * time.Millisecond
	withShortBodyStall(t, stall)

	ln := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusRequestTimeout)
			return
		}
		w.Write(body)
	}))

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))

	const chunks = 7
	chunk := "0123456789"
	want := strings.Repeat(chunk, chunks)
	start := time.Now()
	if _, err := fmt.Fprintf(conn, "POST / HTTP/1.1\r\nHost: pluxy.test\r\nContent-Length: %d\r\n\r\n", len(want)); err != nil {
		t.Fatal(err)
	}
	for i := range chunks {
		if i > 0 {
			time.Sleep(stall / 3)
		}
		if _, err := io.WriteString(conn, chunk); err != nil {
			t.Fatalf("chunk %d write failed: %v", i, err)
		}
	}
	if elapsed := time.Since(start); elapsed <= stall {
		t.Fatalf("slow upload finished in %s; test expected longer than %s", elapsed, stall)
	}

	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || string(body) != want {
		t.Fatalf("reply: status %d, body %q; want 200 and %q", resp.StatusCode, body, want)
	}
}

func TestServerStreamsReplyAfterBodyAndReusesKeepAlive(t *testing.T) {
	const stall = 150 * time.Millisecond
	withShortBodyStall(t, stall)

	streamCtxErr := make(chan error, 1)
	ln := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusRequestTimeout)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		if r.URL.Path == "/second" {
			w.Write(body)
			return
		}
		rc := http.NewResponseController(w)
		w.WriteHeader(http.StatusOK)
		for i := range 6 {
			if i > 0 {
				time.Sleep(stall / 3)
			}
			if err := r.Context().Err(); err != nil {
				streamCtxErr <- err
				return
			}
			fmt.Fprintf(w, "%s:%d\n", body, i)
			_ = rc.Flush()
		}
		streamCtxErr <- nil
	}))

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	br := bufio.NewReader(conn)

	if _, err := io.WriteString(conn, "POST /stream HTTP/1.1\r\nHost: pluxy.test\r\nConnection: keep-alive\r\nContent-Length: 5\r\n\r\nhello"); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := <-streamCtxErr; err != nil {
		t.Fatalf("handler context cancelled during streamed reply: %v", err)
	}
	want := "hello:0\nhello:1\nhello:2\nhello:3\nhello:4\nhello:5\n"
	if resp.StatusCode != http.StatusOK || resp.Close || string(got) != want {
		t.Fatalf("stream reply: status %d, close %v, body %q; want 200, open, %q", resp.StatusCode, resp.Close, got, want)
	}

	if _, err := io.WriteString(conn, "POST /second HTTP/1.1\r\nHost: pluxy.test\r\nConnection: keep-alive\r\nContent-Length: 5\r\n\r\nworld"); err != nil {
		t.Fatal(err)
	}
	resp2, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatalf("second request on keep-alive connection failed: %v", err)
	}
	got2, err := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp2.StatusCode != http.StatusOK || string(got2) != "world" {
		t.Fatalf("second reply: status %d, body %q; want 200, \"world\"", resp2.StatusCode, got2)
	}
}

func TestServerRepliesWhenHandlerDoesNotReadBody(t *testing.T) {
	const stall = 150 * time.Millisecond

	t.Run("with body", func(t *testing.T) {
		withShortBodyStall(t, stall)

		entered := make(chan struct{}, 1)
		ctxErr := make(chan error, 1)
		ln := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/second" {
				body, _ := io.ReadAll(r.Body)
				w.Write(body)
				return
			}
			entered <- struct{}{}
			time.Sleep(2 * stall)
			ctxErr <- r.Context().Err()
			io.WriteString(w, "ok")
		}))

		conn, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(10 * time.Second))
		br := bufio.NewReader(conn)

		if _, err := io.WriteString(conn, "POST /unread HTTP/1.1\r\nHost: pluxy.test\r\nConnection: keep-alive\r\nContent-Length: 5\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		<-entered
		if _, err := io.WriteString(conn, "hello"); err != nil {
			t.Fatal(err)
		}

		resp, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if err := <-ctxErr; err != nil {
			t.Fatalf("handler context cancelled while body unread: %v", err)
		}
		if resp.StatusCode != http.StatusOK || resp.Close || string(body) != "ok" {
			t.Fatalf("reply: status %d, close %v, body %q; want 200, open, \"ok\"", resp.StatusCode, resp.Close, body)
		}

		if _, err := io.WriteString(conn, "POST /second HTTP/1.1\r\nHost: pluxy.test\r\nConnection: keep-alive\r\nContent-Length: 5\r\n\r\nagain"); err != nil {
			t.Fatal(err)
		}
		resp2, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatalf("second request after unread body failed: %v", err)
		}
		body2, err := io.ReadAll(resp2.Body)
		resp2.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if resp2.StatusCode != http.StatusOK || string(body2) != "again" {
			t.Fatalf("second reply: status %d, body %q; want 200, \"again\"", resp2.StatusCode, body2)
		}
	})

	t.Run("without body", func(t *testing.T) {
		withShortBodyStall(t, stall)

		ctxErr := make(chan error, 1)
		ln := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(2 * stall)
			ctxErr <- r.Context().Err()
			io.WriteString(w, "ok")
		}))

		conn, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(10 * time.Second))

		if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: pluxy.test\r\nConnection: keep-alive\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if err := <-ctxErr; err != nil {
			t.Fatalf("handler context cancelled on request without body: %v", err)
		}
		if resp.StatusCode != http.StatusOK || resp.Close || string(body) != "ok" {
			t.Fatalf("reply: status %d, close %v, body %q; want 200, open, \"ok\"", resp.StatusCode, resp.Close, body)
		}
	})
}

func TestServerBodyStallCompatibility(t *testing.T) {
	const stall = 150 * time.Millisecond

	t.Run("MaxBytesReader", func(t *testing.T) {
		withShortBodyStall(t, stall)

		ln := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8))
			if err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					http.Error(w, "too large", http.StatusRequestEntityTooLarge)
					return
				}
				http.Error(w, err.Error(), http.StatusRequestTimeout)
				return
			}
			w.Write(body)
		}))

		client := &http.Client{Timeout: 5 * time.Second}
		defer client.CloseIdleConnections()
		baseURL := "http://" + ln.Addr().String()

		resp, err := client.Post(baseURL, "text/plain", strings.NewReader("small"))
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || string(got) != "small" {
			t.Fatalf("within limit: status %d, body %q; want 200, \"small\"", resp.StatusCode, got)
		}

		resp2, err := client.Post(baseURL, "text/plain", strings.NewReader("0123456789abcdef"))
		if err != nil {
			t.Fatal(err)
		}
		resp2.Body.Close()
		if resp2.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("over limit: status %d; want 413", resp2.StatusCode)
		}
	})

	t.Run("multipart", func(t *testing.T) {
		withShortBodyStall(t, stall)

		ln := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			defer r.MultipartForm.RemoveAll()
			f, _, err := r.FormFile("file")
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			defer f.Close()
			data, err := io.ReadAll(f)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			fmt.Fprintf(w, "%s:%s", r.FormValue("note"), data)
		}))

		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		if err := mw.WriteField("note", "ok"); err != nil {
			t.Fatal(err)
		}
		part, err := mw.CreateFormFile("file", "a.txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(part, "payload"); err != nil {
			t.Fatal(err)
		}
		if err := mw.Close(); err != nil {
			t.Fatal(err)
		}

		client := &http.Client{Timeout: 5 * time.Second}
		defer client.CloseIdleConnections()
		resp, err := client.Post("http://"+ln.Addr().String(), mw.FormDataContentType(), &buf)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || string(got) != "ok:payload" {
			t.Fatalf("multipart reply: status %d, body %q; want 200, \"ok:payload\"", resp.StatusCode, got)
		}
	})

	t.Run("Expect 100-continue", func(t *testing.T) {
		withShortBodyStall(t, stall)

		readErr := make(chan error, 1)
		ln := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/reject" {
				time.Sleep(2 * stall)
				http.Error(w, "denied", http.StatusUnauthorized)
				return
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				readErr <- err
				return
			}
			w.Write(body)
		}))

		conn, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(10 * time.Second))
		br := bufio.NewReader(conn)

		if _, err := io.WriteString(conn, "POST /ok HTTP/1.1\r\nHost: pluxy.test\r\nExpect: 100-continue\r\nContent-Length: 5\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		line, err := br.ReadString('\n')
		if err != nil || !strings.Contains(line, "100 Continue") {
			t.Fatalf("expected 100 Continue, got %q, err %v", line, err)
		}
		if _, err := br.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(conn, "hello"); err != nil {
			t.Fatal(err)
		}
		resp, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || string(got) != "hello" {
			t.Fatalf("100-continue reply: status %d, body %q; want 200, \"hello\"", resp.StatusCode, got)
		}

		rejectConn, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer rejectConn.Close()
		rejectConn.SetDeadline(time.Now().Add(10 * time.Second))
		if _, err := io.WriteString(rejectConn, "POST /reject HTTP/1.1\r\nHost: pluxy.test\r\nExpect: 100-continue\r\nContent-Length: 5\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		rejectResp, err := http.ReadResponse(bufio.NewReader(rejectConn), nil)
		if err != nil {
			t.Fatal(err)
		}
		rejectResp.Body.Close()
		if rejectResp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("rejected 100-continue: status %d; want 401", rejectResp.StatusCode)
		}

		stallConn, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer stallConn.Close()
		stallConn.SetDeadline(time.Now().Add(6 * stall))
		sbr := bufio.NewReader(stallConn)
		if _, err := io.WriteString(stallConn, "POST /stall HTTP/1.1\r\nHost: pluxy.test\r\nExpect: 100-continue\r\nContent-Length: 5\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		line, err = sbr.ReadString('\n')
		if err != nil || !strings.Contains(line, "100 Continue") {
			t.Fatalf("expected 100 Continue before stall, got %q, err %v", line, err)
		}
		select {
		case err := <-readErr:
			if err == nil {
				t.Fatal("stalled 100-continue read succeeded; want error")
			}
		case <-time.After(6 * stall):
			t.Fatal("stalled 100-continue did not time out")
		}
	})
}

func testTLSCert(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

func TestServerBodyStallHTTP2(t *testing.T) {
	const stall = 150 * time.Millisecond
	withShortBodyStall(t, stall)

	readErr := make(chan error, 1)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cert, pool := testTLSCert(t)
	srv := newHTTPServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stall" {
			_, err := io.ReadAll(r.Body)
			readErr <- err
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusRequestTimeout)
			return
		}
		rc := http.NewResponseController(w)
		w.WriteHeader(http.StatusOK)
		for i := range 6 {
			if i > 0 {
				time.Sleep(stall / 3)
			}
			fmt.Fprintf(w, "%s:%d\n", body, i)
			_ = rc.Flush()
		}
	}))
	srv.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}}
	go srv.ServeTLS(ln, "", "")
	t.Cleanup(func() {
		srv.Close()
		ln.Close()
	})

	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{RootCAs: pool},
			ForceAttemptHTTP2: true,
		},
		Timeout: 10 * time.Second,
	}
	defer client.CloseIdleConnections()
	baseURL := "https://" + ln.Addr().String()

	t.Run("stalled body", func(t *testing.T) {
		pr, pw := io.Pipe()
		defer pw.Close()
		reqDone := make(chan error, 1)
		go func() {
			req, err := http.NewRequest(http.MethodPost, baseURL+"/stall", pr)
			if err != nil {
				reqDone <- err
				return
			}
			resp, err := client.Do(req)
			if err == nil {
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
			reqDone <- err
		}()
		if _, err := pw.Write([]byte("half")); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-readErr:
			if err == nil {
				t.Fatal("HTTP/2 stalled body read succeeded; want error")
			}
		case <-time.After(6 * stall):
			t.Fatal("HTTP/2 stalled body did not time out")
		}
		pw.Close()
		<-reqDone
	})

	t.Run("streamed reply after body", func(t *testing.T) {
		resp, err := client.Post(baseURL+"/stream", "text/plain", strings.NewReader("h2"))
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		want := "h2:0\nh2:1\nh2:2\nh2:3\nh2:4\nh2:5\n"
		if resp.ProtoMajor != 2 || resp.StatusCode != http.StatusOK || string(got) != want {
			t.Fatalf("HTTP/2 stream reply: proto HTTP/%d, status %d, body %q; want HTTP/2, 200, %q", resp.ProtoMajor, resp.StatusCode, got, want)
		}
	})
}
