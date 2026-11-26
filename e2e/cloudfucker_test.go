package e2e

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
)

const (
	fakeAPIBasePath = "/client/v4/"
	fakeAccountID   = "acct-0123456789abcdef"
	fakeAPIToken    = "fake_cloudfucker_e2e_token_0123456789abcdef"
	// fakeResponseMarker tags every fake response body so tests can assert the
	// provider never echoes response bodies into diagnostics or state.
	fakeResponseMarker = "FAKE_RESPONSE_BODY_MARKER_7f31c9"
	userCatalogPath    = fakeAPIBasePath + "user/tokens/permission_groups"
	accountCatalogFmt  = fakeAPIBasePath + "accounts/%s/tokens/permission_groups"
)

// fakeAPITokenPattern is the official provider's api_token format. The fake
// token must remain valid so provider schema validation does not mask the e2e
// behavior under test.
var fakeAPITokenPattern = regexp.MustCompile(`^[0-9A-Za-z\-_]{40,80}$`)

// fakePermissionGroup mirrors the subset of the Cloudflare catalog response the
// provider consumes.
type fakePermissionGroup struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Scopes []string `json:"scopes"`
}

// fakeCloudflareAPI serves both permission group catalogs. Every request must
// carry the expected bearer token; response bodies include a marker that tests
// assert never appears in CLI output or state.
type fakeCloudflareAPI struct {
	token          string
	accountID      string
	userCatalog    []fakePermissionGroup
	accountCatalog []fakePermissionGroup

	mu          sync.Mutex
	paths       []string
	authHeaders []string
	userCalls   int
	accountCall int
}

func (f *fakeCloudflareAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.EscapedPath()

	f.mu.Lock()
	f.paths = append(f.paths, path)
	f.authHeaders = append(f.authHeaders, r.Header.Get("Authorization"))
	f.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")

	if r.Method != http.MethodGet {
		f.writeError(w, http.StatusMethodNotAllowed)
		return
	}

	if r.Header.Get("Authorization") != "Bearer "+f.token {
		f.writeError(w, http.StatusUnauthorized)
		return
	}

	switch path {
	case userCatalogPath:
		f.mu.Lock()
		f.userCalls++
		f.mu.Unlock()

		f.writeCatalog(w, f.userCatalog)
	case fmt.Sprintf(accountCatalogFmt, f.accountID):
		f.mu.Lock()
		f.accountCall++
		f.mu.Unlock()

		f.writeCatalog(w, f.accountCatalog)
	default:
		f.writeError(w, http.StatusNotFound)
	}
}

func (f *fakeCloudflareAPI) writeCatalog(w http.ResponseWriter, groups []fakePermissionGroup) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": true,
		"result":  groups,
		"marker":  fakeResponseMarker,
	})
}

func (f *fakeCloudflareAPI) writeError(w http.ResponseWriter, status int) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": false,
		"result":  nil,
		"marker":  fakeResponseMarker,
	})
}

func (f *fakeCloudflareAPI) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.userCalls, f.accountCall
}

func (f *fakeCloudflareAPI) recorded() ([]string, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.paths), slices.Clone(f.authHeaders)
}

func (f *fakeCloudflareAPI) requireRequests(t *testing.T, wantUser, wantAccount bool) {
	t.Helper()

	paths, authHeaders := f.recorded()

	expectedUser := userCatalogPath
	expectedAccount := fmt.Sprintf(accountCatalogFmt, f.accountID)

	var sawUser, sawAccount bool

	for index, path := range paths {
		switch path {
		case expectedUser:
			sawUser = true
		case expectedAccount:
			sawAccount = true
		default:
			t.Fatalf("unexpected fake Cloudflare API path %q (request %d)", path, index)
		}
	}

	if wantUser && !sawUser {
		t.Fatalf("fake Cloudflare API did not receive a user catalog request; paths = %v", paths)
	}

	if wantAccount && !sawAccount {
		t.Fatalf("fake Cloudflare API did not receive an account catalog request; paths = %v", paths)
	}

	for index, header := range authHeaders {
		if header != "Bearer "+f.token {
			t.Fatalf("request %d Authorization = %q, want the configured bearer token", index, header)
		}
	}
}

