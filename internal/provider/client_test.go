package provider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAPIClientUserCatalogRequest(t *testing.T) {
	var (
		gotPath          string
		gotAuthorization string
		gotCacheControl  string
		gotPragma        string
		gotUserAgent     string
		gotAccept        string
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuthorization = r.Header.Get("Authorization")
		gotCacheControl = r.Header.Get("Cache-Control")
		gotPragma = r.Header.Get("Pragma")
		gotUserAgent = r.Header.Get("User-Agent")
		gotAccept = r.Header.Get("Accept")

		_, _ = w.Write([]byte(`{"success":true,"result":[
			{"id":"id-1","name":"DNS Read","scopes":["com.cloudflare.api.account.zone","com.cloudflare.edge.r2.bucket"]}
		]}`))
	}))
	defer server.Close()

	runtime := testRuntime(t, server.URL, map[string]string{
		apiTokenSchemaKey: "test-token",
	})

	catalog, err := runtime.permissionCatalog(context.Background(), catalogKindUser, "")
	if err != nil {
		t.Fatalf("permission catalog: %v", err)
	}

	if gotPath != "/user/tokens/permission_groups" {
		t.Fatalf("path = %q", gotPath)
	}

	if gotAuthorization != "Bearer test-token" {
		t.Fatalf("Authorization = %q", gotAuthorization)
	}

	if gotCacheControl != "no-store" || gotPragma != "no-cache" {
		t.Fatalf("cache headers = %q / %q", gotCacheControl, gotPragma)
	}

	if gotAccept != "application/json" {
		t.Fatalf("Accept = %q", gotAccept)
	}

	if !strings.HasPrefix(gotUserAgent, "terraform-provider-cloudfucker/dev") {
		t.Fatalf("User-Agent = %q", gotUserAgent)
	}

	if !strings.Contains(gotUserAgent, "terraform/1.11.0") {
		t.Fatalf("User-Agent does not contain the OpenTofu version: %q", gotUserAgent)
	}

	if len(catalog) != 1 || catalog[0].ID != "id-1" || len(catalog[0].Scopes) != 2 {
		t.Fatalf("catalog = %#v", catalog)
	}
}

func TestAPIClientAccountCatalogPathAndAuthHeaders(t *testing.T) {
	tests := []struct {
		name       string
		values     map[string]string
		headerName string
		headerWant string
	}{
		{
			name:       "api token",
			values:     map[string]string{apiTokenSchemaKey: "token-value"},
			headerName: "Authorization",
			headerWant: "Bearer token-value",
		},
		{
			name: "api key and email",
			values: map[string]string{
				apiKeySchemaKey: "key-value",
				emailSchemaKey:  "user@example.com",
			},
			headerName: "X-Auth-Key",
			headerWant: "key-value",
		},
		{
			name:       "user service key",
			values:     map[string]string{apiUserServiceKeySchemaKey: "service-value"},
			headerName: "X-Auth-User-Service-Key",
			headerWant: "service-value",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var (
				gotPath   string
				gotHeader string
				gotEmail  string
			)

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				gotHeader = r.Header.Get(tc.headerName)
				gotEmail = r.Header.Get("X-Auth-Email")

				_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
			}))
			defer server.Close()

			runtime := testRuntime(t, server.URL+"/client/v4", tc.values)

			if _, err := runtime.permissionCatalog(context.Background(), catalogKindAccount, "account-123"); err != nil {
				t.Fatalf("permission catalog: %v", err)
			}

			if gotPath != "/client/v4/accounts/account-123/tokens/permission_groups" {
				t.Fatalf("path = %q", gotPath)
			}

			if gotHeader != tc.headerWant {
				t.Fatalf("%s = %q, want %q", tc.headerName, gotHeader, tc.headerWant)
			}

			if tc.values[emailSchemaKey] != "" && gotEmail != tc.values[emailSchemaKey] {
				t.Fatalf("X-Auth-Email = %q", gotEmail)
			}
		})
	}
}

