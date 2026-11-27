package provider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	datasourceschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func TestCIDRFunctionsMetadataAndDefinition(t *testing.T) {
	tests := []struct {
		name string
		fn   function.Function
		want string
	}{
		{name: "ipv4", fn: NewIPv4CIDRsFunction(newProviderState()), want: ipv4CIDRsFunctionName},
		{name: "ipv6", fn: NewIPv6CIDRsFunction(newProviderState()), want: ipv6CIDRsFunctionName},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var metadata function.MetadataResponse
			tc.fn.Metadata(context.Background(), function.MetadataRequest{}, &metadata)

			if metadata.Name != tc.want {
				t.Fatalf("name = %q, want %q", metadata.Name, tc.want)
			}

			var definition function.DefinitionResponse
			tc.fn.Definition(context.Background(), function.DefinitionRequest{}, &definition)

			if definition.Diagnostics.HasError() {
				t.Fatalf("definition diagnostics: %v", definition.Diagnostics.Errors())
			}

			if len(definition.Definition.Parameters) != 0 {
				t.Fatalf("parameters = %d, want 0", len(definition.Definition.Parameters))
			}

			listReturn, ok := definition.Definition.Return.(function.ListReturn)
			if !ok {
				t.Fatalf("return type = %T, want ListReturn", definition.Definition.Return)
			}

			if listReturn.ElementType != types.StringType {
				t.Fatalf("return element type = %v, want string", listReturn.ElementType)
			}
		})
	}
}

func TestParsePublicRanges(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		family  ipFamily
		want    []string
		wantErr string
	}{
		{
			name:   "ipv4 trims and preserves order and text",
			body:   "  173.245.48.0/20 \r\n\n198.51.100.0/24\n\n",
			family: ipFamilyIPv4,
			want:   []string{"173.245.48.0/20", "198.51.100.0/24"},
		},
		{
			name:   "ipv6 trims and preserves order and text",
			body:   "\n2001:db8::/32\n  2001:db8:1::/48  \n",
			family: ipFamilyIPv6,
			want:   []string{"2001:db8::/32", "2001:db8:1::/48"},
		},
		{
			name:    "empty response",
			body:    "",
			family:  ipFamilyIPv4,
			wantErr: "no CIDR prefixes",
		},
		{
			name:    "only blank lines",
			body:    " \n\t\r\n",
			family:  ipFamilyIPv6,
			wantErr: "no CIDR prefixes",
		},
		{
			name:    "invalid prefix",
			body:    "173.245.48.0/20\nnot-a-cidr\n",
			family:  ipFamilyIPv4,
			wantErr: "line 2 is not a valid CIDR prefix",
		},
		{
			name:    "ipv4 response with ipv6 prefix",
			body:    "2001:db8::/32\n",
			family:  ipFamilyIPv4,
			wantErr: "line 1 is not an IPv4 CIDR prefix",
		},
		{
			name:    "ipv6 response with ipv4 prefix",
			body:    "192.0.2.0/24\n",
			family:  ipFamilyIPv6,
			wantErr: "line 1 is not an IPv6 CIDR prefix",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parsePublicRanges([]byte(tc.body), tc.family)

			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tc.wantErr)
				}

				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("prefixes = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCIDRFetchSendsNoCredentialsAndNoStoreHeaders(t *testing.T) {
	var gotHeaders http.Header

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		_, _ = w.Write([]byte("173.245.48.0/20\n198.51.100.0/24\n"))
	}))
	defer server.Close()

	runtime := newProviderRuntime()
	runtime.publicRanges = testPublicRangesClient(map[ipFamily]string{ipFamilyIPv4: server.URL})

	prefixes, err := runtime.publicCIDRs(context.Background(), ipFamilyIPv4)
	if err != nil {
		t.Fatalf("public CIDRs: %v", err)
	}

	want := []string{"173.245.48.0/20", "198.51.100.0/24"}
	if !reflect.DeepEqual(prefixes, want) {
		t.Fatalf("prefixes = %v, want %v", prefixes, want)
	}

	for _, header := range []string{
		"Authorization",
		"X-Auth-Key",
		"X-Auth-Email",
		"X-Auth-User-Service-Key",
	} {
		if value := gotHeaders.Get(header); value != "" {
			t.Fatalf("public CIDR request sent %s = %q", header, value)
		}
	}

	if got := gotHeaders.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}

	if got := gotHeaders.Get("Pragma"); got != "no-cache" {
		t.Fatalf("Pragma = %q, want no-cache", got)
	}
}

