package provider

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	testAPIAccountKey = "com.cloudflare.api.account.0123456789abcdef"
	testAPIWildcard   = "com.cloudflare.api.account.zone.*"
	testEdgeBucketKey = "com.cloudflare.edge.r2.bucket.0123456789abcdef_my-bucket"
)

func runResources(t *testing.T, argument attr.Value) *function.RunResponse {
	t.Helper()

	resp := &function.RunResponse{
		Result: function.NewResultData(types.MapUnknown(types.StringType)),
	}

	NewResourcesFunction().Run(context.Background(), function.RunRequest{
		Arguments: function.NewArgumentsData([]attr.Value{argument}),
	}, resp)

	return resp
}

func runResourcesWithValues(t *testing.T, argument attr.Value) *function.RunResponse {
	t.Helper()

	resp := &function.RunResponse{
		Result: function.NewResultData(types.MapUnknown(types.StringType)),
	}

	NewResourcesWithValuesFunction().Run(context.Background(), function.RunRequest{
		Arguments: function.NewArgumentsData([]attr.Value{argument}),
	}, resp)

	return resp
}

func requireResourcesMapResult(t *testing.T, resp *function.RunResponse) types.Map {
	t.Helper()

	if resp.Error != nil {
		t.Fatalf("unexpected function error: %s", resp.Error.Text)
	}

	value, ok := resp.Result.Value().(types.Map)
	if !ok {
		t.Fatalf("result type = %T, want types.Map", resp.Result.Value())
	}

	if value.IsNull() || value.IsUnknown() {
		t.Fatalf("result = %v, want a known map", value)
	}

	if elementType := value.ElementType(context.Background()); elementType != types.StringType {
		t.Fatalf("map element type = %s, want %s", elementType, types.StringType)
	}

	if value.Elements() == nil {
		t.Fatal("map elements are nil, want a non-nil empty or populated map")
	}

	return value
}

func resourcesMapElements(t *testing.T, value types.Map) map[string]string {
	t.Helper()

	elements := value.Elements()
	got := make(map[string]string, len(elements))

	for key, element := range elements {
		stringValue, ok := element.(types.String)
		if !ok {
			t.Fatalf("element %q type = %T, want types.String", key, element)
		}

		if stringValue.IsNull() || stringValue.IsUnknown() {
			t.Fatalf("element %q = %v, want a known string", key, stringValue)
		}

		got[key] = stringValue.ValueString()
	}

	return got
}

func requireResourcesArgumentError(t *testing.T, resp *function.RunResponse, wantArgument int64, wantText ...string) {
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

	if *resp.Error.FunctionArgument != wantArgument {
		t.Fatalf("error argument = %d, want %d (error: %q)", *resp.Error.FunctionArgument, wantArgument, resp.Error.Text)
	}

	for _, want := range wantText {
		if !strings.Contains(resp.Error.Text, want) {
			t.Fatalf("error = %q, want it to contain %q", resp.Error.Text, want)
		}
	}
}

func stringList(values ...string) types.List {
	elements := make([]attr.Value, 0, len(values))
	for _, value := range values {
		elements = append(elements, types.StringValue(value))
	}

	return types.ListValueMust(types.StringType, elements)
}

func stringMap(values map[string]string) types.Map {
	elements := make(map[string]attr.Value, len(values))
	for key, value := range values {
		elements[key] = types.StringValue(value)
	}

	return types.MapValueMust(types.StringType, elements)
}

func TestResourcesFunctionsMetadata(t *testing.T) {
	tests := []struct {
		name         string
		newFunction  func() function.Function
		wantFunction string
	}{
		{
			name:         "resources",
			newFunction:  NewResourcesFunction,
			wantFunction: "resources",
		},
		{
			name:         "resources_with_values",
			newFunction:  NewResourcesWithValuesFunction,
			wantFunction: "resources_with_values",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var resp function.MetadataResponse
			tc.newFunction().Metadata(context.Background(), function.MetadataRequest{}, &resp)

			if resp.Name != tc.wantFunction {
				t.Fatalf("Name = %q, want %q", resp.Name, tc.wantFunction)
			}
		})
	}
}

