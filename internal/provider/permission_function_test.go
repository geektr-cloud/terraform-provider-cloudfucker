package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const zoneScope = "com.cloudflare.api.account.zone"
const accountScope = "com.cloudflare.api.account"
const r2Scope = "com.cloudflare.edge.r2.bucket"

func TestPermissionGroupsFunctionMetadataAndDefinition(t *testing.T) {
	f := NewPermissionGroupsFunction(newProviderState("dev", "1.19.0"))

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

	scopeParameter, ok := definition.Definition.Parameters[0].(function.StringParameter)
	if !ok || scopeParameter.Name != "scope" {
		t.Fatalf("parameter 0 = %#v", definition.Definition.Parameters[0])
	}

	namesParameter, ok := definition.Definition.Parameters[1].(function.ListParameter)
	if !ok || namesParameter.Name != "names" {
		t.Fatalf("parameter 1 = %#v", definition.Definition.Parameters[1])
	}

	if namesParameter.ElementType != types.StringType {
		t.Fatalf("names element type = %v", namesParameter.ElementType)
	}

	if !scopeParameter.AllowNullValue || !scopeParameter.AllowUnknownValues ||
		!namesParameter.AllowNullValue || !namesParameter.AllowUnknownValues {
		t.Fatal("parameters must handle null and unknown values explicitly")
	}

	listReturn, ok := definition.Definition.Return.(function.ListReturn)
	if !ok {
		t.Fatalf("return type = %T, want ListReturn", definition.Definition.Return)
	}

	objectType, ok := listReturn.ElementType.(types.ObjectType)
	if !ok {
		t.Fatalf("return element type = %T, want types.ObjectType", listReturn.ElementType)
	}

	if objectType.AttrTypes["id"] != types.StringType {
		t.Fatalf("return object id type = %v", objectType.AttrTypes["id"])
	}
}

func TestAccountPermissionGroupsFunctionDefinition(t *testing.T) {
	f := NewAccountPermissionGroupsFunction(newProviderState("dev", "1.19.0"))

	var metadata function.MetadataResponse
	f.Metadata(context.Background(), function.MetadataRequest{}, &metadata)

	if metadata.Name != accountPermissionGroupsFunctionName {
		t.Fatalf("name = %q", metadata.Name)
	}

	var definition function.DefinitionResponse
	f.Definition(context.Background(), function.DefinitionRequest{}, &definition)

	if definition.Diagnostics.HasError() {
		t.Fatalf("unexpected diagnostics: %v", definition.Diagnostics.Errors())
	}

	if len(definition.Definition.Parameters) != 3 {
		t.Fatalf("parameters = %d, want 3", len(definition.Definition.Parameters))
	}

	accountParameter, ok := definition.Definition.Parameters[0].(function.StringParameter)
	if !ok || accountParameter.Name != "account_id" {
		t.Fatalf("parameter 0 = %#v", definition.Definition.Parameters[0])
	}
}

