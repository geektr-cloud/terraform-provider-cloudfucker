package provider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	datasourceschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	providerschema "github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func TestProviderMetadata(t *testing.T) {
	p := New("1.2.3")()

	var resp provider.MetadataResponse
	p.Metadata(context.Background(), provider.MetadataRequest{}, &resp)

	if resp.TypeName != "cloudfucker" {
		t.Fatalf("TypeName = %q, want %q", resp.TypeName, "cloudfucker")
	}

	if resp.Version != "1.2.3" {
		t.Fatalf("Version = %q, want %q", resp.Version, "1.2.3")
	}
}

func TestProviderSchemaFields(t *testing.T) {
	schema := providerSchema(t, New("dev")())

	want := []string{
		apiTokenSchemaKey,
		apiKeySchemaKey,
		emailSchemaKey,
		apiUserServiceKeySchemaKey,
		baseURLSchemaKey,
		userAgentSuffixSchemaKey,
	}

	if len(schema.Attributes) != len(want) {
		t.Fatalf("provider schema attributes = %d, want %d", len(schema.Attributes), len(want))
	}

	for _, name := range want {
		attribute, ok := schema.Attributes[name]
		if !ok {
			t.Fatalf("provider schema is missing %q", name)
		}

		stringAttribute, ok := attribute.(providerschema.StringAttribute)
		if !ok {
			t.Fatalf("attribute %q type = %T, want StringAttribute", name, attribute)
		}

		if !stringAttribute.Optional {
			t.Fatalf("attribute %q is not optional", name)
		}
	}

	for _, name := range []string{apiTokenSchemaKey, apiKeySchemaKey, apiUserServiceKeySchemaKey} {
		if !schema.Attributes[name].(providerschema.StringAttribute).Sensitive {
			t.Fatalf("attribute %q is not sensitive", name)
		}
	}

	tokenAttribute := schema.Attributes[apiTokenSchemaKey].(providerschema.StringAttribute)
	if len(tokenAttribute.Validators) != 1 {
		t.Fatalf("api_token validators = %d, want 1", len(tokenAttribute.Validators))
	}

	keyAttribute := schema.Attributes[apiKeySchemaKey].(providerschema.StringAttribute)
	if len(keyAttribute.Validators) != 2 {
		t.Fatalf("api_key validators = %d, want format and email requirement", len(keyAttribute.Validators))
	}

	for name, envVar := range map[string]string{
		apiTokenSchemaKey:          apiTokenEnvVarKey,
		apiKeySchemaKey:            apiKeyEnvVarKey,
		emailSchemaKey:             emailEnvVarKey,
		apiUserServiceKeySchemaKey: apiUserServiceKeyEnvVarKey,
		baseURLSchemaKey:           baseURLEnvVarKey,
		userAgentSuffixSchemaKey:   userAgentSuffixEnvVarKey,
	} {
		description := schema.Attributes[name].(providerschema.StringAttribute).MarkdownDescription
		if !strings.Contains(description, envVar) {
			t.Fatalf("attribute %q description does not mention %s: %q", name, envVar, description)
		}
	}
}

