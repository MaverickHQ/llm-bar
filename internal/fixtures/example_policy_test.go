package fixtures

import (
	"testing"

	"cel.dev/cel-go/cel"

	"github.com/MaverickHQ/llm-bar/kit"
)

// TestExamplePolicyTypeChecks checks that both of the example app's
// policy.interrupt expressions compile, type-checked, in kit.PolicyEnv() as
// booleans (seam S1-0, design D3), and that the environment does check
// types: an expression that calls in_window with a number doesn't compile.
func TestExamplePolicyTypeChecks(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	env, err := kit.PolicyEnv()
	if err != nil {
		t.Fatal(err)
	}
	policy, _ := readExample(t)["policy"].(map[string]any)
	exprs, _ := policy["interrupt"].([]any)
	if len(exprs) != 2 {
		t.Fatalf("policy.interrupt has %d expressions; want 2", len(exprs))
	}
	for i, e := range exprs {
		src, _ := e.(string)
		ast, iss := env.Compile(src)
		if iss.Err() != nil {
			t.Errorf("policy.interrupt[%d] doesn't compile: %v\n%s", i, iss.Err(), src)
			continue
		}
		if ast.OutputType() != cel.BoolType {
			t.Errorf("policy.interrupt[%d] is %v; want bool", i, ast.OutputType())
		}
	}
	if _, iss := env.Compile(`in_window(1)`); iss.Err() == nil {
		t.Error("in_window(1) compiled; want a type error")
	}
}
