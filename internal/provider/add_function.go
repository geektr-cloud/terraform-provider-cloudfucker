package provider

import (
	"context"
	"math/big"

	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const addFunctionName = "add"

// NewAddFunction returns provider::cloudfucker::add(a, b).
func NewAddFunction() function.Function {
	return &addFunction{}
}

type addFunction struct{}

var _ function.Function = (*addFunction)(nil)

func (f *addFunction) Metadata(_ context.Context, _ function.MetadataRequest, resp *function.MetadataResponse) {
	resp.Name = addFunctionName
}

func (f *addFunction) Definition(_ context.Context, _ function.DefinitionRequest, resp *function.DefinitionResponse) {
	resp.Definition = function.Definition{
		Summary: "Add two numbers.",
		Description: "Returns the sum of a and b. Both arguments are required and must be known. " +
			"The sum is computed with arbitrary-precision floating point arithmetic and is never " +
			"converted through float64.",
		MarkdownDescription: "Returns the sum of `a` and `b`, for example `provider::cloudfucker::add(1, 2)` " +
			"returns `3`.\n\n" +
			"Both arguments are required and must be known when the function runs. The result is computed " +
			"with arbitrary-precision floating point arithmetic; values are never converted through `float64`, " +
			"so large integers and decimal fractions keep their precision.",
		Parameters: []function.Parameter{
			function.NumberParameter{
				Name:        "a",
				Description: "First addend.",
			},
			function.NumberParameter{
				Name:        "b",
				Description: "Second addend.",
			},
		},
		Return: function.NumberReturn{},
	}
}

func (f *addFunction) Run(ctx context.Context, req function.RunRequest, resp *function.RunResponse) {
	var a, b types.Number

	if funcErr := req.Arguments.Get(ctx, &a, &b); funcErr != nil {
		resp.Error = funcErr

		return
	}

	if a.IsNull() {
		resp.Error = function.NewArgumentFuncError(0, "Argument a is required and must not be null.")

		return
	}

	if b.IsNull() {
		resp.Error = function.NewArgumentFuncError(1, "Argument b is required and must not be null.")

		return
	}

	if a.IsUnknown() {
		resp.Error = function.NewArgumentFuncError(0, "Argument a must be known before provider::cloudfucker::add runs.")

		return
	}

	if b.IsUnknown() {
		resp.Error = function.NewArgumentFuncError(1, "Argument b must be known before provider::cloudfucker::add runs.")

		return
	}

	resp.Error = resp.Result.Set(ctx, types.NumberValue(addNumbers(a.ValueBigFloat(), b.ValueBigFloat())))
}

// addNumbers returns a+b without converting through float64. The result
// precision is one bit wider than the widest operand, which is enough to
// represent the exact sum of two binary floats of that precision in the common
// case; big.Float.Add rounds only when the operands' exponent range needs more
// bits than that.
func addNumbers(a, b *big.Float) *big.Float {
	precision := a.Prec()
	if b.Prec() > precision {
		precision = b.Prec()
	}

	sum := new(big.Float).SetPrec(precision + 1).SetMode(big.ToNearestEven)

	return sum.Add(a, b)
}