func TestProviderRegistersAllFunctionsAndDataSources(t *testing.T) {
	p := New("dev")()

	if resources := p.Resources(context.Background()); len(resources) != 0 {
		t.Fatalf("managed resources = %d, want 0", len(resources))
	}

	if _, ok := p.(provider.ProviderWithEphemeralResources); ok {
		t.Fatal("provider implements ephemeral resources, want none")
	}

	functions := p.(provider.ProviderWithFunctions).Functions(context.Background())
	wantFunctions := map[string]bool{
		permissionGroupsFunctionName:        false,
		accountPermissionGroupsFunctionName: false,
		resourcesFunctionName:               false,
		resourcesWithValuesFunctionName:     false,
		ipv4CIDRsFunctionName:               false,
		ipv6CIDRsFunctionName:               false,
	}

	if len(functions) != len(wantFunctions) {
		t.Fatalf("functions = %d, want %d", len(functions), len(wantFunctions))
	}

	for _, factory := range functions {
		f := factory()

		var metadata function.MetadataResponse
		f.Metadata(context.Background(), function.MetadataRequest{}, &metadata)

		if _, ok := wantFunctions[metadata.Name]; !ok {
			t.Fatalf("unexpected function %q", metadata.Name)
		}

		wantFunctions[metadata.Name] = true
	}

	for name, found := range wantFunctions {
		if !found {
			t.Fatalf("function %q is not registered", name)
		}
	}

	dataSources := p.DataSources(context.Background())
	wantDataSources := map[string]bool{
		ipv4CIDRsDataSourceTypeName: false,
		ipv6CIDRsDataSourceTypeName: false,
	}

	if len(dataSources) != len(wantDataSources) {
		t.Fatalf("data sources = %d, want %d", len(dataSources), len(wantDataSources))
	}

	for _, factory := range dataSources {
		ds := factory()

		var metadata datasource.MetadataResponse
		ds.Metadata(context.Background(), datasource.MetadataRequest{}, &metadata)

		if _, ok := wantDataSources[metadata.TypeName]; !ok {
			t.Fatalf("unexpected data source %q", metadata.TypeName)
		}

		wantDataSources[metadata.TypeName] = true

		if _, ok := ds.(datasource.DataSourceWithConfigure); !ok {
			t.Fatalf("data source %q does not implement DataSourceWithConfigure", metadata.TypeName)
		}

		var schemaResponse datasource.SchemaResponse
		ds.Schema(context.Background(), datasource.SchemaRequest{}, &schemaResponse)

		if schemaResponse.Diagnostics.HasError() {
			t.Fatalf("data source %q schema diagnostics: %v", metadata.TypeName, schemaResponse.Diagnostics.Errors())
		}

		if len(schemaResponse.Schema.Attributes) != 1 {
			t.Fatalf("data source %q attributes = %d, want 1", metadata.TypeName, len(schemaResponse.Schema.Attributes))
		}

		cidrsAttribute, ok := schemaResponse.Schema.Attributes["cidrs"].(datasourceschema.ListAttribute)
		if !ok {
			t.Fatalf("data source %q cidrs attribute = %T", metadata.TypeName, schemaResponse.Schema.Attributes["cidrs"])
		}

		if !cidrsAttribute.Computed || cidrsAttribute.Optional || cidrsAttribute.Required {
			t.Fatalf("data source %q cidrs attribute must be computed-only", metadata.TypeName)
		}

		if cidrsAttribute.ElementType != types.StringType {
			t.Fatalf("data source %q cidrs element type = %v, want string", metadata.TypeName, cidrsAttribute.ElementType)
		}
	}

	for name, found := range wantDataSources {
		if !found {
			t.Fatalf("data source %q is not registered", name)
		}
	}
}

func TestProviderConfigureIsOfflineAndInstallsRuntime(t *testing.T) {
	clearProviderEnv(t)
	t.Setenv(apiTokenEnvVarKey, "env-token-should-be-overridden")

	p := New("1.2.3")()

	req := providerConfigureRequest(t, p, map[string]string{
		apiTokenSchemaKey:          "config-token",
		apiKeySchemaKey:            "config-key",
		emailSchemaKey:             "user@example.com",
		apiUserServiceKeySchemaKey: "config-service-key",
		baseURLSchemaKey:           "https://api.example.invalid/client/v4",
		userAgentSuffixSchemaKey:   "operator/9.9",
	}, "1.11.0")

	var resp provider.ConfigureResponse
	p.Configure(context.Background(), req, &resp)

	if resp.Diagnostics.HasError() {
		t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics.Errors())
	}

	state := p.(*cloudfuckerProvider).state
	state.mu.Lock()
	runtime := state.runtime
	state.mu.Unlock()

	if runtime == nil {
		t.Fatal("Configure did not install a runtime")
	}

	if resp.ResourceData != runtime || resp.DataSourceData != runtime || resp.EphemeralResourceData != runtime {
		t.Fatal("Configure did not expose the runtime as provider data")
	}

	if got := runtime.client.credentials.apiToken.value; got != "config-token" {
		t.Fatalf("api_token = %q, want config-token", got)
	}

	if got := runtime.client.baseURLKey; got != "https://api.example.invalid/client/v4/" {
		t.Fatalf("base URL key = %q", got)
	}

	wantUserAgent := "terraform-provider-cloudfucker/1.2.3 terraform-plugin-framework"
	if frameworkVersion := p.(*cloudfuckerProvider).state.frameworkVersion; frameworkVersion != "" {
		wantUserAgent += "/" + frameworkVersion
	}

	wantUserAgent += " operator/9.9"
	if got := runtime.client.userAgent; got != wantUserAgent {
		t.Fatalf("user agent = %q, want %q", got, wantUserAgent)
	}
}

