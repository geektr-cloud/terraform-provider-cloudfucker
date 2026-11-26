package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAddFunctionEndToEnd builds the provider, points OpenTofu at it through a
// temporary dev_overrides CLI config, and drives validate, plan, apply and
// output against a real tofu binary. It needs no network, registry or API.
func TestAddFunctionEndToEnd(t *testing.T) {
	tofu := requireTofu(t)
	binDir := buildProvider(t)

	work := t.TempDir()
	cliConfig := writeFile(t, work, "dev.tfrc", devOverridesConfig(t, binDir))

	writeFile(t, work, "main.tf", `
terraform {
  required_providers {
    cloudfucker = {
      source = "geektr-cloud/cloudfucker"
    }
  }
}

provider "cloudfucker" {}

output "sum" {
  value = provider::cloudfucker::add(2, 3)
}
`)

	env := tofuEnv(t, cliConfig)

	validate := runTofu(t, tofu, work, env, "validate", "-no-color")
	validate.requireSuccess(t, "validate")

	plan := runTofu(t, tofu, work, env, "plan", "-no-color", "-input=false", "-out=plan.bin")
	plan.requireSuccess(t, "plan")

	apply := runTofu(t, tofu, work, env, "apply", "-no-color", "-input=false", "-auto-approve", "plan.bin")
	apply.requireSuccess(t, "apply")

	output := runTofu(t, tofu, work, env, "output", "-raw", "sum")
	output.requireSuccess(t, "output")

	if got := strings.TrimSpace(output.stdout); got != "5" {
		t.Fatalf("output sum = %q, want 5", got)
	}

	// The applied plan must be persisted and readable without recomputing.
	state := readFile(t, filepath.Join(work, "terraform.tfstate"))
	if !strings.Contains(state, `"value": 5`) && !strings.Contains(state, `"value":5`) {
		t.Fatalf("state does not record the computed sum:\n%s", state)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}

	return string(data)
}
