# Origin: herdr-pager's link, copied

Everything under `internal/link/` except this file is a copy of herdr-pager's code and fixtures (R1.2, design D4). herdr-pager is the owner's own project, published at [github.com/MaverickHQ/herdr-pager](https://github.com/MaverickHQ/herdr-pager) from its `v1.0.0` tag, and licensed Apache-2.0 like llm-bar; its files carry no per-file notices, so there are none to keep (decision 16).

The copies were made from herdr-pager's private repository, before its public `v1.0.0`. Its public history starts at that release, so the commits named here (`988a8e9`, `199a40f`) aren't in it. `<herdr-pager>` in the commands below is a checkout of that private repository.

- **Commit:** `988a8e95d826799fea8da55a72007407cdbb4385` (`988a8e9`), read-only: nothing in herdr-pager was edited (R13.5).
- **Date:** 2026-10-31, phase 1 task 1.2.
- **How:** `git archive`, never a working-tree copy:
  ```
  git -C <herdr-pager> archive 988a8e9 bridge/internal/sshserver bridge/internal/devices bridge/internal/provision bridge/internal/clock bridge/internal/devsim | tar -x -C internal/link --strip-components=2
  git -C <herdr-pager> archive 988a8e9 bridge/testdata/provisioning bridge/testdata/config/README.md bridge/testdata/config/devices.toml bridge/testdata/config/devices-invalid | tar -x -C internal/link/testdata --strip-components=2
  ```

## What was copied

| From `bridge/` | To `internal/link/` | What |
|---|---|---|
| `internal/sshserver/` | `sshserver/` | The SSH server: full-key auth, one session per device (`sshserver.go`, `devicesfile.go`, and its test) |
| `internal/devices/` | `devices/` | `devices.toml`: load, add, revoke, match by full key (`devices.go`, and its test) |
| `internal/provision/` | `provision/` | USB pairing over the serial console (`provision.go`, `host.go`, `lines.go`, `parse.go`, `wifi.go`, and their tests, with the pty fake serial peer in `peer_test.go`) |
| `internal/clock/` | `clock/` | The clock interface that tests fake |
| `internal/devsim/` | `devsim/` | A simulated device: an SSH client with a device key, pinned to the host key |
| `testdata/provisioning/` | `testdata/provisioning/` | All 42 provisioning fixtures (`@P` lines) and their README, which `provision`'s tests read |
| `testdata/config/devices.toml`, `devices-invalid/`, `README.md` | `testdata/config/` | The `devices.toml` fixtures that the `devices` and `provision` tests read, and their README |

The recon in design D4 holds: `sshserver` imports only `clock` and `devices`, `provision` imports `devices`, and `devsim` is imported only by `sshserver`'s test. Nothing else of herdr-pager's was needed.

## Every change made to the copy

1. **Imports**, from `herdr-pager/bridge/internal/<pkg>` to `llm-bar/internal/link/<pkg>`: `provision/provision.go` and `provision/provision_test.go` (`devices`), `sshserver/sshserver.go` (`clock`, `devices`), `sshserver/sshserver_test.go` (`clock`, `devices`, `devsim`) and `sshserver/devicesfile.go` (`devices`).
2. **The `pager-bridge` strings,** to `llm-bar`:
   - `sshserver/sshserver.go`: the Permissions extension `keyExt`, `"pager-bridge-key"` → `"llm-bar-key"`;
   - `devices/devices.go`: the header every new `devices.toml` starts with names `` `llm-bar provision` `` and `` `llm-bar devices revoke <name>` ``;
   - `provision/provision.go`: the duplicate-name error says to revoke with `` `llm-bar devices revoke %s` ``;
   - `testdata/config/devices.toml`'s first comment and `testdata/provisioning/README.md`'s first paragraph name `` `llm-bar provision` ``.
3. **`~/.config/herdr-pager` → `~/.config/llm-bar`:** in `testdata/config/README.md`, its only appearance. No copied Go file names herdr-pager's directory: its paths live in herdr-pager's `internal/config`, which isn't copied.
4. **The fixtures' path.** In herdr-pager the fixtures are at `bridge/testdata/`, two levels above each package; here they're beside the packages, so the tests' `../../testdata/` is now `../testdata/`: `devices/devices_test.go` (`configDir`), `provision/fixtures_test.go` (`fixtureDir`) and `provision/provision_test.go` (`pairedTwo`).

Nothing else changed. In particular:
- the prose (comments, messages) still says "the bridge", "the pager", "parent 3.9" and "phase 2", which refer to herdr-pager's own spec;
- the fixtures and tests still name devices `pager-01`, `pager-02` and `pager-03`. llm-bar's default names, `bar-NN` (R9.9), are the `provision` command's, which lane link writes (task 6.6);
- `testdata/config/README.md` still describes herdr-pager's `config.toml` and `status.json` fixtures, which weren't copied; only its `devices.toml` section applies here.

## Two-step pairing: `provision` and the fixtures again, at `199a40f`

Phase 1 task 17.0g (ADR 0014's decision 10) brought pairing to herdr-pager's two steps (its ADR 0011, its phase 5 task 7.0e): a `prov_offer` with nothing secret, then a `prov_set` with only the host key and the networks, sent once both fingerprints are confirmed. The contract changed on both sides, so `provision/` and `testdata/provisioning/` were copied again, whole, from herdr-pager's commit that has it.

- **Commit:** `199a40ff0b87d756738048756ebea5d81fc1a650` (`199a40f`), herdr-pager's HEAD on 2026-11-09, read-only. `git -C <herdr-pager> --no-optional-locks status --short` printed nothing before and after the copy.
- **How:**
  ```
  git -C <herdr-pager> archive 199a40f bridge/testdata/provisioning | tar -x -C internal/link/testdata --strip-components=2
  git -C <herdr-pager> archive 199a40f bridge/internal/provision | tar -x -C internal/link --strip-components=2
  ```
  The five fixtures herdr-pager moved from `prov_set` to `prov_offer` were then removed, since `tar -x` adds and overwrites but doesn't delete: `to-device/invalid/prov_set-bad-host.txt`, `prov_set-bad-name.txt`, `prov_set-no-host-name.txt`, `prov_set-port-zero.txt`, and `to-device/valid/prov_set-ip-host.txt`.
- **New in the copy:** `provision/pagerlog_test.go`, and the `Pairing` type (`Offer`, `Confirmed`, `Set`), `Options.Confirm` and `Options.Log` in `provision.go`. `devices`, `sshserver`, `clock` and `devsim` are still at `988a8e9`, with llm-bar's own changes below.

The changes made to this copy are the first list's items 1, 2 and 4, again, plus these:

1. **Imports** to `llm-bar/internal/link/devices`: `provision/provision.go`, `provision/provision_test.go` and `provision/pagerlog_test.go`.
2. **`pager-bridge`** to `llm-bar`: `provision.go`'s duplicate-name error (`` `llm-bar devices revoke %s` ``); the fixtures README's first paragraph, and its Timing table's `/dev/tty` row.
3. **The fixtures' path**, `../../testdata/` to `../testdata/`: `fixtures_test.go` (`fixtureDir`) and `provision_test.go` (the `devices.toml` fixture).
4. **llm-bar's 1 s BOOT hold** (R9.7), where herdr-pager's pager confirms on a press:
   - `provision.go`'s offer message says to "hold BOOT on it for 1 s to pair, or press PWR to cancel"; its `timeout` error says "nobody held BOOT on the pager for 1 s within 30 s"; its `cancelled` error names "PWR, or a BOOT press shorter than 1 s";
   - the fixtures README gains a paragraph, **In llm-bar**, and its state table's `confirming` row says what the hold, and a shorter press, do.
5. **The older firmware's message:** `provision.go`'s `invalid` before BOOT says to flash this llm-bar's firmware with `idf.py`, where herdr-pager names its setup page's Flash step, which llm-bar doesn't have. `provision_test.go`'s case "an older pager's invalid" expects llm-bar's words, "Flash this llm-bar's firmware first".
6. **The fixtures README's link** to herdr-pager's ADR 0011, which would be broken here, is its name instead, and its suite list names `TestProvisioningFixturesRoundTrip` (`internal/link/provision`).
7. **`TestProvisioningFixturesParse` is named `TestProvisioningFixturesRoundTrip`** (`fixtures_test.go`), as llm-bar's tasks name it (phase 1's 17.0g, phase 3's 1.2).
8. **Pair again over USB** (phase 1 task 17.4g, ADR 0020's decision 6), where herdr-pager's pager has a menu:
   - a new tool message, `pair_again` (`lines.go`'s `PairAgain`, `parse.go`, two fixtures, the README's §Pair again);
   - `Options.PairAgain` and `pairAgain` in `provision.go`, with `PairAgainTimeout` and `PairAgainEvery`. `nameIsFree` lets a pair again take its name back, and `devices.Replace` (`devices/devices.go`) replaces the entry on ok;
   - the waiting and no-hello messages name `--pair-again`, not the menu's Pair again, and `provision_test.go`'s `TestProvisionWaitsForPairAgain` expects that.

## llm-bar's own changes to `sshserver/`, at tasks 17.0a and 18.1, and phase 2's 9a.7

Phase 1 task 17.0a (F12, D4, the 2026-11-01 review) changed the copy at `988a8e9` in place, items 1–5; nothing was copied again. herdr-pager made its own fixes for the same review later (its handshake caps), which weren't taken then. Task 18.1's review added item 6, and phase 2's task 9a.7 took herdr-pager's eviction, item 7.

1. **Pre-auth caps,** in `sshserver.go`: `Server.MaxPreAuth` and `MaxPreAuthPerIP` (0 is `MaxPreAuthDefault`, 16, and `MaxPreAuthPerIPDefault`, 4) count the connections that haven't authenticated, in all and from one address. One over a cap is closed at its accept, before a byte is sent and without a log line, and its slot frees once it authenticates or ends (`preAuth`).
2. **A neutral version line:** the `ssh.ServerConfig` sends `SSH-2.0-Server`, not Go's.
3. **Keepalives:** every `Server.KeepAlive` (0 is `KeepAliveDefault`, 30 s), an authenticated connection is asked `keepalive@openssh.com`, and after 3 unanswered it's closed (`keepAlive`).
4. **The refused-key log, bounded:** at most 5 "key refused" lines a minute, the next one saying how many weren't logged (`logLimit`, `unlogged_before`).
5. **A new test file,** `sshserver/limits_test.go`: `TestPreAuthLimits`, `TestServerVersionIsNeutral`, `TestKeepAlive` and `TestRefusedKeysLogBounded`.
6. **Accept outlives a temporary error** (task 18.1's review, C5): an `Accept` that fails for want of file descriptors or memory, or for a connection gone before it was accepted, is tried again after a wait that doubles from 5 ms to 1 s, logged at most 5 times a minute (`temporary`, `acceptFails`); any other error still ends `Serve`. It's herdr-pager's own later fix, retyped, not archived. Its test is `limits_test.go`'s `TestServeOutlivesAcceptErrors`.
7. **The busiest address's oldest slot makes room** (phase 2's task 9a.7, ADR 0021's decision 17, the security review's S2):
   - With every pre-auth slot taken, a new connection takes the slot of the busiest address's oldest connection, which is closed, if that address holds more than one slot more than the new one's.
   - So four addresses can no longer fill all 16 slots and keep the pager out.
   - It's herdr-pager's `handshakes.acquire` and `drop` (`<herdr-pager>/bridge/internal/sshserver/sshserver.go`, read on 2026-11-16, lines 87–146), retyped into `preAuth.take` and `drop`: per-address slots, oldest first, numbered in order.
   - llm-bar's caps (16, 4) and its silent close stay; herdr-pager's are 32 and 4, with a log line.
   - The session couldn't run git in `<herdr-pager>`, so the commit isn't recorded here.
   - Its test is `limits_test.go`'s `TestPreAuthEvictsTheBusiestAddress`.

## llm-bar's own change to `devsim/`, at phase 2's task 9a.6

Phase 2's fix group (ADR 0021's decision 11, the code review's C8) changed the copy at `988a8e9` in place; nothing was copied again.

1. **An older firmware's limits:** `Device.Limits`, `Limits` and `Phase1`. When set, `Recv` returns `ErrRefused` with a line that firmware's codec would refuse. `Phase1` holds phase 1's: at most 2 actions on a card, and a setup's screens among the four card types (`git show main:device/main/app/codec.c`, `:111` and `:225`). Its test is `internal/surface`'s `TestPhase1FirmwareTakesTheFlatPath`.

## llm-bar's own changes for publishing, at phase 4's tasks 1.1 and 1.8

1. **The module path** (task 1.1, phase 4's D58): every import of `llm-bar/internal/link/<pkg>` named above is now `github.com/MaverickHQ/llm-bar/internal/link/<pkg>`, as llm-bar's module is `github.com/MaverickHQ/llm-bar`.
2. **One staticcheck finding** (task 1.8, S1016): `provision/provision.go`'s `setLine` builds each network as `network(n)`, a conversion, where it listed `n.SSID` and `n.Pass`. The two types have the same fields, so the line it writes is the same.

## Checks

- `go test ./internal/link/...` passes: `devices`, `provision` and `sshserver` (`clock` and `devsim` have no tests of their own).
- `git -C <herdr-pager> --no-optional-locks status --short` printed `?? tools/media/__pycache__/` before and after the copy, and `git -C <herdr-pager> rev-parse HEAD` printed `988a8e95…4385` both times.