func userPermissionCatalog() []fakePermissionGroup {
	return []fakePermissionGroup{
		{
			ID:     "pg-dns-read",
			Name:   "DNS Read",
			Scopes: []string{"com.cloudflare.api.account.zone"},
		},
		{
			ID:     "pg-zone-settings-read",
			Name:   "Zone Settings Read",
			Scopes: []string{"com.cloudflare.api.account.zone"},
		},
		{
			ID:     "pg-zone-scoped",
			Name:   "Scoped Read",
			Scopes: []string{"com.cloudflare.api.account.zone"},
		},
		{
			ID:     "pg-account-scoped",
			Name:   "Scoped Read",
			Scopes: []string{"com.cloudflare.api.account"},
		},
		{
			ID:     "pg-workers-scripts-read",
			Name:   "Workers Scripts Read",
			Scopes: []string{"com.cloudflare.api.account", "com.cloudflare.edge.workers.script"},
		},
		{
			ID:     "pg-r2-bucket-read",
			Name:   "R2 Bucket Read",
			Scopes: []string{"com.cloudflare.edge.r2.bucket"},
		},
	}
}

func accountPermissionCatalog() []fakePermissionGroup {
	return []fakePermissionGroup{
		{
			ID:     "apg-account-settings-read",
			Name:   "Account Settings Read",
			Scopes: []string{"com.cloudflare.api.account"},
		},
		{
			ID:     "apg-workers-scripts-read",
			Name:   "Workers Scripts Read",
			Scopes: []string{"com.cloudflare.api.account", "com.cloudflare.edge.workers.script"},
		},
		{
			ID:     "apg-account-token-read",
			Name:   "Account Token Read",
			Scopes: []string{"com.cloudflare.api.account"},
		},
	}
}

func startFakeCloudflareAPI(t *testing.T) (*httptest.Server, *fakeCloudflareAPI) {
	t.Helper()

	if !fakeAPITokenPattern.MatchString(fakeAPIToken) {
		t.Fatalf("fake API token does not match the provider's api_token format")
	}

	fake := &fakeCloudflareAPI{
		token:          fakeAPIToken,
		accountID:      fakeAccountID,
		userCatalog:    userPermissionCatalog(),
		accountCatalog: accountPermissionCatalog(),
	}

	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)

	return server, fake
}

func fakeBaseURL(server *httptest.Server) string {
	return server.URL + fakeAPIBasePath
}

func fakeProviderConfig(server *httptest.Server, body string) string {
	return fmt.Sprintf(`
terraform {
  required_providers {
    cloudfucker = {
      source = "geektr-cloud/cloudfucker"
    }
  }
}

provider "cloudfucker" {
  base_url  = %q
  api_token = %q
}
%s
`, fakeBaseURL(server), fakeAPIToken, body)
}

// fakeTofuEnv additionally exposes the same fake endpoint and token through the
// documented environment variables. OpenTofu validates provider functions
// before Configure runs; the provider then lazily initializes from the
// environment, so validate stays hermetic instead of reaching the real API.
func fakeTofuEnv(t *testing.T, cliConfig string, server *httptest.Server) []string {
	t.Helper()

	return append(
		tofuEnv(t, cliConfig),
		"CLOUDFLARE_BASE_URL="+fakeBaseURL(server),
		"CLOUDFLARE_API_TOKEN="+fakeAPIToken,
	)
}

func requireNoFakeLeak(t *testing.T, label, text string) {
	t.Helper()

	for _, secret := range []string{fakeAPIToken, fakeResponseMarker} {
		if strings.Contains(text, secret) {
			t.Fatalf("%s leaked fake API data %q:\n%s", label, secret, text)
		}
	}
}

func runSuccess(t *testing.T, tofu, dir string, env []string, args ...string) tofuResult {
	t.Helper()

	result := runTofu(t, tofu, dir, env, args...)
	result.requireSuccess(t, args...)

	return result
}

func exitCode(t *testing.T, result tofuResult) int {
	t.Helper()

	if result.err == nil {
		return 0
	}

	var exitErr *exec.ExitError
	if errors.As(result.err, &exitErr) {
		return exitErr.ExitCode()
	}

	t.Fatalf("tofu did not start: %v", result.err)

	return -1
}

type tofuOutputs map[string]json.RawMessage

func readTofuOutputs(t *testing.T, tofu, dir string, env []string) tofuOutputs {
	t.Helper()

	result := runSuccess(t, tofu, dir, env, "output", "-json", "-no-color")
	requireNoFakeLeak(t, "tofu output", result.output())

	var envelope map[string]struct {
		Value json.RawMessage `json:"value"`
	}

	if err := json.Unmarshal([]byte(result.stdout), &envelope); err != nil {
		t.Fatalf("parsing tofu output JSON: %v\n%s", err, result.stdout)
	}

	outputs := make(tofuOutputs, len(envelope))
	for name, entry := range envelope {
		outputs[name] = entry.Value
	}

	return outputs
}