func TestConfigureReplacesRuntimeForNewConfiguration(t *testing.T) {
	clearProviderEnv(t)

	p := New("dev")()

	var first provider.ConfigureResponse
	p.Configure(context.Background(), providerConfigureRequest(t, p, map[string]string{
		apiTokenSchemaKey: "first-token",
	}, "1.11.0"), &first)

	var second provider.ConfigureResponse
	p.Configure(context.Background(), providerConfigureRequest(t, p, map[string]string{
		apiTokenSchemaKey: "second-token",
	}, "1.11.0"), &second)

	if first.Diagnostics.HasError() || second.Diagnostics.HasError() {
		t.Fatalf("unexpected diagnostics: %v %v", first.Diagnostics.Errors(), second.Diagnostics.Errors())
	}

	if first.ResourceData == second.ResourceData {
		t.Fatal("Configure reused the runtime after configuration changed")
	}
}

func TestProviderConfigureRejectsInvalidBaseURL(t *testing.T) {
	clearProviderEnv(t)

	p := New("dev")()

	var resp provider.ConfigureResponse
	p.Configure(context.Background(), providerConfigureRequest(t, p, map[string]string{
		baseURLSchemaKey: "not a URL",
	}, "1.11.0"), &resp)

	if !resp.Diagnostics.HasError() {
		t.Fatal("expected a diagnostic for an invalid base URL")
	}

	if strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "not a URL") {
		t.Fatal("diagnostic leaked the invalid base URL value")
	}
}

func TestResolveProviderConfigFieldPrecedence(t *testing.T) {
	env := map[string]string{
		apiTokenEnvVarKey:          "env-token",
		apiKeyEnvVarKey:            "env-key",
		emailEnvVarKey:             "env@example.com",
		apiUserServiceKeyEnvVarKey: "env-service",
		baseURLEnvVarKey:           "https://env.example.invalid/",
		userAgentSuffixEnvVarKey:   "env-operator",
	}

	lookup := func(key string) (string, bool) {
		value, ok := env[key]

		return value, ok
	}

	t.Run("environment fallback", func(t *testing.T) {
		config := resolveProviderConfig(cloudfuckerProviderModel{
			APIToken:                types.StringNull(),
			APIKey:                  types.StringNull(),
			Email:                   types.StringNull(),
			APIUserServiceKey:       types.StringNull(),
			BaseURL:                 types.StringNull(),
			UserAgentOperatorSuffix: types.StringNull(),
		}, "1.11.0", lookup)

		assertOptionalString(t, "api_token", config.apiToken, "env-token")
		assertOptionalString(t, "api_key", config.apiKey, "env-key")
		assertOptionalString(t, "email", config.email, "env@example.com")
		assertOptionalString(t, "api_user_service_key", config.apiUserServiceKey, "env-service")
		assertOptionalString(t, "base_url", config.baseURL, "https://env.example.invalid/")
		assertOptionalString(t, "user_agent_operator_suffix", config.userAgentSuffix, "env-operator")
	})

	t.Run("configured value wins per field", func(t *testing.T) {
		config := resolveProviderConfig(cloudfuckerProviderModel{
			APIToken:                types.StringValue("config-token"),
			APIKey:                  types.StringNull(),
			Email:                   types.StringValue("config@example.com"),
			APIUserServiceKey:       types.StringNull(),
			BaseURL:                 types.StringValue("https://config.example.invalid/"),
			UserAgentOperatorSuffix: types.StringNull(),
		}, "1.11.0", lookup)

		assertOptionalString(t, "api_token", config.apiToken, "config-token")
		assertOptionalString(t, "api_key", config.apiKey, "env-key")
		assertOptionalString(t, "email", config.email, "config@example.com")
		assertOptionalString(t, "api_user_service_key", config.apiUserServiceKey, "env-service")
		assertOptionalString(t, "base_url", config.baseURL, "https://config.example.invalid/")
		assertOptionalString(t, "user_agent_operator_suffix", config.userAgentSuffix, "env-operator")
	})

	t.Run("unknown falls back to environment", func(t *testing.T) {
		config := resolveProviderConfig(cloudfuckerProviderModel{
			APIToken:                types.StringUnknown(),
			APIKey:                  types.StringUnknown(),
			Email:                   types.StringUnknown(),
			APIUserServiceKey:       types.StringUnknown(),
			BaseURL:                 types.StringUnknown(),
			UserAgentOperatorSuffix: types.StringUnknown(),
		}, "1.11.0", lookup)

		assertOptionalString(t, "api_token", config.apiToken, "env-token")
	})

	t.Run("explicit empty value wins", func(t *testing.T) {
		config := resolveProviderConfig(cloudfuckerProviderModel{
			APIToken: types.StringValue(""),
		}, "1.11.0", lookup)

		assertOptionalString(t, "api_token", config.apiToken, "")
		if !config.apiToken.set {
			t.Fatal("explicit empty api_token is not marked as set")
		}
	})

	t.Run("no environment or configuration", func(t *testing.T) {
		config := resolveProviderConfig(cloudfuckerProviderModel{}, "1.11.0", func(string) (string, bool) {
			return "", false
		})

		if config.apiToken.set || config.apiKey.set || config.email.set ||
			config.apiUserServiceKey.set || config.baseURL.set || config.userAgentSuffix.set {
			t.Fatal("unset fields were reported as set")
		}
	})
}

