package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	permissionGroupsFunctionName        = "permission_groups"
	accountPermissionGroupsFunctionName = "account_permission_groups"
)

var permissionGroupObjectType = types.ObjectType{
	AttrTypes: map[string]attr.Type{
		"id": types.StringType,
	},
}

// NewPermissionGroupsFunction returns provider::cloudfucker::permission_groups.
func NewPermissionGroupsFunction(state *providerState) function.Function {
	return &permissionGroupsFunction{state: state}
}

// NewAccountPermissionGroupsFunction returns
// provider::cloudfucker::account_permission_groups.
func NewAccountPermissionGroupsFunction(state *providerState) function.Function {
	return &permissionGroupsFunction{state: state, accountScoped: true}
}

type permissionGroupsFunction struct {
	state         *providerState
	accountScoped bool
}

var _ function.Function = (*permissionGroupsFunction)(nil)

func (f *permissionGroupsFunction) Metadata(
	_ context.Context,
	_ function.MetadataRequest,
	resp *function.MetadataResponse,
) {
	if f.accountScoped {
		resp.Name = accountPermissionGroupsFunctionName

		return
	}

	resp.Name = permissionGroupsFunctionName
}

func (f *permissionGroupsFunction) Definition(
	_ context.Context,
	_ function.DefinitionRequest,
	resp *function.DefinitionResponse,
) {
	parameters := []function.Parameter{
		function.StringParameter{
			Name:                "scope",
			Description:         "Full Cloudflare permission group scope identifier.",
			MarkdownDescription: "Full Cloudflare permission group scope identifier starting with `com.cloudflare.api.` or `com.cloudflare.edge.`.",
			AllowNullValue:      true,
			AllowUnknownValues:  true,
		},
		function.ListParameter{
			ElementType:         types.StringType,
			Name:                "names",
			Description:         "Permission group names to resolve.",
			MarkdownDescription: "Permission group names to resolve, matched case-sensitively and returned in the same order.",
			AllowNullValue:      true,
			AllowUnknownValues:  true,
		},
	}

	summary := "Resolve Cloudflare permission group IDs from names and scope."
	description := "Reads the Cloudflare user permission group catalog and returns the IDs of the requested " +
		"permission groups in the same order as `names`. Every name must match exactly one permission group " +
		"whose scopes contain `scope`."
	markdownDescription := "Reads the Cloudflare user permission group catalog and returns the IDs of the " +
		"requested permission groups in the same order as `names`.\n\n" +
		"`scope` must be a full identifier beginning with `com.cloudflare.api.` or `com.cloudflare.edge.`. " +
		"Names are matched case-sensitively against entries whose scopes contain `scope`. Missing names, " +
		"ambiguous names, empty names and duplicate names are errors."

	if f.accountScoped {
		summary = "Resolve Cloudflare account permission group IDs from names and scope."
		description = "Reads the Cloudflare permission group catalog for an account and returns the IDs of the " +
			"requested permission groups in the same order as `names`."
		markdownDescription = "Reads the Cloudflare permission group catalog for the given account and returns " +
			"the IDs of the requested permission groups in the same order as `names`.\n\n" +
			"`scope` must be a full identifier beginning with `com.cloudflare.api.` or `com.cloudflare.edge.`. " +
			"Names are matched case-sensitively against entries whose scopes contain `scope`. Missing names, " +
			"ambiguous names, empty names and duplicate names are errors."

		parameters = append([]function.Parameter{
			function.StringParameter{
				Name:                "account_id",
				Description:         "Cloudflare account identifier.",
				MarkdownDescription: "Cloudflare account identifier whose permission group catalog should be read.",
				AllowNullValue:      true,
				AllowUnknownValues:  true,
			},
		}, parameters...)
	}

	resp.Definition = function.Definition{
		Summary:             summary,
		Description:         description,
		MarkdownDescription: markdownDescription,
		Parameters:          parameters,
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
	name := permissionGroupsFunctionName
	if f.accountScoped {
		name = accountPermissionGroupsFunctionName
	}

	var (
		accountID types.String
		scope     types.String
		names     types.List
	)

	if f.accountScoped {
		if funcErr := req.Arguments.Get(ctx, &accountID, &scope, &names); funcErr != nil {
			resp.Error = funcErr

			return
		}
	} else {
		if funcErr := req.Arguments.Get(ctx, &scope, &names); funcErr != nil {
			resp.Error = funcErr

			return
		}
	}

	accountIDIndex := int64(0)
	scopeIndex := int64(0)
	namesIndex := int64(1)

	if f.accountScoped {
		if funcErr := validateKnownString(accountID, accountIDIndex, "account_id", name); funcErr != nil {
			resp.Error = funcErr

			return
		}

		if accountID.ValueString() == "" {
			resp.Error = function.NewArgumentFuncError(accountIDIndex, "Argument account_id must not be empty.")

			return
		}

		if accountID.ValueString() == "." || accountID.ValueString() == ".." {
			resp.Error = function.NewArgumentFuncError(
				accountIDIndex,
				"Argument account_id must not be a dot or dot-dot path segment.",
			)

			return
		}

		scopeIndex = 1
		namesIndex = 2
	}

	if funcErr := validateKnownString(scope, scopeIndex, "scope", name); funcErr != nil {
		resp.Error = funcErr

		return
	}

	if funcErr := validateScopeArgument(scope.ValueString(), scopeIndex); funcErr != nil {
		resp.Error = funcErr

		return
	}

	requestedNames, funcErr := validateNamesArgument(names, namesIndex, name)
	if funcErr != nil {
		resp.Error = funcErr

		return
	}

	if len(requestedNames) == 0 {
		resp.Error = resp.Result.Set(ctx, emptyPermissionGroupList())

		return
	}

	runtime, err := f.state.getRuntime(ctx)
	if err != nil {
		resp.Error = function.NewFuncError("Unable to initialize the Cloudflare API client: " + err.Error())

		return
	}

	if !runtime.client.credentials.present() {
		resp.Error = function.NewFuncError(
			"Cloudflare API credentials are not configured. Set api_token, api_key with email, or " +
				"api_user_service_key, or the corresponding environment variables.",
		)

		return
	}

	kind := catalogKindUser
	catalogAccountID := ""

	if f.accountScoped {
		kind = catalogKindAccount
		catalogAccountID = accountID.ValueString()
	}

	catalog, err := runtime.permissionCatalog(ctx, kind, catalogAccountID)
	if err != nil {
		resp.Error = function.NewFuncError("Unable to read the Cloudflare permission group catalog: " + err.Error())

		return
	}

	values := make([]attr.Value, 0, len(requestedNames))

	for index, requestedName := range requestedNames {
		var matches []permissionGroup

		for _, entry := range catalog {
			if entry.Name == requestedName && containsScope(entry.Scopes, scope.ValueString()) {
				matches = append(matches, entry)
			}
		}

		switch len(matches) {
		case 0:
			resp.Error = function.NewArgumentFuncError(
				namesIndex,
				fmt.Sprintf(
					"Permission group %q with scope %q was not found in the %s permission group catalog (names element %d).",
					requestedName,
					scope.ValueString(),
					catalogKindDescription(kind),
					index,
				),
			)

			return
		case 1:
			values = append(values, types.ObjectValueMust(permissionGroupObjectType.AttrTypes, map[string]attr.Value{
				"id": types.StringValue(matches[0].ID),
			}))
		default:
			resp.Error = function.NewArgumentFuncError(
				namesIndex,
				fmt.Sprintf(
					"Permission group name %q with scope %q is ambiguous: the %s permission group catalog "+
						"returned %d matching entries (names element %d).",
					requestedName,
					scope.ValueString(),
					catalogKindDescription(kind),
					len(matches),
					index,
				),
			)

			return
		}
	}

	resp.Error = resp.Result.Set(ctx, types.ListValueMust(permissionGroupObjectType, values))
}

func validateKnownString(
	value types.String,
	index int64,
	argumentName string,
	functionName string,
) *function.FuncError {
	if value.IsNull() {
		return function.NewArgumentFuncError(
			index,
			fmt.Sprintf(
				"Argument %s is required and must not be null when provider::cloudfucker::%s runs.",
				argumentName,
				functionName,
			),
		)
	}

	if value.IsUnknown() {
		return function.NewArgumentFuncError(
			index,
			fmt.Sprintf("Argument %s must be known before provider::cloudfucker::%s runs.", argumentName, functionName),
		)
	}

	return nil
}

func validateScopeArgument(scope string, index int64) *function.FuncError {
	if err := validateCloudflareIdentifier(scope); err != nil {
		return function.NewArgumentFuncError(
			index,
			"Argument scope must be a full Cloudflare permission group scope: "+err.Error()+".",
		)
	}

	return nil
}

func validateNamesArgument(
	names types.List,
	index int64,
	functionName string,
) ([]string, *function.FuncError) {
	if names.IsNull() {
		return nil, function.NewArgumentFuncError(
			index,
			fmt.Sprintf(
				"Argument names is required and must not be null when provider::cloudfucker::%s runs.",
				functionName,
			),
		)
	}

	if names.IsUnknown() {
		return nil, function.NewArgumentFuncError(
			index,
			fmt.Sprintf("Argument names must be known before provider::cloudfucker::%s runs.", functionName),
		)
	}

	elements := names.Elements()
	namesList := make([]string, 0, len(elements))
	seen := make(map[string]struct{}, len(elements))

	for elementIndex, element := range elements {
		value, ok := element.(types.String)
		if !ok {
			return nil, function.NewArgumentFuncError(
				index,
				fmt.Sprintf("Argument names element %d must be a string.", elementIndex),
			)
		}

		if value.IsNull() {
			return nil, function.NewArgumentFuncError(
				index,
				fmt.Sprintf("Argument names element %d must not be null.", elementIndex),
			)
		}

		if value.IsUnknown() {
			return nil, function.NewArgumentFuncError(
				index,
				fmt.Sprintf("Argument names element %d must be known before the function runs.", elementIndex),
			)
		}

		name := value.ValueString()
		if name == "" {
			return nil, function.NewArgumentFuncError(
				index,
				fmt.Sprintf("Argument names element %d must not be empty.", elementIndex),
			)
		}

		if _, duplicate := seen[name]; duplicate {
			return nil, function.NewArgumentFuncError(
				index,
				fmt.Sprintf("Argument names contains duplicate permission group name %q at element %d.", name, elementIndex),
			)
		}

		seen[name] = struct{}{}
		namesList = append(namesList, name)
	}

	return namesList, nil
}

func containsScope(scopes []string, scope string) bool {
	for _, candidate := range scopes {
		if candidate == scope {
			return true
		}
	}

	return false
}

func catalogKindDescription(kind catalogKind) string {
	if kind == catalogKindAccount {
		return "account"
	}

	return "user"
}

func emptyPermissionGroupList() types.List {
	return types.ListValueMust(permissionGroupObjectType, []attr.Value{})
}