func TestAPIClientAllAuthHeadersAreSentIndependently(t *testing.T) {
	var headers http.Header

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers = r.Header.Clone()
		_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
	}))
	defer server.Close()

	runtime := testRuntime(t, server.URL, map[string]string{
		apiTokenSchemaKey:          "token-value",
		apiKeySchemaKey:            "key-value",
		emailSchemaKey:             "user@example.com",
		apiUserServiceKeySchemaKey: "service-value",
	})

	if _, err := runtime.permissionCatalog(context.Background(), catalogKindUser, ""); err != nil {
		t.Fatalf("permission catalog: %v", err)
	}

	for header, want := range map[string]string{
		"Authorization":           "Bearer token-value",
		"X-Auth-Key":              "key-value",
		"X-Auth-Email":            "user@example.com",
		"X-Auth-User-Service-Key": "service-value",
	} {
		if got := headers.Get(header); got != want {
			t.Fatalf("%s = %q, want %q", header, got, want)
		}
	}
}

func TestPermissionCatalogResponseValidation(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "invalid JSON", body: `not json`},
		{name: "missing success", body: `{"result":[]}`},
		{name: "null success", body: `{"success":null,"result":[]}`},
		{name: "missing result", body: `{"success":true}`},
		{name: "null result", body: `{"success":true,"result":null}`},
		{name: "unsuccessful response", body: `{"success":false,"result":[]}`},
		{name: "result is not an array", body: `{"success":true,"result":{}}`},
		{
			name: "entry missing id",
			body: `{"success":true,"result":[{"name":"DNS Read","scopes":["com.cloudflare.api.account"]}]}`,
		},
		{
			name: "entry missing name",
			body: `{"success":true,"result":[{"id":"id-1","scopes":["com.cloudflare.api.account"]}]}`,
		},
		{
			name: "entry missing scopes",
			body: `{"success":true,"result":[{"id":"id-1","name":"DNS Read"}]}`,
		},
		{
			name: "entry null scopes",
			body: `{"success":true,"result":[{"id":"id-1","name":"DNS Read","scopes":null}]}`,
		},
		{
			name: "entry empty id",
			body: `{"success":true,"result":[{"id":"","name":"DNS Read","scopes":[]}]}`,
		},
		{
			name: "entry empty name",
			body: `{"success":true,"result":[{"id":"id-1","name":"","scopes":[]}]}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			runtime := testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "token-value"})

			if _, err := runtime.permissionCatalog(context.Background(), catalogKindUser, ""); err == nil {
				t.Fatal("expected an error for an invalid catalog response")
			}

			runtime.cacheMu.RLock()
			cacheSize := len(runtime.cache)
			runtime.cacheMu.RUnlock()

			if cacheSize != 0 {
				t.Fatalf("invalid response was cached (%d entries)", cacheSize)
			}
		})
	}
}

func TestPermissionCatalogPreservesServerOrder(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"result":[
			{"id":"third","name":"Third","scopes":["com.cloudflare.api.account"]},
			{"id":"first","name":"First","scopes":["com.cloudflare.api.account"]},
			{"id":"second","name":"Second","scopes":["com.cloudflare.edge.r2.bucket"]}
		]}`))
	}))
	defer server.Close()

	runtime := testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "token-value"})

	catalog, err := runtime.permissionCatalog(context.Background(), catalogKindUser, "")
	if err != nil {
		t.Fatalf("permission catalog: %v", err)
	}

	want := []string{"third", "first", "second"}
	for index, id := range want {
		if catalog[index].ID != id {
			t.Fatalf("catalog[%d].ID = %q, want %q", index, catalog[index].ID, id)
		}
	}
}

func TestAPIClientRedactsErrors(t *testing.T) {
	const secret = "super-secret-token-value"
	const body = "upstream body with super-secret-token-value and reason"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()

	runtime := testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: secret})

	_, err := runtime.permissionCatalog(context.Background(), catalogKindUser, "")
	if err == nil {
		t.Fatal("expected an error for HTTP 401")
	}

	text := err.Error()
	for _, forbidden := range []string{secret, body, "Unauthorized", "reason"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("error leaked %q: %q", forbidden, text)
		}
	}

	if !strings.Contains(text, "status 401") {
		t.Fatalf("error does not contain the numeric status: %q", text)
	}
}