func TestResourcesFunctionsDefinition(t *testing.T) {
	tests := []struct {
		name          string
		newFunction   func() function.Function
		parameterName string
		listParameter bool
	}{
		{
			name:          "resources",
			newFunction:   NewResourcesFunction,
			parameterName: "keys",
			listParameter: true,
		},
		{
			name:          "resources_with_values",
			newFunction:   NewResourcesWithValuesFunction,
			parameterName: "values",
			listParameter: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var resp function.DefinitionResponse
			tc.newFunction().Definition(context.Background(), function.DefinitionRequest{}, &resp)

			if resp.Diagnostics.HasError() {
				t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics.Errors())
			}

			def := resp.Definition

			if len(def.Parameters) != 1 {
				t.Fatalf("parameters = %d, want 1", len(def.Parameters))
			}

			parameter := def.Parameters[0]
			if parameter.GetName() != tc.parameterName {
				t.Fatalf("parameter name = %q, want %q", parameter.GetName(), tc.parameterName)
			}

			// Null is rejected by OpenTofu as an invalid function argument.
			// Unknown values stay enabled so Run can report a precise
			// argument-indexed error instead of relying on conversion.
			if parameter.GetAllowNullValue() {
				t.Fatalf("parameter %q allows null values, want OpenTofu invalid-argument handling", tc.parameterName)
			}

			if !parameter.GetAllowUnknownValues() {
				t.Fatalf("parameter %q does not allow unknown values, want custom unknown diagnostics", tc.parameterName)
			}

			if tc.listParameter {
				listParameter, ok := parameter.(function.ListParameter)
				if !ok {
					t.Fatalf("parameter type = %T, want function.ListParameter", parameter)
				}

				if listParameter.ElementType != types.StringType {
					t.Fatalf("list element type = %s, want %s", listParameter.ElementType, types.StringType)
				}
			} else {
				mapParameter, ok := parameter.(function.MapParameter)
				if !ok {
					t.Fatalf("parameter type = %T, want function.MapParameter", parameter)
				}

				if mapParameter.ElementType != types.StringType {
					t.Fatalf("map element type = %s, want %s", mapParameter.ElementType, types.StringType)
				}
			}

			returnType, ok := def.Return.(function.MapReturn)
			if !ok {
				t.Fatalf("return type = %T, want function.MapReturn", def.Return)
			}

			if returnType.ElementType != types.StringType {
				t.Fatalf("return element type = %s, want %s", returnType.ElementType, types.StringType)
			}

			for _, want := range []string{
				"com.cloudflare.api",
				"com.cloudflare.edge",
				"jsonencode",
			} {
				if !strings.Contains(def.MarkdownDescription, want) {
					t.Fatalf("definition does not contain %q: %q", want, def.MarkdownDescription)
				}
			}
		})
	}
}

func TestResourcesFunctionRun(t *testing.T) {
	tests := []struct {
		name string
		keys []string
		want map[string]string
	}{
		{
			name: "empty list",
			keys: nil,
			want: map[string]string{},
		},
		{
			name: "api account key",
			keys: []string{testAPIAccountKey},
			want: map[string]string{testAPIAccountKey: "*"},
		},
		{
			name: "edge bucket key",
			keys: []string{testEdgeBucketKey},
			want: map[string]string{testEdgeBucketKey: "*"},
		},
		{
			name: "wildcard final segment",
			keys: []string{testAPIWildcard},
			want: map[string]string{testAPIWildcard: "*"},
		},
		{
			name: "multiple api and edge keys",
			keys: []string{testAPIAccountKey, testEdgeBucketKey, testAPIWildcard},
			want: map[string]string{
				testAPIAccountKey: "*",
				testEdgeBucketKey: "*",
				testAPIWildcard:   "*",
			},
		},
		{
			name: "future identifier characters",
			keys: []string{"com.cloudflare.api.account.zone/group@value%plus+comma,zoné"},
			want: map[string]string{
				"com.cloudflare.api.account.zone/group@value%plus+comma,zoné": "*",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := requireResourcesMapResult(t, runResources(t, stringList(tc.keys...)))
			got := resourcesMapElements(t, result)

			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("resources(%v) = %v, want %v", tc.keys, got, tc.want)
			}

			if len(tc.keys) == 0 && len(result.Elements()) != 0 {
				t.Fatalf("empty input produced %d elements, want 0", len(result.Elements()))
			}
		})
	}
}

func TestResourcesWithValuesFunctionRun(t *testing.T) {
	tests := []struct {
		name   string
		values types.Map
		want   map[string]string
	}{
		{
			name:   "empty map",
			values: types.MapValueMust(types.StringType, map[string]attr.Value{}),
			want:   map[string]string{},
		},
		{
			name: "wildcard value",
			values: stringMap(map[string]string{
				testAPIAccountKey: "*",
			}),
			want: map[string]string{
				testAPIAccountKey: "*",
			},
		},
		{
			name: "custom values pass through unchanged",
			values: stringMap(map[string]string{
				testAPIAccountKey: "read",
				testEdgeBucketKey: "read-write",
				testAPIWildcard:   "custom value with spaces",
			}),
			want: map[string]string{
				testAPIAccountKey: "read",
				testEdgeBucketKey: "read-write",
				testAPIWildcard:   "custom value with spaces",
			},
		},
		{
			name: "whitespace-only value is a non-empty string",
			values: stringMap(map[string]string{
				testAPIAccountKey: " ",
			}),
			want: map[string]string{
				testAPIAccountKey: " ",
			},
		},
		{
			name: "future identifier characters",
			values: stringMap(map[string]string{
				"com.cloudflare.api.account.zone/group@value%plus+comma,zoné": "read",
			}),
			want: map[string]string{
				"com.cloudflare.api.account.zone/group@value%plus+comma,zoné": "read",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := requireResourcesMapResult(t, runResourcesWithValues(t, tc.values))
			got := resourcesMapElements(t, result)

			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("resources_with_values = %v, want %v", got, tc.want)
			}

			if tc.name == "empty map" && len(result.Elements()) != 0 {
				t.Fatalf("empty input produced %d elements, want 0", len(result.Elements()))
			}
		})
	}
}

