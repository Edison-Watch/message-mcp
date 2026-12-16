package remote

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/rs/zerolog"
)

// EgressTraceURL answers with our public address as Cloudflare sees it
// ("ip=") and the country Cloudflare places that address in ("loc=").
const EgressTraceURL = "https://www.cloudflare.com/cdn-cgi/trace"

// EgressInfo is the public address the server's outbound IPv4 traffic leaves
// from, and the country one geolocation provider gives for it.
type EgressInfo struct {
	IP      string
	Country string
}

// LookupEgress asks traceURL which public IPv4 address the request came from.
// It forces IPv4 because the networks' sign-in requests leave over IPv4, so
// this is the address they see.
func LookupEgress(ctx context.Context, traceURL string) (EgressInfo, error) {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = func(ctx context.Context, _, addr string) (net.Conn, error) {
		return dialer.DialContext(ctx, "tcp4", addr)
	}
	defer tr.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, traceURL, nil)
	if err != nil {
		return EgressInfo{}, err
	}
	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		return EgressInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return EgressInfo{}, fmt.Errorf("trace: HTTP %d", resp.StatusCode)
	}
	var info EgressInfo
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 8<<10))
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), "=")
		switch k {
		case "ip":
			info.IP = v
		case "loc":
			info.Country = v
		}
	}
	if ip := net.ParseIP(info.IP); ip == nil || ip.To4() == nil {
		return EgressInfo{}, fmt.Errorf("trace: no IPv4 address in the answer")
	}
	// The address is what matters; a provider without a country for it
	// still tells us which address to look up elsewhere.
	if info.Country == "" {
		info.Country = "unknown"
	}
	return info, nil
}

// LogEgress logs the server's public IPv4 address at start and again whenever
// it changes, checking every interval. Networks such as Facebook place a
// sign-in by this address, so the log shows which address a "login from
// <country>" alert was about. MESSAGE_MCP_EGRESS_CHECK=off turns it off.
func LogEgress(ctx context.Context, log zerolog.Logger, traceURL string, interval time.Duration) {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("MESSAGE_MCP_EGRESS_CHECK")), "off") {
		return
	}
	var last EgressInfo
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		info, err := LookupEgress(ctx, traceURL)
		switch {
		case err != nil:
			if ctx.Err() == nil {
				log.Warn().Err(err).Msg("Could not look up the public egress address")
			}
		case info != last:
			log.Info().Str("egress_ip", info.IP).Str("egress_country", info.Country).
				Str("source", "cloudflare trace").Msg("Public egress address")
			last = info
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
