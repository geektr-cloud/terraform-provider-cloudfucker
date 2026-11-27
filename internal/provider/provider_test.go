package provider

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	datasourceschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	providerschema "github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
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

func TestProviderSchemaHasNoAttributes(t *testing.T) {
	schema := providerSchema(t, New("dev")())

	if len(schema.Attributes) != 0 {
		t.Fatalf("provider schema attributes = %d, want 0", len(schema.Attributes))
	}

	for _, forbidden := range []string{"api_token", "api_key", "base_url", "CLOUDFLARE_"} {
		if strings.Contains(schema.MarkdownDescription, forbidden) {
			t.Fatalf("provider schema description still mentions %q: %q", forbidden, schema.MarkdownDescription)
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
		permissionGroupsFunctionName:    false,
		resourcesFunctionName:           false,
		resourcesWithValuesFunctionName: false,
		ipv4CIDRsFunctionName:           false,
		ipv6CIDRsFunctionName:           false,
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
	if len(dataSources) != 1 {
		t.Fatalf("data sources = %d, want 1", len(dataSources))
	}

	ds := dataSources[0]()

	var metadata datasource.MetadataResponse
	ds.Metadata(context.Background(), datasource.MetadataRequest{}, &metadata)

	if metadata.TypeName != cidrsDataSourceTypeName {
		t.Fatalf("data source type name = %q, want %q", metadata.TypeName, cidrsDataSourceTypeName)
	}

	if _, ok := ds.(datasource.DataSourceWithConfigure); !ok {
		t.Fatal("data source does not implement DataSourceWithConfigure")
	}

	var schemaResponse datasource.SchemaResponse
	ds.Schema(context.Background(), datasource.SchemaRequest{}, &schemaResponse)

	if schemaResponse.Diagnostics.HasError() {
		t.Fatalf("data source schema diagnostics: %v", schemaResponse.Diagnostics.Errors())
	}

	for _, name := range []string{"ipv4", "ipv6"} {
		attribute, ok := schemaResponse.Schema.Attributes[name].(datasourceschema.ListAttribute)
		if !ok {
			t.Fatalf("data source %q attribute = %T, want ListAttribute", name, schemaResponse.Schema.Attributes[name])
		}

		if !attribute.Computed || attribute.Optional || attribute.Required {
			t.Fatalf("data source %q attribute must be computed-only", name)
		}

		if attribute.ElementType != types.StringType {
			t.Fatalf("data source %q element type = %v, want string", name, attribute.ElementType)
		}
	}

	if len(schemaResponse.Schema.Attributes) != 2 {
		t.Fatalf("data source attributes = %d, want 2", len(schemaResponse.Schema.Attributes))
	}
}

func TestProviderConfigureInstallsRuntimeWithoutDiagnostics(t *testing.T) {
	p := New("1.2.3")()

	var resp provider.ConfigureResponse
	p.Configure(context.Background(), provider.ConfigureRequest{TerraformVersion: "1.11.0"}, &resp)

	if resp.Diagnostics.HasError() {
		t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics.Errors())
	}

	runtime := p.(*cloudfuckerProvider).state.getRuntime()

	if resp.DataSourceData != runtime || resp.ResourceData != runtime || resp.EphemeralResourceData != runtime {
		t.Fatal("Configure did not expose the runtime as provider data")
	}
}

func TestProviderConfigureReplacesRuntime(t *testing.T) {
	p := New("dev")()

	var first provider.ConfigureResponse
	p.Configure(context.Background(), provider.ConfigureRequest{}, &first)

	var second provider.ConfigureResponse
	p.Configure(context.Background(), provider.ConfigureRequest{}, &second)

	if first.Diagnostics.HasError() || second.Diagnostics.HasError() {
		t.Fatalf("unexpected diagnostics: %v %v", first.Diagnostics.Errors(), second.Diagnostics.Errors())
	}

	if first.DataSourceData == second.DataSourceData {
		t.Fatal("Configure reused the runtime after a new configuration")
	}
}

func TestProviderInstancesHaveIsolatedRuntimes(t *testing.T) {
	first := New("dev")()
	second := New("dev")()

	var firstResp, secondResp provider.ConfigureResponse
	first.Configure(context.Background(), provider.ConfigureRequest{}, &firstResp)
	second.Configure(context.Background(), provider.ConfigureRequest{}, &secondResp)

	if firstResp.Diagnostics.HasError() || secondResp.Diagnostics.HasError() {
		t.Fatalf("unexpected diagnostics: %v %v", firstResp.Diagnostics.Errors(), secondResp.Diagnostics.Errors())
	}

	if firstResp.DataSourceData == secondResp.DataSourceData {
		t.Fatal("provider instances share a runtime")
	}
}

func TestProviderStateLazilyInitializesRuntime(t *testing.T) {
	state := newProviderState()

	runtime := state.getRuntime()
	if runtime == nil {
		t.Fatal("lazy runtime is nil")
	}

	if runtimeAgain := state.getRuntime(); runtimeAgain != runtime {
		t.Fatal("lazy initialization created more than one runtime")
	}
}

func TestProviderConfigureInstallsStateRuntime(t *testing.T) {
	p := New("dev")()
	state := p.(*cloudfuckerProvider).state

	runtime := state.getRuntime()

	var resp provider.ConfigureResponse
	p.Configure(context.Background(), provider.ConfigureRequest{}, &resp)

	if resp.Diagnostics.HasError() {
		t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics.Errors())
	}

	if state.getRuntime() == runtime {
		t.Fatal("Configure did not replace the lazily initialized runtime")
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
