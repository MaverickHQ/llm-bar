# Third-party software

llm-bar is licensed under Apache-2.0 (`LICENSE`). It uses the third-party software below. There's no GPL code, and LGPL only as a separate library (N7, as herdr-pager's ADR 0004). Before adding to this list, run valvur `check_package` and record a hand check in the run log: licence, origin and exact version (R1.4).

Each component's licence text is in `licenses/`, which the archive carries, and `licenses/README.md` says which file is whose. `go test ./internal/repocheck/` fails when a module the binary links, a component in the firmware's lock, a row of the firmware table below or a package in the flasher's lock has no row here at its version, or no text there (`TestEveryComponentHasALicence`).

## Code copied from herdr-pager

herdr-pager ([github.com/MaverickHQ/herdr-pager](https://github.com/MaverickHQ/herdr-pager), from its `v1.0.0` tag) is the owner's own project, Apache-2.0. Its code is copied at commit `988a8e95d826799fea8da55a72007407cdbb4385` with `git archive`, never edited in place (R1.2, design D4). That commit, and the others named below, are in herdr-pager's private repository, from before its public `v1.0.0`: its public history starts at that release, so they aren't in it. Copied files keep their notices (decision 16), and each copy's `ORIGIN.md` lists every change made to it.

| Copied from | To | Task | Record |
|---|---|---|---|
| `bridge/internal/{sshserver,devices,provision,clock,devsim}` | `internal/link/` | 1.2 | `internal/link/ORIGIN.md` |
| `bridge/testdata/provisioning/` and `bridge/testdata/config/{README.md,devices.toml,devices-invalid/}` (the copied tests' fixtures) | `internal/link/testdata/` | 1.2 | `internal/link/ORIGIN.md` |
| `firmware/main/{net,prov}` | `device/main/{net,prov}` | 1.8 | `device/main/ORIGIN.md` |
| `firmware/test_host` (the rig: `CMakeLists.txt`, `run.sh`, `sdkconfig.defaults`, `main/`, and `test_rig.*` trimmed to its fixture reader) | `device/test_host/` | 1.8 | `device/main/ORIGIN.md` |
| `firmware/CMakeLists.txt`, `firmware/main/{CMakeLists.txt,idf_component.yml}`, `firmware/sdkconfig.defaults*` (adapted) | `device/` | 1.8 | `device/main/ORIGIN.md` |
| `LICENSE` (the Apache-2.0 text, the same file as lcd349-kit's) | `LICENSE` | 1.1 | this file |
| `bridge/cmd/pager-bridge/devices.go`'s three functions (without the `CONNECTED` column), and `bridge/internal/config/init.go`'s `hostKey` and `newHostKey`: modelled on, by hand, not archived | `cmd/llm-bar/devices.go`, `internal/surface` (`HostKey`, `newHostKey`) | lane link (6.x) | `RUNLOG.md`, lane link's provenance note |
| `firmware/main/platform/evq.{c,h}`: its button slots, retyped, not archived | `device/main/platform/evq.{c,h}` | 17.0d | `device/main/ORIGIN.md` |
| `bridge/internal/setup/web/esp-web-tools/10.4.0/` (ESP Web Tools' vendored build, below), whole, and its nine licence texts from `tools/release/licenses/` (`esp-web-tools.txt`, `npm-*.txt`), at herdr-pager's `199a40ff0b87d756738048756ebea5d81fc1a650` | `internal/setup/web/esp-web-tools/10.4.0/`, `licenses/` | phase 3's 1.1 | its `SOURCE.md` (each file's sha256, checked by `TestVendoredFlasherMatchesSource`) |

## Go: the host (`go.mod`)

Exact versions and hashes are in `go.sum`, each verified by `go get` against Go's checksum database.

| Module | Version | Licence | Used for |
|---|---|---|---|
| Go (`go`), its runtime and standard library | go1.26.11 (`go.mod`'s toolchain) | BSD-3-Clause | Linked into every Go binary |
| `cel.dev/cel-go` (the cel-go project, `github.com/cel-expr/cel-go`, formerly `github.com/google/cel-go`) | v0.32.0 | Apache-2.0 | The app's policy expressions (design D3) |
| `github.com/anthropics/anthropic-sdk-go` | v1.84.0 | MIT | The Messages API adapter (`llm/client`) |
| `github.com/pelletier/go-toml/v2` | v2.2.4 | MIT | Apps, profiles, secrets and the copied link's devices file |
| `golang.org/x/crypto` | v0.58.1-0.20261009181718-2f1f834330b2 (a commit after v0.58.0 with the fix for GO-2026-5932, as herdr-pager pins it) | BSD-3-Clause | `x/crypto/ssh`: the SSH server the pagers dial (copied link) |
| `golang.org/x/sys` | v0.49.0 | BSD-3-Clause | `x/sys/unix`: the serial port, for pairing over USB (copied link) |
| `github.com/creack/pty` | v1.1.24 | MIT | Tests only: a pseudo-terminal stands in for the pager's serial port |
| `golang.org/x/mod` | v0.42.0 | BSD-3-Clause | Tests only: `x/mod/modfile` reads `go.mod` and `x/mod/zip` checks the module's zip (`internal/repocheck`) |

### What those modules bring with them

These are in `go.mod` as `// indirect`: the modules above import them, and nothing in llm-bar does.

| Module | Version | Licence | Required by |
|---|---|---|---|
| `cel.dev/expr` | v0.25.1 | Apache-2.0 | cel-go |
| `github.com/antlr4-go/antlr/v4` | v4.13.1 | BSD-3-Clause | cel-go's parser |
| `google.golang.org/protobuf` | v1.36.10 | BSD-3-Clause | cel-go |
| `google.golang.org/genproto/googleapis/api`, `…/rpc` | v0.0.0-20240826202546-f6391c0de4c7 | Apache-2.0 | cel-go |
| `golang.org/x/exp` | v0.0.0-20240823005443-9b4947da3948 | BSD-3-Clause | antlr |
| `go.yaml.in/yaml/v3` | v3.0.5 | MIT and Apache-2.0 | cel-go |
| `github.com/tidwall/gjson`, `match`, `pretty`, `sjson` | v1.18.0, v1.1.1, v1.2.1, v1.2.5 | MIT | anthropic-sdk-go |
| `github.com/invopop/jsonschema` | v0.14.0 | MIT | anthropic-sdk-go |
| `github.com/pb33f/ordered-map/v2` | v2.3.1 | Apache-2.0 | anthropic-sdk-go |
| `go.yaml.in/yaml/v4` | v4.0.0-rc.2 (a pre-release, as ordered-map requires) | MIT and Apache-2.0 | ordered-map |
| `github.com/bahlo/generic-list-go` | v0.2.0 | BSD-3-Clause | ordered-map |
| `github.com/buger/jsonparser` | v1.1.2 | MIT | ordered-map |
| `github.com/standard-webhooks/standard-webhooks/libraries` | v0.0.1 | MIT | anthropic-sdk-go |
| `go.opentelemetry.io/otel`, `otel/log`, `otel/metric`, `otel/trace`, `auto/sdk` | v1.47.0, v1.47.0, v1.47.0, v1.47.0, v1.2.1 | Apache-2.0 | anthropic-sdk-go (otel is raised from the SDK's v1.33.0 to v1.47.0 or later, D72) |
| `github.com/go-logr/logr`, `stdr` | v1.4.4, v1.2.2 | Apache-2.0 | otel |
| `github.com/cespare/xxhash/v2` | v2.3.0 | MIT | otel's `attribute` package (from v1.47.0) |
| `golang.org/x/sync` | v0.16.0 | BSD-3-Clause | anthropic-sdk-go |

`go.sum` also holds hashes of modules that only these modules' own `go.mod` files name (such as the SDK's Bedrock and Vertex clients' dependencies). No package of theirs is built in.

## Firmware (`device/`), resolved by the ESP-IDF component manager

Exact versions are in `device/dependencies.lock.esp32s3`, the board build's lock, tracked so that a clone builds the same components (phase 4's D59), and in `dependencies.lock.linux`, the emulator's, which a build writes (gitignored). The versions below are the board lock's. Each row's first name in backticks is the component's name in the lock, or, for a part of one, the name `licenses/README.md` gives its text.

| Component | Version | Licence | Used for |
|---|---|---|---|
| ESP-IDF (`idf`) | v5.5.6 | Apache-2.0, and its third-party parts' own (`licenses/esp-idf-COPYRIGHT.rst` names them all; the texts of those the firmware links are `licenses/esp-idf-*.txt`) | Build system, FreeRTOS, Wi-Fi, lwIP, mbedTLS, cJSON, newlib, the `linux` host target, and Unity for the host tests |
| lcd349-kit (`lcd349`, its `components/lcd349`), `git+https://github.com/MaverickHQ/lcd349-kit.git` | v0.2.2 (`cdc1d89`) | Apache-2.0 | All hardware access, and the emulator (R1.1). The owner's own kit, taken from its public repository; re-pinned from `v0.1.0` by phase 3's decision 13 |
| `lvgl/lvgl` (through the kit) | 9.6.0 | MIT; its built-in allocator (TLSF) BSD-3-Clause, and its built-in `printf` MIT, each with its own notice | The UI. The firmware uses LVGL's built-in allocator and `printf` (`CONFIG_LV_USE_BUILTIN_MALLOC`, `CONFIG_LV_USE_BUILTIN_SPRINTF`) |
| `montserrat`: LVGL's built-in Montserrat fonts (12, 14, 20 and 28 px) | with LVGL 9.6.0 | OFL-1.1 (the font), MIT (LVGL's conversion) | Text on the board: the band and the body (`device/main/ui`) |
| `fontawesome5`: the FontAwesome 5 symbols in LVGL's built-in fonts | with LVGL 9.6.0 | Font Awesome Free (OFL-1.1 for the font) | Built into each Montserrat font LVGL ships |
| `david-cermak/libssh` (libssh 0.12.2), `esp32s3` only | 0.12.2 | **LGPL-2.1**, with some parts BSD | The SSH client on the board. It's linked as a separately identifiable library. Each release carries libssh's full source as the firmware was built with it, and how to relink the firmware against a modified libssh (`libssh-0.12.2-source.tar.gz`); this repository's source and build files are public (herdr-pager's ADR 0004; N7) |
| `espressif/sock_utils` (required by libssh) | 0.3.0 | Apache-2.0 | Socket helpers for libssh |
| `espressif/esp_lcd_axs15231b` (from the kit) | 2.1.1 | Apache-2.0 | The panel driver |
| `espressif/esp_codec_dev` (from the kit) | 1.6.2 | Apache-2.0 | The audio codec, for tones |
| `espressif/esp_lcd_touch` (required by `esp_lcd_axs15231b`) | 1.2.1 | Apache-2.0 | Present but unused: the kit reads touch itself |
| `espressif/cmake_utilities` (required by `esp_lcd_axs15231b`) | 0.5.3 | Apache-2.0 | Build helpers |

### The emulator build (`linux` target)

| Library | Licence | How |
|---|---|---|
| libssh 0.12.2 (Homebrew) | LGPL-2.1 | Dynamically linked through `pkg-config`; not redistributed |
| OpenSSL 3 (Homebrew, libssh's crypto) | Apache-2.0 | Dynamically linked by libssh; not redistributed |

## The setup page's flasher (`internal/setup/web/esp-web-tools/`), embedded in `llm-bar`

The page `llm-bar setup` serves flashes the bar in Chrome or Edge with ESP Web Tools' browser build (phase 3's D45), vendored and embedded in `llm-bar`. Its `SOURCE.md` says where it's from, how it was checked, its one change (two static `style` attributes dropped for the page's CSP) and each file's sha256. That build bundles the npm packages below, at the versions in its `package-lock.json`, and keeps none of their licence comments: their licence texts are in `licenses/`, one file each, as herdr-pager's `tools/release/licenses/README.md` lists them. valvur `check_package` cleared all 12 packages in that lock (the index of 2026-11-23; `@types/trusted-types` 2.0.7 is type declarations, with no code in the bundle).

| Package | Version | Licence | Text in `licenses/` | Used for |
|---|---|---|---|---|
| `esp-web-tools` (ESP Web Tools, by ESPHome) | 10.4.0 | Apache-2.0 | `esp-web-tools.txt` (the vendored `LICENSE`) | The install button and dialog: flashing and updating the bar over Web Serial |
| `esptool-js` | 0.6.0 | Apache-2.0 | `npm-esptool-js.txt` | Talks to the ESP32-S3's ROM bootloader and writes the images |
| `pako` (`esptool-js`'s) | 2.2.0 | MIT AND Zlib | `npm-pako.txt` (MIT), `npm-pako-zlib.txt` (its port of zlib) | Compresses the images on the way |
| `improv-wifi-serial-sdk` | 2.8.0 | Apache-2.0 | `npm-improv-wifi-serial-sdk.txt` | ESP Web Tools' Improv client (the bar doesn't speak Improv, so it finds nothing) |
| `@material/web` | 2.4.1 | Apache-2.0 | `npm-material-web.txt` | The dialog's buttons, lists and checkbox |
| `lit` | 3.3.3 | BSD-3-Clause | `npm-lit.txt`, for the lit family's five packages | The dialog's web components, with the four below |
| `lit-element` | 4.2.0 | BSD-3-Clause | `npm-lit.txt` | |
| `lit-html` | 3.3.0 | BSD-3-Clause | `npm-lit.txt` | |
| `@lit/reactive-element` | 2.1.0 | BSD-3-Clause | `npm-lit.txt` | |
| `@lit-labs/ssr-dom-shim` | 1.2.0 | BSD-3-Clause | `npm-lit.txt` (it ships no licence file; it's from the same lit repository) | In the lock as `@lit/reactive-element`'s; for server rendering, which the page doesn't do |
| `atob-lite` | 2.0.0 | MIT | `npm-atob-lite.txt` | Base64 decoding, for `esptool-js`'s flasher stubs |
| `tslib` | 2.8.1 | 0BSD | `npm-tslib.txt` | TypeScript's runtime helpers |

## Data

llm-bar shows data from Transport for London ("Powered by TfL Open Data") and Open-Meteo ("Weather: Open-Meteo, CC BY 4.0"), and credits each on the pager (R9.10), with the line that travel-bar isn't affiliated with or endorsed by TfL (phase 2's R14.2). It uses no TfL logo or roundel, and isn't affiliated with or endorsed by TfL, Open-Meteo, Waveshare or Anthropic.
