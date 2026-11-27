package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	datasourceschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const cidrsDataSourceTypeName = "cloudfucker_cidrs"

// NewCIDRsDataSource returns the cloudfucker_cidrs data source.
func NewCIDRsDataSource() datasource.DataSource {
	return &cidrsDataSource{}
}

type cidrsDataSource struct {
	runtime *providerRuntime
}

var (
	_ datasource.DataSource              = (*cidrsDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*cidrsDataSource)(nil)
)

func (d *cidrsDataSource) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = cidrsDataSourceTypeName
}

func (d *cidrsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = datasourceschema.Schema{
		MarkdownDescription: "Reads the current public Cloudflare IPv4 and IPv6 CIDR ranges from " +
			"`https://www.cloudflare.com/ips-v4` and `https://www.cloudflare.com/ips-v6`.",
		Attributes: map[string]datasourceschema.Attribute{
			"ipv4": datasourceschema.ListAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "Cloudflare public IPv4 CIDR prefixes in server order, as originally published.",
			},
			"ipv6": datasourceschema.ListAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "Cloudflare public IPv6 CIDR prefixes in server order, as originally published.",
			},
		},
	}
}

func (d *cidrsDataSource) Configure(
	_ context.Context,
	req datasource.ConfigureRequest,
	resp *datasource.ConfigureResponse,
) {
	if req.ProviderData == nil {
		// Provider data is nil during validate and other schema-only
		// operations. That is normal; Read keeps its own nil guard.
		return
	}

	runtime, ok := req.ProviderData.(*providerRuntime)
	if !ok || runtime == nil {
		resp.Diagnostics.AddError(
			"Unexpected Provider Data Type",
			"The "+cidrsDataSourceTypeName+" data source received provider data of an unexpected type. "+
				"This is always a provider bug; please report it to the provider developer.",
		)

		return
	}

	d.runtime = runtime
}

func (d *cidrsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if d.runtime == nil {
		resp.Diagnostics.AddError(
			"Data Source Not Configured",
			"The "+cidrsDataSourceTypeName+" data source has no provider runtime. Configure the provider "+
				"before reading this data source.",
		)

		return
	}

	ipv4, err := d.runtime.publicCIDRs(ctx, ipFamilyIPv4)
	if err != nil {
		resp.Diagnostics.AddError(
			"Unable to Read Cloudflare Public IPv4 CIDR List",
			"The provider failed to read the public IPv4 CIDR list: "+err.Error(),
		)

		return
	}

	ipv6, err := d.runtime.publicCIDRs(ctx, ipFamilyIPv6)
	if err != nil {
		resp.Diagnostics.AddError(
			"Unable to Read Cloudflare Public IPv6 CIDR List",
			"The provider failed to read the public IPv6 CIDR list: "+err.Error(),
		)

		return
	}

	// Write both address families only after every fetch succeeded, so a
	// failure never leaves partial state.
	resp.Diagnostics.Append(resp.State.Set(ctx, cidrsDataSourceModel{
		IPv4: newCIDRList(ipv4),
		IPv6: newCIDRList(ipv6),
	})...)
}

type cidrsDataSourceModel struct {
	IPv4 types.List `tfsdk:"ipv4"`
	IPv6 types.List `tfsdk:"ipv6"`
}