func TestBuildUserAgent(t *testing.T) {
	tests := []struct {
		name             string
		frameworkVersion string
		terraformVersion string
		suffix           optionalString
		want             string
	}{
		{
			name:             "terraform version",
			frameworkVersion: "1.19.0",
			terraformVersion: "1.11.0",
			want:             "terraform-provider-cloudfucker/1.2.3 terraform-plugin-framework/1.19.0 terraform/1.11.0",
		},
		{
			name:             "operator suffix wins",
			frameworkVersion: "1.19.0",
			terraformVersion: "1.11.0",
			suffix:           optionalString{value: "example/v88", set: true},
			want:             "terraform-provider-cloudfucker/1.2.3 terraform-plugin-framework/1.19.0 example/v88",
		},
		{
			name: "no framework or terraform version",
			want: "terraform-provider-cloudfucker/1.2.3 terraform-plugin-framework",
		},
		{
			name:             "empty operator suffix is still used",
			frameworkVersion: "1.19.0",
			terraformVersion: "1.11.0",
			suffix:           optionalString{value: "", set: true},
			want:             "terraform-provider-cloudfucker/1.2.3 terraform-plugin-framework/1.19.0 ",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := buildUserAgent("1.2.3", tc.frameworkVersion, tc.terraformVersion, tc.suffix)
			if got != tc.want {
				t.Fatalf("user agent = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSensitiveRegexValidatorDoesNotLeakValue(t *testing.T) {
	schema := providerSchema(t, New("dev")())
	tokenAttribute := schema.Attributes[apiTokenSchemaKey].(providerschema.StringAttribute)

	secret := "short-secret-value"

	var resp validator.StringResponse
	tokenAttribute.Validators[0].ValidateString(context.Background(), validator.StringRequest{
		Path:        path.Root(apiTokenSchemaKey),
		ConfigValue: types.StringValue(secret),
	}, &resp)

	if !resp.Diagnostics.HasError() {
		t.Fatal("expected a validation error for the short API token")
	}

	for _, diagnostic := range resp.Diagnostics.Errors() {
		if strings.Contains(diagnostic.Summary(), secret) || strings.Contains(diagnostic.Detail(), secret) {
			t.Fatalf("validation diagnostic leaked the sensitive value: %v", diagnostic)
		}
	}

	var validResp validator.StringResponse
	tokenAttribute.Validators[0].ValidateString(context.Background(), validator.StringRequest{
		Path:        path.Root(apiTokenSchemaKey),
		ConfigValue: types.StringValue(strings.Repeat("a", 40)),
	}, &validResp)

	if validResp.Diagnostics.HasError() {
		t.Fatalf("valid token was rejected: %v", validResp.Diagnostics.Errors())
	}

	for _, value := range []types.String{types.StringNull(), types.StringUnknown()} {
		var skipResp validator.StringResponse
		tokenAttribute.Validators[0].ValidateString(context.Background(), validator.StringRequest{
			Path:        path.Root(apiTokenSchemaKey),
			ConfigValue: value,
		}, &skipResp)

		if skipResp.Diagnostics.HasError() {
			t.Fatalf("null/unknown value was rejected: %v", skipResp.Diagnostics.Errors())
		}
	}
}

func TestAPIKeyFormatValidation(t *testing.T) {
	schema := providerSchema(t, New("dev")())
	keyAttribute := schema.Attributes[apiKeySchemaKey].(providerschema.StringAttribute)

	for _, value := range []string{strings.Repeat("a", 36), strings.Repeat("a", 61), "invalid key!"} {
		var resp validator.StringResponse
		keyAttribute.Validators[0].ValidateString(context.Background(), validator.StringRequest{
			Path:        path.Root(apiKeySchemaKey),
			ConfigValue: types.StringValue(value),
		}, &resp)

		if !resp.Diagnostics.HasError() {
			t.Fatalf("API key length %d was accepted, want rejection", len(value))
		}
	}
}

func TestProviderConfigureDoesNotMakeNetworkRequests(t *testing.T) {
	clearProviderEnv(t)

	var requests atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	p := New("dev")()

	var resp provider.ConfigureResponse
	p.Configure(context.Background(), providerConfigureRequest(t, p, map[string]string{
		apiTokenSchemaKey: "token-value",
		baseURLSchemaKey:  server.URL,
	}, "1.11.0"), &resp)

	if resp.Diagnostics.HasError() {
		t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics.Errors())
	}

	if requests.Load() != 0 {
		t.Fatalf("Configure made %d network requests, want 0", requests.Load())
	}
}

func TestProviderInstancesHaveIsolatedRuntimes(t *testing.T) {
	clearProviderEnv(t)

	var firstRequests, secondRequests atomic.Int32

	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		firstRequests.Add(1)
		_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"zone-read","name":"Zone Read","scopes":["com.cloudflare.api.account.zone"]}]}`))
	}))
	defer first.Close()

	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		secondRequests.Add(1)
		_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"zone-read","name":"Zone Read","scopes":["com.cloudflare.api.account.zone"]}]}`))
	}))
	defer second.Close()

	firstProvider := New("dev")()
	secondProvider := New("dev")()

	var firstResp, secondResp provider.ConfigureResponse
	firstProvider.Configure(context.Background(), providerConfigureRequest(t, firstProvider, map[string]string{
		apiTokenSchemaKey: "first-token",
		baseURLSchemaKey:  first.URL,
	}, "1.11.0"), &firstResp)
	secondProvider.Configure(context.Background(), providerConfigureRequest(t, secondProvider, map[string]string{
		apiTokenSchemaKey: "second-token",
		baseURLSchemaKey:  second.URL,
	}, "1.11.0"), &secondResp)

	if firstResp.Diagnostics.HasError() || secondResp.Diagnostics.HasError() {
		t.Fatalf("unexpected diagnostics: %v %v", firstResp.Diagnostics.Errors(), secondResp.Diagnostics.Errors())
	}

	if firstResp.ResourceData == secondResp.ResourceData {
		t.Fatal("provider instances share a runtime")
	}

	for _, p := range []provider.Provider{firstProvider, secondProvider} {
		f := p.(provider.ProviderWithFunctions).Functions(context.Background())[0]()
		resp := runPermissionFunction(t, f, types.StringValue(zoneScope), permissionStringList("Zone Read"))
		if resp.Error != nil {
			t.Fatalf("function error: %s", resp.Error.Text)
		}
	}

	if firstRequests.Load() != 1 || secondRequests.Load() != 1 {
		t.Fatalf("requests = %d / %d, want 1 / 1", firstRequests.Load(), secondRequests.Load())
	}
}

