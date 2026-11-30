package stress

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ssajaia/hephaestus/internal/database"
)

func TestValidate(t *testing.T) {
	lookupIP = func(_ context.Context, host string) ([]net.IP, error) {
		switch host {
		case "devbox.lan":
			return []net.IP{net.ParseIP("192.168.1.20")}, nil
		case "example.com":
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		}
		return nil, errors.New("no such host")
	}
	t.Cleanup(func() {
		lookupIP = func(ctx context.Context, host string) ([]net.IP, error) {
			return net.DefaultResolver.LookupIP(ctx, "ip", host)
		}
	})

	c, err := Validate(context.Background(), Config{URL: " http://localhost:8080/api "})
	if err != nil || c.VUs != DefaultVUs || c.DurationS != DefaultDurationS || c.URL != "http://localhost:8080/api" {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	ok := []string{"http://127.0.0.1:3000", "https://[::1]:8443/x", "http://10.0.0.5/", "http://devbox.lan:8080"}
	for _, u := range ok {
		if _, err := Validate(context.Background(), Config{URL: u}); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	bad := map[string]Config{
		"empty url":    {},
		"no scheme":    {URL: "localhost:8080"},
		"ftp":          {URL: "ftp://localhost/"},
		"public ip":    {URL: "http://8.8.8.8/"},
		"public host":  {URL: "https://example.com/"},
		"unresolvable": {URL: "http://nope.invalid/"},
		"too many vus": {URL: "http://localhost/", VUs: MaxVUs + 1},
		"negative vus": {URL: "http://localhost/", VUs: -1},
		"too short":    {URL: "http://localhost/", DurationS: MinDurationS - 1},
		"too long":     {URL: "http://localhost/", DurationS: MaxDurationS + 1},
	}
	for name, c := range bad {
		_, err := Validate(context.Background(), c)
		var ie *InputError
		if !errors.As(err, &ie) {
			t.Errorf("%s: want InputError, got %v", name, err)
		}
	}
}

func TestPercentile(t *testing.T) {
	var v []float64
	for i := 1; i <= 100; i++ {
		v = append(v, float64(101-i))
	}
	if p := percentile(v, 0.95); p != 95 {
		t.Fatalf("p95 = %v, want 95", p)
	}
	if percentile(nil, 0.95) != 0 {
		t.Fatal("empty input should give 0")
	}
}

func TestRunCountsRequestsAndFailures(t *testing.T) {
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1)%4 == 0 {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		io.WriteString(w, "ok")
	}))
	defer srv.Close()

	rec := &recorder{start: time.Now()}
	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	defer cancel()
	run(ctx, Config{URL: srv.URL, VUs: 4}, rec)

	var res database.StressRun
	rec.fill(&res, time.Now())
	// Requests in flight at the deadline reach the server but are not counted.
	if seen := n.Load(); res.Requests == 0 || res.Requests > seen || seen-res.Requests > 4 {
		t.Fatalf("requests = %d, server saw %d", res.Requests, seen)
	}
	if res.Failed == 0 || res.Failed > res.Requests/3 {
		t.Fatalf("failed = %d of %d, want about a quarter", res.Failed, res.Requests)
	}
	if !strings.Contains(res.Error, "500") {
		t.Fatalf("error = %q, want the HTTP status", res.Error)
	}
	if res.RPS <= 0 || res.AvgMS <= 0 || res.P95MS < res.AvgMS/10 || len(res.Series) < 2 {
		t.Fatalf("metrics: %+v", res)
	}
	total := 0
	for _, p := range res.Series {
		total += p.Requests
	}
	if int64(total) != res.Requests {
		t.Fatalf("series sum %d != requests %d", total, res.Requests)
	}
}

func TestRunConnectionRefused(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()

	rec := &recorder{start: time.Now()}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	run(ctx, Config{URL: "http://" + addr, VUs: 2}, rec)
	var res database.StressRun
	rec.fill(&res, time.Now())
	if res.Requests == 0 || res.Failed != res.Requests || !strings.Contains(res.Error, "refused") {
		t.Fatalf("got %+v", res)
	}
}

func TestManagerStartStop(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "heph.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, err := db.InsertProject(context.Background(), "p", "/p", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()

	m := NewManager(db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer m.Close()
	ctx := context.Background()

	if _, err := m.Start(ctx, p.ID, Config{URL: srv.URL, VUs: 2, DurationS: MinDurationS}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start(ctx, p.ID, Config{URL: srv.URL}); !errors.Is(err, ErrBusy) {
		t.Fatalf("second start: want ErrBusy, got %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	live, found, err := m.Status(ctx, p.ID)
	if err != nil || !found || live.Status != database.StressRunning || live.Requests == 0 {
		t.Fatalf("live status: %+v %v %v", live, found, err)
	}
	if m.Stop(p.ID + 1) {
		t.Fatal("stopped a test of another project")
	}
	if !m.Stop(p.ID) {
		t.Fatal("Stop returned false")
	}
	deadline := time.Now().Add(5 * time.Second)
	for m.Running(p.ID) {
		if time.Now().After(deadline) {
			t.Fatal("test did not stop")
		}
		time.Sleep(20 * time.Millisecond)
	}
	res, found, err := m.Status(ctx, p.ID)
	if err != nil || !found || res.Status != database.StressStopped || res.ID == 0 || res.Requests == 0 {
		t.Fatalf("stored result: %+v %v %v", res, found, err)
	}
}
