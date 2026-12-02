# Third-party licence texts

The archive carries these files in `licenses/`, beside `LICENSE` and `THIRD_PARTY.md` (`make dist` and `tools/release/pack`). Each is a verbatim copy of the licence or notice file that ships with the component, for the software built into `llm-bar` (the host binary, with the setup page's flasher embedded in it) and the firmware's images. `THIRD_PARTY.md` says what each component is for and at which version.

Each row's second column names, in backticks, the components the file is the text of: a Go module by its path, Go itself as `go`, a firmware component by its name in `device/dependencies.lock.esp32s3`, LVGL's built-in fonts as `montserrat` and `fontawesome5`, and an npm package by its name in the flasher's `package-lock.json`. `internal/repocheck`'s `TestEveryComponentHasALicence` reads this table: it fails when a component has no row here or in `THIRD_PARTY.md`, when a file a row names is missing or empty, and when a file here has no row (R4.1 to R4.3).

## The host binary

| File | Components | Licence | Copied from |
|---|---|---|---|
| `go.txt` | `go` | BSD-3-Clause | Go 1.26.11's `LICENSE`: its runtime and standard library are linked into `llm-bar` |
| `cel.dev-cel-go.txt` | `cel.dev/cel-go` | Apache-2.0 | the module's `LICENSE`, v0.32.0 |
| `cel.dev-expr.txt` | `cel.dev/expr` | Apache-2.0 | the module's `LICENSE`, v0.25.1 |
| `github.com-anthropics-anthropic-sdk-go.txt` | `github.com/anthropics/anthropic-sdk-go` | MIT | the module's `LICENSE`, v1.84.0 |
| `github.com-antlr4-go-antlr-v4.txt` | `github.com/antlr4-go/antlr/v4` | BSD-3-Clause | the module's `LICENSE`, v4.13.1 |
| `github.com-bahlo-generic-list-go.txt` | `github.com/bahlo/generic-list-go` | BSD-3-Clause | the module's `LICENSE`, v0.2.0 |
| `github.com-buger-jsonparser.txt` | `github.com/buger/jsonparser` | MIT | the module's `LICENSE`, v1.1.2 |
| `github.com-cespare-xxhash-v2.txt` | `github.com/cespare/xxhash/v2` | MIT | the module's `LICENSE.txt`, v2.3.0 |
| `github.com-go-logr-logr.txt` | `github.com/go-logr/logr` | Apache-2.0 | the module's `LICENSE`, v1.4.4 |
| `github.com-go-logr-stdr.txt` | `github.com/go-logr/stdr` | Apache-2.0 | the module's `LICENSE`, v1.2.2 |
| `github.com-invopop-jsonschema.txt` | `github.com/invopop/jsonschema` | MIT | the module's `COPYING`, v0.14.0 |
| `github.com-pb33f-ordered-map-v2.txt` | `github.com/pb33f/ordered-map/v2` | Apache-2.0 | the module's `LICENSE`, v2.3.1 |
| `github.com-pelletier-go-toml-v2.txt` | `github.com/pelletier/go-toml/v2` | MIT | the module's `LICENSE`, v2.2.4 |
| `github.com-standard-webhooks-standard-webhooks-libraries.txt` | `github.com/standard-webhooks/standard-webhooks/libraries` | MIT | the module's `LICENSE`, v0.0.1 |
| `github.com-tidwall-gjson.txt` | `github.com/tidwall/gjson` | MIT | the module's `LICENSE`, v1.18.0 |
| `github.com-tidwall-match.txt` | `github.com/tidwall/match` | MIT | the module's `LICENSE`, v1.1.1 |
| `github.com-tidwall-pretty.txt` | `github.com/tidwall/pretty` | MIT | the module's `LICENSE`, v1.2.1 |
| `github.com-tidwall-sjson.txt` | `github.com/tidwall/sjson` | MIT | the module's `LICENSE`, v1.2.5 |
| `go.opentelemetry.io-auto-sdk.txt` | `go.opentelemetry.io/auto/sdk` | Apache-2.0 | the module's `LICENSE`, v1.2.1 |
| `go.opentelemetry.io-otel.txt` | `go.opentelemetry.io/otel` | Apache-2.0 | the module's `LICENSE`, v1.47.0 |
| `go.opentelemetry.io-otel-log.txt` | `go.opentelemetry.io/otel/log` | Apache-2.0 | the module's `LICENSE`, v1.47.0 |
| `go.opentelemetry.io-otel-metric.txt` | `go.opentelemetry.io/otel/metric` | Apache-2.0 | the module's `LICENSE`, v1.47.0 |
| `go.opentelemetry.io-otel-trace.txt` | `go.opentelemetry.io/otel/trace` | Apache-2.0 | the module's `LICENSE`, v1.47.0 |
| `go.yaml.in-yaml-v3.txt` | `go.yaml.in/yaml/v3` | MIT and Apache-2.0 | the module's `LICENSE`, v3.0.5 |
| `go.yaml.in-yaml-v3-NOTICE.txt` | `go.yaml.in/yaml/v3` | Apache-2.0's notice | the module's `NOTICE`, v3.0.5 |
| `go.yaml.in-yaml-v4.txt` | `go.yaml.in/yaml/v4` | MIT and Apache-2.0 | the module's `LICENSE`, v4.0.0-rc.2 |
| `go.yaml.in-yaml-v4-NOTICE.txt` | `go.yaml.in/yaml/v4` | Apache-2.0's notice | the module's `NOTICE`, v4.0.0-rc.2 |
| `golang.org-x-crypto.txt` | `golang.org/x/crypto` | BSD-3-Clause | the module's `LICENSE`, v0.58.1-0.20261009181718-2f1f834330b2 |
| `golang.org-x-exp.txt` | `golang.org/x/exp` | BSD-3-Clause | the module's `LICENSE`, v0.0.0-20240823005443-9b4947da3948 |
| `golang.org-x-sync.txt` | `golang.org/x/sync` | BSD-3-Clause | the module's `LICENSE`, v0.16.0 |
| `golang.org-x-sys.txt` | `golang.org/x/sys` | BSD-3-Clause | the module's `LICENSE`, v0.49.0 |
| `google.golang.org-genproto-googleapis-api.txt` | `google.golang.org/genproto/googleapis/api` | Apache-2.0 | the module's `LICENSE`, v0.0.0-20240826202546-f6391c0de4c7 |
| `google.golang.org-genproto-googleapis-rpc.txt` | `google.golang.org/genproto/googleapis/rpc` | Apache-2.0 | the module's `LICENSE`, v0.0.0-20240826202546-f6391c0de4c7 |
| `google.golang.org-protobuf.txt` | `google.golang.org/protobuf` | BSD-3-Clause | the module's `LICENSE`, v1.36.10 |

## The firmware

| File | Components | Licence | Copied from |
|---|---|---|---|
| `esp-idf.txt` | `idf` | Apache-2.0 | ESP-IDF v5.5.6's `LICENSE` |
| `esp-idf-COPYRIGHT.rst` | `idf` | various | ESP-IDF v5.5.6's `docs/en/COPYRIGHT.rst`: the third-party software inside ESP-IDF (FreeRTOS, lwIP, mbedTLS, newlib and the rest), with their licences |
| `esp-idf-newlib.txt` | `idf` | BSD and others, each with its notice | ESP-IDF v5.5.6's `components/newlib/COPYING.NEWLIB`: newlib, the C library the firmware links (`CONFIG_LIBC_NEWLIB`) |
| `esp-idf-lwip.txt` | `idf` | BSD-3-Clause | ESP-IDF v5.5.6's `components/lwip/lwip/COPYING`: lwIP, the TCP/IP stack |
| `esp-idf-wpa_supplicant.txt` | `idf` | BSD-3-Clause | ESP-IDF v5.5.6's `components/wpa_supplicant/COPYING`: wpa_supplicant, for Wi-Fi's security |
| `esp-idf-freertos.txt` | `idf` | MIT | ESP-IDF v5.5.6's `components/freertos/FreeRTOS-Kernel/LICENSE.md`, after the copyright line at the head of its `tasks.c`: FreeRTOS |
| `esp-idf-cjson.txt` | `idf` | MIT | ESP-IDF v5.5.6's `components/json/cJSON/LICENSE`: cJSON |
| `esp-idf-http_parser.txt` | `idf` | MIT | ESP-IDF v5.5.6's `components/http_parser/LICENSE.txt`: the HTTP parser under the offline fetch's client |
| `esp-idf-tlsf.txt` | `idf` | BSD-3-Clause | TLSF's notice, as `lvgl-tlsf.txt` holds it: ESP-IDF's heap allocator (`components/heap/tlsf/tlsf.c`, `SPDX-FileCopyrightText: 2006-2016 Matthew Conte`, BSD-3-Clause) is the same TLSF by the same author |
| `esp-idf-ubsan.txt` | `idf` | BSD-2-Clause | the notice at the head of ESP-IDF v5.5.6's `components/esp_system/ubsan.c`, without its `//` comment marks: the UBSAN runtime, which every image links |
| `lcd349-kit.txt` | `lcd349` | Apache-2.0 | lcd349-kit's `LICENSE` (its `components/lcd349` ships none), as herdr-pager's `tools/release/licenses/` holds it; the same bytes as the kit's own `LICENSE` (compared 2026-11-30) |
| `lvgl.txt` | `lvgl/lvgl` | MIT | LVGL 9.6.0's `LICENCE.txt` |
| `lvgl-tlsf.txt` | `lvgl/lvgl` | BSD-3-Clause | LVGL 9.6.0's `src/stdlib/builtin/LICENSE_TLSF.txt` (one line), then TLSF's own notice, at the head of `src/stdlib/builtin/lv_tlsf.h`, without its `**` comment marks: its built-in allocator, which the firmware uses (`CONFIG_LV_USE_BUILTIN_MALLOC`) |
| `lvgl-sprintf.txt` | `lvgl/lvgl` | MIT | LVGL 9.6.0's `src/stdlib/builtin/LICENSE_SPRINTF.txt`: its built-in `printf`, which the firmware uses (`CONFIG_LV_USE_BUILTIN_SPRINTF`) |
| `lvgl-font-montserrat-OFL.txt` | `montserrat` | OFL-1.1 | LVGL 9.6.0's `scripts/generators/built_in_font/font_license/Montserrat/OFL.txt` |
| `lvgl-font-fontawesome5.txt` | `fontawesome5` | Font Awesome Free (OFL-1.1 for the font) | LVGL 9.6.0's `scripts/generators/built_in_font/font_license/FontAwesome5/LICENSE.txt` |
| `libssh-COPYING.txt` | `david-cermak/libssh` | LGPL-2.1 | the component's `libssh-mirror/COPYING`, 0.12.2 |
| `libssh-BSD.txt` | `david-cermak/libssh` | BSD | the component's `libssh-mirror/BSD`, 0.12.2: the parts of libssh under a BSD licence |
| `espressif-sock_utils.txt` | `espressif/sock_utils` | Apache-2.0 | the component's `LICENSE`, 0.3.0 |
| `espressif-esp_lcd_axs15231b.txt` | `espressif/esp_lcd_axs15231b` | Apache-2.0 | the component's `license.txt`, 2.1.1 |
| `espressif-esp_codec_dev.txt` | `espressif/esp_codec_dev` | Apache-2.0 | the component's `LICENSE`, 1.6.2 (its `zl38063` driver, under its own licence, isn't built: `CONFIG_CODEC_ZL38063_SUPPORT` is off) |
| `espressif-esp_lcd_touch.txt` | `espressif/esp_lcd_touch` | Apache-2.0 | the component's `license.txt`, 1.2.1 |
| `espressif-cmake_utilities.txt` | `espressif/cmake_utilities` | Apache-2.0 | the component's `license.txt`, 0.5.3 |

