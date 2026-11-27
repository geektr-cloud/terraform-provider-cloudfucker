package e2e

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// tofuConfig wraps a configuration body with the provider source used by the
// dev override. The permission group functions are pure, so no provider
// configuration or credentials are needed.
func tofuConfig(body string) string {
	return `
terraform {
  required_providers {
    cloudfucker = {
      source = "geektr-cloud/cloudfucker"
    }
  }
}
` + body
}

// permissionCatalogHCL is an official-like permission group catalog. The
// function reads only result; name, scope and max_items mirror the data source
// object and must be ignored. Result entries carry the full official shape,
// including category and is_selectable.
const permissionCatalogHCL = `
locals {
  catalog = {
    name      = "e2e permission groups"
    scope     = "com.cloudflare.api.account.zone"
    max_items = 1000

    result = [
      {
        id            = "pg-dns-read"
        name          = "DNS Read"
        scopes        = ["com.cloudflare.api.account.zone"]
        category      = "dns_and_zones"
        is_selectable = true
      },
      {
        id            = "pg-zone-settings-read"
        name          = "Zone Settings Read"
        scopes        = ["com.cloudflare.api.account.zone"]
        category      = "dns_and_zones"
        is_selectable = true
      },
      {
        id            = "pg-workers-scripts-read"
        name          = "Workers Scripts Read"
        scopes        = ["com.cloudflare.api.account", "com.cloudflare.edge.workers.script"]
        category      = "developer_platform"
        is_selectable = true
      },
      {
        id            = "pg-account-settings-read"
        name          = "Account Settings Read"
        scopes        = ["com.cloudflare.api.account"]
        category      = "account_and_billing"
        is_selectable = true
      },
      {
        id            = "pg-r2-bucket-read"
        name          = "R2 Bucket Read"
        scopes        = ["com.cloudflare.edge.r2.bucket"]
        category      = "developer_platform"
        is_selectable = false
      },
      {
        id            = "pg-zone-scoped-read"
        name          = "Scoped Read"
        scopes        = ["com.cloudflare.api.account.zone"]
        category      = "dns_and_zones"
        is_selectable = true
      },
      {
        id            = "pg-account-scoped-read"
        name          = "Scoped Read"
        scopes        = ["com.cloudflare.api.account"]
        category      = "account_and_billing"
        is_selectable = true
      },
    ]
  }
}
`

// permissionCatalogJSON is a JSON permission catalog. jsondecode produces
// tuples for the arrays, so this exercises the same collection compatibility
// through a real OpenTofu evaluation.
const permissionCatalogJSON = `{
  "name": "e2e json permission groups",
  "scope": "com.cloudflare.api.account.zone",
  "max_items": 1000,
  "result": [
    {
      "id": "pg-json-dns-read",
      "name": "JSON DNS Read",
      "scopes": ["com.cloudflare.api.account.zone"],
      "category": "dns_and_zones",
      "is_selectable": true
    },
    {
      "id": "pg-json-workers-read",
      "name": "JSON Workers Read",
      "scopes": ["com.cloudflare.api.account"],
      "category": "developer_platform",
      "is_selectable": true
    }
  ]
}
`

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

