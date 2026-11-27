package provider

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	testZoneScope    = "com.cloudflare.api.account.zone"
	testAccountScope = "com.cloudflare.api.account"
	testR2Scope      = "com.cloudflare.edge.r2.bucket"
)

var (
	testCatalogEntryType = types.ObjectType{
		AttrTypes: map[string]attr.Type{
			"category":      types.StringType,
			"id":            types.StringType,
			"is_selectable": types.BoolType,
			"name":          types.StringType,
			"scopes":        types.ListType{ElemType: types.StringType},
		},
	}

	testCatalogAttrTypes = map[string]attr.Type{
		"max_items": types.Int64Type,
		"name":      types.StringType,
		"result":    types.ListType{ElemType: testCatalogEntryType},
		"scope":     types.StringType,
	}

	testMinimalEntryType = types.ObjectType{
		AttrTypes: map[string]attr.Type{
			"id":     types.StringType,
			"name":   types.StringType,
			"scopes": types.ListType{ElemType: types.StringType},
		},
	}
)

func TestPermissionGroupsFunctionMetadataAndDefinition(t *testing.T) {
	f := NewPermissionGroupsFunction()

	var metadata function.MetadataResponse
	f.Metadata(context.Background(), function.MetadataRequest{}, &metadata)

	if metadata.Name != permissionGroupsFunctionName {
		t.Fatalf("name = %q", metadata.Name)
	}

	var definition function.DefinitionResponse
	f.Definition(context.Background(), function.DefinitionRequest{}, &definition)

	if definition.Diagnostics.HasError() {
		t.Fatalf("unexpected diagnostics: %v", definition.Diagnostics.Errors())
	}

	if len(definition.Definition.Parameters) != 2 {
		t.Fatalf("parameters = %d, want 2", len(definition.Definition.Parameters))
	}

	catalogParameter, ok := definition.Definition.Parameters[0].(function.DynamicParameter)
	if !ok || catalogParameter.Name != "catalog" {
		t.Fatalf("parameter 0 = %#v", definition.Definition.Parameters[0])
	}

	requestsParameter, ok := definition.Definition.Parameters[1].(function.MapParameter)
	if !ok || requestsParameter.Name != "requests" {
		t.Fatalf("parameter 1 = %#v", definition.Definition.Parameters[1])
	}

	if !requestsParameter.ElementType.Equal(permissionGroupNamesType) {
		t.Fatalf("requests element type = %v", requestsParameter.ElementType)
	}

	if catalogParameter.AllowNullValue || requestsParameter.AllowNullValue {
		t.Fatal("parameters must reject null values so OpenTofu reports an invalid function argument")
	}

	if !catalogParameter.AllowUnknownValues || !requestsParameter.AllowUnknownValues {
		t.Fatal("parameters must handle unknown values explicitly")
	}

	listReturn, ok := definition.Definition.Return.(function.ListReturn)
	if !ok {
		t.Fatalf("return type = %T, want ListReturn", definition.Definition.Return)
	}

	if !listReturn.ElementType.Equal(permissionGroupObjectType) {
		t.Fatalf("return element type = %v", listReturn.ElementType)
	}
}

func TestPermissionGroupsFunctionResolvesOfficialCatalogObject(t *testing.T) {
	catalog := officialPermissionCatalog(
		officialPermissionEntry("d1-edit", "D1 Edit", testAccountScope),
		officialPermissionEntry("kv-edit", "Workers KV Storage Edit", testAccountScope),
		officialPermissionEntry("dns-write", "DNS Write", testZoneScope),
	)

	resp := runPermissionGroupsFunction(t, types.DynamicValue(catalog), permissionRequests(map[string]attr.Value{
		testAccountScope: permissionNames("D1 Edit", "Workers KV Storage Edit"),
		testZoneScope:    permissionNames("DNS Write"),
	}))

	ids := permissionResultIDs(t, resp)
	want := []string{"d1-edit", "kv-edit", "dns-write"}

	if len(ids) != len(want) {
		t.Fatalf("ids = %v, want %v", ids, want)
	}

	for index := range want {
		if ids[index] != want[index] {
			t.Fatalf("ids = %v, want %v", ids, want)
		}
	}
}