func TestCIDRFunctionsUseFamilyEndpoints(t *testing.T) {
	ipv4Server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("173.245.48.0/20\n"))
	}))
	defer ipv4Server.Close()

	ipv6Server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("2001:db8::/32\n"))
	}))
	defer ipv6Server.Close()

	runtime := newProviderRuntime()
	runtime.publicRanges = testPublicRangesClient(map[ipFamily]string{
		ipFamilyIPv4: ipv4Server.URL,
		ipFamilyIPv6: ipv6Server.URL,
	})
	state := stateWithPublicCIDRRuntime(runtime)

	ipv4Resp := runCIDRFunction(t, NewIPv4CIDRsFunction(state))
	if got := cidrResult(t, ipv4Resp); !reflect.DeepEqual(got, []string{"173.245.48.0/20"}) {
		t.Fatalf("ipv4 result = %v", got)
	}

	ipv6Resp := runCIDRFunction(t, NewIPv6CIDRsFunction(state))
	if got := cidrResult(t, ipv6Resp); !reflect.DeepEqual(got, []string{"2001:db8::/32"}) {
		t.Fatalf("ipv6 result = %v", got)
	}
}

func TestCIDRDefaultEndpoints(t *testing.T) {
	runtime := newProviderRuntime()

	if got := runtime.publicRanges.endpoints[ipFamilyIPv4]; got != publicIPv4RangesURL {
		t.Fatalf("ipv4 endpoint = %q, want %q", got, publicIPv4RangesURL)
	}

	if got := runtime.publicRanges.endpoints[ipFamilyIPv6]; got != publicIPv6RangesURL {
		t.Fatalf("ipv6 endpoint = %q, want %q", got, publicIPv6RangesURL)
	}
}

func TestPublicRangesHTTPClientDisablesRedirectsAndSetsTimeout(t *testing.T) {
	client := newPublicRangesHTTPClient()

	if client.Timeout <= 0 {
		t.Fatal("public ranges HTTP client has no timeout")
	}

	if client.CheckRedirect == nil {
		t.Fatal("public ranges HTTP client does not set CheckRedirect")
	}

	if err := client.CheckRedirect(nil, nil); !errors.Is(err, http.ErrUseLastResponse) {
		t.Fatalf("CheckRedirect error = %v, want http.ErrUseLastResponse", err)
	}

	var followed atomic.Int32

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		followed.Add(1)
		_, _ = w.Write([]byte("192.0.2.0/24\n"))
	}))
	defer target.Close()

	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", target.URL)
		w.WriteHeader(http.StatusFound)
	}))
	defer redirect.Close()

	runtime := newProviderRuntime()
	runtime.publicRanges = &publicRangesClient{
		endpoints:  map[ipFamily]string{ipFamilyIPv4: redirect.URL},
		httpClient: newPublicRangesHTTPClient(),
		timeout:    time.Second,
	}

	_, err := runtime.publicCIDRs(context.Background(), ipFamilyIPv4)
	if err == nil || !strings.Contains(err.Error(), "status 302") {
		t.Fatalf("error = %v, want redirect status 302", err)
	}

	if followed.Load() != 0 {
		t.Fatalf("redirect target received %d requests, want 0", followed.Load())
	}
}

func TestPublicRangesTimeoutAndSizeLimits(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
		defer server.Close()

		runtime := newProviderRuntime()
		runtime.publicRanges = &publicRangesClient{
			endpoints:  map[ipFamily]string{ipFamilyIPv4: server.URL},
			httpClient: newPublicRangesHTTPClient(),
			timeout:    50 * time.Millisecond,
		}

		_, err := runtime.publicCIDRs(context.Background(), ipFamilyIPv4)
		if err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("error = %v, want a timeout", err)
		}
	})

	t.Run("response too large", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(strings.Repeat("x", maxPublicRangesBytes+1)))
		}))
		defer server.Close()

		runtime := newProviderRuntime()
		runtime.publicRanges = testPublicRangesClient(map[ipFamily]string{ipFamilyIPv4: server.URL})

		_, err := runtime.publicCIDRs(context.Background(), ipFamilyIPv4)
		if err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("error = %v, want an oversized response error", err)
		}
	})
}