func TestPermissionGroupsFunctionMatchesOrderAndScopes(t *testing.T) {
	var gotPath string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"success":true,"result":[
			{"id":"zone-read","name":"Zone Read","scopes":["com.cloudflare.api.account.zone"]},
			{"id":"dns-read","name":"DNS Read","scopes":["com.cloudflare.api.account.zone","com.cloudflare.edge.r2.bucket"]},
			{"id":"r2-bucket","name":"R2 Bucket","scopes":["com.cloudflare.edge.r2.bucket"]}
		]}`))
	}))
	defer server.Close()

	state := stateWithRuntime(t, testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "token-value"}))
	f := NewPermissionGroupsFunction(state)

	resp := runPermissionFunction(t, f,
		types.StringValue(zoneScope),
		permissionStringList("DNS Read", "Zone Read"),
	)

	ids := resultIDs(t, resp)
	if gotPath != "/user/tokens/permission_groups" {
		t.Fatalf("path = %q", gotPath)
	}

	if len(ids) != 2 || ids[0] != "dns-read" || ids[1] != "zone-read" {
		t.Fatalf("ids = %v", ids)
	}

	edgeResp := runPermissionFunction(t, f,
		types.StringValue(r2Scope),
		permissionStringList("R2 Bucket", "DNS Read"),
	)

	edgeIDs := resultIDs(t, edgeResp)
	if len(edgeIDs) != 2 || edgeIDs[0] != "r2-bucket" || edgeIDs[1] != "dns-read" {
		t.Fatalf("edge ids = %v", edgeIDs)
	}
}

func TestAccountPermissionGroupsFunctionUsesAccountPath(t *testing.T) {
	var gotPath string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"success":true,"result":[
			{"id":"zone-read","name":"Zone Read","scopes":["com.cloudflare.api.account.zone"]}
		]}`))
	}))
	defer server.Close()

	state := stateWithRuntime(t, testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "token-value"}))
	f := NewAccountPermissionGroupsFunction(state)

	resp := runPermissionFunction(t, f,
		types.StringValue("account-123"),
		types.StringValue(zoneScope),
		permissionStringList("Zone Read"),
	)

	ids := resultIDs(t, resp)
	if gotPath != "/accounts/account-123/tokens/permission_groups" {
		t.Fatalf("path = %q", gotPath)
	}

	if len(ids) != 1 || ids[0] != "zone-read" {
		t.Fatalf("ids = %v", ids)
	}
}

func TestPermissionGroupsFunctionNameMatchingIsCaseSensitive(t *testing.T) {
	server := catalogServer(t, `{"success":true,"result":[
		{"id":"zone-read","name":"Zone Read","scopes":["com.cloudflare.api.account.zone"]}
	]}`)
	defer server.Close()

	state := stateWithRuntime(t, testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "token-value"}))
	f := NewPermissionGroupsFunction(state)

	resp := runPermissionFunction(t, f,
		types.StringValue(zoneScope),
		permissionStringList("zone read"),
	)

	requireArgumentError(t, resp, 1, "was not found")
}

func TestPermissionGroupsFunctionRejectsMissingAndAmbiguousMatches(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		server := catalogServer(t, `{"success":true,"result":[
			{"id":"zone-read","name":"Zone Read","scopes":["com.cloudflare.api.account.zone"]}
		]}`)
		defer server.Close()

		state := stateWithRuntime(t, testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "token-value"}))
		f := NewPermissionGroupsFunction(state)

		resp := runPermissionFunction(t, f,
			types.StringValue(zoneScope),
			permissionStringList("Missing"),
		)

		requireArgumentError(t, resp, 1, "was not found")
	})

	t.Run("wrong scope", func(t *testing.T) {
		server := catalogServer(t, `{"success":true,"result":[
			{"id":"zone-read","name":"Zone Read","scopes":["com.cloudflare.api.account.zone"]}
		]}`)
		defer server.Close()

		state := stateWithRuntime(t, testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "token-value"}))
		f := NewPermissionGroupsFunction(state)

		resp := runPermissionFunction(t, f,
			types.StringValue(accountScope),
			permissionStringList("Zone Read"),
		)

		requireArgumentError(t, resp, 1, "was not found")
	})

	t.Run("ambiguous", func(t *testing.T) {
		server := catalogServer(t, `{"success":true,"result":[
			{"id":"one","name":"DNS Read","scopes":["com.cloudflare.api.account.zone"]},
			{"id":"two","name":"DNS Read","scopes":["com.cloudflare.api.account.zone"]}
		]}`)
		defer server.Close()

		state := stateWithRuntime(t, testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "token-value"}))
		f := NewPermissionGroupsFunction(state)

		resp := runPermissionFunction(t, f,
			types.StringValue(zoneScope),
			permissionStringList("DNS Read"),
		)

		requireArgumentError(t, resp, 1, "ambiguous")
	})
}