func TestResourcesFunctionsRejectNullAndUnknownArguments(t *testing.T) {
	tests := []struct {
		name     string
		argument attr.Value
		run      func(*testing.T, attr.Value) *function.RunResponse
		want     string
	}{
		{
			name:     "resources null keys",
			argument: types.ListNull(types.StringType),
			run:      runResources,
			want:     "Argument keys is required and must not be null",
		},
		{
			name:     "resources unknown keys",
			argument: types.ListUnknown(types.StringType),
			run:      runResources,
			want:     "Argument keys must be known before provider::cloudfucker::resources runs",
		},
		{
			name:     "resources_with_values null values",
			argument: types.MapNull(types.StringType),
			run:      runResourcesWithValues,
			want:     "Argument values is required and must not be null",
		},
		{
			name:     "resources_with_values unknown values",
			argument: types.MapUnknown(types.StringType),
			run:      runResourcesWithValues,
			want:     "Argument values must be known before provider::cloudfucker::resources_with_values runs",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			requireResourcesArgumentError(t, tc.run(t, tc.argument), 0, tc.want)
		})
	}
}

func TestResourcesFunctionRejectsInvalidElements(t *testing.T) {
	tests := []struct {
		name     string
		argument attr.Value
		want     []string
	}{
		{
			name: "null element",
			argument: types.ListValueMust(types.StringType, []attr.Value{
				types.StringNull(),
			}),
			want: []string{"Argument keys element 0", "must not be null"},
		},
		{
			name: "unknown element",
			argument: types.ListValueMust(types.StringType, []attr.Value{
				types.StringValue(testAPIAccountKey),
				types.StringUnknown(),
			}),
			want: []string{"Argument keys element 1", "must be known"},
		},
		{
			name: "non-string element",
			argument: types.ListValueMust(types.BoolType, []attr.Value{
				types.BoolValue(true),
			}),
			want: []string{"Argument keys element 0", "unexpected value type"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			requireResourcesArgumentError(t, runResources(t, tc.argument), 0, tc.want...)
		})
	}
}

func TestResourcesFunctionRejectsInvalidKeys(t *testing.T) {
	tests := []struct {
		name string
		key  string
		want string
	}{
		{
			name: "empty key",
			key:  "",
			want: "must be a complete com.cloudflare.api.* or com.cloudflare.edge.* identifier",
		},
		{
			name: "shorthand key",
			key:  "api.account.0123456789abcdef",
			want: "must be a complete com.cloudflare.api.* or com.cloudflare.edge.* identifier",
		},
		{
			name: "wrong cloudflare prefix",
			key:  "org.cloudflare.api.account.0123456789abcdef",
			want: "must be a complete com.cloudflare.api.* or com.cloudflare.edge.* identifier",
		},
		{
			name: "uppercase prefix",
			key:  "COM.CLOUDFLARE.API.account.0123456789abcdef",
			want: "must be a complete com.cloudflare.api.* or com.cloudflare.edge.* identifier",
		},
		{
			name: "api prefix without dot",
			key:  "com.cloudflare.api",
			want: "must be a complete com.cloudflare.api.* or com.cloudflare.edge.* identifier",
		},
		{
			name: "edge prefix without dot",
			key:  "com.cloudflare.edge",
			want: "must be a complete com.cloudflare.api.* or com.cloudflare.edge.* identifier",
		},
		{
			name: "api prefix with empty suffix",
			key:  "com.cloudflare.api.",
			want: "must include a non-empty suffix",
		},
		{
			name: "edge prefix with empty suffix",
			key:  "com.cloudflare.edge.",
			want: "must include a non-empty suffix",
		},
		{
			name: "empty middle segment",
			key:  "com.cloudflare.api.account..zone",
			want: "must not contain empty dot-separated segments",
		},
		{
			name: "trailing dot",
			key:  "com.cloudflare.api.account.zone.",
			want: "must not contain empty dot-separated segments",
		},
		{
			name: "leading whitespace",
			key:  " com.cloudflare.api.account",
			want: "must be a complete com.cloudflare.api.* or com.cloudflare.edge.* identifier",
		},
		{
			name: "trailing whitespace",
			key:  "com.cloudflare.api.account ",
			want: "must not contain whitespace or control characters",
		},
		{
			name: "space inside suffix",
			key:  "com.cloudflare.api.account.zone 0123456789abcdef",
			want: "must not contain whitespace or control characters",
		},
		{
			name: "tab inside suffix",
			key:  "com.cloudflare.api.account.\t0123456789abcdef",
			want: "must not contain whitespace or control characters",
		},
		{
			name: "newline inside suffix",
			key:  "com.cloudflare.api.account.0123456789abcdef\n",
			want: "must not contain whitespace or control characters",
		},
		{
			name: "control character inside suffix",
			key:  "com.cloudflare.api.account.0123456789abcdef\x00",
			want: "must not contain whitespace or control characters",
		},
		{
			name: "non-breaking space inside suffix",
			key:  "com.cloudflare.api.account.0123456789abcdef\u00a0",
			want: "must not contain whitespace or control characters",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			requireResourcesArgumentError(
				t,
				runResources(t, stringList(tc.key)),
				0,
				"Argument keys element 0",
				tc.want,
			)
		})
	}
}

