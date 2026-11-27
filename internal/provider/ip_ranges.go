package provider

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

const (
	publicIPv4RangesURL = "https://www.cloudflare.com/ips-v4"
	publicIPv6RangesURL = "https://www.cloudflare.com/ips-v6"

	publicRangesRequestTimeout = 15 * time.Second
	maxPublicRangesBytes       = 1 << 20
)

// ipFamily identifies one of the two public Cloudflare address families. The
// family is also the cache and singleflight key so IPv4 and IPv6 requests
// never share a result.
type ipFamily string

const (
	ipFamilyIPv4 ipFamily = "ipv4"
	ipFamilyIPv6 ipFamily = "ipv6"
)

func (f ipFamily) description() string {
	if f == ipFamilyIPv6 {
		return "IPv6"
	}

	return "IPv4"
}

func (f ipFamily) endpoint() string {
	if f == ipFamilyIPv6 {
		return publicIPv6RangesURL
	}

	return publicIPv4RangesURL
}

func (f ipFamily) accepted(addr netip.Addr) bool {
	if f == ipFamilyIPv6 {
		return addr.Is6()
	}

	return addr.Is4()
}

// publicRangesClient is intentionally independent of any provider
// configuration: it reads only the fixed public Cloudflare endpoints. Tests
// replace it on a providerRuntime to point at a loopback endpoint.
type publicRangesClient struct {
	endpoints  map[ipFamily]string
	httpClient *http.Client
	timeout    time.Duration
}

func newPublicRangesClient() *publicRangesClient {
	return &publicRangesClient{
		endpoints: map[ipFamily]string{
			ipFamilyIPv4: publicIPv4RangesURL,
			ipFamilyIPv6: publicIPv6RangesURL,
		},
		httpClient: newPublicRangesHTTPClient(),
		timeout:    publicRangesRequestTimeout,
	}
}

func newPublicRangesHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()

	return &http.Client{
		Transport: transport,
		Timeout:   publicRangesRequestTimeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (c *publicRangesClient) fetch(ctx context.Context, family ipFamily) ([]string, error) {
	endpoint := c.endpoints[family]
	if endpoint == "" {
		return nil, fmt.Errorf("public %s CIDR list endpoint is not configured", family.description())
	}

	timeout := c.timeout
	if timeout <= 0 {
		timeout = publicRangesRequestTimeout
	}

	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("public %s CIDR list request could not be built", family.description())
	}

	req.Header.Set("Accept", "text/plain")
	req.Header.Set("Cache-Control", "no-store")
	req.Header.Set("Pragma", "no-cache")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, safePublicRangesTransportError(requestCtx, family, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))

		return nil, fmt.Errorf(
			"public %s CIDR list request failed with status %d",
			family.description(),
			resp.StatusCode,
		)
	}

	if resp.ContentLength > maxPublicRangesBytes {
		return nil, publicRangesTooLargeError(family)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPublicRangesBytes+1))
	if err != nil {
		return nil, safePublicRangesTransportError(requestCtx, family, err)
	}

	if len(body) > maxPublicRangesBytes {
		return nil, publicRangesTooLargeError(family)
	}

	prefixes, err := parsePublicRanges(body, family)
	if err != nil {
		return nil, fmt.Errorf("public %s CIDR list response is invalid: %w", family.description(), err)
	}

	return prefixes, nil
}

func publicRangesTooLargeError(family ipFamily) error {
	return fmt.Errorf(
		"public %s CIDR list response body exceeds %d bytes",
		family.description(),
		maxPublicRangesBytes,
	)
}

func safePublicRangesTransportError(ctx context.Context, family ipFamily, err error) error {
	return fmt.Errorf(
		"public %s CIDR list request %s",
		family.description(),
		transportFailureReason(ctx, err),
	)
}

// transportFailureReason classifies an error without inspecting or exposing its
// text. Callers only ever emit this fixed safe reason.
func transportFailureReason(ctx context.Context, err error) string {
	switch {
	case errors.Is(ctx.Err(), context.Canceled), errors.Is(err, context.Canceled):
		return "was cancelled"
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
		return "timed out"
	default:
		var netError net.Error
		if errors.As(err, &netError) && netError.Timeout() {
			return "timed out"
		}

		return "failed with a transport error"
	}
}

// parsePublicRanges trims every line, ignores blank lines and preserves the
// server's order and CIDR text. Each non-blank line must parse as a CIDR prefix
// of the requested address family.
func parsePublicRanges(body []byte, family ipFamily) ([]string, error) {
	prefixes := make([]string, 0, strings.Count(string(body), "\n")+1)

	for index, rawLine := range strings.Split(string(body), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}

		prefix, err := netip.ParsePrefix(line)
		if err != nil {
			return nil, fmt.Errorf("line %d is not a valid CIDR prefix", index+1)
		}

		if !family.accepted(prefix.Addr()) {
			return nil, fmt.Errorf("line %d is not an %s CIDR prefix", index+1, family.description())
		}

		prefixes = append(prefixes, line)
	}

	if len(prefixes) == 0 {
		return nil, errors.New("response contains no CIDR prefixes")
	}

	return prefixes, nil
}