func TestPermissionGroupsFunctionRejectsInvalidNamesBeforeRequest(t *testing.T) {
	var requests atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
	}))
	defer server.Close()

	state := stateWithRuntime(t, testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "token-value"}))
	f := NewPermissionGroupsFunction(state)

	tests := []struct {
		name  string
		names attr.Value
		want  string
	}{
		{name: "duplicate", names: permissionStringList("DNS Read", "DNS Read"), want: "duplicate"},
		{name: "empty name", names: permissionStringList(""), want: "must not be empty"},
		{name: "null element", names: types.ListValueMust(types.StringType, []attr.Value{
			types.StringValue("DNS Read"),
			types.StringNull(),
		}), want: "element 1 must not be null"},
		{name: "unknown element", names: types.ListValueMust(types.StringType, []attr.Value{
			types.StringUnknown(),
		}), want: "element 0 must be known"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := runPermissionFunction(t, f, types.StringValue(zoneScope), tc.names)
			requireArgumentError(t, resp, 1, tc.want)
		})
	}

	if requests.Load() != 0 {
		t.Fatalf("invalid names triggered %d API requests, want 0", requests.Load())
	}
}

func TestPermissionGroupsFunctionEmptyNamesSkipsRequestAndCredentials(t *testing.T) {
	var requests atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
	}))
	defer server.Close()

	state := stateWithRuntime(t, testRuntime(t, server.URL, nil))
	f := NewPermissionGroupsFunction(state)

	resp := runPermissionFunction(t, f, types.StringValue(zoneScope), permissionStringList())

	if resp.Error != nil {
		t.Fatalf("unexpected function error: %s", resp.Error.Text)
	}

	ids := resultIDs(t, resp)
	if len(ids) != 0 {
		t.Fatalf("ids = %v, want empty", ids)
	}

	if requests.Load() != 0 {
		t.Fatalf("empty names triggered %d API requests, want 0", requests.Load())
	}
}

func TestPermissionGroupsFunctionRequiresCredentials(t *testing.T) {
	var requests atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
	}))
	defer server.Close()

	state := stateWithRuntime(t, testRuntime(t, server.URL, nil))
	f := NewPermissionGroupsFunction(state)

	resp := runPermissionFunction(t, f, types.StringValue(zoneScope), permissionStringList("Zone Read"))

	if resp.Error == nil || resp.Error.FunctionArgument != nil {
		t.Fatalf("expected a provider function error, got %#v", resp.Error)
	}

	if !strings.Contains(resp.Error.Text, "credentials") {
		t.Fatalf("error = %q", resp.Error.Text)
	}

	if requests.Load() != 0 {
		t.Fatalf("missing credentials triggered %d API requests, want 0", requests.Load())
	}
}

func TestAccountPermissionGroupsFunctionRejectsDotAccountIDsWithoutRequests(t *testing.T) {
	var requests atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
	}))
	defer server.Close()

	state := stateWithRuntime(t, testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "token-value"}))
	f := NewAccountPermissionGroupsFunction(state)

	for _, accountID := range []string{".", ".."} {
		t.Run(accountID, func(t *testing.T) {
			resp := runPermissionFunction(t, f,
				types.StringValue(accountID),
				types.StringValue(zoneScope),
				permissionStringList("Zone Read"),
			)

			requireArgumentError(t, resp, 0, "account_id")
		})
	}

	if requests.Load() != 0 {
		t.Fatalf("dot account IDs triggered %d API requests, want 0", requests.Load())
	}
}

func TestPermissionGroupsFunctionRejectsInvalidScopeSegments(t *testing.T) {
	f := NewPermissionGroupsFunction(newProviderState("dev", "1.19.0"))

	for _, scope := range []string{
		"",
		"account.zone",
		"com.cloudflare.api.",
		"com.cloudflare.edge.",
		"com.cloudflare.api..zone",
		"com.cloudflare.api.account..zone",
		"com.cloudflare.api.account.",
		"com.cloudflare.api.account.zone ",
		"com.cloudflare.api.account.zone\t",
		"com.cloudflare.api.account.zone\n",
		"com.cloudflare.api.account.zone\x00",
	} {
		t.Run(scope, func(t *testing.T) {
			resp := runPermissionFunction(t, f, types.StringValue(scope), permissionStringList())
			requireArgumentError(t, resp, 0, "scope")
		})
	}
}

