// Package provider implements the cloudfucker OpenTofu provider.
//
// The provider exposes exactly one provider function,
// provider::cloudfucker::add(a, b). It registers no resources, data sources or
// ephemeral resources, has no HCL configuration, and reads no environment
// variables or network endpoints.
package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	providerschema "github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

// New returns a provider factory for providerserver.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &cloudfuckerProvider{version: version}
	}
}

type cloudfuckerProvider struct {
	version string
}

var (
	_ provider.Provider              = (*cloudfuckerProvider)(nil)
	_ provider.ProviderWithFunctions = (*cloudfuckerProvider)(nil)
)

func (p *cloudfuckerProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "cloudfucker"
	resp.Version = p.version
}

// Schema has no attributes on purpose: the provider takes no HCL
// configuration and no environment variables.
func (p *cloudfuckerProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = providerschema.Schema{
		MarkdownDescription: "The cloudfucker provider exposes the `provider::cloudfucker::add` function, " +
			"which returns the sum of two numbers. The provider has no HCL arguments, resources, " +
			"data sources or ephemeral resources; it performs no network I/O.",
		Attributes: map[string]providerschema.Attribute{},
	}
}

// Configure is a no-op: there is nothing to configure.
func (p *cloudfuckerProvider) Configure(_ context.Context, _ provider.ConfigureRequest, _ *provider.ConfigureResponse) {
}

func (p *cloudfuckerProvider) Resources(_ context.Context) []func() resource.Resource {
	return nil
}

func (p *cloudfuckerProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return nil
}

func (p *cloudfuckerProvider) Functions(_ context.Context) []func() function.Function {
	return []func() function.Function{
		NewAddFunction,
	}
}