func TestPermissionGroupsFunctionProcessesScopesSortedAndNamesInOrder(t *testing.T) {
	catalog := officialPermissionCatalog(
		officialPermissionEntry("zone-read", "Zone Read", testZoneScope),
		officialPermissionEntry("dns-write", "DNS Write", testZoneScope),
		officialPermissionEntry("r2-bucket", "R2 Bucket", testR2Scope),
	)

	resp := runPermissionGroupsFunction(t, types.DynamicValue(catalog), permissionRequests(map[string]attr.Value{
		testR2Scope:   permissionNames("R2 Bucket"),
		testZoneScope: permissionNames("DNS Write", "Zone Read"),
	}))

	ids := permissionResultIDs(t, resp)
	want := []string{"dns-write", "zone-read", "r2-bucket"}

	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
}

func TestPermissionGroupsFunctionMatchesScopesByContainment(t *testing.T) {
	catalog := officialPermissionCatalog(
		officialPermissionEntry("dns-write", "DNS Write", testAccountScope, testZoneScope),
	)

	resp := runPermissionGroupsFunction(t, types.DynamicValue(catalog), permissionRequests(map[string]attr.Value{
		testAccountScope: permissionNames("DNS Write"),
		testZoneScope:    permissionNames("DNS Write"),
	}))

	ids := permissionResultIDs(t, resp)
	want := []string{"dns-write", "dns-write"}

	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
}

func TestPermissionGroupsFunctionAllowsSameNameInDifferentScopes(t *testing.T) {
	catalog := officialPermissionCatalog(
		officialPermissionEntry("account-dns-write", "DNS Write", testAccountScope),
		officialPermissionEntry("zone-dns-write", "DNS Write", testZoneScope),
	)

	resp := runPermissionGroupsFunction(t, types.DynamicValue(catalog), permissionRequests(map[string]attr.Value{
		testAccountScope: permissionNames("DNS Write"),
		testZoneScope:    permissionNames("DNS Write"),
	}))

	ids := permissionResultIDs(t, resp)
	want := []string{"account-dns-write", "zone-dns-write"}

	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
}

func TestPermissionGroupsFunctionDecodesMinimalCatalogObject(t *testing.T) {
	entry := permissionCatalogEntryObject(map[string]attr.Value{
		"id":     types.StringValue("dns-write"),
		"name":   types.StringValue("DNS Write"),
		"scopes": permissionNames(testZoneScope),
	})
	catalog := catalogObjectWithAttributeTypes(map[string]attr.Type{
		"result": types.ListType{ElemType: testMinimalEntryType},
	}, map[string]attr.Value{
		"result": types.ListValueMust(testMinimalEntryType, []attr.Value{entry}),
	})

	resp := runPermissionGroupsFunction(t, types.DynamicValue(catalog), permissionRequests(map[string]attr.Value{
		testZoneScope: permissionNames("DNS Write"),
	}))

	ids := permissionResultIDs(t, resp)
	if len(ids) != 1 || ids[0] != "dns-write" {
		t.Fatalf("ids = %v", ids)
	}
}

func TestCollectionElementsAcceptsListsSetsAndTuples(t *testing.T) {
	tests := []struct {
		name      string
		value     attr.Value
		wantCount int
		wantOK    bool
	}{
		{
			name:      "list",
			value:     permissionNames("a", "b"),
			wantCount: 2,
			wantOK:    true,
		},
		{
			name:      "tuple",
			value:     tuplePermissionNames("a", "b"),
			wantCount: 2,
			wantOK:    true,
		},
		{
			name:      "set",
			value:     permissionNameSet("a", "b"),
			wantCount: 2,
			wantOK:    true,
		},
		{
			name:      "empty tuple",
			value:     types.TupleValueMust([]attr.Type{}, []attr.Value{}),
			wantCount: 0,
			wantOK:    true,
		},
		{
			name:      "string is not a collection",
			value:     types.StringValue("not a collection"),
			wantCount: 0,
			wantOK:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			elements, ok := collectionElements(tc.value)

			if ok != tc.wantOK {
				t.Fatalf("collectionElements() ok = %t, want %t", ok, tc.wantOK)
			}

			if len(elements) != tc.wantCount {
				t.Fatalf("collectionElements() returned %d elements, want %d", len(elements), tc.wantCount)
			}
		})
	}
}

func TestPermissionGroupsFunctionAcceptsPlainTupleCatalog(t *testing.T) {
	entry := permissionEntryWithScopes(
		"dns-write",
		"DNS Write",
		tuplePermissionNames(testAccountScope, testZoneScope),
	)
	catalog := catalogWithResult(types.TupleValueMust(
		[]attr.Type{entry.Type(context.Background())},
		[]attr.Value{entry},
	))

	resp := runPermissionGroupsFunction(t, types.DynamicValue(catalog), permissionRequests(map[string]attr.Value{
		testZoneScope: permissionNames("DNS Write"),
	}))

	ids := permissionResultIDs(t, resp)
	if len(ids) != 1 || ids[0] != "dns-write" {
		t.Fatalf("ids = %v", ids)
	}
}

