package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestLoginToAnAddressNothingAnswersSaysSoPlainly(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()

	_, err = login(context.Background(), apiKeyCall("http://"+addr+"/v1", "made-up-login-key"), nil)
	want := fmt.Sprintf("pluxy could not reach http://%s/v1: nothing answers at that address. Check the service address, and that the service is running", addr)
	var e *llm.Error
	if !errors.As(err, &e) || e.Message != want || e.Code != llm.CodeUnavailable {
		t.Fatalf("login to a closed port = %v, want unavailable with %q", err, want)
	}
}

func TestUnreachableWhyNamesTheCommonCauses(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{&net.DNSError{Err: "no such host", Name: "x.invalid", IsNotFound: true}, "there is no computer with that name"},
		{&net.DNSError{Err: "server misbehaving", Name: "x.example"}, "its name could not be looked up"},
		{fmt.Errorf("get: %w", context.DeadlineExceeded), "it did not answer in time"},
		{&tls.CertificateVerificationError{Err: errors.New("unknown authority")}, "its certificate is not one pluxy can trust"},
		{&net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")}, "nothing answers at that address"},
		{errors.New("EOF"), "the connection failed"},
	} {
		if got := unreachableWhy(c.err); got != c.want {
			t.Errorf("unreachableWhy(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}
