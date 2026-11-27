package provider

import (
	"context"
	"fmt"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	resourcesFunctionName           = "resources"
	resourcesWithValuesFunctionName = "resources_with_values"

	resourcesWildcardValue = "*"
)

// NewResourcesFunction returns provider::cloudfucker::resources(keys).
func NewResourcesFunction() function.Function {
	return &resourcesFunction{}
}

type resourcesFunction struct{}

var _ function.Function = (*resourcesFunction)(nil)

func (f *resourcesFunction) Metadata(_ context.Context, _ function.MetadataRequest, resp *function.MetadataResponse) {
	resp.Name = resourcesFunctionName
}

func (f *resourcesFunction) Definition(_ context.Context, _ function.DefinitionRequest, resp *function.DefinitionResponse) {
	resp.Definition = function.Definition{
		Summary: "Build a Cloudflare token resource map with wildcard values.",
		Description: "Returns a map from each complete Cloudflare resource key in keys to the wildcard value \"*\". " +
			"Every key must be a complete com.cloudflare.api.* or com.cloudflare.edge.* identifier with a non-empty " +
			"suffix. Blank keys, malformed keys and duplicate keys are rejected.",
		MarkdownDescription: "Returns a `map(string)` from each complete Cloudflare resource key in `keys` to the " +
			"wildcard value `\"*\"`, for example " +
			"`provider::cloudfucker::resources([\"com.cloudflare.api.account.0123456789abcdef\"])`.\n\n" +
			"Keys must be complete `com.cloudflare.api.*` or `com.cloudflare.edge.*` identifiers with a non-empty " +
			"suffix. The function does not add, remove or replace a prefix and does not restrict deeper key " +
			"segments to a hard-coded account, zone or scope list. Blank keys, keys containing whitespace or " +
			"control characters, and empty dot-separated segments are rejected; other non-whitespace characters " +
			"are accepted and JSON encoding handles escaping. Duplicate keys are rejected. An empty `keys` list " +
			"returns an empty map.\n\n" +
			"The result can be passed through `jsonencode(...)` to the `resources` field of a Cloudflare token " +
			"policy.",
		Parameters: []function.Parameter{
			function.ListParameter{
				Name:        "keys",
				ElementType: types.StringType,
				Description: "Complete Cloudflare resource keys.",
				// Null is rejected by OpenTofu as an invalid function
				// argument. Unknown and malformed values are validated by Run
				// so every failure carries an argument index. Run keeps its
				// null defense for direct calls.
				AllowNullValue:     false,
				AllowUnknownValues: true,
			},
		},
		Return: function.MapReturn{
			ElementType: types.StringType,
		},
	}
}

func (f *resourcesFunction) Run(ctx context.Context, req function.RunRequest, resp *function.RunResponse) {
	var keys types.List

	if funcErr := req.Arguments.Get(ctx, &keys); funcErr != nil {
		resp.Error = funcErr

		return
	}

	if keys.IsNull() {
		resp.Error = function.NewArgumentFuncError(0, "Argument keys is required and must not be null")

		return
	}

	if keys.IsUnknown() {
		resp.Error = function.NewArgumentFuncError(0, "Argument keys must be known before provider::cloudfucker::resources runs")

		return
	}

	elements := keys.Elements()
	validKeys := make([]string, 0, len(elements))
	seen := make(map[string]struct{}, len(elements))

	for index, element := range elements {
		value, ok := element.(types.String)
		if !ok {
			resp.Error = function.NewArgumentFuncError(0, fmt.Sprintf(
				"Argument keys element %d has unexpected value type %s; expected string",
				index,
				attributeValueTypeName(element),
			))

			return
		}

		if value.IsNull() {
			resp.Error = function.NewArgumentFuncError(0, fmt.Sprintf(
				"Argument keys element %d must not be null", index,
			))

			return
		}

		if value.IsUnknown() {
			resp.Error = function.NewArgumentFuncError(0, fmt.Sprintf(
				"Argument keys element %d must be known before provider::cloudfucker::resources runs", index,
			))

			return
		}

		key := value.ValueString()
		if err := validateResourceMapKey(key); err != nil {
			resp.Error = function.NewArgumentFuncError(0, fmt.Sprintf(
				"Argument keys element %d %q %s", index, key, err,
			))

			return
		}

		if _, duplicate := seen[key]; duplicate {
			resp.Error = function.NewArgumentFuncError(0, fmt.Sprintf(
				"Argument keys element %d duplicates resource key %q", index, key,
			))

			return
		}

		seen[key] = struct{}{}
		validKeys = append(validKeys, key)
	}

	// Build the result only after every key has been validated, so failures
	// never expose a partially built map.
	result := make(map[string]string, len(validKeys))
	for _, key := range validKeys {
		result[key] = resourcesWildcardValue
	}

	resp.Error = resp.Result.Set(ctx, result)
}

// NewResourcesWithValuesFunction returns provider::cloudfucker::resources_with_values(values).
func NewResourcesWithValuesFunction() function.Function {
	return &resourcesWithValuesFunction{}
}

