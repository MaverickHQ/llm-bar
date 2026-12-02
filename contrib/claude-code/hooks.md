# Claude Code: a notice on the bar when an agent stops

A Claude Code Stop hook that tells llm-bar when Claude Code finishes, through `llm-bar notify --source agents`. travel-bar shows it as a notice, such as `claude: llm-bar done`, and folds several in 2 minutes into one card, such as `3 agents done`.

It's a snippet for you to paste. llm-bar never edits `~/.claude/settings.json` or any other Claude Code file.

## The snippet

Add this to `~/.claude/settings.json` for every project, or to one project's `.claude/settings.local.json`:

```json
{
  "hooks": {
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "p=\"$(basename \"$CLAUDE_PROJECT_DIR\")\"; \"/opt/homebrew/bin/llm-bar\" notify --source agents --key \"claude:$p\" \"claude: $p done\" 2>/dev/null || true",
            "timeout": 10
          }
        ]
      }
    ]
  }
}
```

If the file already has a `"hooks"` object, add the `"Stop"` entry to it; if it already has `"Stop"` hooks, add this one to that list. Claude Code's `/hooks` command shows what it has loaded.

The command, unquoted from JSON:

```sh
p="$(basename "$CLAUDE_PROJECT_DIR")"; "/opt/homebrew/bin/llm-bar" notify --source agents --key "claude:$p" "claude: $p done" 2>/dev/null || true
```

- **The binary** is `/opt/homebrew/bin/llm-bar`, where Homebrew installs it on a Mac with Apple silicon. Hooks don't see the PATH your shell gives itself, so the path is absolute: if you run llm-bar from the release archive or a checkout, put that binary's absolute path there instead (`command -v llm-bar` prints it, if it's on your PATH).
- **The key** is one per project, `claude:<project>`, so a project's newer notice replaces its older one instead of stacking.
- **The text** is the project's directory name and `done`. Claude Code runs a Stop hook each time it finishes a response, not only at the end of a task.
- **It never gets in the agent's way.** `notify` gives up after 5 s and exits 1 when `serve` isn't running; `2>/dev/null || true` makes the hook exit 0 and stay quiet either way. A Stop hook that exits 2 would stop Claude Code from finishing, and this one never does. The `timeout` is a second bound, in seconds.
- `--source agents` is travel-bar's name for its `agents.notify` source. In another app, use that app's name for its push source.

## Try it

With `serve` running:

```sh
CLAUDE_PROJECT_DIR="$PWD" sh -c 'p="$(basename "$CLAUDE_PROJECT_DIR")"; "/opt/homebrew/bin/llm-bar" notify --source agents --key "claude:$p" "claude: $p done"'
```

In a session, the notice is on the pager within 1 s. travel-bar is off between sessions, and drops a notice that comes then: `notify` still exits 0, and nothing shows (`docs/llm-bar.md` §Sessions). Without `serve`, the same command prints `llm-bar notify: llm-bar serve isn't running` and exits 1.

## What it sends, and what it can't do

- The notice goes over the control socket, `~/.local/state/llm-bar/ctl.sock` (in a 0700 directory), to `serve`, and from there to the pager. Nothing else.
- The `agents` source is private: its text never goes to the LLM API unless the app sets `llm = "allow"`, and `serve --record` writes it as `[redacted]` unless `--record-private` is given.
- Its ceiling is `show`, so an agent's notice never interrupts or plays a tone, whatever it says. Any process running as you can post one: llm-bar is an attention device, not a security gate.