func TestPermissionGroupsFunctionAcceptsSetCatalog(t *testing.T) {
	entry := permissionEntryWithScopes(
		"dns-write",
		"DNS Write",
		permissionNameSet(testZoneScope),
	)
	catalog := catalogWithResult(types.SetValueMust(
		entry.Type(context.Background()),
		[]attr.Value{entry},
	))

	resp := runPermissionGroupsFunction(t, types.DynamicValue(catalog), permissionRequests(map[string]attr.Value{
		testZoneScope: permissionNames("DNS Write"),
	}))

	ids := permissionResultIDs(t, resp)
	if len(ids) != 1 || ids[0] != "dns-write" {
		t.Fatalf("ids = %v", ids)
	}
}

func TestPermissionGroupsFunctionAcceptsEmptyTupleCatalog(t *testing.T) {
	catalog := catalogWithResult(types.TupleValueMust([]attr.Type{}, []attr.Value{}))

	resp := runPermissionGroupsFunction(t, types.DynamicValue(catalog), permissionRequests(map[string]attr.Value{}))

	ids := permissionResultIDs(t, resp)
	if len(ids) != 0 {
		t.Fatalf("ids = %v, want empty", ids)
	}
}

func TestPermissionGroupsFunctionAcceptsJSONDecodeShape(t *testing.T) {
	// jsondecode produces tuples for JSON arrays and objects for JSON
	// objects. Top-level and entry fields the function does not consume stay
	// ignored, even when unknown.
	scopes := tuplePermissionNames(testZoneScope)
	entryType := types.ObjectType{AttrTypes: map[string]attr.Type{
		"id":            types.StringType,
		"name":          types.StringType,
		"scopes":        scopes.Type(context.Background()),
		"category":      types.StringType,
		"is_selectable": types.BoolType,
	}}
	entry := types.ObjectValueMust(entryType.AttrTypes, map[string]attr.Value{
		"id":            types.StringValue("dns-write"),
		"name":          types.StringValue("DNS Write"),
		"scopes":        scopes,
		"category":      types.StringUnknown(),
		"is_selectable": types.BoolUnknown(),
	})
	result := types.TupleValueMust([]attr.Type{entryType}, []attr.Value{entry})
	catalog := catalogObjectWithAttributeTypes(map[string]attr.Type{
		"name":      types.StringType,
		"scope":     types.StringType,
		"max_items": types.Int64Type,
		"result":    result.Type(context.Background()),
	}, map[string]attr.Value{
		"name":      types.StringUnknown(),
		"scope":     types.StringUnknown(),
		"max_items": types.Int64Unknown(),
		"result":    result,
	})

	resp := runPermissionGroupsFunction(t, types.DynamicValue(catalog), permissionRequests(map[string]attr.Value{
		testZoneScope: permissionNames("DNS Write"),
	}))

	ids := permissionResultIDs(t, resp)
	if len(ids) != 1 || ids[0] != "dns-write" {
		t.Fatalf("ids = %v", ids)
	}
}

func TestPermissionGroupsFunctionRejectsStrictRequestErrors(t *testing.T) {
	catalog := officialPermissionCatalog(
		officialPermissionEntry("zone-read", "Zone Read", testZoneScope),
		officialPermissionEntry("dns-write", "DNS Write", testZoneScope),
	)

	tests := []struct {
		name     string
		requests types.Map
		want     string
	}{
		{
			name: "missing name",
			requests: permissionRequests(map[string]attr.Value{
				testZoneScope: permissionNames("Missing"),
			}),
			want: "was not found",
		},
		{
			name: "wrong scope",
			requests: permissionRequests(map[string]attr.Value{
				testAccountScope: permissionNames("Zone Read"),
			}),
			want: "was not found",
		},
		{
			name: "case sensitive",
			requests: permissionRequests(map[string]attr.Value{
				testZoneScope: permissionNames("zone read"),
			}),
			want: "was not found",
		},
		{
			name: "empty name",
			requests: permissionRequests(map[string]attr.Value{
				testZoneScope: permissionNames(""),
			}),
			want: "must not be empty",
		},
		{
			name: "duplicate name in same scope",
			requests: permissionRequests(map[string]attr.Value{
				testZoneScope: permissionNames("DNS Write", "DNS Write"),
			}),
			want: "duplicate",
		},
		{
			name: "invalid scope key",
			requests: permissionRequests(map[string]attr.Value{
				"account.zone": permissionNames("DNS Write"),
			}),
			want: "scope",
		},
		{
			name: "null names list",
			requests: permissionRequests(map[string]attr.Value{
				testZoneScope: types.ListNull(types.StringType),
			}),
			want: "must not be null",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := runPermissionGroupsFunction(t, types.DynamicValue(catalog), tc.requests)
			requirePermissionArgumentError(t, resp, 1, tc.want)
		})
	}
}