type resourcesWithValuesFunction struct{}

var _ function.Function = (*resourcesWithValuesFunction)(nil)

func (f *resourcesWithValuesFunction) Metadata(_ context.Context, _ function.MetadataRequest, resp *function.MetadataResponse) {
	resp.Name = resourcesWithValuesFunctionName
}

func (f *resourcesWithValuesFunction) Definition(_ context.Context, _ function.DefinitionRequest, resp *function.DefinitionResponse) {
	resp.Definition = function.Definition{
		Summary: "Build a Cloudflare token resource map with custom values.",
		Description: "Returns values unchanged as a map after validating every key. Keys must be complete " +
			"com.cloudflare.api.* or com.cloudflare.edge.* identifiers with a non-empty suffix and values must " +
			"be non-empty strings. Blank keys, malformed keys and empty values are rejected.",
		MarkdownDescription: "Returns the `values` map unchanged after validating its keys, for example " +
			"`provider::cloudfucker::resources_with_values({ \"com.cloudflare.api.account.0123456789abcdef\" = \"*\" })`.\n\n" +
			"Keys must be complete `com.cloudflare.api.*` or `com.cloudflare.edge.*` identifiers with a non-empty " +
			"suffix. The function does not add, remove or replace a prefix and does not restrict deeper key " +
			"segments to a hard-coded account, zone or scope list. Blank keys, keys containing whitespace or " +
			"control characters, and empty dot-separated segments are rejected; other non-whitespace characters " +
			"are accepted and JSON encoding handles escaping.\n\n" +
			"Values are passed through unchanged: any non-empty string is accepted, without enumerating read or " +
			"write values. Null values and empty strings are rejected. An empty `values` map returns an empty " +
			"map.\n\n" +
			"The result can be passed through `jsonencode(...)` to the `resources` field of a Cloudflare token " +
			"policy.",
		Parameters: []function.Parameter{
			function.MapParameter{
				Name:        "values",
				ElementType: types.StringType,
				Description: "Complete Cloudflare resource keys mapped to non-empty resource values.",
				// Null is rejected by OpenTofu as an invalid function
				// argument. Unknown and malformed values are validated by Run
				// so every failure carries an argument index. Run keeps its
				// null defense for direct calls.
				AllowNullValue:     false,
				AllowUnknownValues: true,
			},
		},
		Return: function.MapReturn{
			ElementType: types.StringType,
		},
	}
}

func (f *resourcesWithValuesFunction) Run(ctx context.Context, req function.RunRequest, resp *function.RunResponse) {
	var values types.Map

	if funcErr := req.Arguments.Get(ctx, &values); funcErr != nil {
		resp.Error = funcErr

		return
	}

	if values.IsNull() {
		resp.Error = function.NewArgumentFuncError(0, "Argument values is required and must not be null")

		return
	}

	if values.IsUnknown() {
		resp.Error = function.NewArgumentFuncError(0, "Argument values must be known before provider::cloudfucker::resources_with_values runs")

		return
	}

	elements := values.Elements()
	keys := make([]string, 0, len(elements))
	for key := range elements {
		keys = append(keys, key)
	}

	// Map iteration is unordered; sort keys so failures are deterministic
	// when more than one entry is invalid.
	slices.Sort(keys)

	validated := make(map[string]string, len(keys))

	for _, key := range keys {
		element := elements[key]

		stringValue, ok := element.(types.String)
		if !ok {
			resp.Error = function.NewArgumentFuncError(0, fmt.Sprintf(
				"Argument values key %q has unexpected value type %s; expected string",
				key,
				attributeValueTypeName(element),
			))

			return
		}

		if stringValue.IsNull() {
			resp.Error = function.NewArgumentFuncError(0, fmt.Sprintf(
				"Argument values key %q must not be null", key,
			))

			return
		}

		if stringValue.IsUnknown() {
			resp.Error = function.NewArgumentFuncError(0, fmt.Sprintf(
				"Argument values key %q must be known before provider::cloudfucker::resources_with_values runs", key,
			))

			return
		}

		if err := validateResourceMapKey(key); err != nil {
			resp.Error = function.NewArgumentFuncError(0, fmt.Sprintf(
				"Argument values key %q %s", key, err,
			))

			return
		}

		value := stringValue.ValueString()
		if value == "" {
			resp.Error = function.NewArgumentFuncError(0, fmt.Sprintf(
				"Argument values key %q must not be an empty string", key,
			))

			return
		}

		validated[key] = value
	}

	resp.Error = resp.Result.Set(ctx, validated)
}

// validateResourceMapKey accepts only complete Cloudflare resource identifiers.
// The suffix must be non-empty, must not contain empty dot-separated segments
// and must not contain whitespace or control characters. Deeper segments are
// intentionally not restricted to a hard-coded enumeration or character
// whitelist.
func validateResourceMapKey(key string) error {
	return validateCloudflareIdentifier(key)
}
