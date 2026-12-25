package main

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/sdktest"
)

func TestLargeBodiesGoToGoogleCompressed(t *testing.T) {
	body := []byte(`{"contents":[{"role":"user","parts":[{"text":"` + strings.Repeat("the same words ", 4000) + `"}]}]}`)
	for url, want := range map[string]string{
		"https://generativelanguage.googleapis.com/v1beta/models/m:generateContent":                                      "gzip",
		"https://aiplatform.googleapis.com/v1/publishers/google/models/m:generateContent":                                "gzip",
		"https://us-central1-aiplatform.googleapis.com/v1/projects/p/locations/l/publishers/google/models/m:countTokens": "gzip",
		"https://aiplatform.eu.rep.googleapis.com/v1/projects/p/locations/eu/publishers/google/models/m:generateContent": "gzip",
		"https://gateway.example/v1beta/models/m:generateContent":                                                        "",
		"https://generativelanguage.googleapis.com.evil.x/v1beta/models/m:generateContent":                               "",
	} {
		t.Run(url, func(t *testing.T) {
			up := sdktest.AnyHost(t)
			original := client
			client = sdk.NewClient(sdk.TuneTransport(up.Tune))
			t.Cleanup(func() { client = original })
			resp, err := postBody(context.Background(), target{url: url, authorize: func(http.Header) {}}, body, false, "m")
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if got := up.Last(); got.Encoding != want || string(got.Body) != string(body) {
				t.Fatalf("Content-Encoding %q, want %q; body unchanged: %v", got.Encoding, want, string(got.Body) == string(body))
			}
		})
	}
}