func TestCIDRDataSourceReadsBothFamiliesIntoState(t *testing.T) {
	var ipv4Requests, ipv6Requests atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v4":
			ipv4Requests.Add(1)
			_, _ = w.Write([]byte(" 173.245.48.0/20 \n\n198.51.100.0/24\n"))
		case "/v6":
			ipv6Requests.Add(1)
			_, _ = w.Write([]byte("2001:db8::/32\n2001:db8:1::/48\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	runtime := newProviderRuntime()
	runtime.publicRanges = testPublicRangesClient(map[ipFamily]string{
		ipFamilyIPv4: server.URL + "/v4",
		ipFamilyIPv6: server.URL + "/v6",
	})

	ds := NewCIDRsDataSource()
	configureCIDRDataSource(t, ds, runtime)

	first := readCIDRDataSource(t, ds)
	firstIPv4, firstIPv6 := cidrStateValues(t, first)

	if !reflect.DeepEqual(firstIPv4, []string{"173.245.48.0/20", "198.51.100.0/24"}) {
		t.Fatalf("ipv4 state = %v", firstIPv4)
	}

	if !reflect.DeepEqual(firstIPv6, []string{"2001:db8::/32", "2001:db8:1::/48"}) {
		t.Fatalf("ipv6 state = %v", firstIPv6)
	}

	second := readCIDRDataSource(t, ds)
	secondIPv4, secondIPv6 := cidrStateValues(t, second)

	if !reflect.DeepEqual(secondIPv4, firstIPv4) || !reflect.DeepEqual(secondIPv6, firstIPv6) {
		t.Fatalf("second read changed state: %v / %v", secondIPv4, secondIPv6)
	}

	if ipv4Requests.Load() != 1 || ipv6Requests.Load() != 1 {
		t.Fatalf("requests = %d ipv4 / %d ipv6, want 1 / 1", ipv4Requests.Load(), ipv6Requests.Load())
	}
}

func TestCIDRDataSourceConfigureValidation(t *testing.T) {
	t.Run("nil provider data is silently ignored", func(t *testing.T) {
		ds := NewCIDRsDataSource()
		configured := ds.(datasource.DataSourceWithConfigure)

		var resp datasource.ConfigureResponse
		configured.Configure(context.Background(), datasource.ConfigureRequest{}, &resp)

		if resp.Diagnostics.HasError() {
			t.Fatalf("nil provider data produced diagnostics: %v", resp.Diagnostics.Errors())
		}
	})

	tests := []struct {
		name string
		data any
	}{
		{name: "wrong provider data type", data: "secret-provider-data"},
		{name: "typed nil runtime", data: (*providerRuntime)(nil)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ds := NewCIDRsDataSource()
			configured, ok := ds.(datasource.DataSourceWithConfigure)
			if !ok {
				t.Fatal("data source does not implement DataSourceWithConfigure")
			}

			var resp datasource.ConfigureResponse
			configured.Configure(context.Background(), datasource.ConfigureRequest{ProviderData: tc.data}, &resp)

			if !resp.Diagnostics.HasError() {
				t.Fatal("expected a configuration diagnostic")
			}

			for _, diagnostic := range resp.Diagnostics.Errors() {
				if strings.Contains(diagnostic.Summary(), "secret-provider-data") ||
					strings.Contains(diagnostic.Detail(), "secret-provider-data") {
					t.Fatalf("diagnostic leaked provider data: %v", diagnostic)
				}
			}
		})
	}
}

func TestCIDRDataSourceReadWithoutConfiguration(t *testing.T) {
	ds := NewCIDRsDataSource()

	resp := &datasource.ReadResponse{
		State: tfsdk.State{Schema: dataSourceSchema(t, ds)},
	}

	ds.Read(context.Background(), datasource.ReadRequest{}, resp)

	if !resp.Diagnostics.HasError() {
		t.Fatal("expected a diagnostic for a data source without a runtime")
	}
}

func TestCIDRDataSourceReadErrorsDoNotWritePartialState(t *testing.T) {
	tests := []struct {
		name       string
		ipv4Body   string
		ipv4Status int
		ipv6Body   string
		ipv6Status int
		wantDetail string
	}{
		{
			name:       "ipv4 failure",
			ipv4Status: http.StatusForbidden,
			ipv4Body:   "response body containing data-source-secret",
			ipv6Body:   "2001:db8::/32\n",
			ipv6Status: http.StatusOK,
			wantDetail: "status 403",
		},
		{
			name:       "ipv6 failure after ipv4 succeeds",
			ipv4Body:   "173.245.48.0/20\n",
			ipv4Status: http.StatusOK,
			ipv6Status: http.StatusForbidden,
			ipv6Body:   "response body containing data-source-secret",
			wantDetail: "status 403",
		},
		{
			name:       "ipv6 invalid prefix after ipv4 succeeds",
			ipv4Body:   "173.245.48.0/20\n",
			ipv4Status: http.StatusOK,
			ipv6Body:   "not-a-cidr\n",
			ipv6Status: http.StatusOK,
			wantDetail: "line 1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ipv4Server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.ipv4Status)
				_, _ = w.Write([]byte(tc.ipv4Body))
			}))
			defer ipv4Server.Close()

			ipv6Server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.ipv6Status)
				_, _ = w.Write([]byte(tc.ipv6Body))
			}))
			defer ipv6Server.Close()

			runtime := newProviderRuntime()
			runtime.publicRanges = testPublicRangesClient(map[ipFamily]string{
				ipFamilyIPv4: ipv4Server.URL,
				ipFamilyIPv6: ipv6Server.URL,
			})

			ds := NewCIDRsDataSource()
			configureCIDRDataSource(t, ds, runtime)

			resp := readCIDRDataSource(t, ds)
			if !resp.Diagnostics.HasError() {
				t.Fatal("expected a read diagnostic")
			}

			detail := resp.Diagnostics.Errors()[0].Detail()
			if !strings.Contains(detail, tc.wantDetail) {
				t.Fatalf("diagnostic = %q, want it to contain %q", detail, tc.wantDetail)
			}

			for _, forbidden := range []string{"data-source-secret", "Forbidden"} {
				if strings.Contains(detail, forbidden) {
					t.Fatalf("diagnostic leaked %q: %q", forbidden, detail)
				}
			}

			// A failed read must not write any state. If the state was
			// touched at all, both address families must still be null.
			if !resp.State.Raw.IsNull() {
				model := cidrStateModel(t, resp)
				if !model.IPv4.IsNull() || !model.IPv6.IsNull() {
					t.Fatalf("failed read wrote partial state: ipv4=%v ipv6=%v", model.IPv4, model.IPv6)
				}
			}
		})
	}
}

