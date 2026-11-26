// Package provider implements the cloudfucker OpenTofu provider.
//
// The provider exposes Cloudflare API token construction helpers as provider
// functions and read-only public IP range data sources. It registers no managed
// resources and performs no network I/O during configuration.
package provider

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	providerschema "github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	apiTokenSchemaKey          = "api_token"
	apiTokenEnvVarKey          = "CLOUDFLARE_API_TOKEN"
	apiKeySchemaKey            = "api_key"
	apiKeyEnvVarKey            = "CLOUDFLARE_API_KEY"
	emailSchemaKey             = "email"
	emailEnvVarKey             = "CLOUDFLARE_EMAIL"
	apiUserServiceKeySchemaKey = "api_user_service_key"
	apiUserServiceKeyEnvVarKey = "CLOUDFLARE_API_USER_SERVICE_KEY"
	baseURLSchemaKey           = "base_url"
	baseURLEnvVarKey           = "CLOUDFLARE_BASE_URL"
	userAgentSuffixSchemaKey   = "user_agent_operator_suffix"
	userAgentSuffixEnvVarKey   = "CLOUDFLARE_USER_AGENT_OPERATOR_SUFFIX"
	frameworkModulePath        = "github.com/hashicorp/terraform-plugin-framework"
	apiTokenPattern            = `^[0-9A-Za-z\-_]{40,80}$`
	apiKeyPattern              = `^[0-9A-Za-z\-_]{37,60}$`
	apiTokenPatternDescription = "API tokens must only contain characters a-z, A-Z, 0-9, hyphens and underscores"
	apiKeyPatternDescription   = "API key must only contain characters 0-9, a-z, A-Z, hyphens and underscores"
)

// New returns a provider factory for providerserver.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &cloudfuckerProvider{
			version: version,
			state:   newProviderState(version, findFrameworkVersion()),
		}
	}
}

type cloudfuckerProvider struct {
	version string
	state   *providerState
}

var (
	_ provider.Provider              = (*cloudfuckerProvider)(nil)
	_ provider.ProviderWithFunctions = (*cloudfuckerProvider)(nil)
)

func (p *cloudfuckerProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "cloudfucker"
	resp.Version = p.version
}

func (p *cloudfuckerProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = providerschema.Schema{
		MarkdownDescription: "The cloudfucker provider exposes provider functions that help construct Cloudflare API " +
			"token policies and query Cloudflare public metadata, plus read-only data sources for the public " +
			"Cloudflare IPv4 and IPv6 CIDR ranges.",
		Attributes: map[string]providerschema.Attribute{
			emailSchemaKey: providerschema.StringAttribute{
				Optional: true,
				MarkdownDescription: fmt.Sprintf(
					"A registered Cloudflare email address. Alternatively, can be configured using the `%s` "+
						"environment variable. Required when using `api_key`.",
					emailEnvVarKey,
				),
			},
			apiKeySchemaKey: providerschema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				MarkdownDescription: fmt.Sprintf(
					"The API key for operations. Alternatively, can be configured using the `%s` environment "+
						"variable. API keys are considered legacy by Cloudflare; API tokens should be used instead.",
					apiKeyEnvVarKey,
				),
				Validators: []validator.String{
					newSensitiveRegexMatchesValidator(
						regexp.MustCompile(apiKeyPattern),
						apiKeyPatternDescription,
					),
					stringvalidator.AlsoRequires(path.MatchRoot(emailSchemaKey)),
				},
			},
			apiTokenSchemaKey: providerschema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				MarkdownDescription: fmt.Sprintf(
					"The API Token for operations. Alternatively, can be configured using the `%s` environment "+
						"variable.",
					apiTokenEnvVarKey,
				),
				Validators: []validator.String{
					newSensitiveRegexMatchesValidator(
						regexp.MustCompile(apiTokenPattern),
						apiTokenPatternDescription,
					),
				},
			},
			apiUserServiceKeySchemaKey: providerschema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				MarkdownDescription: fmt.Sprintf(
					"A special Cloudflare API key good for a restricted set of endpoints. Alternatively, can be "+
						"configured using the `%s` environment variable.",
					apiUserServiceKeyEnvVarKey,
				),
			},
			baseURLSchemaKey: providerschema.StringAttribute{
				Optional: true,
				MarkdownDescription: fmt.Sprintf(
					"Value to override the default HTTP client base URL. Alternatively, can be configured using the "+
						"`%s` environment variable.",
					baseURLEnvVarKey,
				),
			},
			userAgentSuffixSchemaKey: providerschema.StringAttribute{
				Optional: true,
				MarkdownDescription: fmt.Sprintf(
					"A value to append to the HTTP User Agent for all API calls instead of the OpenTofu version. "+
						"Alternatively, can be configured using the `%s` environment variable.",
					userAgentSuffixEnvVarKey,
				),
			},
		},
	}
}

