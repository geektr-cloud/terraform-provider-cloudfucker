package provider

import (
	"context"
	"fmt"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const permissionGroupsFunctionName = "permission_groups"

var permissionGroupObjectType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"id": types.StringType,
	},
}

var permissionGroupNamesType = types.ListType{
	ElemType: types.StringType,
}

// NewPermissionGroupsFunction returns provider::cloudfucker::permission_groups.
func NewPermissionGroupsFunction() function.Function {
	return &permissionGroupsFunction{}
}

type permissionGroupsFunction struct{}

var _ function.Function = (*permissionGroupsFunction)(nil)

func (f *permissionGroupsFunction) Metadata(
	_ context.Context,
	_ function.MetadataRequest,
	resp *function.MetadataResponse,
) {
	resp.Name = permissionGroupsFunctionName
}

func (f *permissionGroupsFunction) Definition(
	_ context.Context,
	_ function.DefinitionRequest,
	resp *function.DefinitionResponse,
) {
	resp.Definition = function.Definition{
		Summary: "Resolve Cloudflare permission group IDs from a permission group catalog.",
		Description: "Reads the result of a Cloudflare permission group list data source and returns the IDs " +
			"of the requested permission groups. Requests are grouped by full scope identifiers; names are " +
			"matched case-sensitively against entries whose scopes contain the scope and are returned in " +
			"request order within each scope. Missing names, ambiguous names, empty names and duplicate names " +
			"within one scope are errors.",
		MarkdownDescription: "Reads the `result` attribute of a Cloudflare permission group list data source " +
			"object and returns a `list(object({ id = string }))` of the requested permission groups.\n\n" +
			"`catalog` accepts either `data.cloudflare_api_token_permission_groups_list` or " +
			"`data.cloudflare_account_api_token_permission_groups_list`, or any object with a compatible " +
			"`result` collection. `result` and each entry's `scopes` may be a list, set or tuple, so both HCL " +
			"list literals and `jsondecode(...)` values are accepted. Additional object and entry attributes " +
			"are ignored.\n\n" +
			"`requests` maps each full `com.cloudflare.api.*` or `com.cloudflare.edge.*` scope to the " +
			"permission group names requested for that scope, for example " +
			"`{ \"com.cloudflare.api.account\" = [\"D1 Edit\", \"Workers KV Storage Edit\"] }`. Scopes are " +
			"processed in sorted order and names keep their order within a scope. Names are matched " +
			"case-sensitively against entries whose `scopes` contain the scope. Missing names, ambiguous " +
			"names, empty names, duplicate names within one scope, null values and malformed scope keys are " +
			"errors. An empty `requests` map returns an empty list; a scope with no names contributes no entries.\n\n" +
			"Unknown `catalog` values, unknown `result` values, unknown consumed entry fields (`id`, `name`, " +
			"`scopes`) and unknown request values return an unknown list so that the data source can resolve " +
			"them before the function is evaluated. Unknown ignored fields such as `category`, `is_selectable` " +
			"or other top-level catalog attributes do not affect the result.",
		Parameters: []function.Parameter{
			function.DynamicParameter{
				Name:                "catalog",
				Description:         "Cloudflare permission group list data source object.",
				MarkdownDescription: "A Cloudflare permission group list data source object, such as `data.cloudflare_api_token_permission_groups_list.all`. The function reads its `result` collection.",
				// Null is rejected by OpenTofu as an invalid function
				// argument. Unknown values are handled explicitly so they
				// produce a typed unknown result. Run keeps its null defense
				// for direct calls.
				AllowNullValue:     false,
				AllowUnknownValues: true,
			},
			function.MapParameter{
				Name:        "requests",
				ElementType: permissionGroupNamesType,
				Description: "Permission group names keyed by full scope identifier.",
				MarkdownDescription: "Map of full `com.cloudflare.api.*` or `com.cloudflare.edge.*` scope " +
					"identifiers to the permission group names requested for that scope.",
				// Null is rejected by OpenTofu as an invalid function
				// argument. Unknown values are handled explicitly. Run keeps
				// its null defense for direct calls.
				AllowNullValue:     false,
				AllowUnknownValues: true,
			},
		},
		Return: function.ListReturn{
			ElementType: permissionGroupObjectType,
		},
	}
}

