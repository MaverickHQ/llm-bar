# internal/doctor's fixtures

What the Mac's probes print, for `doctor`'s tests (seam S3-1), beside the shared ones in `testdata/mac/` (phase 3's 1.4), which hold the firewall's state and its verdict on the binary. These are lane mac's own (phase 3's 2.3 and 2.4), since `testdata/` changes only in the foundation.

| File | Command | Its state | Made by |
|---|---|---|---|
| `lsof-listen.txt` | `lsof -nP -iTCP -sTCP:LISTEN -Fpcn` | Three processes listening: ControlCenter (pid 501) on `*:7000`; `nc` (pid 4242) on `*:2278`, holding llm-bar's port; `python3.12` (pid 4311) on `127.0.0.1:8080` and `[::1]:8080` | Hand-made, 2026-11-25: the runner's sessions may not run `lsof`. In `lsof`'s field form (`-F`, lsof(8) §OUTPUT FOR OTHER PROGRAMS): a `p` (pid) line and a `c` (command) line for each process, then an `f` (descriptor) and an `n` (name, `address:port`) line for each of its files; `lsof` always adds the `f` lines. ControlCenter on 7000 is what macOS's AirPlay Receiver listens on |
| `blockall-on.txt` | `/usr/libexec/ApplicationFirewall/socketfilterfw --getblockall` | The firewall blocks all incoming connections: `Firewall has block all state set to enabled.` | Hand-made, 2026-11-25: the runner's sessions may ask the firewall only `--getglobalstate` and `--getappblocked`. herdr-pager's doctor test's words (`bridge/internal/doctor/doctor_test.go`), with this Mac's line end, as `testdata/mac/`'s hand-made files |
| `blockall-off.txt` | the same | It doesn't: `Firewall has block all state set to disabled.` | Hand-made, the same way |

`doctor` asks `lsof` for every TCP listener, with fixed words, and picks out the port itself: `internal/repocheck`'s N8 rule lets a launch take only constants, so the port can't be an argument. Its one exception is the firewall's question about this binary, `socketfilterfw --getappblocked` with `ownPath`'s result (ADR 0023).

Run at login has no fixture here: `doctor` runs no `launchctl`. A test writes the agent's plist into its temp HOME, from `contrib/launchd`'s template, and serve's answer comes from a fake control socket.