func TestProviderStateLazilyInitializesFromEnvironment(t *testing.T) {
	clearProviderEnv(t)
	t.Setenv(apiTokenEnvVarKey, "lazy-token")
	t.Setenv(baseURLEnvVarKey, "https://lazy.example.invalid/")

	state := newProviderState("dev", "1.19.0")

	runtime, err := state.getRuntime(context.Background())
	if err != nil {
		t.Fatalf("lazy runtime: %v", err)
	}

	if got := runtime.client.credentials.apiToken.value; got != "lazy-token" {
		t.Fatalf("lazy api_token = %q", got)
	}

	runtimeAgain, err := state.getRuntime(context.Background())
	if err != nil {
		t.Fatalf("second lazy runtime: %v", err)
	}

	if runtime != runtimeAgain {
		t.Fatal("lazy initialization created more than one runtime")
	}
}

func TestConfigureFailureInvalidatesPreviousRuntimeAndPreventsEnvFallback(t *testing.T) {
	clearProviderEnv(t)

	p := New("dev")()

	var first provider.ConfigureResponse
	p.Configure(context.Background(), providerConfigureRequest(t, p, map[string]string{
		apiTokenSchemaKey: "first-token",
		baseURLSchemaKey:  "https://first.example.invalid/",
	}, "1.11.0"), &first)

	if first.Diagnostics.HasError() {
		t.Fatalf("first configure diagnostics: %v", first.Diagnostics.Errors())
	}

	var failed provider.ConfigureResponse
	p.Configure(context.Background(), providerConfigureRequest(t, p, map[string]string{
		baseURLSchemaKey: "http://remote.example.com/",
	}, "1.11.0"), &failed)

	if !failed.Diagnostics.HasError() {
		t.Fatal("expected the second configure to fail")
	}

	t.Setenv(apiTokenEnvVarKey, "environment-token-after-failure")
	t.Setenv(baseURLEnvVarKey, "https://environment.example.invalid/")

	_, err := p.(*cloudfuckerProvider).state.getRuntime(context.Background())
	if !errors.Is(err, errProviderConfigurationFailed) {
		t.Fatalf("getRuntime error = %v, want configuration failure", err)
	}
}