func TestCIDRFunctionsRedactHTTPErrors(t *testing.T) {
	const body = "response body containing function-secret-token"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()

	runtime := newProviderRuntime()
	runtime.publicRanges = testPublicRangesClient(map[ipFamily]string{ipFamilyIPv4: server.URL})
	state := stateWithPublicCIDRRuntime(runtime)

	resp := runCIDRFunction(t, NewIPv4CIDRsFunction(state))
	if resp.Error == nil {
		t.Fatal("expected a function error")
	}

	if resp.Error.FunctionArgument != nil {
		t.Fatalf("expected a provider function error, got argument %d", *resp.Error.FunctionArgument)
	}

	for _, forbidden := range []string{body, "Forbidden"} {
		if strings.Contains(resp.Error.Text, forbidden) {
			t.Fatalf("function error leaked %q: %q", forbidden, resp.Error.Text)
		}
	}

	if !strings.Contains(resp.Error.Text, "status 403") {
		t.Fatalf("function error = %q, want status 403", resp.Error.Text)
	}
}

func TestPublicRangesCacheByFamily(t *testing.T) {
	var ipv4Requests, ipv6Requests atomic.Int32

	ipv4Server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		ipv4Requests.Add(1)
		_, _ = w.Write([]byte("173.245.48.0/20\n"))
	}))
	defer ipv4Server.Close()

	ipv6Server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		ipv6Requests.Add(1)
		_, _ = w.Write([]byte("2001:db8::/32\n"))
	}))
	defer ipv6Server.Close()

	runtime := newProviderRuntime()
	runtime.publicRanges = testPublicRangesClient(map[ipFamily]string{
		ipFamilyIPv4: ipv4Server.URL,
		ipFamilyIPv6: ipv6Server.URL,
	})

	for range 2 {
		if _, err := runtime.publicCIDRs(context.Background(), ipFamilyIPv4); err != nil {
			t.Fatalf("ipv4: %v", err)
		}
	}

	if _, err := runtime.publicCIDRs(context.Background(), ipFamilyIPv6); err != nil {
		t.Fatalf("ipv6: %v", err)
	}

	if ipv4Requests.Load() != 1 || ipv6Requests.Load() != 1 {
		t.Fatalf("requests = %d ipv4 / %d ipv6, want 1 / 1", ipv4Requests.Load(), ipv6Requests.Load())
	}
}