## The setup page's flasher

These nine came with ESP Web Tools from herdr-pager's `tools/release/licenses/` (phase 3's 1.1). The packages are the ones in the vendored ESP Web Tools' `package-lock.json`, but `@types/trusted-types`, type declarations with no code. The browser build keeps none of their licence comments, so these files are their notices.

| File | Components | Licence | Copied from |
|---|---|---|---|
| `esp-web-tools.txt` | `esp-web-tools` | Apache-2.0 | the package's `LICENSE` (the vendored copy beside it), 10.4.0 |
| `npm-material-web.txt` | `@material/web` | Apache-2.0 | the package's `LICENSE`, 2.4.1 |
| `npm-esptool-js.txt` | `esptool-js` | Apache-2.0 | the package's `LICENSE`, 0.6.0 |
| `npm-improv-wifi-serial-sdk.txt` | `improv-wifi-serial-sdk` | Apache-2.0 | the package's `LICENSE`, 2.8.0 |
| `npm-lit.txt` | `lit`, `lit-element`, `lit-html`, `@lit/reactive-element`, `@lit-labs/ssr-dom-shim` | BSD-3-Clause | `lit`'s `LICENSE`, 3.3.3; `lit-element`'s and `@lit/reactive-element`'s are the same text, `lit-html`'s too but for a final newline, and `@lit-labs/ssr-dom-shim` ships none (its `package.json` says BSD-3-Clause; it's from the same lit repository) |
| `npm-pako.txt` | `pako` | MIT AND Zlib: this is the MIT part | the package's `LICENSE`, 2.2.0 |
| `npm-pako-zlib.txt` | `pako` | Zlib | the notice at the head of the package's `lib/zlib/deflate.js`, without its `//` comment marks |
| `npm-atob-lite.txt` | `atob-lite` | MIT | the package's `LICENSE.md`, 2.0.0 |
| `npm-tslib.txt` | `tslib` | 0BSD | the package's `LICENSE.txt`, 2.8.1 |

libssh is LGPL-2.1: each release also carries libssh 0.12.2's full source as the firmware was built with it, with how to relink the firmware against a changed libssh (`libssh-0.12.2-source.tar.gz`), and this repository's source and build files are public.

When a component is added or updated, or its licence changes, copy its licence file here verbatim, add or change its row here and in `THIRD_PARTY.md`, and run `go test ./internal/repocheck/`. `make dist` and `tools/release/pack` copy every file here into the archive; `pack` refuses an empty one.
