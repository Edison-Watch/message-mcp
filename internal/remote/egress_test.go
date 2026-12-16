package remote

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func traceServer(t *testing.T, body func(n int64) (int, string)) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		code, b := body(calls.Add(1))
		w.WriteHeader(code)
		fmt.Fprint(w, b)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestLookupEgressParsesTrace(t *testing.T) {
	srv, _ := traceServer(t, func(int64) (int, string) {
		return 200, "fl=1\nh=www.cloudflare.com\nip=203.0.113.7\nts=1\nloc=NL\ncolo=AMS\n"
	})
	got, err := LookupEgress(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if want := (EgressInfo{IP: "203.0.113.7", Country: "NL"}); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestLookupEgressUnknownCountry(t *testing.T) {
	srv, _ := traceServer(t, func(int64) (int, string) { return 200, "ip=203.0.113.7\n" })
	got, err := LookupEgress(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if want := (EgressInfo{IP: "203.0.113.7", Country: "unknown"}); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestLookupEgressRejectsBadAnswers(t *testing.T) {
	for name, resp := range map[string]struct {
		code int
		body string
	}{
		"http error": {500, "ip=203.0.113.7\n"},
		"no ip":      {200, "loc=NL\n"},
		"garbage ip": {200, "ip=not-an-ip\n"},
		"ipv6":       {200, "ip=2001:db8::1\nloc=NL\n"},
	} {
		t.Run(name, func(t *testing.T) {
			srv, _ := traceServer(t, func(int64) (int, string) { return resp.code, resp.body })
			if _, err := LookupEgress(context.Background(), srv.URL); err == nil {
				t.Fatal("want an error")
			}
		})
	}
}

// syncBuf is a log sink the LogEgress goroutine and the test can share.
type syncBuf struct {
	mu  chan struct{}
	buf bytes.Buffer
}

func newSyncBuf() *syncBuf { b := &syncBuf{mu: make(chan struct{}, 1)}; b.mu <- struct{}{}; return b }
func (b *syncBuf) Write(p []byte) (int, error) {
	<-b.mu
	defer func() { b.mu <- struct{}{} }()
	return b.buf.Write(p)
}
func (b *syncBuf) String() string {
	<-b.mu
	defer func() { b.mu <- struct{}{} }()
	return b.buf.String()
}

func TestLogEgressLogsOnlyChanges(t *testing.T) {
	srv, calls := traceServer(t, func(n int64) (int, string) {
		if n <= 3 {
			return 200, "ip=203.0.113.7\nloc=IR\n"
		}
		return 200, "ip=203.0.113.8\nloc=NL\n"
	})
	out := newSyncBuf()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { LogEgress(ctx, zerolog.New(out), srv.URL, 5*time.Millisecond); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for calls.Load() < 6 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	log := out.String()
	if n := strings.Count(log, "Public egress address"); n != 2 {
		t.Fatalf("want 2 log lines (one per address), got %d:\n%s", n, log)
	}
	for _, want := range []string{`"egress_ip":"203.0.113.7","egress_country":"IR"`, `"egress_ip":"203.0.113.8","egress_country":"NL"`} {
		if !strings.Contains(log, want) {
			t.Fatalf("log lacks %s:\n%s", want, log)
		}
	}
}

func TestLogEgressOff(t *testing.T) {
	t.Setenv("MESSAGE_MCP_EGRESS_CHECK", "off")
	srv, calls := traceServer(t, func(int64) (int, string) { return 200, "ip=203.0.113.7\n" })
	LogEgress(context.Background(), zerolog.Nop(), srv.URL, time.Millisecond)
	if calls.Load() != 0 {
		t.Fatal("the check ran although MESSAGE_MCP_EGRESS_CHECK=off")
	}
}