// Configure resolves provider settings and installs a per-instance runtime. It
// performs no network I/O.
func (p *cloudfuckerProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	// Any Configure attempt invalidates the previous runtime immediately. A
	// failed attempt must not leave old credentials usable or fall back to the
	// environment later.
	p.state.beginConfigure()

	var data cloudfuckerProviderModel

	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	config := resolveProviderConfig(data, req.TerraformVersion, os.LookupEnv)

	rt, err := newProviderRuntime(config, p.version, p.state.frameworkVersion)
	if err != nil {
		resp.Diagnostics.AddError(
			"Unable to Configure Cloudflare API Client",
			"The configured Cloudflare API base URL is not a valid absolute URL.",
		)

		return
	}

	p.state.setRuntime(rt)

	// Resources and data sources added later use the same per-instance runtime.
	resp.DataSourceData = rt
	resp.ResourceData = rt
	resp.EphemeralResourceData = rt
	resp.ActionData = rt
}

func (p *cloudfuckerProvider) Resources(_ context.Context) []func() resource.Resource {
	return nil
}

func (p *cloudfuckerProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewIPv4CIDRsDataSource,
		NewIPv6CIDRsDataSource,
	}
}

func (p *cloudfuckerProvider) Functions(_ context.Context) []func() function.Function {
	return []func() function.Function{
		func() function.Function { return NewPermissionGroupsFunction(p.state) },
		func() function.Function { return NewAccountPermissionGroupsFunction(p.state) },
		func() function.Function { return NewResourcesFunction() },
		func() function.Function { return NewResourcesWithValuesFunction() },
		func() function.Function { return NewIPv4CIDRsFunction(p.state) },
		func() function.Function { return NewIPv6CIDRsFunction(p.state) },
	}
}

type cloudfuckerProviderModel struct {
	APIKey                  types.String `tfsdk:"api_key"`
	APIUserServiceKey       types.String `tfsdk:"api_user_service_key"`
	Email                   types.String `tfsdk:"email"`
	APIToken                types.String `tfsdk:"api_token"`
	UserAgentOperatorSuffix types.String `tfsdk:"user_agent_operator_suffix"`
	BaseURL                 types.String `tfsdk:"base_url"`
}

// optionalString preserves whether a value was explicitly configured, so an
// explicitly empty value still overrides an environment variable exactly like
// the official provider's per-field precedence.
type optionalString struct {
	value string
	set   bool
}

type providerConfig struct {
	apiToken          optionalString
	apiKey            optionalString
	email             optionalString
	apiUserServiceKey optionalString
	baseURL           optionalString
	userAgentSuffix   optionalString
	terraformVersion  string
}