func (f *permissionGroupsFunction) Run(
	ctx context.Context,
	req function.RunRequest,
	resp *function.RunResponse,
) {
	var (
		catalog  attr.Value
		requests types.Map
	)

	if funcErr := req.Arguments.Get(ctx, &catalog, &requests); funcErr != nil {
		resp.Error = funcErr

		return
	}

	if catalog == nil || catalog.IsNull() {
		resp.Error = function.NewArgumentFuncError(
			0,
			"Argument catalog is required and must not be null",
		)

		return
	}

	if catalog.IsUnknown() {
		resp.Error = setUnknownPermissionGroupResult(ctx, resp)

		return
	}

	catalogValue := catalog
	if dynamic, ok := catalogValue.(types.Dynamic); ok {
		catalogValue = dynamic.UnderlyingValue()
	}

	if catalogValue == nil {
		// A known dynamic without an underlying value cannot be decoded. Treat
		// it like an unknown value rather than panicking.
		resp.Error = setUnknownPermissionGroupResult(ctx, resp)

		return
	}

	if catalogValue.IsNull() {
		resp.Error = function.NewArgumentFuncError(
			0,
			"Argument catalog is required and must not be null",
		)

		return
	}

	if catalogValue.IsUnknown() {
		resp.Error = setUnknownPermissionGroupResult(ctx, resp)

		return
	}

	catalogObject, ok := catalogValue.(types.Object)
	if !ok {
		resp.Error = function.NewArgumentFuncError(0, fmt.Sprintf(
			"Argument catalog must be an object with a result attribute; got %s",
			attributeValueTypeName(catalogValue),
		))

		return
	}

	entries, unknown, funcErr := decodePermissionGroupCatalog(catalogObject)
	if funcErr != nil {
		resp.Error = funcErr

		return
	}

	if unknown {
		resp.Error = setUnknownPermissionGroupResult(ctx, resp)

		return
	}

	switch {
	case requests.IsNull():
		resp.Error = function.NewArgumentFuncError(
			1,
			"Argument requests is required and must not be null",
		)

		return
	case requests.IsUnknown():
		resp.Error = setUnknownPermissionGroupResult(ctx, resp)

		return
	}

	decoded, unknown, funcErr := decodePermissionGroupRequests(requests)
	if funcErr != nil {
		resp.Error = funcErr

		return
	}

	if unknown {
		resp.Error = setUnknownPermissionGroupResult(ctx, resp)

		return
	}

	values := make([]attr.Value, 0)

	for _, request := range decoded {
		for _, requestedName := range request.names {
			var (
				match *permissionGroupCatalogEntry
				count int
			)

			for index := range entries {
				entry := &entries[index]
				if entry.name == requestedName && containsScope(entry.scopes, request.scope) {
					match = entry
					count++
				}
			}

			switch count {
			case 0:
				resp.Error = function.NewArgumentFuncError(1, fmt.Sprintf(
					"Permission group name %q with scope %q was not found in the permission group catalog",
					requestedName,
					request.scope,
				))

				return
			case 1:
				values = append(values, types.ObjectValueMust(permissionGroupObjectType.AttrTypes, map[string]attr.Value{
					"id": types.StringValue(match.id),
				}))
			default:
				resp.Error = function.NewArgumentFuncError(1, fmt.Sprintf(
					"Permission group name %q with scope %q is ambiguous: the permission group catalog "+
						"returned %d matching entries",
					requestedName,
					request.scope,
					count,
				))

				return
			}
		}
	}

	resp.Error = resp.Result.Set(ctx, types.ListValueMust(permissionGroupObjectType, values))
}

type permissionGroupCatalogEntry struct {
	id     string
	name   string
	scopes []string
}

type permissionGroupRequest struct {
	scope string
	names []string
}

func decodePermissionGroupCatalog(
	catalog types.Object,
) ([]permissionGroupCatalogEntry, bool, *function.FuncError) {
	resultValue, ok := catalog.Attributes()["result"]
	if !ok || resultValue == nil {
		return nil, false, function.NewArgumentFuncError(
			0,
			"Argument catalog must contain a result attribute",
		)
	}

	if resultValue.IsNull() {
		return nil, false, function.NewArgumentFuncError(
			0,
			"Argument catalog result must not be null",
		)
	}

	if resultValue.IsUnknown() {
		return nil, true, nil
	}

	elements, ok := collectionElements(resultValue)
	if !ok {
		return nil, false, function.NewArgumentFuncError(0, fmt.Sprintf(
			"Argument catalog result must be a list, set or tuple of objects; got %s",
			attributeValueTypeName(resultValue),
		))
	}

	entries := make([]permissionGroupCatalogEntry, 0, len(elements))

	for index, element := range elements {
		if element == nil || element.IsNull() {
			return nil, false, function.NewArgumentFuncError(0, fmt.Sprintf(
				"Argument catalog result element %d must not be null",
				index,
			))
		}

		if element.IsUnknown() {
			return nil, true, nil
		}

		entryObject, ok := element.(types.Object)
		if !ok {
			return nil, false, function.NewArgumentFuncError(0, fmt.Sprintf(
				"Argument catalog result element %d must be an object; got %s",
				index,
				attributeValueTypeName(element),
			))
		}

		entry, unknown, funcErr := decodePermissionGroupCatalogEntry(entryObject, index)
		if funcErr != nil {
			return nil, false, funcErr
		}

		if unknown {
			return nil, true, nil
		}

		entries = append(entries, entry)
	}

	return entries, false, nil
}