func decodeOutput(t *testing.T, outputs tofuOutputs, name string, target any) {
	t.Helper()

	raw, ok := outputs[name]
	if !ok {
		t.Fatalf("tofu output %q is missing; outputs = %v", name, slices.Collect(maps.Keys(outputs)))
	}

	if err := json.Unmarshal(raw, target); err != nil {
		t.Fatalf("decoding tofu output %q (%s): %v", name, raw, err)
	}
}

func requireStringListOutput(t *testing.T, outputs tofuOutputs, name string, want []string) {
	t.Helper()

	var got []string
	decodeOutput(t, outputs, name, &got)

	if !slices.Equal(got, want) {
		t.Fatalf("output %q = %v, want %v", name, got, want)
	}
}

func requireEncodedMapOutput(t *testing.T, outputs tofuOutputs, name string, want map[string]string) {
	t.Helper()

	var encoded string
	decodeOutput(t, outputs, name, &encoded)

	var got map[string]string
	if err := json.Unmarshal([]byte(encoded), &got); err != nil {
		t.Fatalf("decoding jsonencode output %q: %v\n%s", name, err, encoded)
	}

	if !maps.Equal(got, want) {
		t.Fatalf("output %q = %v, want %v", name, got, want)
	}
}

func requirePermissionGroupObjectsOutput(t *testing.T, outputs tofuOutputs, name string, wantIDs []string) {
	t.Helper()

	var got []struct {
		ID string `json:"id"`
	}
	decodeOutput(t, outputs, name, &got)

	ids := make([]string, len(got))
	for index, group := range got {
		ids[index] = group.ID
	}

	if !slices.Equal(ids, wantIDs) {
		t.Fatalf("output %q ids = %v, want %v", name, ids, wantIDs)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}

	return string(data)
}