func TestAPIClientDoesNotFollowRedirects(t *testing.T) {
	var targetRequests atomic.Int32

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		targetRequests.Add(1)
		_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
	}))
	defer target.Close()

	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/stolen", http.StatusFound)
	}))
	defer redirect.Close()

	runtime := testRuntime(t, redirect.URL, map[string]string{apiTokenSchemaKey: "token-value"})

	_, err := runtime.permissionCatalog(context.Background(), catalogKindUser, "")
	if err == nil {
		t.Fatal("expected a redirect to fail")
	}

	if !strings.Contains(err.Error(), "status 302") {
		t.Fatalf("error does not contain the redirect status: %q", err.Error())
	}

	if targetRequests.Load() != 0 {
		t.Fatalf("redirect target received %d requests, want 0", targetRequests.Load())
	}
}

func TestAPIClientResponseSizeLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("a", maxResponseBytes+1)))
	}))
	defer server.Close()

	runtime := testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "token-value"})

	_, err := runtime.permissionCatalog(context.Background(), catalogKindUser, "")
	if err == nil {
		t.Fatal("expected an error for an oversized response")
	}

	if !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("error = %q, want a response size error", err.Error())
	}
}

func TestAPIClientContextCancellationIsNotCached(t *testing.T) {
	requests := make(chan struct{}, 2)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests <- struct{}{}
		time.Sleep(100 * time.Millisecond)

		_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
	}))
	defer server.Close()

	runtime := testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "token-value"})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()

	_, err := runtime.permissionCatalog(ctx, catalogKindUser, "")
	if err == nil {
		t.Fatal("expected a timeout error")
	}

	if !strings.Contains(err.Error(), "timed out") && !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("error = %q, want a timeout/cancellation error", err.Error())
	}

	runtime.cacheMu.RLock()
	cacheSize := len(runtime.cache)
	runtime.cacheMu.RUnlock()

	if cacheSize != 0 {
		t.Fatalf("cancelled response was cached (%d entries)", cacheSize)
	}

	select {
	case <-requests:
	default:
	}

	if _, err := runtime.permissionCatalog(context.Background(), catalogKindUser, ""); err != nil {
		t.Fatalf("retry after cancellation: %v", err)
	}

	runtime.cacheMu.RLock()
	cacheSize = len(runtime.cache)
	runtime.cacheMu.RUnlock()

	if cacheSize != 1 {
		t.Fatalf("cached entries = %d, want 1", cacheSize)
	}
}

