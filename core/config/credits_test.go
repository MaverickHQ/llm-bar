package config_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// TestCreditCountHoldsTheAppsOwn is the code review's C28: check counts
// the credits serve's setup would carry, the app's credit and disclaimer
// among them, against the protocol's 8 (12.1's M2). With seven packs that
// each have a credit, the app's credit makes 8, which goes; its disclaimer
// too makes 9, a problem at app.credit.
func TestCreditCountHoldsTheAppsOwn(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if protocol.MaxCredits != 8 {
		t.Fatalf("the protocol carries %d credits; this test is worked for 8", protocol.MaxCredits)
	}
	reg := &kit.Registry{}
	var sources strings.Builder
	for i := 1; i <= 7; i++ {
		pack := fmt.Sprintf("p%d", i)
		reg.AddSource(pack+".feed", kit.SourceDef{Kind: kit.KindPush, Ceiling: kit.Show, Sensitivity: kit.Public, LLM: kit.LLMAllow})
		reg.AddCredit(pack, "Data: pack "+pack)
		fmt.Fprintf(&sources, "\n[sources.s%d]\npack = %q\n", i, pack+".feed")
	}
	for _, tc := range []struct {
		name, app string
		problem   bool
	}{
		{"credit", "credit = \"demo, by its author\"\n", false},
		{"credit and disclaimer", "credit = \"demo, by its author\"\ndisclaimer = \"Not affiliated with the data's providers\"\n", true},
	} {
		path := filepath.Join(t.TempDir(), "app.toml")
		if err := os.WriteFile(path, []byte("[app]\nname = \"demo\"\n"+tc.app+sources.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		_, problems := config.Load(path, "", "", config.WithRegistry(reg))
		var credit []config.Problem
		for _, p := range problems {
			if p.Field == "app.credit" {
				credit = append(credit, p)
			} else {
				t.Errorf("with the app's %s: problem %s; want none but app.credit's", tc.name, p)
			}
		}
		if got := len(credit) > 0; got != tc.problem {
			t.Errorf("with the app's %s and seven packs' credits: app.credit problems %q; want a problem %v", tc.name, credit, tc.problem)
		}
	}
}
