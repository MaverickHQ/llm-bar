# ESP Web Tools 10.4.0, vendored

- **What:** the browser build (`dist/web/`) of [ESP Web Tools](https://github.com/esphome/esp-web-tools) 10.4.0, by ESPHome (the Open Home Foundation), Apache-2.0 (`LICENSE`, from the package). The setup page flashes the pager with it (phase 5 design D5P-4).
- **From:** the npm package `esp-web-tools@10.4.0`, checked with valvur `check_package` (not flagged) on 2026-11-03 and again on 2026-11-07.
  - The registry's `shasum` (sha1): `594e2c7c06dced84bfc6dd1d0ee80e591867769f`
  - Its `integrity`: `sha512-3pwkeFFm5Fj7UQo8SJNYK5RXrtNCpq6X9QoI6bMT4GBZWgrJqjn0YvM9ihG74BtMoSFYXfmDtkehuxe50PTMPQ==`, which is sha512 `de9c24785166e458…d0f4cc3d` in hex; the tarball's own `shasum -a 512` matched it before anything was taken from it.
- **What's here:** `package/dist/web/*` unchanged, `package/LICENSE` and `package/package.json`. Nothing else from the package (its TypeScript sources, logos, screenshots or scripts).
- **What its browser build bundles:** its `package.json`'s dependencies, `lit`, `@material/web`, `esptool-js`, `improv-wifi-serial-sdk` and `tslib`, with theirs. That `package.json` is the package's own, kept for its version and licence fields: it isn't this project's manifest, and nothing installs from it. valvur `check_package` flagged none of them (2026-11-07). `THIRD_PARTY.md` lists ESP Web Tools and what it bundles.
- **`package-lock.json`, the runtime part of the release's lock file** (added 2026-11-07, open-items O-94): the browser build bundles the package's runtime dependencies at the versions its own lock resolved, but `package.json` names only ranges, so a scan couldn't check them (valvur: `inconclusive`). This file is `package-lock.json` from ESP Web Tools' tag `10.4.0` (commit `fab2ba48253d19fd29a15af57bec771d34978b62`), its `dependencies` the same as this `package.json`'s, with the 304 packages it marks `"dev": true` (the build tools, rollup, babel, typescript and the rest, which never reach the bundle) removed and its version set to 10.4.0. The 12 left are what the bundle carries: `lit` 3.3.3, `lit-element` 4.2.0, `lit-html` 3.3.0, `@lit/reactive-element` 2.1.0, `@lit-labs/ssr-dom-shim` 1.2.0, `@material/web` 2.4.1, `esptool-js` 0.6.0 (with `pako` 2.2.0 and `atob-lite` 2.0.0), `improv-wifi-serial-sdk` 2.8.0, `tslib` 2.8.1 and `@types/trusted-types` 2.0.7. valvur `check_package` cleared all 12, and a valvur scan of them found no vulnerability (2026-11-07). On an update, take the new tag's lock the same way.
- **Nothing is fetched at run time:** the page loads `install-button.js` from here, and it imports only its own chunks beside it. Its scripts name other sites only as links a person may follow (USB drivers, Home Assistant), never as something to load.
- **Under the page's CSP:** ESP Web Tools styles its elements through constructable style sheets, which `style-src 'self'` allows. Two static `style` attributes in `index-*.js` (the no-port-picked help's icon size and an SVG fill) are dropped, so that icon may draw at its natural size. No directive was added for them.
- **To update:** take a new version the same way, into a folder of its own name; change the `<script>` in `../../../index.html`, this repository's `THIRD_PARTY.md` and the licence texts in `tools/release/licenses/` (one per bundled package; `TestTheLicencesCoverTheSetupPagesBundle` names any missing), and the test's expectations if the chunk names it reads change.

## In llm-bar