func TestPermissionGroupsFunctionRejectsAmbiguousCatalogEntry(t *testing.T) {
	catalog := officialPermissionCatalog(
		officialPermissionEntry("one", "DNS Write", testZoneScope),
		officialPermissionEntry("two", "DNS Write", testZoneScope),
	)

	resp := runPermissionGroupsFunction(t, types.DynamicValue(catalog), permissionRequests(map[string]attr.Value{
		testZoneScope: permissionNames("DNS Write"),
	}))

	requirePermissionArgumentError(t, resp, 1, "ambiguous")
}

func TestPermissionGroupsFunctionRejectsCatalogStructureErrors(t *testing.T) {
	tests := []struct {
		name    string
		catalog attr.Value
		want    string
	}{
		{
			name:    "catalog is not an object",
			catalog: types.StringValue("not a catalog"),
			want:    "must be an object",
		},
		{
			name: "missing result",
			catalog: catalogObjectWithAttributeTypes(map[string]attr.Type{
				"name": types.StringType,
			}, map[string]attr.Value{
				"name": types.StringValue("catalog"),
			}),
			want: "must contain a result attribute",
		},
		{
			name:    "null result",
			catalog: catalogWithResult(types.ListNull(testCatalogEntryType)),
			want:    "result must not be null",
		},
		{
			name:    "result is not a collection",
			catalog: catalogWithResult(types.StringValue("not a collection")),
			want:    "result must be a list, set or tuple",
		},
		{
			name: "result element is not an object",
			catalog: catalogWithResult(types.ListValueMust(types.StringType, []attr.Value{
				types.StringValue("not an entry"),
			})),
			want: "result element 0 must be an object",
		},
		{
			name: "result element is null",
			catalog: catalogWithResult(types.ListValueMust(testMinimalEntryType, []attr.Value{
				types.ObjectNull(testMinimalEntryType.AttrTypes),
			})),
			want: "result element 0 must not be null",
		},
		{
			name: "entry missing id",
			catalog: catalogWithResult(permissionObjectList(permissionCatalogEntryObject(map[string]attr.Value{
				"name":   types.StringValue("DNS Write"),
				"scopes": permissionNames(testZoneScope),
			}))),
			want: "must contain id",
		},
		{
			name: "entry null id",
			catalog: catalogWithResult(permissionObjectList(permissionCatalogEntryObject(map[string]attr.Value{
				"id":     types.StringNull(),
				"name":   types.StringValue("DNS Write"),
				"scopes": permissionNames(testZoneScope),
			}))),
			want: "id must not be null",
		},
		{
			name: "entry missing name",
			catalog: catalogWithResult(permissionObjectList(permissionCatalogEntryObject(map[string]attr.Value{
				"id":     types.StringValue("dns-write"),
				"scopes": permissionNames(testZoneScope),
			}))),
			want: "must contain name",
		},
		{
			name: "entry missing scopes",
			catalog: catalogWithResult(permissionObjectList(permissionCatalogEntryObject(map[string]attr.Value{
				"id":   types.StringValue("dns-write"),
				"name": types.StringValue("DNS Write"),
			}))),
			want: "must contain scopes",
		},
		{
			name: "entry null scopes",
			catalog: catalogWithResult(permissionObjectList(permissionCatalogEntryObject(map[string]attr.Value{
				"id":     types.StringValue("dns-write"),
				"name":   types.StringValue("DNS Write"),
				"scopes": types.ListNull(types.StringType),
			}))),
			want: "scopes must not be null",
		},
		{
			name: "entry scopes not a collection",
			catalog: catalogWithResult(permissionObjectList(permissionCatalogEntryObject(map[string]attr.Value{
				"id":     types.StringValue("dns-write"),
				"name":   types.StringValue("DNS Write"),
				"scopes": types.StringValue("not a collection"),
			}))),
			want: "scopes must be a list, set or tuple",
		},
		{
			name: "entry scopes element null",
			catalog: catalogWithResult(permissionObjectList(permissionCatalogEntryObject(map[string]attr.Value{
				"id":     types.StringValue("dns-write"),
				"name":   types.StringValue("DNS Write"),
				"scopes": types.ListValueMust(types.StringType, []attr.Value{types.StringNull()}),
			}))),
			want: "scopes element 0 must not be null",
		},
		{
			name: "entry scopes element not a string",
			catalog: catalogWithResult(permissionObjectList(permissionCatalogEntryObject(map[string]attr.Value{
				"id":     types.StringValue("dns-write"),
				"name":   types.StringValue("DNS Write"),
				"scopes": types.ListValueMust(types.Int64Type, []attr.Value{types.Int64Value(1)}),
			}))),
			want: "scopes element 0 must be a string",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := runPermissionGroupsFunction(t, types.DynamicValue(tc.catalog), permissionRequests(map[string]attr.Value{}))
			requirePermissionArgumentError(t, resp, 0, tc.want)
		})
	}
}