func decodePermissionGroupCatalogEntry(
	entry types.Object,
	index int,
) (permissionGroupCatalogEntry, bool, *function.FuncError) {
	id, unknown, funcErr := decodePermissionGroupCatalogString(entry, index, "id")
	if funcErr != nil || unknown {
		return permissionGroupCatalogEntry{}, unknown, funcErr
	}

	name, unknown, funcErr := decodePermissionGroupCatalogString(entry, index, "name")
	if funcErr != nil || unknown {
		return permissionGroupCatalogEntry{}, unknown, funcErr
	}

	scopesValue, ok := entry.Attributes()["scopes"]
	if !ok || scopesValue == nil {
		return permissionGroupCatalogEntry{}, false, function.NewArgumentFuncError(0, fmt.Sprintf(
			"Argument catalog result element %d must contain scopes",
			index,
		))
	}

	if scopesValue.IsNull() {
		return permissionGroupCatalogEntry{}, false, function.NewArgumentFuncError(0, fmt.Sprintf(
			"Argument catalog result element %d scopes must not be null",
			index,
		))
	}

	if scopesValue.IsUnknown() {
		return permissionGroupCatalogEntry{}, true, nil
	}

	scopeElements, ok := collectionElements(scopesValue)
	if !ok {
		return permissionGroupCatalogEntry{}, false, function.NewArgumentFuncError(0, fmt.Sprintf(
			"Argument catalog result element %d scopes must be a list, set or tuple of strings; got %s",
			index,
			attributeValueTypeName(scopesValue),
		))
	}

	scopes := make([]string, 0, len(scopeElements))

	for scopeIndex, scopeElement := range scopeElements {
		if scopeElement == nil || scopeElement.IsNull() {
			return permissionGroupCatalogEntry{}, false, function.NewArgumentFuncError(0, fmt.Sprintf(
				"Argument catalog result element %d scopes element %d must not be null",
				index,
				scopeIndex,
			))
		}

		if scopeElement.IsUnknown() {
			return permissionGroupCatalogEntry{}, true, nil
		}

		scopeValue, ok := scopeElement.(types.String)
		if !ok {
			return permissionGroupCatalogEntry{}, false, function.NewArgumentFuncError(0, fmt.Sprintf(
				"Argument catalog result element %d scopes element %d must be a string; got %s",
				index,
				scopeIndex,
				attributeValueTypeName(scopeElement),
			))
		}

		scopes = append(scopes, scopeValue.ValueString())
	}

	return permissionGroupCatalogEntry{
		id:     id,
		name:   name,
		scopes: scopes,
	}, false, nil
}

func decodePermissionGroupCatalogString(
	entry types.Object,
	index int,
	attribute string,
) (string, bool, *function.FuncError) {
	value, ok := entry.Attributes()[attribute]
	if !ok || value == nil {
		return "", false, function.NewArgumentFuncError(0, fmt.Sprintf(
			"Argument catalog result element %d must contain %s",
			index,
			attribute,
		))
	}

	if value.IsNull() {
		return "", false, function.NewArgumentFuncError(0, fmt.Sprintf(
			"Argument catalog result element %d %s must not be null",
			index,
			attribute,
		))
	}

	if value.IsUnknown() {
		return "", true, nil
	}

	stringValue, ok := value.(types.String)
	if !ok {
		return "", false, function.NewArgumentFuncError(0, fmt.Sprintf(
			"Argument catalog result element %d %s must be a string; got %s",
			index,
			attribute,
			attributeValueTypeName(value),
		))
	}

	return stringValue.ValueString(), false, nil
}