func TestConfigureConfigReadFailureInvalidatesRuntime(t *testing.T) {
	clearProviderEnv(t)

	p := New("dev")()

	var first provider.ConfigureResponse
	p.Configure(context.Background(), providerConfigureRequest(t, p, map[string]string{
		apiTokenSchemaKey: "first-token",
	}, "1.11.0"), &first)

	if first.Diagnostics.HasError() {
		t.Fatalf("first configure diagnostics: %v", first.Diagnostics.Errors())
	}

	schema := providerSchema(t, p)
	badRequest := provider.ConfigureRequest{
		Config: tfsdk.Config{
			Raw:    tftypes.NewValue(tftypes.String, "not an object"),
			Schema: schema,
		},
		TerraformVersion: "1.11.0",
	}

	var failed provider.ConfigureResponse
	p.Configure(context.Background(), badRequest, &failed)

	if !failed.Diagnostics.HasError() {
		t.Fatal("expected the malformed configuration read to fail")
	}

	t.Setenv(apiTokenEnvVarKey, "environment-token-after-failure")

	_, err := p.(*cloudfuckerProvider).state.getRuntime(context.Background())
	if !errors.Is(err, errProviderConfigurationFailed) {
		t.Fatalf("getRuntime error = %v, want configuration failure", err)
	}
}

func providerSchema(t *testing.T, p provider.Provider) providerschema.Schema {
	t.Helper()

	var resp provider.SchemaResponse
	p.Schema(context.Background(), provider.SchemaRequest{}, &resp)

	if resp.Diagnostics.HasError() {
		t.Fatalf("unexpected schema diagnostics: %v", resp.Diagnostics.Errors())
	}

	return resp.Schema
}

func providerConfigureRequest(
	t *testing.T,
	p provider.Provider,
	values map[string]string,
	terraformVersion string,
) provider.ConfigureRequest {
	t.Helper()

	schema := providerSchema(t, p)

	attributeTypes := make(map[string]tftypes.Type, len(schema.Attributes))
	attributeValues := make(map[string]tftypes.Value, len(schema.Attributes))

	for name := range schema.Attributes {
		attributeTypes[name] = tftypes.String

		if value, ok := values[name]; ok {
			attributeValues[name] = tftypes.NewValue(tftypes.String, value)
		} else {
			attributeValues[name] = tftypes.NewValue(tftypes.String, nil)
		}
	}

	return provider.ConfigureRequest{
		Config: tfsdk.Config{
			Raw:    tftypes.NewValue(tftypes.Object{AttributeTypes: attributeTypes}, attributeValues),
			Schema: schema,
		},
		TerraformVersion: terraformVersion,
	}
}

func clearProviderEnv(t *testing.T) {
	t.Helper()

	for _, key := range []string{
		apiTokenEnvVarKey,
		apiKeyEnvVarKey,
		emailEnvVarKey,
		apiUserServiceKeyEnvVarKey,
		baseURLEnvVarKey,
		userAgentSuffixEnvVarKey,
	} {
		oldValue, hadValue := os.LookupEnv(key)
		_ = os.Unsetenv(key)

		t.Cleanup(func() {
			if hadValue {
				_ = os.Setenv(key, oldValue)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
}

func assertOptionalString(t *testing.T, name string, got optionalString, want string) {
	t.Helper()

	if !got.set {
		t.Fatalf("%s is not set, want %q", name, want)
	}

	if got.value != want {
		t.Fatalf("%s = %q, want %q", name, got.value, want)
	}
}