func TestPermissionGroupsFunctionErrorsUseTerraformTypeNames(t *testing.T) {
	tests := []struct {
		name     string
		catalog  attr.Value
		requests types.Map
		wantType string
	}{
		{
			name:     "catalog is a string",
			catalog:  types.StringValue("not a catalog"),
			requests: permissionRequests(map[string]attr.Value{}),
			wantType: "got string",
		},
		{
			name:     "result is a string",
			catalog:  catalogWithResult(types.StringValue("not a collection")),
			requests: permissionRequests(map[string]attr.Value{}),
			wantType: "got string",
		},
		{
			name: "result element is a string",
			catalog: catalogWithResult(types.ListValueMust(types.StringType, []attr.Value{
				types.StringValue("not an entry"),
			})),
			requests: permissionRequests(map[string]attr.Value{}),
			wantType: "got string",
		},
		{
			name: "scopes is a string",
			catalog: catalogWithResult(permissionObjectList(permissionCatalogEntryObject(map[string]attr.Value{
				"id":     types.StringValue("dns-write"),
				"name":   types.StringValue("DNS Write"),
				"scopes": types.StringValue("not a collection"),
			}))),
			requests: permissionRequests(map[string]attr.Value{}),
			wantType: "got string",
		},
		{
			name: "scopes element is a bool",
			catalog: catalogWithResult(permissionObjectList(permissionCatalogEntryObject(map[string]attr.Value{
				"id":     types.StringValue("dns-write"),
				"name":   types.StringValue("DNS Write"),
				"scopes": types.ListValueMust(types.BoolType, []attr.Value{types.BoolValue(true)}),
			}))),
			requests: permissionRequests(map[string]attr.Value{}),
			wantType: "got bool",
		},
		{
			name: "entry id is a number",
			catalog: catalogWithResult(permissionObjectList(permissionCatalogEntryObject(map[string]attr.Value{
				"id":     types.Int64Value(1),
				"name":   types.StringValue("DNS Write"),
				"scopes": permissionNames(testZoneScope),
			}))),
			requests: permissionRequests(map[string]attr.Value{}),
			wantType: "got number",
		},
		{
			name:    "request value is a string",
			catalog: types.DynamicValue(officialPermissionCatalog()),
			requests: types.MapValueMust(types.StringType, map[string]attr.Value{
				testZoneScope: types.StringValue("DNS Write"),
			}),
			wantType: "got string",
		},
		{
			name:    "request element is a bool",
			catalog: types.DynamicValue(officialPermissionCatalog()),
			requests: types.MapValueMust(types.ListType{ElemType: types.BoolType}, map[string]attr.Value{
				testZoneScope: types.ListValueMust(types.BoolType, []attr.Value{types.BoolValue(true)}),
			}),
			wantType: "got bool",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := runPermissionGroupsFunction(t, tc.catalog, tc.requests)

			if resp.Error == nil {
				t.Fatal("expected a function error")
			}

			if strings.Contains(resp.Error.Text, "basetypes") {
				t.Fatalf("error exposes a basetypes type: %q", resp.Error.Text)
			}

			if !strings.Contains(resp.Error.Text, tc.wantType) {
				t.Fatalf("error = %q, want it to contain %q", resp.Error.Text, tc.wantType)
			}
		})
	}
}