func TestPublicRangesFailureIsNotCached(t *testing.T) {
	var requests atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("temporary failure"))

			return
		}

		_, _ = w.Write([]byte("173.245.48.0/20\n"))
	}))
	defer server.Close()

	runtime := newProviderRuntime()
	runtime.publicRanges = testPublicRangesClient(map[ipFamily]string{ipFamilyIPv4: server.URL})

	if _, err := runtime.publicCIDRs(context.Background(), ipFamilyIPv4); err == nil {
		t.Fatal("expected the first request to fail")
	}

	prefixes, err := runtime.publicCIDRs(context.Background(), ipFamilyIPv4)
	if err != nil {
		t.Fatalf("second request: %v", err)
	}

	if !reflect.DeepEqual(prefixes, []string{"173.245.48.0/20"}) {
		t.Fatalf("prefixes = %v", prefixes)
	}

	if requests.Load() != 2 {
		t.Fatalf("requests = %d, want 2", requests.Load())
	}
}

func TestPublicRangesReturnSliceCopies(t *testing.T) {
	var requests atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte("173.245.48.0/20\n198.51.100.0/24\n"))
	}))
	defer server.Close()

	runtime := newProviderRuntime()
	runtime.publicRanges = testPublicRangesClient(map[ipFamily]string{ipFamilyIPv4: server.URL})

	first, err := runtime.publicCIDRs(context.Background(), ipFamilyIPv4)
	if err != nil {
		t.Fatalf("first: %v", err)
	}

	first[0] = "mutated"
	first = append(first[:1], "also-mutated")

	second, err := runtime.publicCIDRs(context.Background(), ipFamilyIPv4)
	if err != nil {
		t.Fatalf("second: %v", err)
	}

	want := []string{"173.245.48.0/20", "198.51.100.0/24"}
	if !reflect.DeepEqual(second, want) {
		t.Fatalf("second result = %v, want %v", second, want)
	}

	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want 1", requests.Load())
	}
}

func TestPublicRangesSingleflight(t *testing.T) {
	const callers = 16

	var (
		requests  atomic.Int32
		entered   = make(chan struct{})
		release   = make(chan struct{})
		enterOnce sync.Once
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		enterOnce.Do(func() { close(entered) })
		<-release
		_, _ = w.Write([]byte("173.245.48.0/20\n"))
	}))
	defer server.Close()

	runtime := newProviderRuntime()
	runtime.publicRanges = testPublicRangesClient(map[ipFamily]string{ipFamilyIPv4: server.URL})

	results := make([][]string, callers)
	errs := make([]error, callers)

	var (
		ready sync.WaitGroup
		start = make(chan struct{})
		done  sync.WaitGroup
	)

	ready.Add(callers)
	done.Add(callers)

	for index := range callers {
		go func() {
			defer done.Done()

			ready.Done()
			<-start

			results[index], errs[index] = runtime.publicCIDRs(context.Background(), ipFamilyIPv4)
		}()
	}

	ready.Wait()
	close(start)
	<-entered

	// Give the remaining callers a chance to join the in-flight request.
	time.Sleep(20 * time.Millisecond)
	close(release)
	done.Wait()

	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want 1", requests.Load())
	}

	for index := range callers {
		if errs[index] != nil {
			t.Fatalf("caller %d error: %v", index, errs[index])
		}

		if !reflect.DeepEqual(results[index], []string{"173.245.48.0/20"}) {
			t.Fatalf("caller %d result = %v", index, results[index])
		}
	}
}

func TestPublicRangesRuntimeIsolation(t *testing.T) {
	firstServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("173.245.48.0/20\n"))
	}))
	defer firstServer.Close()

	secondServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("198.51.100.0/24\n"))
	}))
	defer secondServer.Close()

	first := newProviderRuntime()
	first.publicRanges = testPublicRangesClient(map[ipFamily]string{ipFamilyIPv4: firstServer.URL})

	second := newProviderRuntime()
	second.publicRanges = testPublicRangesClient(map[ipFamily]string{ipFamilyIPv4: secondServer.URL})

	firstPrefixes, err := first.publicCIDRs(context.Background(), ipFamilyIPv4)
	if err != nil {
		t.Fatalf("first runtime: %v", err)
	}

	secondPrefixes, err := second.publicCIDRs(context.Background(), ipFamilyIPv4)
	if err != nil {
		t.Fatalf("second runtime: %v", err)
	}

	if !reflect.DeepEqual(firstPrefixes, []string{"173.245.48.0/20"}) ||
		!reflect.DeepEqual(secondPrefixes, []string{"198.51.100.0/24"}) {
		t.Fatalf("runtimes shared results: %v / %v", firstPrefixes, secondPrefixes)
	}
}