func TestPermissionGroupsFunctionAcceptsFutureScopeCharacters(t *testing.T) {
	f := NewPermissionGroupsFunction(stateWithRuntime(t, testRuntime(t, "https://example.invalid", nil)))

	scope := "com.cloudflare.api.account.zone:group@value%plus+comma,zoné"
	resp := runPermissionFunction(t, f, types.StringValue(scope), permissionStringList())

	if resp.Error != nil {
		t.Fatalf("future-valid scope was rejected: %s", resp.Error.Text)
	}

	if ids := resultIDs(t, resp); len(ids) != 0 {
		t.Fatalf("ids = %v, want empty", ids)
	}
}

func TestPermissionGroupsFunctionRejectsNullAndUnknownArguments(t *testing.T) {
	name := permissionGroupsFunctionName

	tests := []struct {
		name  string
		args  []attr.Value
		index int64
		want  string
	}{
		{
			name:  "null scope",
			args:  []attr.Value{types.StringNull(), permissionStringList("DNS Read")},
			index: 0,
			want:  "Argument scope is required",
		},
		{
			name:  "unknown scope",
			args:  []attr.Value{types.StringUnknown(), permissionStringList("DNS Read")},
			index: 0,
			want:  "Argument scope must be known",
		},
		{
			name:  "null names",
			args:  []attr.Value{types.StringValue(zoneScope), types.ListNull(types.StringType)},
			index: 1,
			want:  "Argument names is required",
		},
		{
			name:  "unknown names",
			args:  []attr.Value{types.StringValue(zoneScope), types.ListUnknown(types.StringType)},
			index: 1,
			want:  "Argument names must be known",
		},
	}

	f := NewPermissionGroupsFunction(newProviderState("dev", "1.19.0"))

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := runPermissionFunction(t, f, tc.args...)
			requireArgumentError(t, resp, tc.index, tc.want)

			if !strings.Contains(resp.Error.Text, name) {
				t.Fatalf("error does not mention function name: %q", resp.Error.Text)
			}
		})
	}
}

func TestAccountPermissionGroupsFunctionRejectsNullAndUnknownAccountID(t *testing.T) {
	f := NewAccountPermissionGroupsFunction(newProviderState("dev", "1.19.0"))

	tests := []struct {
		name  string
		value types.String
		want  string
	}{
		{name: "null", value: types.StringNull(), want: "Argument account_id is required"},
		{name: "unknown", value: types.StringUnknown(), want: "Argument account_id must be known"},
		{name: "empty", value: types.StringValue(""), want: "must not be empty"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := runPermissionFunction(t, f,
				tc.value,
				types.StringValue(zoneScope),
				permissionStringList("Zone Read"),
			)
			requireArgumentError(t, resp, 0, tc.want)
		})
	}
}

