package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	ipv4CIDRsFunctionName = "ipv4_cidrs"
	ipv6CIDRsFunctionName = "ipv6_cidrs"
)

// NewIPv4CIDRsFunction returns provider::cloudfucker::ipv4_cidrs.
func NewIPv4CIDRsFunction(state *providerState) function.Function {
	return &cidrsFunction{state: state, family: ipFamilyIPv4}
}

// NewIPv6CIDRsFunction returns provider::cloudfucker::ipv6_cidrs.
func NewIPv6CIDRsFunction(state *providerState) function.Function {
	return &cidrsFunction{state: state, family: ipFamilyIPv6}
}

type cidrsFunction struct {
	state  *providerState
	family ipFamily
}

var _ function.Function = (*cidrsFunction)(nil)

func (f *cidrsFunction) Metadata(_ context.Context, _ function.MetadataRequest, resp *function.MetadataResponse) {
	if f.family == ipFamilyIPv6 {
		resp.Name = ipv6CIDRsFunctionName

		return
	}

	resp.Name = ipv4CIDRsFunctionName
}

func (f *cidrsFunction) Definition(_ context.Context, _ function.DefinitionRequest, resp *function.DefinitionResponse) {
	description := f.family.description()
	endpoint := f.family.endpoint()

	resp.Definition = function.Definition{
		Summary:     "Return the current Cloudflare public " + description + " CIDR ranges.",
		Description: "Reads the public Cloudflare " + description + " CIDR list and returns every prefix in server order.",
		MarkdownDescription: "Reads `" + endpoint + "` and returns the published Cloudflare " + description +
			" CIDR ranges as a `list(string)` in server order. The request uses no Cloudflare API credentials " +
			"and is not affected by the provider `base_url` setting.\n\n" +
			"Blank lines are ignored. Every non-blank line must be a valid " + description + " CIDR prefix; " +
			"an empty response, a malformed prefix or a prefix from the other address family is an error.",
		Parameters: []function.Parameter{},
		Return: function.ListReturn{
			ElementType: types.StringType,
		},
	}
}

func (f *cidrsFunction) Run(ctx context.Context, _ function.RunRequest, resp *function.RunResponse) {
	runtime, err := f.state.getRuntime(ctx)
	if err != nil {
		resp.Error = function.NewFuncError(
			"Unable to initialize the Cloudflare provider runtime: " + err.Error(),
		)

		return
	}

	prefixes, err := runtime.publicCIDRs(ctx, f.family)
	if err != nil {
		resp.Error = function.NewFuncError(
			"Unable to read the Cloudflare public " + f.family.description() + " CIDR list: " + err.Error(),
		)

		return
	}

	resp.Error = resp.Result.Set(ctx, newCIDRList(prefixes))
}

func newCIDRList(prefixes []string) types.List {
	elements := make([]attr.Value, len(prefixes))
	for index, prefix := range prefixes {
		elements[index] = types.StringValue(prefix)
	}

	return types.ListValueMust(types.StringType, elements)
}
