// Package stress runs simple HTTP load tests against local services: a fixed
// number of virtual users send GET requests to one URL for a fixed duration.
package stress

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ssajaia/hephaestus/internal/database"
)

// Limits and defaults.
const (
	DefaultVUs       = 10
	MaxVUs           = 100
	DefaultDurationS = 30
	MinDurationS     = 5
	MaxDurationS     = 300

	requestTimeout = 10 * time.Second
	maxBodyRead    = 1 << 20 // bytes read per response; the rest is dropped
	maxSamples     = 100_000 // latency samples kept for the P95 estimate
)

// Config describes a stress test.
type Config struct {
	URL       string `json:"url"`
	VUs       int    `json:"vus"`
	DurationS int    `json:"durationS"`
}

// InputError is a validation error safe to show to the user.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

func inputErr(format string, args ...any) error { return &InputError{fmt.Sprintf(format, args...)} }

// lookupIP resolves host names; replaced in tests.
var lookupIP = func(ctx context.Context, host string) ([]net.IP, error) {
	return net.DefaultResolver.LookupIP(ctx, "ip", host)
}

// Validate applies defaults and checks limits. Only local targets (loopback
// and private networks) are allowed, so Heph cannot be used to flood
// third-party sites.
func Validate(ctx context.Context, c Config) (Config, error) {
	c.URL = strings.TrimSpace(c.URL)
	if c.VUs == 0 {
		c.VUs = DefaultVUs
	}
	if c.DurationS == 0 {
		c.DurationS = DefaultDurationS
	}
	if c.VUs < 1 || c.VUs > MaxVUs {
		return c, inputErr("Virtual users must be between 1 and %d.", MaxVUs)
	}
	if c.DurationS < MinDurationS || c.DurationS > MaxDurationS {
		return c, inputErr("Duration must be between %d and %d seconds.", MinDurationS, MaxDurationS)
	}
	if c.URL == "" {
		return c, inputErr("A target URL is required.")
	}
	u, err := url.Parse(c.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return c, inputErr("Enter a full http:// or https:// URL, e.g. http://localhost:8080/.")
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return c, nil
	}
	ips := []net.IP{net.ParseIP(host)}
	if ips[0] == nil {
		lctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if ips, err = lookupIP(lctx, host); err != nil || len(ips) == 0 {
			return c, inputErr("Cannot resolve host %q.", host)
		}
	}
	for _, ip := range ips {
		if !ip.IsLoopback() && !ip.IsPrivate() {
			return c, inputErr("Only local targets are allowed: localhost, 127.0.0.1 or a private network address.")
		}
	}
	return c, nil
}

// recorder collects results from all virtual users.
type recorder struct {
	mu       sync.Mutex
	start    time.Time
	requests int64
	failed   int64
	latSum   time.Duration
	series   []bucket
	samples  []float64 // milliseconds; reservoir sample once full
	firstErr string
}

type bucket struct {
	requests, failed int
	latSum           time.Duration
}

func (r *recorder) add(done time.Time, lat time.Duration, ok bool, errMsg string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests++
	r.latSum += lat
	sec := int(done.Sub(r.start) / time.Second)
	if sec > MaxDurationS {
		sec = MaxDurationS
	}
	for len(r.series) <= sec {
		r.series = append(r.series, bucket{})
	}
	b := &r.series[sec]
	b.requests++
	b.latSum += lat
	if !ok {
		r.failed++
		b.failed++
		if r.firstErr == "" {
			r.firstErr = errMsg
		}
	}
	ms := float64(lat) / float64(time.Millisecond)
	if len(r.samples) < maxSamples {
		r.samples = append(r.samples, ms)
	} else if i := rand.Int64N(r.requests); i < maxSamples {
		r.samples[i] = ms
	}
}

// fill copies the current totals into run.
func (r *recorder) fill(run *database.StressRun, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	elapsed := now.Sub(r.start)
	run.ElapsedMS = elapsed.Milliseconds()
	run.Requests, run.Failed = r.requests, r.failed
	run.RPS, run.AvgMS, run.P95MS = 0, 0, 0
	if s := elapsed.Seconds(); s > 0 {
		run.RPS = float64(r.requests) / s
	}
	if r.requests > 0 {
		run.AvgMS = float64(r.latSum) / float64(r.requests) / float64(time.Millisecond)
	}
	run.P95MS = percentile(r.samples, 0.95)
	run.Series = make([]database.StressPoint, len(r.series))
	for i, b := range r.series {
		p := database.StressPoint{Requests: b.requests, Failed: b.failed}
		if b.requests > 0 {
			p.AvgMS = float64(b.latSum) / float64(b.requests) / float64(time.Millisecond)
		}
		run.Series[i] = p
	}
	if r.failed > 0 && run.Error == "" {
		run.Error = "First failure: " + r.firstErr
	}
}

// percentile returns the nearest-rank percentile of values (0 if empty).
func percentile(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	i := int(float64(len(sorted))*p+0.999999) - 1
	return sorted[max(0, min(i, len(sorted)-1))]
}

// newClient returns a client sized for the test. It never uses a proxy and
// never follows redirects, so requests stay on the validated target.
func newClient(vus int) *http.Client {
	return &http.Client{
		Timeout: requestTimeout,
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			MaxIdleConns:        vus,
			MaxIdleConnsPerHost: vus,
			MaxConnsPerHost:     vus,
			IdleConnTimeout:     30 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// run sends requests with c.VUs workers until ctx ends.
func run(ctx context.Context, c Config, rec *recorder) {
	client := newClient(c.VUs)
	defer client.CloseIdleConnections()
	var wg sync.WaitGroup
	for range c.VUs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL, nil)
				if err != nil {
					return
				}
				start := time.Now()
				resp, err := client.Do(req)
				if err != nil {
					if ctx.Err() != nil {
						return // cut off by the end of the test; not a failure
					}
					rec.add(time.Now(), time.Since(start), false, unwrapErr(err))
					continue
				}
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBodyRead))
				resp.Body.Close()
				ok := resp.StatusCode < 400
				rec.add(time.Now(), time.Since(start), ok, "HTTP "+resp.Status)
			}
		}()
	}
	wg.Wait()
}

// unwrapErr drops the "Get "url": " prefix of client errors.
func unwrapErr(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return err.Error()
}