// requirePermissionGroupObjectsOutput verifies both the ordered IDs and the
// exact returned object shape: each element is an object with only an id.
func requirePermissionGroupObjectsOutput(t *testing.T, outputs tofuOutputs, name string, wantIDs []string) {
	t.Helper()

	var got []map[string]json.RawMessage
	decodeOutput(t, outputs, name, &got)

	if len(got) != len(wantIDs) {
		t.Fatalf("output %q has %d objects, want %d", name, len(got), len(wantIDs))
	}

	for index, group := range got {
		if len(group) != 1 {
			t.Fatalf("output %q object %d has attributes %v, want only id", name, index, slices.Collect(maps.Keys(group)))
		}

		rawID, ok := group["id"]
		if !ok {
			t.Fatalf("output %q object %d has no id attribute", name, index)
		}

		var id string
		if err := json.Unmarshal(rawID, &id); err != nil {
			t.Fatalf("output %q object %d id is not a string: %v", name, index, err)
		}

		if id != wantIDs[index] {
			t.Fatalf("output %q object %d id = %q, want %q", name, index, id, wantIDs[index])
		}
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

// TestCloudfuckerFunctionsEndToEnd drives the pure permission group resolver
// and resource map helpers through a real OpenTofu CLI. It covers HCL literal
// tuples and a jsondecode(file(...)) catalog, multiple scopes, multi-valued
// scopes, deterministic scope ordering, request name ordering, the returned
// object shape, jsonencode, validate, plan, apply, output, persisted state and
// a second apply with no changes.
func TestCloudfuckerFunctionsEndToEnd(t *testing.T) {
	tofu := requireTofu(t)
	binDir := buildProvider(t)

	work := t.TempDir()
	cliConfig := writeFile(t, work, "dev.tfrc", devOverridesConfig(t, binDir))

	writeFile(t, work, "permission_catalog.json", permissionCatalogJSON)

	writeFile(t, work, "main.tf", tofuConfig(permissionCatalogHCL+`
locals {
  requested = provider::cloudfucker::permission_groups(local.catalog, {
    "com.cloudflare.api.account"          = ["Account Settings Read", "Workers Scripts Read", "Scoped Read"]
    "com.cloudflare.api.account.zone"     = ["Zone Settings Read", "DNS Read"]
    "com.cloudflare.edge.r2.bucket"       = ["R2 Bucket Read"]
    "com.cloudflare.edge.workers.script"  = ["Workers Scripts Read"]
  })

  json_catalog = jsondecode(file("${path.module}/permission_catalog.json"))

  requested_from_json = provider::cloudfucker::permission_groups(local.json_catalog, {
    "com.cloudflare.api.account"      = ["JSON Workers Read"]
    "com.cloudflare.api.account.zone" = ["JSON DNS Read"]
  })

  wildcard_resources = provider::cloudfucker::resources([
    "com.cloudflare.api.account.0123456789abcdef",
    "com.cloudflare.api.account.zone.0123456789abcdef",
    "com.cloudflare.edge.r2.bucket.0123456789abcdef",
  ])

  custom_resources = provider::cloudfucker::resources_with_values({
    "com.cloudflare.api.account.0123456789abcdef"    = "read"
    "com.cloudflare.edge.r2.bucket.0123456789abcdef" = "write"
  })
}

resource "terraform_data" "results" {
  input = {
    permission_group_ids = [for group in local.requested : group.id]
    permission_groups    = local.requested
    wildcard_resources   = jsonencode(local.wildcard_resources)
    custom_resources     = jsonencode(local.custom_resources)
  }
}

output "permission_group_ids" {
  value = [for group in local.requested : group.id]
}

output "permission_group_objects" {
  value = local.requested
}

output "json_catalog_ids" {
  value = [for group in local.requested_from_json : group.id]
}

output "wildcard_resources_json" {
  value = jsonencode(local.wildcard_resources)
}

output "custom_resources_json" {
  value = jsonencode(local.custom_resources)
}
`))

	env := tofuEnv(t, cliConfig)

	validate := runTofu(t, tofu, work, env, "validate", "-no-color")
	validate.requireSuccess(t, "validate")

	runSuccess(t, tofu, work, env, "plan", "-no-color", "-input=false", "-out=plan.bin")
	runSuccess(t, tofu, work, env, "apply", "-no-color", "-input=false", "-auto-approve", "plan.bin")

	outputs := readTofuOutputs(t, tofu, work, env)

	wantIDs := []string{
		// com.cloudflare.api.account: names keep request order.
		"pg-account-settings-read",
		"pg-workers-scripts-read",
		"pg-account-scoped-read",
		// com.cloudflare.api.account.zone: sorted after com.cloudflare.api.account.
		"pg-zone-settings-read",
		"pg-dns-read",
		// com.cloudflare.edge.r2.bucket.
		"pg-r2-bucket-read",
		// com.cloudflare.edge.workers.script: the multi-scope entry is also
		// selectable through its edge scope.
		"pg-workers-scripts-read",
	}

	requireStringListOutput(t, outputs, "permission_group_ids", wantIDs)
	requirePermissionGroupObjectsOutput(t, outputs, "permission_group_objects", wantIDs)

	// jsondecode yields tuples for both result and scopes; the function must
	// resolve them through a real OpenTofu evaluation.
	requireStringListOutput(t, outputs, "json_catalog_ids", []string{
		"pg-json-workers-read",
		"pg-json-dns-read",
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
		"permission_group_ids",
		"permission_group_objects",
		"json_catalog_ids",
		"wildcard_resources_json",
		"custom_resources_json",
		"pg-account-settings-read",
		"pg-zone-settings-read",
		"pg-r2-bucket-read",
		"com.cloudflare.api.account.0123456789abcdef",
	} {
		if !strings.Contains(state, want) {
			t.Fatalf("state does not record %q:\n%s", want, state)
		}
	}

	secondPlan := runTofu(t, tofu, work, env, "plan", "-no-color", "-input=false", "-detailed-exitcode")
	if code := exitCode(t, secondPlan); code != 0 {
		t.Fatalf(
			"second plan exit code = %d, want 0 (no changes)\nstdout:\n%s\nstderr:\n%s",
			code, secondPlan.stdout, secondPlan.stderr,
		)
	}

	secondApply := runSuccess(t, tofu, work, env, "apply", "-no-color", "-input=false", "-auto-approve")
	if !strings.Contains(secondApply.output(), "No changes") {
		t.Fatalf("second apply reported changes:\n%s", secondApply.output())
	}
}

// TestCloudfuckerPermissionGroupsCLIErrors exercises user-facing failure paths.
// The catalog is supplied as HCL, so every failure is a deterministic local
// function error.
func TestCloudfuckerPermissionGroupsCLIErrors(t *testing.T) {
	tests := []struct {
		name          string
		body          string
		wantErrorText []string
	}{
		{
			name: "missing name",
			body: permissionCatalogHCL + `
output "result" {
  value = provider::cloudfucker::permission_groups(local.catalog, {
    "com.cloudflare.api.account.zone" = ["Missing Permission Read"]
  })
}
`,
			wantErrorText: []string{"Missing Permission Read", "not found"},
		},
		{
			name: "duplicate names",
			body: permissionCatalogHCL + `
output "result" {
  value = provider::cloudfucker::permission_groups(local.catalog, {
    "com.cloudflare.api.account.zone" = ["DNS Read", "DNS Read"]
  })
}
`,
			wantErrorText: []string{"duplicate", "DNS Read"},
		},
		{
			name: "catalog missing result",
			body: `
locals {
  catalog = {
    name      = "catalog without result"
    scope     = "com.cloudflare.api.account.zone"
    max_items = 1000
  }
}

output "result" {
  value = provider::cloudfucker::permission_groups(local.catalog, {
    "com.cloudflare.api.account.zone" = ["DNS Read"]
  })
}
`,
			wantErrorText: []string{"catalog", "result"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			tofu := requireTofu(t)
			binDir := buildProvider(t)

			work := t.TempDir()
			cliConfig := writeFile(t, work, "dev.tfrc", devOverridesConfig(t, binDir))
			writeFile(t, work, "main.tf", tofuConfig(test.body))

			env := tofuEnv(t, cliConfig)

			plan := runTofu(t, tofu, work, env, "plan", "-no-color", "-input=false")
			if plan.err == nil {
				t.Fatalf("tofu plan unexpectedly succeeded:\n%s", plan.output())
			}

			output := plan.output()
			for _, want := range test.wantErrorText {
				if !strings.Contains(output, want) {
					t.Fatalf("failed plan output does not contain %q:\n%s", want, output)
				}
			}
		})
	}
}

// TestCloudfuckerNullArguments verifies that OpenTofu rejects null arguments
// as ordinary invalid function arguments. The provider must not be blamed, and
// a dynamic null must not silently produce a null result.
func TestCloudfuckerNullArguments(t *testing.T) {
	const minimalCatalog = `
locals {
  catalog = {
    result = [
      {
        id     = "pg-account-settings-read"
        name   = "Account Settings Read"
        scopes = ["com.cloudflare.api.account"]
      },
    ]
  }
}
`

	tests := []struct {
		name string
		body string
	}{
		{
			name: "permission_groups null catalog",
			body: `
locals {
  catalog = null
}

output "result" {
  value = provider::cloudfucker::permission_groups(local.catalog, {
    "com.cloudflare.api.account" = ["Account Settings Read"]
  })
}
`,
		},
		{
			name: "permission_groups dynamic null catalog",
			body: `
locals {
  catalog = jsondecode("null")
}

output "result" {
  value = provider::cloudfucker::permission_groups(local.catalog, {
    "com.cloudflare.api.account" = ["Account Settings Read"]
  })
}
`,
		},
		{
			name: "permission_groups null requests",
			body: minimalCatalog + `
output "result" {
  value = provider::cloudfucker::permission_groups(local.catalog, null)
}
`,
		},
		{
			name: "resources null keys",
			body: `
output "result" {
  value = provider::cloudfucker::resources(null)
}
`,
		},
		{
			name: "resources dynamic null keys",
			body: `
output "result" {
  value = provider::cloudfucker::resources(jsondecode("null"))
}
`,
		},
		{
			name: "resources_with_values null values",
			body: `
output "result" {
  value = provider::cloudfucker::resources_with_values(null)
}
`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			tofu := requireTofu(t)
			binDir := buildProvider(t)

			work := t.TempDir()
			cliConfig := writeFile(t, work, "dev.tfrc", devOverridesConfig(t, binDir))
			writeFile(t, work, "main.tf", tofuConfig(test.body))

			env := tofuEnv(t, cliConfig)

			plan := runTofu(t, tofu, work, env, "plan", "-no-color", "-input=false")
			if plan.err == nil {
				t.Fatalf("tofu plan unexpectedly succeeded with a null argument:\n%s", plan.output())
			}

			output := plan.output()
			if !strings.Contains(output, "Invalid function argument") {
				t.Fatalf("plan output does not report an invalid function argument:\n%s", output)
			}

			for _, forbidden := range []string{"provider developer", "Please report", "please report"} {
				if strings.Contains(output, forbidden) {
					t.Fatalf("plan output blames the provider (%q):\n%s", forbidden, output)
				}
			}
		})
	}
}

// TestCloudfuckerPermissionGroupsUnknownCatalogValidate verifies that an unknown
// catalog result flows through validate as an unknown result instead of a
// decoding failure. terraform_data supplies the unknown value without requiring
// an external provider or network access.
func TestCloudfuckerPermissionGroupsUnknownCatalogValidate(t *testing.T) {
	tofu := requireTofu(t)
	binDir := buildProvider(t)

	work := t.TempDir()
	cliConfig := writeFile(t, work, "dev.tfrc", devOverridesConfig(t, binDir))

	writeFile(t, work, "main.tf", tofuConfig(`
resource "terraform_data" "catalog_source" {
  input = []
}

locals {
  catalog = {
    name      = "pending catalog"
    scope     = "com.cloudflare.api.account"
    max_items = 1000
    result    = terraform_data.catalog_source.output
  }
}

output "result" {
  value = provider::cloudfucker::permission_groups(local.catalog, {
    "com.cloudflare.api.account" = ["Account Settings Read"]
  })
}
`))

	env := tofuEnv(t, cliConfig)

	validate := runTofu(t, tofu, work, env, "validate", "-no-color")
	validate.requireSuccess(t, "validate")
}