func TestPermissionCatalogCacheReusesEntries(t *testing.T) {
	var requests atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"success":true,"result":[
			{"id":"id-1","name":"DNS Read","scopes":["com.cloudflare.api.account","com.cloudflare.edge.r2.bucket"]}
		]}`))
	}))
	defer server.Close()

	runtime := testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "token-value"})

	first, err := runtime.permissionCatalog(context.Background(), catalogKindUser, "")
	if err != nil {
		t.Fatalf("first catalog: %v", err)
	}

	_, err = runtime.permissionCatalog(context.Background(), catalogKindUser, "")
	if err != nil {
		t.Fatalf("second catalog: %v", err)
	}

	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want 1", requests.Load())
	}

	first[0].ID = "mutated"
	first[0].Scopes[0] = "mutated"

	third, err := runtime.permissionCatalog(context.Background(), catalogKindUser, "")
	if err != nil {
		t.Fatalf("third catalog: %v", err)
	}

	if third[0].ID != "id-1" || third[0].Scopes[0] != "com.cloudflare.api.account" {
		t.Fatalf("cached data was mutated through a returned copy: %#v", third)
	}
}

func TestPermissionCatalogFailureIsNotCached(t *testing.T) {
	var requests atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)

			return
		}

		_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
	}))
	defer server.Close()

	runtime := testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "token-value"})

	if _, err := runtime.permissionCatalog(context.Background(), catalogKindUser, ""); err == nil {
		t.Fatal("expected the first request to fail")
	}

	if _, err := runtime.permissionCatalog(context.Background(), catalogKindUser, ""); err != nil {
		t.Fatalf("retry: %v", err)
	}

	if _, err := runtime.permissionCatalog(context.Background(), catalogKindUser, ""); err != nil {
		t.Fatalf("cached read: %v", err)
	}

	if requests.Load() != 2 {
		t.Fatalf("requests = %d, want 2", requests.Load())
	}
}

func TestPermissionCatalogSingleflightCoalescesConcurrentMisses(t *testing.T) {
	var requests atomic.Int32

	release := make(chan struct{})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		<-release

		_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
	}))
	defer server.Close()

	runtime := testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "token-value"})

	const callers = 16

	var (
		wg    sync.WaitGroup
		errCh = make(chan error, callers)
	)

	for range callers {
		wg.Add(1)

		go func() {
			defer wg.Done()

			_, err := runtime.permissionCatalog(context.Background(), catalogKindUser, "")
			errCh <- err
		}()
	}

	deadline := time.Now().Add(time.Second)
	for requests.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}

	close(release)
	wg.Wait()
	close(errCh)

	for err := range errCh {
		if err != nil {
			t.Fatalf("concurrent catalog: %v", err)
		}
	}

	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want 1", requests.Load())
	}
}

func TestPermissionCatalogCacheKeySeparatesRequests(t *testing.T) {
	var requests atomic.Int32

	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
	})

	server := httptest.NewServer(handler)
	defer server.Close()

	runtime := testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "token-value"})

	if _, err := runtime.permissionCatalog(context.Background(), catalogKindUser, ""); err != nil {
		t.Fatalf("user catalog: %v", err)
	}

	if _, err := runtime.permissionCatalog(context.Background(), catalogKindAccount, "account-1"); err != nil {
		t.Fatalf("account catalog: %v", err)
	}

	if _, err := runtime.permissionCatalog(context.Background(), catalogKindAccount, "account-2"); err != nil {
		t.Fatalf("second account catalog: %v", err)
	}

	if _, err := runtime.permissionCatalog(context.Background(), catalogKindAccount, "account-1"); err != nil {
		t.Fatalf("cached account catalog: %v", err)
	}

	if requests.Load() != 3 {
		t.Fatalf("requests = %d, want 3", requests.Load())
	}

	otherRuntime := testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "other-token"})

	if _, err := otherRuntime.permissionCatalog(context.Background(), catalogKindUser, ""); err != nil {
		t.Fatalf("other credential catalog: %v", err)
	}

	if requests.Load() != 4 {
		t.Fatalf("requests after credential change = %d, want 4", requests.Load())
	}
}

func TestPermissionCatalogRequestUsesEscapedAccountID(t *testing.T) {
	var gotPath string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
	}))
	defer server.Close()

	runtime := testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "token-value"})

	if _, err := runtime.permissionCatalog(context.Background(), catalogKindAccount, "account/with space"); err != nil {
		t.Fatalf("account catalog: %v", err)
	}

	if gotPath != "/accounts/account%2Fwith%20space/tokens/permission_groups" {
		t.Fatalf("escaped path = %q", gotPath)
	}
}

func TestPermissionCatalogTransportErrorIsRedacted(t *testing.T) {
	const secret = "transport-secret-token"

	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	baseURL := server.URL
	server.Close()

	runtime := testRuntime(t, baseURL, map[string]string{apiTokenSchemaKey: secret})

	_, err := runtime.permissionCatalog(context.Background(), catalogKindUser, "")
	if err == nil {
		t.Fatal("expected a transport error")
	}

	for _, forbidden := range []string{secret, baseURL} {
		if strings.Contains(err.Error(), forbidden) {
			t.Fatalf("transport error leaked %q: %q", forbidden, err.Error())
		}
	}
}

func TestPermissionCatalogEmptyResultWithSuccessIsValid(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
	}))
	defer server.Close()

	runtime := testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "token-value"})

	catalog, err := runtime.permissionCatalog(context.Background(), catalogKindUser, "")
	if err != nil {
		t.Fatalf("permission catalog: %v", err)
	}

	if catalog == nil || len(catalog) != 0 {
		t.Fatalf("catalog = %#v, want a non-nil empty slice", catalog)
	}
}

func TestBaseURLValidation(t *testing.T) {
	tests := []struct {
		name    string
		baseURL string
		wantErr bool
	}{
		{name: "https remote", baseURL: "https://api.example.com/client/v4/"},
		{name: "http localhost", baseURL: "http://localhost:8080/"},
		{name: "http ipv4 loopback", baseURL: "http://127.0.0.1:8080/"},
		{name: "http ipv6 loopback", baseURL: "http://[::1]:8080/"},
		{name: "http remote", baseURL: "http://api.example.com/", wantErr: true},
		{name: "http localhost lookalike", baseURL: "http://localhost.example.com/", wantErr: true},
		{name: "non http scheme", baseURL: "ftp://api.example.com/", wantErr: true},
		{name: "userinfo", baseURL: "https://user:password@api.example.com/", wantErr: true},
		{name: "query", baseURL: "https://api.example.com/?token=secret", wantErr: true},
		{name: "fragment", baseURL: "https://api.example.com/#fragment", wantErr: true},
		{name: "opaque", baseURL: "https:api.example.com", wantErr: true},
		{name: "relative", baseURL: "/client/v4/", wantErr: true},
		{name: "missing host", baseURL: "https:///client/v4/", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runtime, err := newProviderRuntime(providerConfig{
				baseURL: optionalString{value: tc.baseURL, set: true},
			}, "dev", "1.19.0")

			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an invalid base URL error")
				}

				if strings.Contains(err.Error(), tc.baseURL) {
					t.Fatalf("invalid base URL error leaked the configured value: %q", err.Error())
				}

				if runtime != nil {
					t.Fatal("invalid base URL produced a runtime")
				}

				return
			}

			if err != nil {
				t.Fatalf("unexpected base URL error: %v", err)
			}

			if runtime == nil {
				t.Fatal("valid base URL did not produce a runtime")
			}
		})
	}
}

func TestTransportFailureReasonClassifiesWithoutExposingText(t *testing.T) {
	ctx := context.Background()

	if got := transportFailureReason(ctx, context.DeadlineExceeded); got != "timed out" {
		t.Fatalf("deadline reason = %q", got)
	}

	if got := transportFailureReason(ctx, context.Canceled); got != "was cancelled" {
		t.Fatalf("cancel reason = %q", got)
	}

	timeout := &testTimeoutError{}
	if got := transportFailureReason(ctx, timeout); got != "timed out" {
		t.Fatalf("net timeout reason = %q", got)
	}

	if got := transportFailureReason(ctx, errors.New("secret transport text")); got != "failed with a transport error" {
		t.Fatalf("generic reason = %q", got)
	}
}

type testTimeoutError struct{}

func (*testTimeoutError) Error() string   { return "secret timeout text" }
func (*testTimeoutError) Timeout() bool   { return true }
func (*testTimeoutError) Temporary() bool { return true }

func testRuntime(t *testing.T, baseURL string, values map[string]string) *providerRuntime {
	t.Helper()

	config := providerConfig{
		baseURL:          optionalString{value: baseURL, set: true},
		terraformVersion: "1.11.0",
	}

	if value, ok := values[apiTokenSchemaKey]; ok {
		config.apiToken = optionalString{value: value, set: true}
	}

	if value, ok := values[apiKeySchemaKey]; ok {
		config.apiKey = optionalString{value: value, set: true}
	}

	if value, ok := values[emailSchemaKey]; ok {
		config.email = optionalString{value: value, set: true}
	}

	if value, ok := values[apiUserServiceKeySchemaKey]; ok {
		config.apiUserServiceKey = optionalString{value: value, set: true}
	}

	runtime, err := newProviderRuntime(config, "dev", "1.19.0")
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}

	return runtime
}
