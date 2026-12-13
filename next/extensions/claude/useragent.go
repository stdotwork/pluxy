package main

import "net/http"

const userAgent = "pluxy-claude/" + version

type defaultUserAgent struct{ next http.RoundTripper }

func (t defaultUserAgent) RoundTrip(req *http.Request) (*http.Response, error) {
	if _, set := req.Header["User-Agent"]; !set {
		req = req.Clone(req.Context())
		req.Header.Set("User-Agent", userAgent)
	}
	return t.next.RoundTrip(req)
}

func identifiedClient(c *http.Client) *http.Client {
	c.Transport = defaultUserAgent{next: c.Transport}
	return c
}
