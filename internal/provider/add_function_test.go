package provider

import (
	"context"
	"math/big"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// numberFromDecimal parses a decimal string with the same arbitrary precision
// Terraform uses internally, so tests never build values through float64.
func numberFromDecimal(t *testing.T, value string) types.Number {
	t.Helper()

	parsed, _, err := big.ParseFloat(value, 10, 512, big.ToNearestEven)
	if err != nil {
		t.Fatalf("parsing number %q: %v", value, err)
	}

	return types.NumberValue(parsed)
}

func runAdd(t *testing.T, a, b attr.Value) *function.RunResponse {
	t.Helper()

	resp := &function.RunResponse{
		Result: function.NewResultData(types.NumberUnknown()),
	}

	NewAddFunction().Run(context.Background(), function.RunRequest{
		Arguments: function.NewArgumentsData([]attr.Value{a, b}),
	}, resp)

	return resp
}

func resultNumber(t *testing.T, resp *function.RunResponse) *big.Float {
	t.Helper()

	if resp.Error != nil {
		t.Fatalf("unexpected function error: %s", resp.Error.Text)
	}

	value, ok := resp.Result.Value().(types.Number)
	if !ok {
		t.Fatalf("result type = %T, want types.Number", resp.Result.Value())
	}

	if value.IsNull() || value.IsUnknown() {
		t.Fatalf("result = %v, want a known number", value)
	}

	return value.ValueBigFloat()
}

func TestAddFunctionMetadata(t *testing.T) {
	f := NewAddFunction()

	var resp function.MetadataResponse
	f.Metadata(context.Background(), function.MetadataRequest{}, &resp)

	if resp.Name != "add" {
		t.Fatalf("Name = %q, want add", resp.Name)
	}
}

func TestAddFunctionDefinition(t *testing.T) {
	f := NewAddFunction()

	var resp function.DefinitionResponse
	f.Definition(context.Background(), function.DefinitionRequest{}, &resp)

	if resp.Diagnostics.HasError() {
		t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics.Errors())
	}

	def := resp.Definition

	if len(def.Parameters) != 2 {
		t.Fatalf("parameters = %d, want 2", len(def.Parameters))
	}

	for index, want := range []string{"a", "b"} {
		param, ok := def.Parameters[index].(function.NumberParameter)
		if !ok {
			t.Fatalf("parameter %d type = %T, want NumberParameter", index, def.Parameters[index])
		}

		if param.Name != want {
			t.Fatalf("parameter %d name = %q, want %q", index, param.Name, want)
		}

		if param.AllowNullValue {
			t.Fatalf("parameter %q allows null values, want required", param.Name)
		}

		if param.AllowUnknownValues {
			t.Fatalf("parameter %q allows unknown values, want required", param.Name)
		}
	}

	if _, ok := def.Return.(function.NumberReturn); !ok {
		t.Fatalf("return type = %T, want NumberReturn", def.Return)
	}

	for _, want := range []string{"sum", "arbitrary-precision", "float64"} {
		if !strings.Contains(def.MarkdownDescription, want) {
			t.Fatalf("definition does not contain %q: %q", want, def.MarkdownDescription)
		}
	}
}

func TestAddFunctionRun(t *testing.T) {
	tests := []struct {
		name string
		a    string
		b    string
		want string
	}{
		{name: "positive integers", a: "1", b: "2", want: "3"},
		{name: "decimal fractions", a: "1.5", b: "2.25", want: "3.75"},
		{name: "negative fraction", a: "-2.5", b: "1.25", want: "-1.25"},
		{name: "both negative", a: "-1.5", b: "-2.25", want: "-3.75"},
		{name: "zero plus zero", a: "0", b: "0", want: "0"},
		{name: "zero plus negative", a: "0", b: "-7.5", want: "-7.5"},
		{name: "additive inverse", a: "-3", b: "3", want: "0"},
		{
			name: "integer beyond float64 precision",
			a:    "9007199254740992",
			b:    "1",
			want: "9007199254740993",
		},
		{
			name: "large power of two",
			a:    "1267650600228229401496703205376",
			b:    "1267650600228229401496703205376",
			want: "2535301200456458802993406410752",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := resultNumber(t, runAdd(t,
				numberFromDecimal(t, tc.a),
				numberFromDecimal(t, tc.b),
			))

			want := numberFromDecimal(t, tc.want)
			if got.Cmp(want.ValueBigFloat()) != 0 {
				t.Fatalf("add(%s, %s) = %s, want %s", tc.a, tc.b, got.Text('g', -1), tc.want)
			}
		})
	}
}

// TestAddFunctionRetainsDecimalPrecision proves that decimal inputs are not
// rounded through float64: the exact 512-bit sum of 0.1 and 0.2 must stay
// within a far tighter tolerance than a float64 result could.
func TestAddFunctionRetainsDecimalPrecision(t *testing.T) {
	got := resultNumber(t, runAdd(t,
		numberFromDecimal(t, "0.1"),
		numberFromDecimal(t, "0.2"),
	))

	gotRat, _ := got.Rat(nil)
	if gotRat == nil {
		t.Fatal("result cannot be represented as a finite rational")
	}

	diff := new(big.Rat).Sub(gotRat, big.NewRat(3, 10))
	diff.Abs(diff)

	tolerance := new(big.Rat).SetFrac(
		big.NewInt(1),
		new(big.Int).Exp(big.NewInt(10), big.NewInt(100), nil),
	)

	if diff.Cmp(tolerance) >= 0 {
		t.Fatalf("add(0.1, 0.2) differs from 0.3 by %s, want less than 1e-100", diff.RatString())
	}
}

func TestAddFunctionRejectsNullArguments(t *testing.T) {
	tests := []struct {
		name string
		a    attr.Value
		b    attr.Value
		want string
	}{
		{
			name: "null a",
			a:    types.NumberNull(),
			b:    numberFromDecimal(t, "2"),
			want: "Argument a is required",
		},
		{
			name: "null b",
			a:    numberFromDecimal(t, "1"),
			b:    types.NumberNull(),
			want: "Argument b is required",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := runAdd(t, tc.a, tc.b)

			if resp.Error == nil {
				t.Fatal("expected a function error for a null argument")
			}

			if !strings.Contains(resp.Error.Text, tc.want) {
				t.Fatalf("error = %q, want it to contain %q", resp.Error.Text, tc.want)
			}
		})
	}
}

func TestAddFunctionRejectsUnknownArguments(t *testing.T) {
	tests := []struct {
		name string
		a    attr.Value
		b    attr.Value
		want string
	}{
		{
			name: "unknown a",
			a:    types.NumberUnknown(),
			b:    numberFromDecimal(t, "2"),
			want: "Argument a must be known",
		},
		{
			name: "unknown b",
			a:    numberFromDecimal(t, "1"),
			b:    types.NumberUnknown(),
			want: "Argument b must be known",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := runAdd(t, tc.a, tc.b)

			if resp.Error == nil {
				t.Fatal("expected a function error for an unknown argument")
			}

			if !strings.Contains(resp.Error.Text, tc.want) {
				t.Fatalf("error = %q, want it to contain %q", resp.Error.Text, tc.want)
			}
		})
	}
}
