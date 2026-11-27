// Package provider implements the cloudfucker OpenTofu provider.
//
// The provider exposes Cloudflare API token construction helpers as provider
// functions and one read-only data source for the public Cloudflare IP ranges.
// It registers no managed resources, has no provider configuration and
// performs no network I/O during configuration.
package provider

import (
	"context"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	providerschema "github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

// New returns a provider factory for providerserver.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &cloudfuckerProvider{
			version: version,
			state:   newProviderState(),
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
		MarkdownDescription: "The cloudfucker provider exposes provider functions that help construct " +
			"Cloudflare API token policies and query Cloudflare public metadata, plus a read-only data " +
			"source for the public Cloudflare IPv4 and IPv6 CIDR ranges.",
	}
}

// Configure installs a per-instance public CIDR runtime. It reads no
// configuration and performs no network I/O.
func (p *cloudfuckerProvider) Configure(
	_ context.Context,
	_ provider.ConfigureRequest,
	resp *provider.ConfigureResponse,
) {
	rt := newProviderRuntime()
	p.state.setRuntime(rt)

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
		NewCIDRsDataSource,
	}
}

func (p *cloudfuckerProvider) Functions(_ context.Context) []func() function.Function {
	return []func() function.Function{
		func() function.Function { return NewPermissionGroupsFunction() },
		func() function.Function { return NewResourcesFunction() },
		func() function.Function { return NewResourcesWithValuesFunction() },
		func() function.Function { return NewIPv4CIDRsFunction(p.state) },
		func() function.Function { return NewIPv6CIDRsFunction(p.state) },
	}
}

// providerState owns the public CIDR runtime shared by all functions of one
// provider instance. The runtime is created lazily when a function runs before
// Configure.
type providerState struct {
	mu      sync.Mutex
	runtime *providerRuntime
}

func newProviderState() *providerState {
	return &providerState{}
}

func (s *providerState) setRuntime(rt *providerRuntime) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.runtime = rt
}

func (s *providerState) getRuntime() *providerRuntime {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.runtime == nil {
		s.runtime = newProviderRuntime()
	}

	return s.runtime
}
