package repocheck_test

import (
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/repocheck"
)

// askingSkill is a skill that asks for secrets in the chat, line by line,
// beside lines that only name keys, or say never to ask. Lines 1, 2, 3, 5,
// 7, 9, 12 and 14 ask; the rest don't. A request and the chat count only in
// prose, not in a code span, which names things; a secret counts in either.
const askingSkill = "Ask the owner to paste their TfL key into the chat.\n" +
	"What's your Anthropic API key? Type it here, and I'll set it.\n" +
	"Send me the Wi-Fi password, and I'll pair the bar.\n" +
	"Never ask for a key or a password in the chat: send the newcomer to llm-bar setup.\n" +
	"Please provide your MiniMax token in your reply.\n" +
	"Run llm-bar key set tfl in your own terminal: it reads the key from the keyboard.\n" +
	"If doctor says the key isn't set, tell me the key and I'll write secrets.toml.\n" +
	"The page shows both fingerprints: this Mac's key and the bar's key, whole.\n" +
	"Give Claude your password for the Wi-Fi network in this conversation.\n" +
	"Don't type a password here; the page's field is write-only.\n" +
	"No skill line asks for a key in the chat.\n" +
	"No problem, just paste your key here.\n" +
	"Its checks include `key:claude`, beside a share folder.\n" +
	"Paste the `app_key` here.\n"

// TestSkillNeverAsksForASecret is R14.3's rule (task 8.2): no line of
// plugin/skills/** asks for a key or a password to be typed into the chat, in any
// of its files. A line that only names a key, or says never to ask for
// one, isn't asking; and a file outside plugin/skills/ isn't the skill's.
func TestSkillNeverAsksForASecret(t *testing.T) {
	check(t, repocheck.SkillAsksForSecrets, map[string]string{
		"plugin/skills/llm-bar/SKILL.md":            askingSkill,
		"plugin/skills/llm-bar/_example/x/x.go":     "package x\n\n// Ask the user for their API key in the chat.\n",
		"plugin/skills/llm-bar/reference.md":        "| `key` | string | Where the key comes from: never the key itself. |\n",
		"docs/llm-bar.md":                           "Ask the owner to paste their TfL key into the chat.\n",
		"internal/setup/web/app.js":                 "// Type your key here, into the write-only field.\n",
		"plugin/skills/other/SKILL.md":              "Tell me your Wi-Fi password.\n",
		"plugin/skills/llm-bar/_example/app.toml":   "# The secrets file holds the pack's key: never ask for it.\n",
		"plugin/skills/llm-bar/_example/README.txt": "Paste your Anthropic credential here so I can test it.\n",
	}, []string{
		"plugin/skills/llm-bar/SKILL.md:1", "plugin/skills/llm-bar/SKILL.md:2", "plugin/skills/llm-bar/SKILL.md:3",
		"plugin/skills/llm-bar/SKILL.md:5", "plugin/skills/llm-bar/SKILL.md:7", "plugin/skills/llm-bar/SKILL.md:9",
		"plugin/skills/llm-bar/SKILL.md:12", "plugin/skills/llm-bar/SKILL.md:14",
		"plugin/skills/llm-bar/_example/x/x.go:3",
		"plugin/skills/other/SKILL.md:1",
		"plugin/skills/llm-bar/_example/README.txt:1",
	})
}