// TestCloudfuckerFunctionsEndToEnd drives permission group resolution and
// resource map construction through a real OpenTofu CLI against a hermetic fake
// Cloudflare API. It covers validate, plan, apply, output, persisted state and a
// second apply with no changes.
func TestCloudfuckerFunctionsEndToEnd(t *testing.T) {
	tofu := requireTofu(t)
	binDir := buildProvider(t)

	server, fake := startFakeCloudflareAPI(t)

	work := t.TempDir()
	cliConfig := writeFile(t, work, "dev.tfrc", devOverridesConfig(t, binDir))

	writeFile(t, work, "main.tf", fakeProviderConfig(server, `
locals {
  zone_groups = provider::cloudfucker::permission_groups(
    "com.cloudflare.api.account.zone",
    ["DNS Read", "Zone Settings Read"],
  )

  scoped_zone_groups = provider::cloudfucker::permission_groups(
    "com.cloudflare.api.account.zone",
    ["Scoped Read"],
  )

  edge_r2_groups = provider::cloudfucker::permission_groups(
    "com.cloudflare.edge.r2.bucket",
    ["R2 Bucket Read"],
  )

  edge_workers_groups = provider::cloudfucker::permission_groups(
    "com.cloudflare.edge.workers.script",
    ["Workers Scripts Read"],
  )

  account_groups = provider::cloudfucker::account_permission_groups(
    "acct-0123456789abcdef",
    "com.cloudflare.api.account",
    ["Account Settings Read", "Workers Scripts Read"],
  )

  combined_groups = concat(local.zone_groups, local.edge_r2_groups)

  wildcard_resources = provider::cloudfucker::resources([
    "com.cloudflare.api.account.0123456789abcdef",
    "com.cloudflare.api.account.zone.0123456789abcdef",
    "com.cloudflare.edge.r2.bucket.0123456789abcdef",
  ])

  custom_resources = provider::cloudfucker::resources_with_values({
    "com.cloudflare.api.account.0123456789abcdef"        = "read"
    "com.cloudflare.edge.r2.bucket.0123456789abcdef"     = "write"
  })
}

resource "terraform_data" "results" {
  input = {
    zone_group_ids     = [for group in local.zone_groups : group.id]
    account_group_ids  = [for group in local.account_groups : group.id]
    combined_group_ids = [for group in local.combined_groups : group.id]
    permission_groups  = local.zone_groups
    wildcard_resources = jsonencode(local.wildcard_resources)
    custom_resources   = jsonencode(local.custom_resources)
  }
}

output "zone_group_ids" {
  value = [for group in local.zone_groups : group.id]
}

output "scoped_zone_group_ids" {
  value = [for group in local.scoped_zone_groups : group.id]
}

output "edge_workers_group_ids" {
  value = [for group in local.edge_workers_groups : group.id]
}

output "account_group_ids" {
  value = [for group in local.account_groups : group.id]
}

output "combined_group_ids" {
  value = [for group in local.combined_groups : group.id]
}

output "permission_group_objects" {
  value = local.zone_groups
}

output "wildcard_resources_json" {
  value = jsonencode(local.wildcard_resources)
}

output "custom_resources_json" {
  value = jsonencode(local.custom_resources)
}
`))

	env := fakeTofuEnv(t, cliConfig, server)

	validate := runTofu(t, tofu, work, env, "validate", "-no-color")
	validate.requireSuccess(t, "validate")
	requireNoFakeLeak(t, "validate output", validate.output())

	plan := runSuccess(t, tofu, work, env, "plan", "-no-color", "-input=false", "-out=plan.bin")
	requireNoFakeLeak(t, "plan output", plan.output())

	apply := runSuccess(t, tofu, work, env, "apply", "-no-color", "-input=false", "-auto-approve", "plan.bin")
	requireNoFakeLeak(t, "apply output", apply.output())

	outputs := readTofuOutputs(t, tofu, work, env)

	requireStringListOutput(t, outputs, "zone_group_ids", []string{"pg-dns-read", "pg-zone-settings-read"})
	requireStringListOutput(t, outputs, "scoped_zone_group_ids", []string{"pg-zone-scoped"})
	requireStringListOutput(t, outputs, "edge_workers_group_ids", []string{"pg-workers-scripts-read"})
	requireStringListOutput(t, outputs, "account_group_ids", []string{"apg-account-settings-read", "apg-workers-scripts-read"})
	requireStringListOutput(t, outputs, "combined_group_ids", []string{
		"pg-dns-read",
		"pg-zone-settings-read",
		"pg-r2-bucket-read",
	})
	requirePermissionGroupObjectsOutput(t, outputs, "permission_group_objects", []string{
		"pg-dns-read",
		"pg-zone-settings-read",
	})

	requireEncodedMapOutput(t, outputs, "wildcard_resources_json", map[string]string{
		"com.cloudflare.api.account.0123456789abcdef":      "*",
		"com.cloudflare.api.account.zone.0123456789abcdef": "*",
		"com.cloudflare.edge.r2.bucket.0123456789abcdef":   "*",
	})

	requireEncodedMapOutput(t, outputs, "custom_resources_json", map[string]string{
		"com.cloudflare.api.account.0123456789abcdef":    "read",
		"com.cloudflare.edge.r2.bucket.0123456789abcdef": "write",
	})

	state := readTestFile(t, filepath.Join(work, "terraform.tfstate"))
	for _, want := range []string{
		"zone_group_ids",
		"account_group_ids",
		"combined_group_ids",
		"permission_group_objects",
		"wildcard_resources_json",
		"pg-dns-read",
		"apg-account-settings-read",
	} {
		if !strings.Contains(state, want) {
			t.Fatalf("state does not record %q:\n%s", want, state)
		}
	}

	requireNoFakeLeak(t, "state", state)

	firstUserCalls, firstAccountCalls := fake.counts()
	if firstUserCalls < 1 || firstAccountCalls < 1 {
		t.Fatalf(
			"catalog requests after first apply = user %d, account %d; want at least one of each",
			firstUserCalls, firstAccountCalls,
		)
	}

	secondPlan := runTofu(t, tofu, work, env, "plan", "-no-color", "-input=false", "-detailed-exitcode")
	if code := exitCode(t, secondPlan); code != 0 {
		t.Fatalf(
			"second plan exit code = %d, want 0 (no changes)\nstdout:\n%s\nstderr:\n%s",
			code, secondPlan.stdout, secondPlan.stderr,
		)
	}

	secondUserCalls, secondAccountCalls := fake.counts()

	// The configuration makes four user catalog calls and one account catalog
	// call. A provider process that reuses its cache adds at most one request
	// per catalog, while OpenTofu may start more than one provider process.
	// Strict singleflight is covered by unit tests, so only rule out a fetch
	// per function call here. The account catalog is called once per process,
	// so its growth estimates the number of provider processes.
	userDelta := secondUserCalls - firstUserCalls
	accountDelta := secondAccountCalls - firstAccountCalls
	t.Logf("catalog requests after first apply: user=%d account=%d", firstUserCalls, firstAccountCalls)
	t.Logf("second plan request deltas: user=%d account=%d", userDelta, accountDelta)

	if userDelta < 0 || accountDelta < 0 || accountDelta == 0 || userDelta >= 4*accountDelta {
		t.Fatalf(
			"second plan catalog requests = user %d -> %d, account %d -> %d; want cached user catalog reuse",
			firstUserCalls, secondUserCalls, firstAccountCalls, secondAccountCalls,
		)
	}

	secondApply := runSuccess(t, tofu, work, env, "apply", "-no-color", "-input=false", "-auto-approve")
	requireNoFakeLeak(t, "second apply output", secondApply.output())

	if !strings.Contains(secondApply.output(), "No changes") {
		t.Fatalf("second apply reported changes:\n%s", secondApply.output())
	}

	finalUserCalls, finalAccountCalls := fake.counts()

	userDelta = finalUserCalls - secondUserCalls
	accountDelta = finalAccountCalls - secondAccountCalls
	t.Logf("second apply request deltas: user=%d account=%d", userDelta, accountDelta)

	if userDelta < 0 || accountDelta < 0 || accountDelta == 0 || userDelta >= 4*accountDelta {
		t.Fatalf(
			"second apply catalog requests = user %d -> %d, account %d -> %d; want cached user catalog reuse",
			secondUserCalls, finalUserCalls, secondAccountCalls, finalAccountCalls,
		)
	}

	fake.requireRequests(t, true, true)
}