func resolveProviderConfig(
	data cloudfuckerProviderModel,
	terraformVersion string,
	lookupEnv func(string) (string, bool),
) providerConfig {
	return providerConfig{
		apiToken:          resolveOptional(data.APIToken, apiTokenEnvVarKey, lookupEnv),
		apiKey:            resolveOptional(data.APIKey, apiKeyEnvVarKey, lookupEnv),
		email:             resolveOptional(data.Email, emailEnvVarKey, lookupEnv),
		apiUserServiceKey: resolveOptional(data.APIUserServiceKey, apiUserServiceKeyEnvVarKey, lookupEnv),
		baseURL:           resolveOptional(data.BaseURL, baseURLEnvVarKey, lookupEnv),
		userAgentSuffix:   resolveOptional(data.UserAgentOperatorSuffix, userAgentSuffixEnvVarKey, lookupEnv),
		terraformVersion:  terraformVersion,
	}
}

func resolveOptional(
	configValue types.String,
	envVar string,
	lookupEnv func(string) (string, bool),
) optionalString {
	if !configValue.IsNull() && !configValue.IsUnknown() {
		return optionalString{value: configValue.ValueString(), set: true}
	}

	if value, ok := lookupEnv(envVar); ok {
		return optionalString{value: value, set: true}
	}

	return optionalString{}
}

func envOnlyProviderConfig(lookupEnv func(string) (string, bool)) providerConfig {
	config := providerConfig{}

	for _, field := range []struct {
		target *optionalString
		name   string
	}{
		{&config.apiToken, apiTokenEnvVarKey},
		{&config.apiKey, apiKeyEnvVarKey},
		{&config.email, emailEnvVarKey},
		{&config.apiUserServiceKey, apiUserServiceKeyEnvVarKey},
		{&config.baseURL, baseURLEnvVarKey},
		{&config.userAgentSuffix, userAgentSuffixEnvVarKey},
	} {
		if value, ok := lookupEnv(field.name); ok {
			*field.target = optionalString{value: value, set: true}
		}
	}

	return config
}

// providerState owns the runtime shared by all functions of one provider
// instance. It is lazily initialized from environment variables when a
// function runs before Configure.
type providerState struct {
	version          string
	frameworkVersion string

	mu         sync.Mutex
	runtime    *providerRuntime
	configured bool
}

var errProviderConfigurationFailed = errors.New(
	"provider configuration failed; check the provider diagnostics",
)

func newProviderState(version, frameworkVersion string) *providerState {
	return &providerState{version: version, frameworkVersion: frameworkVersion}
}

// beginConfigure marks the instance as configured for the current attempt and
// discards any runtime from an earlier configuration. If the attempt fails,
// configured stays true with a nil runtime so getRuntime will not fall back to
// environment-based lazy initialization.
func (s *providerState) beginConfigure() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.configured = true
	s.runtime = nil
}

func (s *providerState) setRuntime(rt *providerRuntime) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.configured = true
	s.runtime = rt
}

func (s *providerState) getRuntime(_ context.Context) (*providerRuntime, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.runtime != nil {
		return s.runtime, nil
	}

	if s.configured {
		return nil, errProviderConfigurationFailed
	}

	rt, err := newProviderRuntime(envOnlyProviderConfig(os.LookupEnv), s.version, s.frameworkVersion)
	if err != nil {
		return nil, err
	}

	s.runtime = rt

	return rt, nil
}

func findFrameworkVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}

	for _, dependency := range info.Deps {
		if dependency.Path != frameworkModulePath {
			continue
		}

		return strings.TrimPrefix(dependency.Version, "v")
	}

	return ""
}

// Sensitive diagnostics must never echo the configured value.
type sensitiveRegexMatchesValidator struct {
	pattern *regexp.Regexp
	message string
}

func newSensitiveRegexMatchesValidator(pattern *regexp.Regexp, message string) validator.String {
	return sensitiveRegexMatchesValidator{pattern: pattern, message: message}
}

func (v sensitiveRegexMatchesValidator) Description(context.Context) string {
	return v.message
}

func (v sensitiveRegexMatchesValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v sensitiveRegexMatchesValidator) ValidateString(
	_ context.Context,
	req validator.StringRequest,
	resp *validator.StringResponse,
) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}

	if !v.pattern.MatchString(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(
			req.Path,
			"Invalid Attribute Value",
			fmt.Sprintf("Attribute %s %s", req.Path, v.message),
		)
	}
}