func decodePermissionGroupRequests(
	requests types.Map,
) ([]permissionGroupRequest, bool, *function.FuncError) {
	elements := requests.Elements()
	scopes := make([]string, 0, len(elements))

	for scope := range elements {
		scopes = append(scopes, scope)
	}

	// Map iteration is unordered. Processing scopes in sorted order keeps both
	// the result order and any reported error deterministic.
	slices.Sort(scopes)

	decoded := make([]permissionGroupRequest, 0, len(scopes))

	for _, scope := range scopes {
		if err := validateCloudflareIdentifier(scope); err != nil {
			return nil, false, function.NewArgumentFuncError(1, fmt.Sprintf(
				"Argument requests scope key %q must be a full Cloudflare permission group scope: %s",
				scope,
				err,
			))
		}

		value := elements[scope]
		if value == nil || value.IsNull() {
			return nil, false, function.NewArgumentFuncError(1, fmt.Sprintf(
				"Argument requests value for scope %q must not be null",
				scope,
			))
		}

		if value.IsUnknown() {
			return nil, true, nil
		}

		namesList, ok := value.(types.List)
		if !ok {
			return nil, false, function.NewArgumentFuncError(1, fmt.Sprintf(
				"Argument requests value for scope %q must be a list of strings; got %s",
				scope,
				attributeValueTypeName(value),
			))
		}

		names, unknown, funcErr := decodePermissionGroupNames(namesList, scope)
		if funcErr != nil {
			return nil, false, funcErr
		}

		if unknown {
			return nil, true, nil
		}

		decoded = append(decoded, permissionGroupRequest{
			scope: scope,
			names: names,
		})
	}

	return decoded, false, nil
}

func decodePermissionGroupNames(
	names types.List,
	scope string,
) ([]string, bool, *function.FuncError) {
	elements := names.Elements()
	decoded := make([]string, 0, len(elements))
	seen := make(map[string]struct{}, len(elements))

	for index, element := range elements {
		if element == nil || element.IsNull() {
			return nil, false, function.NewArgumentFuncError(1, fmt.Sprintf(
				"Argument requests value for scope %q element %d must not be null",
				scope,
				index,
			))
		}

		if element.IsUnknown() {
			return nil, true, nil
		}

		stringValue, ok := element.(types.String)
		if !ok {
			return nil, false, function.NewArgumentFuncError(1, fmt.Sprintf(
				"Argument requests value for scope %q element %d must be a string; got %s",
				scope,
				index,
				attributeValueTypeName(element),
			))
		}

		name := stringValue.ValueString()
		if name == "" {
			return nil, false, function.NewArgumentFuncError(1, fmt.Sprintf(
				"Argument requests value for scope %q element %d must not be empty",
				scope,
				index,
			))
		}

		if _, duplicate := seen[name]; duplicate {
			return nil, false, function.NewArgumentFuncError(1, fmt.Sprintf(
				"Argument requests value for scope %q contains duplicate permission group name %q at element %d",
				scope,
				name,
				index,
			))
		}

		seen[name] = struct{}{}
		decoded = append(decoded, name)
	}

	return decoded, false, nil
}

// collectionElements returns the elements of a list, set or tuple. The official
// data sources return lists, while HCL list literals and jsondecode results are
// tuples, and callers may supply sets; all three carry the same element values.
func collectionElements(value attr.Value) ([]attr.Value, bool) {
	switch collection := value.(type) {
	case types.List:
		return collection.Elements(), true
	case types.Set:
		return collection.Elements(), true
	case types.Tuple:
		return collection.Elements(), true
	default:
		return nil, false
	}
}

// attributeValueTypeName returns a Terraform-facing type name so function
// errors do not expose terraform-plugin-framework basetypes type names.
func attributeValueTypeName(value attr.Value) string {
	switch value.(type) {
	case nil:
		return "null"
	case types.String:
		return "string"
	case types.Bool:
		return "bool"
	case types.Number, types.Int64, types.Float64, types.Int32, types.Float32:
		return "number"
	case types.List:
		return "list"
	case types.Set:
		return "set"
	case types.Tuple:
		return "tuple"
	case types.Map:
		return "map"
	case types.Object:
		return "object"
	case types.Dynamic:
		return "dynamic"
	default:
		return "unknown value"
	}
}

func containsScope(scopes []string, scope string) bool {
	for _, candidate := range scopes {
		if candidate == scope {
			return true
		}
	}

	return false
}

func setUnknownPermissionGroupResult(ctx context.Context, resp *function.RunResponse) *function.FuncError {
	return resp.Result.Set(ctx, types.ListUnknown(permissionGroupObjectType))
}