func TestPermissionGroupsFunctionEmptyInputsReturnEmptyList(t *testing.T) {
	catalog := officialPermissionCatalog(
		officialPermissionEntry("dns-write", "DNS Write", testZoneScope),
	)

	tests := []struct {
		name     string
		requests types.Map
	}{
		{
			name:     "empty map",
			requests: permissionRequests(map[string]attr.Value{}),
		},
		{
			name: "empty names list",
			requests: permissionRequests(map[string]attr.Value{
				testZoneScope: permissionNames(),
			}),
		},
		{
			name: "some scopes empty",
			requests: permissionRequests(map[string]attr.Value{
				testAccountScope: permissionNames(),
				testZoneScope:    permissionNames("DNS Write"),
			}),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := runPermissionGroupsFunction(t, types.DynamicValue(catalog), tc.requests)
			ids := permissionResultIDs(t, resp)

			if tc.name == "some scopes empty" {
				if len(ids) != 1 || ids[0] != "dns-write" {
					t.Fatalf("ids = %v", ids)
				}

				return
			}

			if len(ids) != 0 {
				t.Fatalf("ids = %v, want empty", ids)
			}
		})
	}
}

func TestPermissionGroupsFunctionNullArguments(t *testing.T) {
	tests := []struct {
		name     string
		catalog  attr.Value
		requests types.Map
		index    int64
		want     string
	}{
		{
			name:     "null catalog",
			catalog:  types.DynamicNull(),
			requests: permissionRequests(map[string]attr.Value{}),
			index:    0,
			want:     "catalog is required",
		},
		{
			name:     "typed null catalog",
			catalog:  types.DynamicValue(types.ObjectNull(testCatalogAttrTypes)),
			requests: permissionRequests(map[string]attr.Value{}),
			index:    0,
			want:     "catalog is required",
		},
		{
			name:     "null requests",
			catalog:  types.DynamicValue(officialPermissionCatalog()),
			requests: types.MapNull(permissionGroupNamesType),
			index:    1,
			want:     "requests is required",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := runPermissionGroupsFunction(t, tc.catalog, tc.requests)
			requirePermissionArgumentError(t, resp, tc.index, tc.want)
		})
	}
}

func TestPermissionGroupsFunctionUnknownValuesReturnTypedUnknownList(t *testing.T) {
	unknownCatalogEntry := permissionCatalogEntryObjectWithAttributeTypes(
		map[string]attr.Type{
			"id":     types.StringType,
			"name":   types.StringType,
			"scopes": types.ListType{ElemType: types.StringType},
		},
		map[string]attr.Value{
			"id":     types.StringUnknown(),
			"name":   types.StringValue("DNS Write"),
			"scopes": permissionNames(testZoneScope),
		},
	)
	unknownNameEntry := permissionCatalogEntryObjectWithAttributeTypes(
		map[string]attr.Type{
			"id":     types.StringType,
			"name":   types.StringType,
			"scopes": types.ListType{ElemType: types.StringType},
		},
		map[string]attr.Value{
			"id":     types.StringValue("dns-write"),
			"name":   types.StringUnknown(),
			"scopes": permissionNames(testZoneScope),
		},
	)
	unknownScopesEntry := permissionCatalogEntryObjectWithAttributeTypes(
		map[string]attr.Type{
			"id":     types.StringType,
			"name":   types.StringType,
			"scopes": types.ListType{ElemType: types.StringType},
		},
		map[string]attr.Value{
			"id":     types.StringValue("dns-write"),
			"name":   types.StringValue("DNS Write"),
			"scopes": types.ListUnknown(types.StringType),
		},
	)
	unknownScopeElementEntry := permissionCatalogEntryObjectWithAttributeTypes(
		map[string]attr.Type{
			"id":     types.StringType,
			"name":   types.StringType,
			"scopes": types.ListType{ElemType: types.StringType},
		},
		map[string]attr.Value{
			"id":     types.StringValue("dns-write"),
			"name":   types.StringValue("DNS Write"),
			"scopes": types.ListValueMust(types.StringType, []attr.Value{types.StringUnknown()}),
		},
	)

	tests := []struct {
		name     string
		catalog  attr.Value
		requests types.Map
	}{
		{
			name:     "unknown catalog",
			catalog:  types.DynamicUnknown(),
			requests: permissionRequests(map[string]attr.Value{}),
		},
		{
			name:     "unknown catalog object",
			catalog:  types.DynamicValue(types.ObjectUnknown(testCatalogAttrTypes)),
			requests: permissionRequests(map[string]attr.Value{}),
		},
		{
			name:     "unknown result",
			catalog:  types.DynamicValue(catalogWithResult(types.ListUnknown(testCatalogEntryType))),
			requests: permissionRequests(map[string]attr.Value{}),
		},
		{
			name: "unknown entry object",
			catalog: types.DynamicValue(catalogWithResult(types.ListValueMust(testMinimalEntryType, []attr.Value{
				types.ObjectUnknown(testMinimalEntryType.AttrTypes),
			}))),
			requests: permissionRequests(map[string]attr.Value{}),
		},
		{
			name:     "unknown entry id",
			catalog:  types.DynamicValue(catalogWithResult(permissionEntryList(unknownCatalogEntry))),
			requests: permissionRequests(map[string]attr.Value{}),
		},
		{
			name:     "unknown entry name",
			catalog:  types.DynamicValue(catalogWithResult(permissionEntryList(unknownNameEntry))),
			requests: permissionRequests(map[string]attr.Value{}),
		},
		{
			name:     "unknown entry scopes",
			catalog:  types.DynamicValue(catalogWithResult(permissionEntryList(unknownScopesEntry))),
			requests: permissionRequests(map[string]attr.Value{}),
		},
		{
			name:     "unknown entry scope element",
			catalog:  types.DynamicValue(catalogWithResult(permissionEntryList(unknownScopeElementEntry))),
			requests: permissionRequests(map[string]attr.Value{}),
		},
		{
			name:     "unknown requests",
			catalog:  types.DynamicValue(officialPermissionCatalog()),
			requests: types.MapUnknown(permissionGroupNamesType),
		},
		{
			name:    "unknown names list",
			catalog: types.DynamicValue(officialPermissionCatalog()),
			requests: permissionRequests(map[string]attr.Value{
				testZoneScope: types.ListUnknown(types.StringType),
			}),
		},
		{
			name:    "unknown name element",
			catalog: types.DynamicValue(officialPermissionCatalog()),
			requests: permissionRequests(map[string]attr.Value{
				testZoneScope: types.ListValueMust(types.StringType, []attr.Value{types.StringUnknown()}),
			}),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := runPermissionGroupsFunction(t, tc.catalog, tc.requests)
			requireUnknownPermissionResult(t, resp)
		})
	}
}

