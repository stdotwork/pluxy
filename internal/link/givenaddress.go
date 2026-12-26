package link

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/management"
)

const (
	codeHead   = 1 + 2*codeHalf
	prefixLong = len(management.JoinCodePrefix)

	addressMarks = "!\"$&'()*+,-.;<=>[]_~:/ "
)

var (
	versionedPayload = `A[Q-Za-f][A-Za-z0-9_-]{21,}`
	bareHead         = regexp.MustCompile(`^` + versionedPayload + `$`)
	damagedPrefix    = regexp.MustCompile(`^(?:(?i:pxj)[.-]?|(?i:[pxj]{0,3})_)` + versionedPayload)
	versionStart     = regexp.MustCompile(`^A[Q-Za-f]`)
	codeText         = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	encodedAddress   = regexp.MustCompile(`https://|[0-9]{1,3}(?:\.[0-9]{1,3}){3}|\[[0-9A-Fa-f:]{0,4}:[0-9A-Fa-f:.]{3,}| {4}`)

	errHoldsCode   = &HomeError{Code: "invalid_request", Message: "that has a join code in it: copy all of it, from " + management.JoinCodePrefix + " on, and nothing else"}
	errNameOrPiece = &HomeError{Code: "invalid_request", Message: "that is built like a part of a join code: copy all of it, from " + management.JoinCodePrefix + " on. If it is the name of your home's computer instead, type the name in small letters"}
)

func GivenAddress(s string) (string, error) {
	if strings.Contains(strings.ToLower(s), management.JoinCodePrefix) {
		return "", errHoldsCode
	}
	address, err := NormalizeAddress(s)
	if err != nil {
		return "", err
	}
	host := hostOf(address)
	switch {
	case isPlainIP(host):
		return address, nil
	case damagedPrefix.MatchString(host), slices.ContainsFunc(strings.Split(host, "."), holdsCodeAddresses), bareHead.MatchString(strings.Trim(strings.TrimSpace(s), "/")):
		return "", errNameOrPiece
	}
	return address, nil
}

func holdsCodeAddresses(label string) bool {
	if !codeText.MatchString(label) {
		return false
	}
	for lost := range min(prefixLong+1, len(label)) {
		payload := label[lost:]
		if b := decoded(payload); versionStart.MatchString(payload) && len(b) > codeHead && startsAddresses(b[codeHead:]) {
			return true
		}
	}
	for offset := range min(4, len(label)) {
		if encodedAddress.Match(decoded(label[offset:])) {
			return true
		}
	}
	return false
}

func startsAddresses(b []byte) bool {
	for len(b) > 0 && utf8.FullRune(b) {
		r, size := utf8.DecodeRune(b)
		plain := r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || strings.ContainsRune(addressMarks, r)
		if r == utf8.RuneError || r < utf8.RuneSelf && !plain {
			return false
		}
		b = b[size:]
	}
	return true
}

func decoded(text string) []byte {
	if len(text)%4 == 1 {
		text = text[:len(text)-1]
	}
	b, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil {
		return nil
	}
	return b
}

func hostOf(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func isPlainIP(host string) bool {
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Zone() == ""
}

func shownAddress(address string) string {
	if isPlainIP(hostOf(address)) {
		return address
	}
	return ""
}

func placeOf(address string) string {
	return cmpOr(shownAddress(address), "that address")
}

func withoutName(address string, err error) error {
	if err == nil || shownAddress(address) != "" {
		return err
	}
	switch he := (*HomeError)(nil); {
	case errors.Is(err, errPlainRefused):
		return err
	case errors.As(err, &he) && he.Shaped:
		return &HomeError{Code: he.Code, Status: he.Status, Shaped: true, Message: "your home says: " + refusalOf(he)}
	case errors.As(err, &he) && he.Status != 0:
		return &HomeError{Code: he.Code, Status: he.Status, Message: fmt.Sprintf("that address did not answer as a pluxy home: HTTP %d", he.Status)}
	case errors.As(err, &he):
		return &HomeError{Code: he.Code, Message: "that address did not answer as a pluxy home"}
	case errors.Is(err, ErrUnreachable):
		return &unreachableError{cause: errors.New(whyUnreachable(err))}
	}
	return errors.New("this pluxy could not ask that address")
}

func refusalOf(he *HomeError) string {
	switch he.Code {
	case "link_closed":
		return "it is not taking link requests"
	case "too_many_requests":
		return ErrTooMany.Error()
	}
	return fmt.Sprintf("it refused, with HTTP %d", he.Status)
}

func whyUnreachable(err error) string {
	var (
		lookup    *net.DNSError
		timeout   net.Error
		errno     syscall.Errno
		otherName x509.HostnameError
		unknown   x509.UnknownAuthorityError
		invalid   x509.CertificateInvalidError
		untrusted *tls.CertificateVerificationError
		op        *net.OpError
		notTLS    tls.RecordHeaderError
	)
	switch {
	case errors.As(err, &lookup) && lookup.IsNotFound:
		return "no computer has that name. Check it, or give your home's IP address"
	case errors.As(err, &lookup) && lookup.IsTimeout:
		return "looking up that name took too long"
	case errors.As(err, &lookup):
		return "that name could not be looked up. Check it, or give your home's IP address"
	case errors.As(err, &otherName):
		return "the certificate there is for another name"
	case errors.As(err, &unknown):
		return "the certificate there is signed by an authority this computer does not trust"
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return "the certificate there has expired or is not valid yet"
	case errors.As(err, &untrusted):
		return "the certificate there is not one this computer trusts"
	case errors.Is(err, http.ErrSchemeMismatch), errors.As(err, &notTLS):
		return "what answered there does not speak https"
	case errors.As(err, &op) && op.Op == "remote error":
		return "no secure connection could be made there"
	case errors.As(err, &errno):
		return errno.Error()
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return "it did not answer in time"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "the connection closed before a whole answer"
	}
	return "it did not answer as a pluxy home"
}