func TestResourcesFunctionRejectsDuplicateKeys(t *testing.T) {
	argument := stringList(testAPIAccountKey, testEdgeBucketKey, testAPIAccountKey)

	requireResourcesArgumentError(
		t,
		runResources(t, argument),
		0,
		"Argument keys element 2",
		"duplicates resource key",
		testAPIAccountKey,
	)
}

func TestResourcesWithValuesFunctionRejectsInvalidEntries(t *testing.T) {
	tests := []struct {
		name     string
		argument attr.Value
		want     []string
	}{
		{
			name: "null value",
			argument: types.MapValueMust(types.StringType, map[string]attr.Value{
				testAPIAccountKey: types.StringNull(),
			}),
			want: []string{"Argument values key " + `"` + testAPIAccountKey + `"`, "must not be null"},
		},
		{
			name: "unknown value",
			argument: types.MapValueMust(types.StringType, map[string]attr.Value{
				testAPIAccountKey: types.StringUnknown(),
			}),
			want: []string{"Argument values key " + `"` + testAPIAccountKey + `"`, "must be known"},
		},
		{
			name: "non-string value",
			argument: types.MapValueMust(types.BoolType, map[string]attr.Value{
				testAPIAccountKey: types.BoolValue(true),
			}),
			want: []string{"Argument values key " + `"` + testAPIAccountKey + `"`, "unexpected value type"},
		},
		{
			name: "empty value",
			argument: stringMap(map[string]string{
				testAPIAccountKey: "",
			}),
			want: []string{"Argument values key " + `"` + testAPIAccountKey + `"`, "must not be an empty string"},
		},
		{
			name: "empty key",
			argument: stringMap(map[string]string{
				"": "*",
			}),
			want: []string{`Argument values key ""`, "must be a complete com.cloudflare.api.* or com.cloudflare.edge.* identifier"},
		},
		{
			name: "shorthand key",
			argument: stringMap(map[string]string{
				"api.account.0123456789abcdef": "*",
			}),
			want: []string{`Argument values key "api.account.0123456789abcdef"`, "must be a complete"},
		},
		{
			name: "key with whitespace",
			argument: stringMap(map[string]string{
				"com.cloudflare.api.account.zone 0123456789abcdef": "*",
			}),
			want: []string{"must not contain whitespace or control characters"},
		},
		{
			name: "key with empty segment",
			argument: stringMap(map[string]string{
				"com.cloudflare.api.account..zone": "*",
			}),
			want: []string{"must not contain empty dot-separated segments"},
		},
		{
			name: "key with no suffix",
			argument: stringMap(map[string]string{
				"com.cloudflare.edge.": "*",
			}),
			want: []string{"must include a non-empty suffix"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			requireResourcesArgumentError(t, runResourcesWithValues(t, tc.argument), 0, tc.want...)
		})
	}
}

func TestResourcesFunctionsDoNotSetResultOnError(t *testing.T) {
	tests := []struct {
		name     string
		argument attr.Value
		run      func(*testing.T, attr.Value) *function.RunResponse
	}{
		{
			name: "resources validates all keys before returning",
			argument: stringList(
				testAPIAccountKey,
				"api.account.invalid",
			),
			run: runResources,
		},
		{
			name: "resources_with_values validates all entries before returning",
			argument: stringMap(map[string]string{
				testAPIAccountKey: "*",
				testEdgeBucketKey: "",
			}),
			run: runResourcesWithValues,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := tc.run(t, tc.argument)

			if resp.Error == nil {
				t.Fatal("expected a function error")
			}

			if !resp.Result.Value().IsUnknown() {
				t.Fatalf("result = %v, want the initial unknown value after an error", resp.Result.Value())
			}
		})
	}
}
