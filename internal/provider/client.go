package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultBaseURL        = "https://api.cloudflare.com/client/v4/"
	defaultRequestTimeout = 30 * time.Second
	maxResponseBytes      = 4 << 20
)

type catalogKind string

const (
	catalogKindUser    catalogKind = "user"
	catalogKindAccount catalogKind = "account"
)

// permissionGroup is the validated public metadata used for name and scope
// matching. Catalog responses never contain credentials.
type permissionGroup struct {
	ID     string
	Name   string
	Scopes []string
}

type credentials struct {
	apiToken          optionalString
	apiKey            optionalString
	email             optionalString
	apiUserServiceKey optionalString
}

func (c credentials) present() bool {
	return c.apiToken.set || c.apiKey.set || c.apiUserServiceKey.set
}

// fingerprint identifies the credential set without exposing it. Presence bits
// keep an explicitly empty credential distinct from an absent one.
func (c credentials) fingerprint() string {
	hash := sha256.New()

	for _, field := range []optionalString{
		c.apiToken,
		c.apiKey,
		c.email,
		c.apiUserServiceKey,
	} {
		if field.set {
			_, _ = hash.Write([]byte("1:"))
		} else {
			_, _ = hash.Write([]byte("0:"))
		}

		_, _ = hash.Write([]byte(strconv.Itoa(len(field.value))))
		_, _ = hash.Write([]byte(":"))
		_, _ = hash.Write([]byte(field.value))
		_, _ = hash.Write([]byte("\x00"))
	}

	return hex.EncodeToString(hash.Sum(nil))
}

type apiClient struct {
	baseURL          *url.URL
	baseURLKey       string
	credentials      credentials
	version          string
	frameworkVersion string
	userAgent        string
	httpClient       *http.Client
}

func newAPIClient(
	config providerConfig,
	version string,
	frameworkVersion string,
) (*apiClient, error) {
	rawBaseURL := defaultBaseURL
	if config.baseURL.set {
		rawBaseURL = config.baseURL.value
	}

	baseURL, err := url.Parse(rawBaseURL)
	if err != nil || validateBaseURL(baseURL) != nil {
		return nil, errors.New("invalid base URL")
	}

	if baseURL.Path != "" && !strings.HasSuffix(baseURL.Path, "/") {
		baseURL.Path += "/"
	}

	userAgent := buildUserAgent(
		version,
		frameworkVersion,
		config.terraformVersion,
		config.userAgentSuffix,
	)

	return &apiClient{
		baseURL:    baseURL,
		baseURLKey: baseURL.String(),
		credentials: credentials{
			apiToken:          config.apiToken,
			apiKey:            config.apiKey,
			email:             config.email,
			apiUserServiceKey: config.apiUserServiceKey,
		},
		version:          version,
		frameworkVersion: frameworkVersion,
		userAgent:        userAgent,
		httpClient:       newHTTPClient(),
	}, nil
}

func validateBaseURL(baseURL *url.URL) error {
	if baseURL == nil || !baseURL.IsAbs() || baseURL.Opaque != "" || baseURL.Host == "" {
		return errors.New("base URL must be an absolute hierarchical URL")
	}

	if baseURL.User != nil || baseURL.RawQuery != "" || baseURL.ForceQuery || baseURL.Fragment != "" {
		return errors.New("base URL must not contain user information, a query or a fragment")
	}

	switch {
	case strings.EqualFold(baseURL.Scheme, "https"):
		return nil
	case strings.EqualFold(baseURL.Scheme, "http"):
		if !isLiteralLoopbackHost(baseURL.Hostname()) {
			return errors.New("HTTP base URLs must use a literal loopback host")
		}

		return nil
	default:
		return errors.New("base URL scheme must be HTTPS, or HTTP with a literal loopback host")
	}
}

func isLiteralLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}

	if address, err := netip.ParseAddr(host); err == nil {
		if address.IsLoopback() || address.Unmap().IsLoopback() {
			return true
		}
	}

	if address := net.ParseIP(host); address != nil && address.IsLoopback() {
		return true
	}

	return false
}

func newHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()

	return &http.Client{
		Transport: transport,
		Timeout:   defaultRequestTimeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// buildUserAgent mirrors the official provider's user-agent assembly, using
// this provider's own name.
func buildUserAgent(
	version string,
	frameworkVersion string,
	terraformVersion string,
	operatorSuffix optionalString,
) string {
	var userAgent strings.Builder

	userAgent.WriteString("terraform-provider-cloudfucker/")
	userAgent.WriteString(version)
	userAgent.WriteString(" terraform-plugin-framework")

	if frameworkVersion != "" {
		userAgent.WriteString("/")
		userAgent.WriteString(frameworkVersion)
	}

	if operatorSuffix.set {
		userAgent.WriteString(" ")
		userAgent.WriteString(operatorSuffix.value)
	} else if terraformVersion != "" {
		userAgent.WriteString(" terraform/")
		userAgent.WriteString(terraformVersion)
	}

	return userAgent.String()
}

func (c *apiClient) fetchPermissionCatalog(
	ctx context.Context,
	kind catalogKind,
	accountID string,
) ([]permissionGroup, error) {
	path := "user/tokens/permission_groups"
	operation := "read user permission group catalog"

	if kind == catalogKindAccount {
		path = "accounts/" + url.PathEscape(accountID) + "/tokens/permission_groups"
		operation = "read account permission group catalog"
	}

	requestURL, err := c.baseURL.Parse(path)
	if err != nil {
		return nil, errors.New("build Cloudflare API request URL failed")
	}

	requestCtx, cancel := context.WithTimeout(ctx, defaultRequestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, requestURL.String(), nil)
	if err != nil {
		return nil, errors.New("build Cloudflare API request failed")
	}

	c.applyHeaders(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, safeTransportError(requestCtx, operation, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))

		return nil, fmt.Errorf("Cloudflare API %s failed with status %d", operation, resp.StatusCode)
	}

	if resp.ContentLength > maxResponseBytes {
		return nil, fmt.Errorf("Cloudflare API %s failed: response body exceeds %d bytes", operation, maxResponseBytes)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, safeTransportError(requestCtx, operation, err)
	}

	if len(body) > maxResponseBytes {
		return nil, fmt.Errorf("Cloudflare API %s failed: response body exceeds %d bytes", operation, maxResponseBytes)
	}

	return parsePermissionCatalog(body)
}

func (c *apiClient) applyHeaders(req *http.Request) {
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	req.Header.Set("Pragma", "no-cache")
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("X-Stainless-Package-Version", c.version)
	req.Header.Set("X-Stainless-Runtime", "terraform-plugin-framework")
	req.Header.Set("X-Stainless-Lang", "Terraform")

	if c.frameworkVersion != "" {
		req.Header.Set("X-Stainless-Runtime-Version", c.frameworkVersion)
	}

	if c.credentials.apiToken.set {
		req.Header.Set("Authorization", "Bearer "+c.credentials.apiToken.value)
	}

	if c.credentials.apiKey.set {
		req.Header.Set("X-Auth-Key", c.credentials.apiKey.value)
	}

	if c.credentials.email.set {
		req.Header.Set("X-Auth-Email", c.credentials.email.value)
	}

	if c.credentials.apiUserServiceKey.set {
		req.Header.Set("X-Auth-User-Service-Key", c.credentials.apiUserServiceKey.value)
	}
}

func safeTransportError(ctx context.Context, operation string, err error) error {
	return fmt.Errorf("Cloudflare API %s failed: request %s", operation, transportFailureReason(ctx, err))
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

type permissionCatalogEnvelope struct {
	Result  json.RawMessage `json:"result"`
	Success *bool           `json:"success"`
}

type rawPermissionGroup struct {
	ID     *string   `json:"id"`
	Name   *string   `json:"name"`
	Scopes *[]string `json:"scopes"`
}

func parsePermissionCatalog(body []byte) ([]permissionGroup, error) {
	var envelope permissionCatalogEnvelope

	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, errors.New("Cloudflare API permission group catalog response is not valid JSON")
	}

	if envelope.Success == nil {
		return nil, errors.New("Cloudflare API permission group catalog response is missing success")
	}

	if !*envelope.Success {
		return nil, errors.New("Cloudflare API permission group catalog response reports failure")
	}

	if len(envelope.Result) == 0 || string(envelope.Result) == "null" {
		return nil, errors.New("Cloudflare API permission group catalog response is missing result")
	}

	var rawEntries []rawPermissionGroup
	if err := json.Unmarshal(envelope.Result, &rawEntries); err != nil {
		return nil, errors.New("Cloudflare API permission group catalog result is not an array")
	}

	entries := make([]permissionGroup, 0, len(rawEntries))

	for index, raw := range rawEntries {
		switch {
		case raw.ID == nil || *raw.ID == "":
			return nil, fmt.Errorf("Cloudflare API permission group catalog entry %d is missing id", index)
		case raw.Name == nil || *raw.Name == "":
			return nil, fmt.Errorf("Cloudflare API permission group catalog entry %d is missing name", index)
		case raw.Scopes == nil:
			return nil, fmt.Errorf("Cloudflare API permission group catalog entry %d is missing scopes", index)
		}

		entries = append(entries, permissionGroup{
			ID:     *raw.ID,
			Name:   *raw.Name,
			Scopes: append([]string(nil), (*raw.Scopes)...),
		})
	}

	return entries, nil
}