func runPermissionGroupsFunction(t *testing.T, args ...attr.Value) *function.RunResponse {
	t.Helper()

	resp := &function.RunResponse{
		Result: function.NewResultData(types.ListNull(permissionGroupObjectType)),
	}

	NewPermissionGroupsFunction().Run(context.Background(), function.RunRequest{
		Arguments: function.NewArgumentsData(args),
	}, resp)

	return resp
}

func officialPermissionCatalog(entries ...types.Object) types.Object {
	elements := make([]attr.Value, len(entries))
	for index, entry := range entries {
		elements[index] = entry
	}

	return catalogObjectWithAttributeTypes(testCatalogAttrTypes, map[string]attr.Value{
		"max_items": types.Int64Value(1000),
		"name":      types.StringNull(),
		"result":    types.ListValueMust(testCatalogEntryType, elements),
		"scope":     types.StringNull(),
	})
}

func officialPermissionEntry(id, name string, scopes ...string) types.Object {
	return permissionCatalogEntryObjectWithAttributeTypes(testCatalogEntryType.AttrTypes, map[string]attr.Value{
		"category":      types.StringValue("developer_platform"),
		"id":            types.StringValue(id),
		"is_selectable": types.BoolValue(true),
		"name":          types.StringValue(name),
		"scopes":        permissionNames(scopes...),
	})
}

func permissionCatalogEntryObject(attributes map[string]attr.Value) types.Object {
	return permissionCatalogEntryObjectWithAttributeTypes(attributeTypes(attributes), attributes)
}

func permissionCatalogEntryObjectWithAttributeTypes(
	attributeTypes map[string]attr.Type,
	attributes map[string]attr.Value,
) types.Object {
	return types.ObjectValueMust(attributeTypes, attributes)
}

func permissionObjectList(entries ...types.Object) types.List {
	elements := make([]attr.Value, len(entries))
	for index, entry := range entries {
		elements[index] = entry
	}

	if len(entries) == 0 {
		return types.ListValueMust(testMinimalEntryType, elements)
	}

	elementType := types.ObjectType{AttrTypes: attributeTypes(entries[0].Attributes())}

	return types.ListValueMust(elementType, elements)
}

func permissionEntryList(entries ...types.Object) types.List {
	return permissionObjectList(entries...)
}

