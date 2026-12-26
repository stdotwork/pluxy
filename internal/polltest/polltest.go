package polltest

import (
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stdotwork/pluxy/sdk"
)

func Run(t *testing.T, client **http.Client, want time.Duration, poll func(t *testing.T)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		old := *client
		*client = sdk.NewClient(sdk.NoRedirects(), sdk.WithTimeout(old.Timeout), sdk.TuneTransport(func(tr *http.Transport) {
			tr.DisableKeepAlives = true
		}))
		defer func() { *client = old }()
		start := time.Now()
		poll(t)
		if got := time.Since(start); got != want {
			t.Errorf("polling took %v, want %v", got, want)
		}
	})
}
