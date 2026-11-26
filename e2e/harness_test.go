package e2e

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// minTofuMinor is the first OpenTofu minor release covered by CI. Provider
// functions need less, but the e2e suite matches the supported CI matrix.
const minTofuMinor = 11

var (
	moduleRoot = findModuleRoot()

	buildMu   sync.Mutex
	buildDirs = map[string]string{}

	tofuOnce sync.Once
	tofuPath string
	tofuErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()

	cleanupBuilds()

	os.Exit(code)
}

func findModuleRoot() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		panic("cannot locate e2e harness source file")
	}

	return filepath.Dir(filepath.Dir(file))
}

// requireTofu returns the tofu binary path, skipping the test when OpenTofu is
// missing or too old, or when -short is set.
func requireTofu(t *testing.T) string {
	t.Helper()

	if testing.Short() {
		t.Skip("skipping OpenTofu e2e test in -short mode")
	}

	tofuOnce.Do(func() {
		tofuPath, tofuErr = exec.LookPath("tofu")
	})

	if tofuErr != nil {
		t.Skipf("tofu not found in PATH (%v); install OpenTofu >= 1.%d to run e2e tests", tofuErr, minTofuMinor)
	}

	major, minor, err := tofuVersion(t, tofuPath)
	if err != nil {
		t.Skipf("cannot determine tofu version: %v", err)
	}

	if major < 1 || (major == 1 && minor < minTofuMinor) {
		t.Skipf("tofu %d.%d is too old; the e2e suite needs OpenTofu >= 1.%d", major, minor, minTofuMinor)
	}

	return tofuPath
}

var tofuVersionPattern = regexp.MustCompile(`v(\d+)\.(\d+)`)

func tofuVersion(t *testing.T, path string) (int, int, error) {
	t.Helper()

	out, err := exec.Command(path, "version").CombinedOutput()
	if err != nil {
		return 0, 0, fmt.Errorf("tofu version: %w: %s", err, out)
	}

	match := tofuVersionPattern.FindStringSubmatch(string(out))
	if match == nil {
		return 0, 0, fmt.Errorf("unexpected tofu version output: %q", out)
	}

	major, err := strconv.Atoi(match[1])
	if err != nil {
		return 0, 0, err
	}

	minor, err := strconv.Atoi(match[2])
	if err != nil {
		return 0, 0, err
	}

	return major, minor, nil
}

// buildProvider builds the provider binary once per test binary and returns the
// directory containing it.
func buildProvider(t *testing.T) string {
	t.Helper()

	buildMu.Lock()
	defer buildMu.Unlock()

	if dir, ok := buildDirs["dev"]; ok {
		return dir
	}

	dir, err := os.MkdirTemp("", "cloudfucker-provider-bin-*")
	if err != nil {
		t.Fatalf("creating provider build dir: %v", err)
	}

	binary := filepath.Join(dir, "terraform-provider-cloudfucker")

	cmd := exec.Command("go", "build", "-o", binary, "-ldflags", "-X main.version=dev", ".")
	cmd.Dir = moduleRoot
	cmd.Env = os.Environ()

	if out, err := cmd.CombinedOutput(); err != nil {
		_ = os.RemoveAll(dir)
		t.Fatalf("building provider binary: %v\n%s", err, out)
	}

	buildDirs["dev"] = dir

	return dir
}

func cleanupBuilds() {
	buildMu.Lock()
	defer buildMu.Unlock()

	for _, dir := range buildDirs {
		_ = os.RemoveAll(dir)
	}
}

// writeFile writes content into a test work directory.
func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("creating directory for %s: %v", name, err)
	}

	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("writing %s: %v", name, err)
	}

	return path
}

// devOverridesConfig renders a CLI config that points the provider at a local
// binary directory and skips installation.
func devOverridesConfig(t *testing.T, binDir string) string {
	t.Helper()

	return fmt.Sprintf(`provider_installation {
  dev_overrides {
    "registry.opentofu.org/geektr-cloud/cloudfucker" = %q
  }
  direct {}
}
`, binDir)
}

// tofuEnv builds a hermetic environment for tofu runs. HOME is isolated so a
// developer's real CLI configuration cannot leak into the test.
func tofuEnv(t *testing.T, cliConfig string) []string {
	t.Helper()

	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + t.TempDir(),
		"CHECKPOINT_DISABLE=1",
	}

	if tmp := os.Getenv("TMPDIR"); tmp != "" {
		env = append(env, "TMPDIR="+tmp)
	}

	if cliConfig != "" {
		env = append(env, "TF_CLI_CONFIG_FILE="+cliConfig)
	}

	return env
}

type tofuResult struct {
	stdout string
	stderr string
	err    error
}

func (r tofuResult) output() string {
	return r.stdout + "\n" + r.stderr
}

func (r tofuResult) requireSuccess(t *testing.T, args ...string) {
	t.Helper()

	if r.err != nil {
		t.Fatalf("tofu %s failed: %v\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), r.err, r.stdout, r.stderr)
	}
}

// runTofu executes tofu in dir with the given environment and arguments.
func runTofu(t *testing.T, tofu, dir string, env []string, args ...string) tofuResult {
	t.Helper()

	t.Logf("running: tofu %s (dir %s)", strings.Join(args, " "), dir)

	cmd := exec.Command(tofu, args...)
	cmd.Dir = dir
	cmd.Env = env

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()

	return tofuResult{stdout: stdout.String(), stderr: stderr.String(), err: err}
}