func catalogWithResult(result attr.Value) types.Object {
	return catalogObjectWithAttributeTypes(map[string]attr.Type{
		"result": result.Type(context.Background()),
	}, map[string]attr.Value{
		"result": result,
	})
}

func catalogObjectWithAttributeTypes(
	attributeTypes map[string]attr.Type,
	attributes map[string]attr.Value,
) types.Object {
	return types.ObjectValueMust(attributeTypes, attributes)
}

func attributeTypes(attributes map[string]attr.Value) map[string]attr.Type {
	typesByAttribute := make(map[string]attr.Type, len(attributes))
	for name, value := range attributes {
		typesByAttribute[name] = value.Type(context.Background())
	}

	return typesByAttribute
}

func permissionRequests(values map[string]attr.Value) types.Map {
	return types.MapValueMust(permissionGroupNamesType, values)
}

func permissionNames(values ...string) types.List {
	elements := make([]attr.Value, len(values))
	for index, value := range values {
		elements[index] = types.StringValue(value)
	}

	return types.ListValueMust(types.StringType, elements)
}

func tuplePermissionNames(values ...string) types.Tuple {
	elements := make([]attr.Value, len(values))
	elementTypes := make([]attr.Type, len(values))
	for index, value := range values {
		elements[index] = types.StringValue(value)
		elementTypes[index] = types.StringType
	}

	return types.TupleValueMust(elementTypes, elements)
}

func permissionNameSet(values ...string) types.Set {
	elements := make([]attr.Value, len(values))
	for index, value := range values {
		elements[index] = types.StringValue(value)
	}

	return types.SetValueMust(types.StringType, elements)
}

func permissionEntryWithScopes(id, name string, scopes attr.Value) types.Object {
	attributeTypes := map[string]attr.Type{
		"id":     types.StringType,
		"name":   types.StringType,
		"scopes": scopes.Type(context.Background()),
	}

	return types.ObjectValueMust(attributeTypes, map[string]attr.Value{
		"id":     types.StringValue(id),
		"name":   types.StringValue(name),
		"scopes": scopes,
	})
}

func permissionResultIDs(t *testing.T, resp *function.RunResponse) []string {
	t.Helper()

	if resp.Error != nil {
		t.Fatalf("unexpected function error: %s", resp.Error.Text)
	}

	list, ok := resp.Result.Value().(types.List)
	if !ok {
		t.Fatalf("result type = %T", resp.Result.Value())
	}

	if list.IsNull() || list.IsUnknown() {
		t.Fatalf("result is not a known list: %s", list.String())
	}

	ids := make([]string, 0, len(list.Elements()))

	for _, element := range list.Elements() {
		object, ok := element.(types.Object)
		if !ok {
			t.Fatalf("result element type = %T", element)
		}

		id, ok := object.Attributes()["id"].(types.String)
		if !ok {
			t.Fatalf("id attribute type = %T", object.Attributes()["id"])
		}

		ids = append(ids, id.ValueString())
	}

	return ids
}

func requireUnknownPermissionResult(t *testing.T, resp *function.RunResponse) {
	t.Helper()

	if resp.Error != nil {
		t.Fatalf("unexpected function error: %s", resp.Error.Text)
	}

	list, ok := resp.Result.Value().(types.List)
	if !ok {
		t.Fatalf("result type = %T", resp.Result.Value())
	}

	if !list.IsUnknown() {
		t.Fatalf("result is not unknown: %s", list.String())
	}

	if !list.ElementType(context.Background()).Equal(permissionGroupObjectType) {
		t.Fatalf("unknown result element type = %v", list.ElementType(context.Background()))
	}
}

func requirePermissionArgumentError(t *testing.T, resp *function.RunResponse, index int64, want string) {
	t.Helper()

	if resp.Error == nil {
		t.Fatal("expected a function error")
	}

	if resp.Error.FunctionArgument == nil {
		t.Fatalf("error has no argument index: %q", resp.Error.Text)
	}

	if strings.Contains(resp.Error.Text, "basetypes") {
		t.Fatalf("error exposes a basetypes type: %q", resp.Error.Text)
	}

	if *resp.Error.FunctionArgument != index {
		t.Fatalf("argument index = %d, want %d (%q)", *resp.Error.FunctionArgument, index, resp.Error.Text)
	}

	if !strings.Contains(resp.Error.Text, want) {
		t.Fatalf("error = %q, want it to contain %q", resp.Error.Text, want)
	}
}