func testPublicRangesClient(endpoints map[ipFamily]string) *publicRangesClient {
	return &publicRangesClient{
		endpoints:  endpoints,
		httpClient: newPublicRangesHTTPClient(),
		timeout:    2 * time.Second,
	}
}

func stateWithPublicCIDRRuntime(runtime *providerRuntime) *providerState {
	state := newProviderState()
	state.setRuntime(runtime)

	return state
}

func runCIDRFunction(t *testing.T, f function.Function) *function.RunResponse {
	t.Helper()

	resp := &function.RunResponse{
		Result: function.NewResultData(types.ListNull(types.StringType)),
	}

	f.Run(context.Background(), function.RunRequest{
		Arguments: function.NewArgumentsData(nil),
	}, resp)

	return resp
}

func cidrResult(t *testing.T, resp *function.RunResponse) []string {
	t.Helper()

	if resp.Error != nil {
		t.Fatalf("unexpected function error: %s", resp.Error.Text)
	}

	list, ok := resp.Result.Value().(types.List)
	if !ok {
		t.Fatalf("result type = %T, want types.List", resp.Result.Value())
	}

	values := make([]string, 0, len(list.Elements()))
	for _, element := range list.Elements() {
		value, ok := element.(types.String)
		if !ok {
			t.Fatalf("result element type = %T", element)
		}

		values = append(values, value.ValueString())
	}

	return values
}

func dataSourceSchema(t *testing.T, ds datasource.DataSource) datasourceschema.Schema {
	t.Helper()

	var resp datasource.SchemaResponse
	ds.Schema(context.Background(), datasource.SchemaRequest{}, &resp)

	if resp.Diagnostics.HasError() {
		t.Fatalf("schema diagnostics: %v", resp.Diagnostics.Errors())
	}

	return resp.Schema
}

func configureCIDRDataSource(t *testing.T, ds datasource.DataSource, runtime *providerRuntime) {
	t.Helper()

	configured, ok := ds.(datasource.DataSourceWithConfigure)
	if !ok {
		t.Fatal("data source does not implement DataSourceWithConfigure")
	}

	var resp datasource.ConfigureResponse
	configured.Configure(context.Background(), datasource.ConfigureRequest{ProviderData: runtime}, &resp)

	if resp.Diagnostics.HasError() {
		t.Fatalf("configure diagnostics: %v", resp.Diagnostics.Errors())
	}
}

func readCIDRDataSource(t *testing.T, ds datasource.DataSource) *datasource.ReadResponse {
	t.Helper()

	schema := dataSourceSchema(t, ds)

	resp := &datasource.ReadResponse{
		State: tfsdk.State{
			Schema: schema,
			Raw:    tftypes.NewValue(schema.Type().TerraformType(context.Background()), nil),
		},
	}

	ds.Read(context.Background(), datasource.ReadRequest{}, resp)

	return resp
}

func cidrStateModel(t *testing.T, resp *datasource.ReadResponse) cidrsDataSourceModel {
	t.Helper()

	var model cidrsDataSourceModel
	if diags := resp.State.Get(context.Background(), &model); diags.HasError() {
		t.Fatalf("state diagnostics: %v", diags.Errors())
	}

	return model
}

func cidrStateValues(t *testing.T, resp *datasource.ReadResponse) ([]string, []string) {
	t.Helper()

	if resp.Diagnostics.HasError() {
		t.Fatalf("read diagnostics: %v", resp.Diagnostics.Errors())
	}

	model := cidrStateModel(t, resp)

	return listStrings(t, model.IPv4, "ipv4"), listStrings(t, model.IPv6, "ipv6")
}

func listStrings(t *testing.T, list types.List, name string) []string {
	t.Helper()

	if list.IsNull() || list.IsUnknown() {
		t.Fatalf("%s state = %v, want a known list", name, list)
	}

	values := make([]string, 0, len(list.Elements()))
	for _, element := range list.Elements() {
		value, ok := element.(types.String)
		if !ok {
			t.Fatalf("%s state element type = %T", name, element)
		}

		values = append(values, value.ValueString())
	}

	return values
}