- **Copied from herdr-pager** ([github.com/MaverickHQ/herdr-pager](https://github.com/MaverickHQ/herdr-pager), the owner's own, Apache-2.0): its `bridge/internal/setup/web/esp-web-tools/10.4.0/`, whole, with `git archive` at `199a40ff0b87d756738048756ebea5d81fc1a650`, a commit in its private repository from before its public `v1.0.0` (its public history starts at that release, so the commit isn't in it), on 2026-11-24 (llm-bar's phase 3, task 1.1; design D45). valvur `check_package` cleared the 12 packages above again (the index of 2026-11-23). The text above is herdr-pager's; in llm-bar, the page is `llm-bar setup`'s (`internal/setup/`), the licence texts are in `licenses/` at the repository's root, and `THIRD_PARTY.md` lists them.
- **The only change here is this section.** Every other file is herdr-pager's byte for byte. `TestVendoredFlasherMatchesSource` (`internal/setup/vendor_test.go`) checks each against the sha256 below, which `shasum -a 256` gave for herdr-pager's files at that commit; a file changed, added or missing fails it. On an update, list the new folder's files the same way, from its source.

| File | sha256 |
|---|---|
| `LICENSE` | `c71d239df91726fc519c6eb72d318ec65820627232b2f796219e87dcf35d0ab4` |
| `package.json` | `f3e3fdf7eaff2c06cfbdd13e7ec45a1e88088840134bae57cea5fcab9ab545cd` |
| `package-lock.json` | `84ef42f84124878e19e922eae0e1d7dcd738b9b36b02e63ade7a4875e19928f8` |
| `install-button.js` | `46128e030adf46ce3876ac28ca2103ee842cc50526e49409e8430e3b4c795f79` |
| `install-dialog-im156JnI.js` | `6dcfc30fb4bbf18e19a141c5eb9a694edafc5d4480b45762c221173f47effdb5` |
| `index-Dt9w-IG1.js` | `1967f0ef76d492c982284c15c48f5c5022a37137786bc16a1e2d012cf69a2166` |
| `styles-sT2V1cOw.js` | `ad32b41ad8507aed4f7241178d9a472457355ecf0282faaa655de3ea37809c9a` |
| `esp32-DNPRK0Ay.js` | `ec2dd4fca5b46a9655b153312d2d1183b2a7fbaec4073955839a4a0432df04d0` |
| `esp32c2-CQ3ns5Nm.js` | `46daa5633a1088e35b1185f046e1fa0612f163391f2be9f4f2ba51d24ee1e7ae` |
| `esp32c3-2tchr35W.js` | `814afa136c90d2645e9094d0a4ab78dd00ccbd622e5e635c238d86023818d00b` |
| `esp32c5-CeCSizBL.js` | `796a1a410b8bfffefa6068b2f78fdd547542d9b8d45d1338bfb1125bb804e395` |
| `esp32c6-DolpfL0e.js` | `ac8db86eb42c223fe47d3e74e5d03422eb9a45cc54d31df18a5bb2f38c28048e` |
| `esp32c61-C8HktcOt.js` | `c1090dce2ed0ac6909945ec1cdf73ee199821b592e9c748f28c0b029baf1cc60` |
| `esp32h2-L0n5WuSo.js` | `e7c3be1c07192fa678a46eea6d480e8c5a73098c1cceaa4097ef3c44052e9594` |
| `esp32p4-MR0ikcda.js` | `7648a93d8edcfb3898aad0799c8103c8f855f088b7cb2d3dc1415a14392f3d29` |
| `esp32s2-w9SUkb7o.js` | `5b0c5ca43181096c044ce6280fc9cf616e161e566390ba10997c5a6cc97d53c4` |
| `esp32s3-DQt_R3ZE.js` | `6a874d98e77dba5602100660c1c0cf1d3b3e6c0bc7b07ce3959d77c6106cef66` |
| `stub_flasher_32-BLbsWvxO.js` | `57581b04181316599594acb500b7a36316e9861f244508fb3c9efe0ccad9f27e` |
| `stub_flasher_32c2-wLQhZItC.js` | `dae20b50bc4b5d54982204fd86f7aace42c8e2a0953938e0fe3516fc544a4cd2` |
| `stub_flasher_32c3-DmSvHQKL.js` | `3f37f501942572fdec58c8cc3550ad558c931a9469b3e65fb88c9b016c1a39a7` |
| `stub_flasher_32c5-D1WK4DyB.js` | `221fa5ffb15094c439ee4dcb53157b3f7cd1dec7383297a6185b1d1b5cd60a9f` |
| `stub_flasher_32c6-ZuxjUVr4.js` | `8c936767aafb82e5e1e61cc965ace311f89182b1335737f1cd3bf2ac7573f014` |
| `stub_flasher_32c61-DeKkw9vN.js` | `7720d8b83e696520fa80e46829b0e5aa6ea88596dee6d448a5b1d8d8fef55715` |
| `stub_flasher_32h2-CZ4EIL3w.js` | `a6724fc931e0bb9153c9b104cfe128b66ab0e71e405c10d529951debb31387d8` |
| `stub_flasher_32p4-CpHBYEwI.js` | `fcf4cb2317525fd942210df8be84064b631ffe208f11aec81b53c8ccb6e359e2` |
| `stub_flasher_32p4rc1-DyGqUAeZ.js` | `d032d82b4188867dd2951b1f02bd5bcf8a7669e16184bbda87b67b757d7ec352` |
| `stub_flasher_32s2-CrsP1231.js` | `61bf5c06933184007050bb9fa6c93d0577e42208b5212cda7e806ac614b0e14a` |
| `stub_flasher_32s3-CiJyd6Fk.js` | `7c05cb1dc75da8ebca5199e53de474e037f82ce5bf1978330a35354e40e87494` |
| `stub_flasher_8266-CQFcqJ_a.js` | `7ca214be908aacff37fd937188f55042c9aeae8af30da7141d634ef68778fc79` |
