package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/provider"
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
	p := New("dev")()

	var resp provider.SchemaResponse
	p.Schema(context.Background(), provider.SchemaRequest{}, &resp)

	if resp.Diagnostics.HasError() {
		t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics.Errors())
	}

	if len(resp.Schema.Attributes) != 0 {
		t.Fatalf("provider schema has attributes %v, want none", resp.Schema.Attributes)
	}

	if len(resp.Schema.Blocks) != 0 {
		t.Fatalf("provider schema has blocks %v, want none", resp.Schema.Blocks)
	}
}

func TestProviderRegistersOnlyAddFunction(t *testing.T) {
	p := New("dev")()

	if resources := p.Resources(context.Background()); len(resources) != 0 {
		t.Fatalf("managed resources = %d, want 0", len(resources))
	}

	if dataSources := p.DataSources(context.Background()); len(dataSources) != 0 {
		t.Fatalf("data sources = %d, want 0", len(dataSources))
	}

	if _, ok := p.(provider.ProviderWithEphemeralResources); ok {
		t.Fatal("provider implements ephemeral resources, want none")
	}

	functions := p.(provider.ProviderWithFunctions).Functions(context.Background())
	if len(functions) != 1 {
		t.Fatalf("functions = %d, want exactly 1", len(functions))
	}

	f := functions[0]()
	if _, ok := f.(*addFunction); !ok {
		t.Fatalf("function type = %T, want *addFunction", f)
	}

	var metadata function.MetadataResponse
	f.Metadata(context.Background(), function.MetadataRequest{}, &metadata)

	if metadata.Name != "add" {
		t.Fatalf("function name = %q, want add", metadata.Name)
	}
}

func TestProviderConfigureIsNoOp(t *testing.T) {
	p := New("dev")()

	var resp provider.ConfigureResponse
	p.Configure(context.Background(), provider.ConfigureRequest{}, &resp)

	if resp.Diagnostics.HasError() {
		t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics.Errors())
	}

	if resp.ResourceData != nil || resp.DataSourceData != nil || resp.EphemeralResourceData != nil {
		t.Fatalf(
			"Configure set provider data (resource=%v data source=%v ephemeral=%v), want none",
			resp.ResourceData, resp.DataSourceData, resp.EphemeralResourceData,
		)
	}
}