func TestPermissionGroupsFunctionCatalogIsReusedAcrossCalls(t *testing.T) {
	var requests atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"success":true,"result":[
			{"id":"zone-read","name":"Zone Read","scopes":["com.cloudflare.api.account.zone"]},
			{"id":"dns-read","name":"DNS Read","scopes":["com.cloudflare.edge.r2.bucket"]}
		]}`))
	}))
	defer server.Close()

	state := stateWithRuntime(t, testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "token-value"}))
	f := NewPermissionGroupsFunction(state)

	first := runPermissionFunction(t, f, types.StringValue(zoneScope), permissionStringList("Zone Read"))
	resultIDs(t, first)

	second := runPermissionFunction(t, f, types.StringValue(r2Scope), permissionStringList("DNS Read"))
	resultIDs(t, second)

	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want 1", requests.Load())
	}
}

func TestPermissionGroupsFunctionRedactsAPIErrors(t *testing.T) {
	const secret = "function-secret-token"
	const body = "response body containing function-secret-token"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()

	state := stateWithRuntime(t, testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: secret}))
	f := NewPermissionGroupsFunction(state)

	resp := runPermissionFunction(t, f, types.StringValue(zoneScope), permissionStringList("Zone Read"))

	if resp.Error == nil {
		t.Fatal("expected a function error")
	}

	for _, forbidden := range []string{secret, body, "Forbidden"} {
		if strings.Contains(resp.Error.Text, forbidden) {
			t.Fatalf("function error leaked %q: %q", forbidden, resp.Error.Text)
		}
	}

	if !strings.Contains(resp.Error.Text, "status 403") {
		t.Fatalf("function error does not contain the numeric status: %q", resp.Error.Text)
	}
}

func TestPermissionGroupResultUsesObjectShape(t *testing.T) {
	server := catalogServer(t, `{"success":true,"result":[
		{"id":"zone-read","name":"Zone Read","scopes":["com.cloudflare.api.account.zone"]}
	]}`)
	defer server.Close()

	state := stateWithRuntime(t, testRuntime(t, server.URL, map[string]string{apiTokenSchemaKey: "token-value"}))
	f := NewPermissionGroupsFunction(state)

	resp := runPermissionFunction(t, f, types.StringValue(zoneScope), permissionStringList("Zone Read"))
	if resp.Error != nil {
		t.Fatalf("unexpected function error: %s", resp.Error.Text)
	}

	list, ok := resp.Result.Value().(types.List)
	if !ok {
		t.Fatalf("result type = %T", resp.Result.Value())
	}

	elements := list.Elements()
	if len(elements) != 1 {
		t.Fatalf("result elements = %d", len(elements))
	}

	object, ok := elements[0].(types.Object)
	if !ok {
		t.Fatalf("result element type = %T", elements[0])
	}

	attributes := object.Attributes()
	if len(attributes) != 1 {
		t.Fatalf("object attributes = %v", attributes)
	}

	if attributes["id"] != types.StringValue("zone-read") {
		t.Fatalf("id attribute = %#v", attributes["id"])
	}
}

func runPermissionFunction(t *testing.T, f function.Function, args ...attr.Value) *function.RunResponse {
	t.Helper()

	resp := &function.RunResponse{
		Result: function.NewResultData(types.ListNull(permissionGroupObjectType)),
	}

	f.Run(context.Background(), function.RunRequest{
		Arguments: function.NewArgumentsData(args),
	}, resp)

	return resp
}

func permissionStringList(values ...string) types.List {
	elements := make([]attr.Value, len(values))
	for index, value := range values {
		elements[index] = types.StringValue(value)
	}

	return types.ListValueMust(types.StringType, elements)
}

func resultIDs(t *testing.T, resp *function.RunResponse) []string {
	t.Helper()

	if resp.Error != nil {
		t.Fatalf("unexpected function error: %s", resp.Error.Text)
	}

	list, ok := resp.Result.Value().(types.List)
	if !ok {
		t.Fatalf("result type = %T", resp.Result.Value())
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

func requireArgumentError(t *testing.T, resp *function.RunResponse, index int64, want string) {
	t.Helper()

	if resp.Error == nil {
		t.Fatal("expected a function error")
	}

	if resp.Error.FunctionArgument == nil {
		t.Fatalf("error has no argument index: %q", resp.Error.Text)
	}

	if *resp.Error.FunctionArgument != index {
		t.Fatalf("argument index = %d, want %d (%q)", *resp.Error.FunctionArgument, index, resp.Error.Text)
	}

	if !strings.Contains(resp.Error.Text, want) {
		t.Fatalf("error = %q, want it to contain %q", resp.Error.Text, want)
	}
}

func stateWithRuntime(t *testing.T, runtime *providerRuntime) *providerState {
	t.Helper()

	state := newProviderState("dev", "1.19.0")
	state.setRuntime(runtime)

	return state
}

func catalogServer(t *testing.T, body string) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
}