// TestCloudfuckerPermissionGroupsCLIErrors exercises user-facing failure paths
// and verifies that neither the fake token nor the fake response body leaks into
// CLI output.
func TestCloudfuckerPermissionGroupsCLIErrors(t *testing.T) {
	tests := []struct {
		name          string
		body          string
		wantErrorText []string
		expectRequest bool
	}{
		{
			name: "missing name",
			body: `
output "result" {
  value = provider::cloudfucker::permission_groups(
    "com.cloudflare.api.account.zone",
    ["Missing Permission Read"],
  )
}
`,
			wantErrorText: []string{"Missing Permission Read", "not found"},
			expectRequest: true,
		},
		{
			name: "duplicate names",
			body: `
output "result" {
  value = provider::cloudfucker::permission_groups(
    "com.cloudflare.api.account.zone",
    ["DNS Read", "DNS Read"],
  )
}
`,
			wantErrorText: []string{"duplicate", "DNS Read"},
			expectRequest: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			tofu := requireTofu(t)
			binDir := buildProvider(t)

			server, fake := startFakeCloudflareAPI(t)

			work := t.TempDir()
			cliConfig := writeFile(t, work, "dev.tfrc", devOverridesConfig(t, binDir))
			writeFile(t, work, "main.tf", fakeProviderConfig(server, test.body))

			beforeUserCalls, beforeAccountCalls := fake.counts()

			env := fakeTofuEnv(t, cliConfig, server)

			plan := runTofu(t, tofu, work, env, "plan", "-no-color", "-input=false")
			if plan.err == nil {
				t.Fatalf("tofu plan unexpectedly succeeded:\n%s", plan.output())
			}

			output := plan.output()
			requireNoFakeLeak(t, "failed plan output", output)

			for _, want := range test.wantErrorText {
				if !strings.Contains(output, want) {
					t.Fatalf("failed plan output does not contain %q:\n%s", want, output)
				}
			}

			afterUserCalls, afterAccountCalls := fake.counts()

			if test.expectRequest {
				if afterUserCalls <= beforeUserCalls {
					t.Fatalf("missing-name failure made no user catalog request (before %d, after %d)", beforeUserCalls, afterUserCalls)
				}
			} else {
				if afterUserCalls != beforeUserCalls || afterAccountCalls != beforeAccountCalls {
					t.Fatalf(
						"duplicate-name failure made an API request: user %d->%d, account %d->%d",
						beforeUserCalls, afterUserCalls, beforeAccountCalls, afterAccountCalls,
					)
				}
			}

			fake.requireRequests(t, test.expectRequest, false)
		})
	}
}
