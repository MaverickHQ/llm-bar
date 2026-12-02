package config

import (
	"fmt"
	"io"
	"strings"
)

// A Key is one key of an app's config, for the reference that
// llm-bar check --print-schema prints (R11.4).
type Key struct {
	// Path is the key's field path. <name> stands for a name the app
	// chooses, and processors[] for each [[processors]] entry.
	Path string
	Type string
	// Default is the value when the key isn't set; "required" if it must be
	// set; or "none" if, unset, it's off or empty.
	Default string
	Doc     string
}

// A Section is one table of the reference.
type Section struct {
	Table string // as the app writes it, such as [sources.<name>]
	Doc   string
	Keys  []Key
}

// Reference is every key the loader accepts, by table, in the order an app
// writes them (design §App config).
var Reference = []Section{
	{"[app]", "The app.", []Key{
		{"app.name", "string", "required", "The app's name."},
		{"app.credit", "string", "none", "The credits screen's first line, the app's own, such as `travel-bar, by MaverickHQ`, before the packs' credits."},
		{"app.disclaimer", "string", "none", "The credits screen's last line, after the packs' credits, such as that the app isn't affiliated with or endorsed by its data's providers."},
	}},
	{"[server]", "The host's server for devices (D11).", []Key{
		{"server.listen", "string, host:port", `"0.0.0.0:2278"`, "Where serve listens for devices, over SSH."},
	}},
	{"[profile]", "The owner's profile. `--profile <file>` overrides it: that file's top level is this table, merged in key by key (D9). Settings refer to it with `${profile.…}`.", []Key{
		{"profile.timezone", "string, an IANA zone", "none", "The zone of windows, quiet hours, schedules and the local times ops may show, such as `Europe/London`."},
		{"profile.quiet_hours", `string, "HH:MM-HH:MM"`, "none", "While they're in force, no tone, and interrupts go out as `show` (R4.3)."},
		{"profile.lines", "list of strings", "none", "The owner's lines, for the sources and ops that use them."},
		{"profile.windows.<window>.days", `string, such as "Mon-Fri"`, "none", "The days the window is open; policy asks with `in_window(\"<window>\")`."},
		{"profile.windows.<window>.at", `string, "HH:MM-HH:MM"`, "none", "The hours the window is open, on its days."},
		{"profile.places.<place>.<setting>", "any", "none", "A place's settings, such as its stop, walk and direction, for `${…}` references."},
	}},
	{"[sources.<name>]", "One source; `<name>` is the app's name for it, which policy sees as `c.source`.", []Key{
		{"sources.<name>.pack", `string, "<pack>.<source>"`, "required", "The pack's source it runs."},
		{"sources.<name>.every", `duration, such as "30s"`, "none", "How often a poll source fetches. A response's Cache-Control max-age and a 429's Retry-After can only make it wait longer (R2.4)."},
		{"sources.<name>.base_url", "string, a URL", "the pack's", "Where the source fetches from, in place of the pack's own (R2.9)."},
		{"sources.<name>.sensitivity", `"public" or "private"`, `the pack's, or else "public"`, "Whether the source's text is private."},
		{"sources.<name>.llm", `"allow" or "deny"`, `the pack's, or else "allow" if public and "deny" if private`, "Whether the source's text may go to the LLM API; check lists those that may (R2.8)."},
		{"sources.<name>.triage", "bool", "false", "Whether its free text goes to the triage op (R5.1)."},
		{"sources.<name>.<setting>", "any", "the pack's", "The pack's own settings for the source, such as its stop or lines."},
	}},
	{"[[processors]]", "One processor, run on one source's signals, in the file's order.", []Key{
		{"processors[].use", `string, "<pack>.<processor>" or a core processor's name`, "required", "The processor it runs. The core's are `match`, `threshold`, `delta`, `dedupe` and `digest`."},
		{"processors[].from", "string, a source's name", "required", "The source whose signals it takes."},
		{"processors[].<setting>", "any", "the processor's", "The processor's own settings, such as a duration's window."},
	}},
	{"[ops.<op>]", "One LLM op: `triage`, `brief` or `ask`.", []Key{
		{"ops.<op>.provider", "string, a provider's name", `"claude"`, "The `[llm.providers]` entry it calls (R8.8)."},
		{"ops.<op>.model", "string, a model id", "required", "The model it calls. It must have a price in `[prices]` (D10)."},
		{"ops.<op>.effort", `"low", "medium" or "high"`, "none", "The model's effort (D5)."},
		{"ops.<op>.per_hour", "integer, at least 1", "none", "At most this many calls in any hour; past it, templates stand in (R8.5)."},
		{"ops.brief.at", `string, "HH:MM"`, "none", "When the brief is due on the device, in the profile's zone (R6.1)."},
		{"ops.brief.days", `string, such as "Mon-Fri"`, "none", "The days a brief is due."},
		{"ops.brief.uses", "list of source names", "none", "The sources whose live signals the brief is composed from."},
		{"ops.brief.until_window", "window name", "none", "The profile's window the brief lasts until the end of: its span that holds the brief's time, or else its next span that day, and at least 60 minutes (R6.5). With none, the brief lasts as long as `policy.expire` says."},
		{"ops.brief.add_lines", "list of template names", "none", "Templates whose lines follow the brief's own, worded from the live signals without the LLM, such as a pack's `<pack>.brief` (R6.4)."},
		{"ops.ask.tools", `list of strings, "<pack>.<tool>"`, "none", "The read-only tools ask may call (R7.1)."},
	}},
	{"[llm.providers.<name>]", "An LLM endpoint that speaks the Anthropic Messages API: Claude's own, or one compatible with it, such as MiniMax's (R8.8, ADR 0007). `claude` is always there, with the defaults below.", []Key{
		{"llm.providers.<name>.base_url", "string, a URL", "the SDK's (Claude's)", "The endpoint, such as `https://api.minimax.io/anthropic`."},
		{"llm.providers.<name>.key", `string, "secret:<name>" or "env:<VAR>"`, "the SDK's: `ANTHROPIC_API_KEY` or `ant auth`", "Where the key comes from: `[llm] <name>` in `secrets.toml`, or an environment variable. Never the key itself: `check` refuses that."},
		{"llm.providers.<name>.structured", `"output_config" or "tool"`, `"output_config"`, "How it gives structured output: Claude's `output_config.format`, or a forced tool carrying the op's schema, for an endpoint that ignores `output_config`."},
		{"llm.providers.<name>.effort", "boolean", "true", "Whether it takes `output_config.effort`."},
	}},
	{"[policy]", "The router's policy (R4).", []Key{
		{"policy.<class>", "list of CEL expressions", "none", "For each class, `interrupt`, `show`, `queue`, `log` or `drop`: a candidate any of whose expressions is true gets the class; one no expression matches is `show`. The expressions see `c` (`c.source`, `c.class`, `c.facts`, `c.op`) and `in_window(name)`, and must type-check as bools (D3)."},
		{"policy.expire.default", `duration, such as "15m"`, `"15m"`, "How long a signal lives when its pack gives no expiry."},
		{"policy.expire.<source>", "duration", "`policy.expire.default`", "The same, for one source."},
		{"policy.tones.max_per_hour", "integer", "none", "At most this many tones in any rolling hour; past it, interrupts go out without a tone (R4.4)."},
		{"policy.ceilings.<source>", "a class", "the pack's", "The highest class the source's cards may have, whatever a processor or op says (R4.2)."},
	}},
	{"[budget]", "The LLM's spending caps (R8.4).", []Key{
		{"budget.daily_usd", "number, USD", "1.00", "Past this spend in a day, no API call until local midnight."},
	}},
	{"[prices.<model>]", "Each model's prices, in USD per million tokens, with the date of their source in a comment (D10). No price is built in.", []Key{
		{"prices.<model>.input", "number", "required", "Per million input tokens."},
		{"prices.<model>.output", "number", "required", "Per million output tokens."},
		{"prices.<model>.cache_read", "number", "none", "Per million tokens read from the prompt cache."},
	}},
	{"[surface]", "The device and what `setup` sends it (R9.2).", []Key{
		{"surface.device", "string, a device's name", "none", "The paired device to show cards on."},
		{"surface.screens", "list of strings", "none", "The device's screens, in order: `board`, `brief`, `notice`."},
		{"surface.buttons.<button>", `string, a verb, such as "next" or "act:going"`, "none", "What a button press sends, by button and press, such as `\"BOOT.short\"`."},
		{"surface.offline.url", "string, a URL", "none", "What the device fetches itself when the link has been down for 60 s (R9.6)."},
		{"surface.offline.format", "string, a parser's name", "none", "The parser the device reads the fetch with."},
		{"surface.offline.every_s", "integer, seconds", "none", "How often the device fetches while the link is down."},
	}},
}

// WriteReference writes the config reference, in Markdown, to w.
func WriteReference(w io.Writer) error {
	var b strings.Builder
	b.WriteString("# llm-bar app config reference\n\n")
	b.WriteString("Every key an app's TOML file may set, printed by `llm-bar check --print-schema`. ")
	b.WriteString("A string setting may hold `${a.b.c}` references to other keys; one that is only a reference takes the value's type.\n")
	for _, s := range Reference {
		fmt.Fprintf(&b, "\n## %s\n\n%s\n\n| Key | Type | Default | Meaning |\n|---|---|---|---|\n", s.Table, s.Doc)
		for _, k := range s.Keys {
			fmt.Fprintf(&b, "| `%s` | %s | %s | %s |\n", k.Path, k.Type, k.Default, k.Doc)
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
