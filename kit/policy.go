package kit

import (
	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
)

// inWindowOverload is in_window's one overload: in_window(string) -> bool.
const inWindowOverload = "in_window_string"

// PolicyEnv is the CEL environment the app's policy expressions are checked
// in (design D3). They see two names:
//   - c, the candidate: c.source and c.class (strings), c.facts (the
//     candidate's facts) and c.op (its op's output, such as c.op.affects_me);
//   - in_window(name), whether the profile's window name is open now.
//
// in_window is only declared here, which is enough to type-check. To
// evaluate, extend the environment with InWindow.
func PolicyEnv() (*cel.Env, error) {
	return cel.NewEnv(
		cel.Variable("c", cel.MapType(cel.StringType, cel.DynType)),
		cel.Function("in_window",
			cel.Overload(inWindowOverload, []*cel.Type{cel.StringType}, cel.BoolType)),
	)
}

// InWindow binds in_window to open, which says whether the profile's window
// name is open at the runtime's now. Use it with Env.Extend.
func InWindow(open func(name string) bool) cel.EnvOption {
	return cel.Function("in_window",
		cel.Overload(inWindowOverload, []*cel.Type{cel.StringType}, cel.BoolType,
			cel.UnaryBinding(func(v ref.Val) ref.Val {
				name, ok := v.(types.String)
				if !ok {
					return types.MaybeNoSuchOverloadErr(v)
				}
				return types.Bool(open(string(name)))
			})))
}

// PolicyVars are the variables a policy expression sees for c (PolicyEnv).
func PolicyVars(c Candidate) map[string]any {
	facts, op := c.Facts, c.OpOut
	if facts == nil {
		facts = map[string]any{}
	}
	if op == nil {
		op = map[string]any{}
	}
	return map[string]any{"c": map[string]any{
		"source": c.Source,
		"class":  c.Class.String(),
		"facts":  facts,
		"op":     op,
	}}
}
