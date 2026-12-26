package packages

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
)

var (
	IndexTimeout    = 30 * time.Second
	DownloadTimeout = 10 * time.Minute
	StallTimeout    = 30 * time.Second
)

var MaxArchive int64 = maxArchiveSize

var (
	errWhole = errors.New("whole-download deadline")
	errStall = errors.New("stall deadline")
)

type limits struct {
	whole time.Duration
	max   int64
}

type fetched struct {
	size   int64
	sha256 string
	base   string
}

func fetchTo(ctx context.Context, client *http.Client, loc string, l limits, w io.Writer) (fetched, error) {
	ctx, cancelWhole := context.WithTimeoutCause(ctx, l.whole, errWhole)
	defer cancelWhole()
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stall := StallTimeout
	timer := time.AfterFunc(stall, func() { cancel(errStall) })
	defer timer.Stop()
	limited := func(err error) error {
		switch context.Cause(ctx) {
		case errWhole:
			return fmt.Errorf("%w: GET %s: the download did not finish within %s", ErrFetch, RedactURL(loc), l.whole)
		case errStall:
			return fmt.Errorf("%w: GET %s: no data came for %s", ErrFetch, RedactURL(loc), stall)
		}
		return err
	}
	body, base, err := open(ctx, client, loc, l.max)
	if err != nil {
		return fetched{}, limited(err)
	}
	defer body.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), &stallReader{r: io.LimitReader(body, l.max+1), timer: timer, every: stall})
	if err != nil {
		return fetched{}, limited(fmt.Errorf("%w: reading %s: %v", ErrFetch, RedactURL(loc), err))
	}
	if n > l.max {
		return fetched{}, tooLarge{loc: loc, max: l.max}
	}
	return fetched{size: n, sha256: hex.EncodeToString(h.Sum(nil)), base: base}, nil
}

type tooLarge struct {
	loc string
	max int64
}

func (e tooLarge) Error() string {
	return fmt.Sprintf("%v: %s is larger than the %s allowed", ErrRefused, RedactURL(e.loc), sizeText(e.max))
}

func (e tooLarge) Is(target error) bool { return target == ErrRefused || target == ErrTooLarge }

var ErrTooLarge = errors.New("too large")

var errMissing = errors.New("missing")

type stallReader struct {
	r     io.Reader
	timer *time.Timer
	every time.Duration
}

func (s *stallReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if n > 0 {
		s.timer.Reset(s.every)
	}
	return n, err
}

func sizeText(n int64) string {
	if n > 0 && n%(1<<20) == 0 {
		return fmt.Sprintf("%d MiB", n>>20)
	}
	return fmt.Sprintf("%d bytes", n)
}

func open(ctx context.Context, client *http.Client, loc string, limit int64) (io.ReadCloser, string, error) {
	if !isHTTPS(loc) {
		f, err := private.Open(loc)
		if errors.Is(err, os.ErrNotExist) {
			return nil, "", fmt.Errorf("%w: %w: %v", ErrFetch, errMissing, err)
		}
		if err != nil {
			return nil, "", fmt.Errorf("%w: %v", ErrFetch, err)
		}
		return f, loc, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, loc, nil)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %s is not a valid URL", ErrFetch, RedactURL(loc))
	}
	req.Header.Set("Accept-Encoding", "identity")
	if client.CheckRedirect == nil {
		c := *client
		c.CheckRedirect = httpsRedirectsOnly
		client = &c
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("%w: GET %s: %v", ErrFetch, RedactURL(loc), withoutURLAndQuery(err))
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, "", fmt.Errorf("%w: %w: GET %s: %s", ErrFetch, errMissing, RedactURL(loc), resp.Status)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, "", fmt.Errorf("%w: GET %s: %s", ErrFetch, RedactURL(loc), resp.Status)
	}
	if resp.ContentLength > limit {
		resp.Body.Close()
		return nil, "", tooLarge{loc: loc, max: limit}
	}
	return resp.Body, baseOf(resp), nil
}

func baseOf(resp *http.Response) string {
	for r := resp.Request; ; r = r.Response.Request {
		if strings.EqualFold(path.Ext(r.URL.Path), ".json") {
			return r.URL.String()
		}
		if r.Response == nil || r.Response.Request == nil {
			return resp.Request.URL.String()
		}
	}
}

func withoutURLAndQuery(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}
