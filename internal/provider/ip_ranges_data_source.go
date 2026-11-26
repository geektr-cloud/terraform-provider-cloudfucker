package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	datasourceschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	ipv4CIDRsDataSourceTypeName = "cloudfucker_ipv4_cidrs"
	ipv6CIDRsDataSourceTypeName = "cloudfucker_ipv6_cidrs"
)

// NewIPv4CIDRsDataSource returns the cloudfucker_ipv4_cidrs data source.
func NewIPv4CIDRsDataSource() datasource.DataSource {
	return &cidrsDataSource{family: ipFamilyIPv4}
}

// NewIPv6CIDRsDataSource returns the cloudfucker_ipv6_cidrs data source.
func NewIPv6CIDRsDataSource() datasource.DataSource {
	return &cidrsDataSource{family: ipFamilyIPv6}
}

type cidrsDataSource struct {
	family  ipFamily
	runtime *providerRuntime
}

var (
	_ datasource.DataSource              = (*cidrsDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*cidrsDataSource)(nil)
)

func (d *cidrsDataSource) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	if d.family == ipFamilyIPv6 {
		resp.TypeName = ipv6CIDRsDataSourceTypeName

		return
	}

	resp.TypeName = ipv4CIDRsDataSourceTypeName
}

func (d *cidrsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	description := d.family.description()

	resp.Schema = datasourceschema.Schema{
		MarkdownDescription: "Reads the current public Cloudflare " + description + " CIDR ranges from `" +
			d.family.endpoint() + "`. The request uses no Cloudflare API credentials and is not affected by the " +
			"provider `base_url` setting.",
		Attributes: map[string]datasourceschema.Attribute{
			"cidrs": datasourceschema.ListAttribute{
				ElementType: types.StringType,
				Computed:    true,
				MarkdownDescription: "Cloudflare public " + description + " CIDR prefixes in server order, " +
					"as originally published.",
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
			"The "+d.typeName()+" data source received provider data of an unexpected type. "+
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
			"The "+d.typeName()+" data source has no provider runtime. Configure the provider before reading "+
				"this data source.",
		)

		return
	}

	prefixes, err := d.runtime.publicCIDRs(ctx, d.family)
	if err != nil {
		resp.Diagnostics.AddError(
			"Unable to Read Cloudflare Public "+d.family.description()+" CIDR List",
			"The provider failed to read the public "+d.family.description()+" CIDR list: "+err.Error(),
		)

		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, cidrsDataSourceModel{
		CIDRs: newCIDRList(prefixes),
	})...)
}

func (d *cidrsDataSource) typeName() string {
	if d.family == ipFamilyIPv6 {
		return ipv6CIDRsDataSourceTypeName
	}

	return ipv4CIDRsDataSourceTypeName
}

type cidrsDataSourceModel struct {
	CIDRs types.List `tfsdk:"cidrs"`
}
