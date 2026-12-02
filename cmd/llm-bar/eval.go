package main

import (
	"context"
	"flag"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/MaverickHQ/llm-bar/eval"
	"github.com/MaverickHQ/llm-bar/internal/fakellm"
	"github.com/MaverickHQ/llm-bar/llm/client"
)

// evalSynopsis is eval's usage, after "llm-bar ".
const evalSynopsis = "eval <op> --pack <pack> [-c <app.toml>] [--answers <file>] [--live]"

// eval is lane eval's (task 13.2).
var evalCmd = command{"eval", []string{
	evalSynopsis,
	"Score an op on its pack's eval set, on the board's caps: agreement, the beep decision's agreement, the lines grounding and fit rejected, p50, p95, tokens and cost. Without --live, the fake LLM gives the recorded answers.",
}, runEval}

// runEval scores an op on a pack's eval set (R11.2). It's run from the
// repository's root: the set is eval/sets/<pack>/cases.jsonl, the recorded
// answers are eval/sets/<pack>/<op>.fakellm.jsonl (a fakellm script), and
// the op's model, effort and prices come from the example app.
func runEval(c *cli, args []string) int {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(c.stderr, "usage: llm-bar "+evalSynopsis)
		return 2
	}
	op := args[0]
	fs := flag.NewFlagSet("eval", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	pack := fs.String("pack", "", "the `pack` whose eval set, eval/sets/<pack>/cases.jsonl, is scored")
	app := fs.String("c", "apps/travel-bar/llm-bar.toml", "the app `file` whose [ops.<op>] and [prices] the run uses")
	answers := fs.String("answers", "", "the fake LLM's script of recorded answers (`file`); by default eval/sets/<pack>/<op>.fakellm.jsonl")
	live := fs.Bool("live", false, "call the Messages API with ANTHROPIC_API_KEY instead of the fake LLM; this spends money")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if *pack == "" || fs.NArg() > 0 {
		fmt.Fprintln(c.stderr, "usage: llm-bar "+evalSynopsis)
		return 2
	}
	if op != "triage" {
		fmt.Fprintf(c.stderr, "llm-bar eval: no eval for op %q; there's one for triage\n", op)
		return 2
	}
	set := filepath.Join("eval", "sets", *pack)
	cfg, err := eval.FromApp(*app, op, registry())
	if err != nil {
		fmt.Fprintln(c.stderr, "llm-bar eval:", err)
		return 1
	}
	cases, err := eval.Load(filepath.Join(set, "cases.jsonl"))
	if err != nil {
		fmt.Fprintln(c.stderr, "llm-bar eval:", err)
		return 1
	}
	if *live {
		cfg.Client = client.New(client.Config{})
	} else {
		if *answers == "" {
			*answers = filepath.Join(set, op+".fakellm.jsonl")
		}
		fake, err := fakellm.Load(*answers)
		if err != nil {
			fmt.Fprintf(c.stderr, "llm-bar eval: the recorded answers: %v\n", err)
			return 1
		}
		cfg.Client = fake
	}
	fmt.Fprint(c.stdout, eval.Run(context.Background(), cfg, cases))
	return 0
}
