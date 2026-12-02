/* Pairing mode (app_internal.h, R9.7): the device's side of `llm-bar provision`, over the USB
 * serial console. The contract is the copied host side's fixtures and their README
 * (internal/link/testdata/provisioning/): what each @P line holds, the limits, the timings, and what
 * each line and button does in each state (§The device's states).
 *
 * Pairing is two steps (task 17.0g, ADR 0014's decision 10, after herdr-pager's ADR 0011), so
 * nothing secret reaches the device before both fingerprints are confirmed. An unpaired boot shows
 * PAIR VIA USB and writes a prov_hello at once and every 2 s. A prov_offer (the name, address, port,
 * host key and the Mac's name: nothing secret) shows the host's name and both full fingerprints for
 * 30 s: only a 1 s BOOT hold confirms it; a short press, PWR or the 30 s cancel it. Confirmed, the
 * device says so in a prov_hello at once, and waits 30 s for the prov_set: the networks, with the
 * offer's host key exactly. It takes that without another press, stores it all and restarts paired;
 * any other prov_set, PWR or the 30 s discard everything. The offer is never stored. The device's
 * private key never reaches the core.
 *
 * Adapted from herdr-pager's firmware/main/app/pairing.c at 988a8e9, and its two steps at 199a40f
 * (device/main/ORIGIN.md), where a BOOT press confirms: here it's a hold, so a stray press can't
 * pair. */
#include <stdio.h>
#include <string.h>

#include "app_internal.h"
#include "mbedtls/base64.h"
#include "mbedtls/sha256.h"

#define HELLO_MS 2000    /* prov_hello, again, while in pairing mode */
#define CONFIRM_MS 30000 /* an offer waits this long for the hold or PWR; then, confirmed, for its prov_set */
#define HOLD_MS 1000     /* a BOOT hold this long confirms the offer */
#define OK_TIMES 3       /* ok goes out three times: a console the Mac isn't reading can cut a line */

/* Writes prov_result on the serial console: ok, or not ok with err. */
static void result(app_out_t *out, const char *err)
{
    app_action_t *a = app_emit(out, APP_ACT_SERIAL);
    if (a == NULL) {
        return;
    }
    int n = err == NULL ? snprintf(a->text, sizeof(a->text), "@P {\"t\":\"prov_result\",\"ok\":true}")
                        : snprintf(a->text, sizeof(a->text), "@P {\"t\":\"prov_result\",\"ok\":false,\"err\":\"%s\"}", err);
    a->len = (size_t)n; /* err is one of the README's five words: it fits */
}

static void hello(app_state_t *s, app_ms_t now, app_out_t *out)
{
    static const char *const states[] = {
        [APP_PAIR_WAITING] = "waiting", [APP_PAIR_CONFIRMING] = "confirming", [APP_PAIR_CONFIRMED] = "confirmed"};
    s->pair.hello_at = now + HELLO_MS;
    app_action_t *a = app_emit(out, APP_ACT_SERIAL);
    if (a == NULL) {
        return;
    }
    a->len = codec_prov_hello(s->fw, s->pair.pubkey, states[s->pair.state], a->text, sizeof(a->text));
    if (a->len == 0) {
        out->n--; /* it doesn't fit: write nothing */
    }
}

/* Forgets the offer and any prov_set, passwords and all, and answers err: back to PAIR VIA USB,
 * waiting for the next offer. */
static void discard(app_state_t *s, const char *err, app_out_t *out)
{
    s->pair.state = APP_PAIR_WAITING;
    memset(&s->pair.offer, 0, sizeof(s->pair.offer));
    memset(&s->pair.set, 0, sizeof(s->pair.set));
    result(out, err);
    s->dirty = true;
}

/* Stores value under key in llm-bar's namespace, never herdr-pager's (R9.9). value is the state's,
 * so it's good until the next app_handle. */
static void store(app_out_t *out, const char *key, const char *value)
{
    app_action_t *a = app_emit(out, APP_ACT_STORE);
    if (a != NULL) {
        snprintf(a->ns, sizeof(a->ns), "%s", APP_NVS_NS);
        snprintf(a->key, sizeof(a->key), "%s", key);
        a->data = value;
        a->len = strlen(value);
    }
}

/* Everything accept writes fits one app_out_t: the stores, the oks, the restart and a render. */
_Static_assert(3 + 2 * APP_NETS_MAX + 1 + OK_TIMES + 1 + 1 <= APP_MAX_ACTIONS, "pairing's accept doesn't fit");

/* Stores the confirmed offer and its prov_set, the pinned host key last: it's what makes the device
 * paired, so a write cut short leaves it unpaired, never paired to half a setting. Then ok, and the
 * restart, paired. */
static void accept(app_state_t *s, app_out_t *out)
{
    const app_prov_offer_t *o = &s->pair.offer;
    const app_prov_set_t *p = &s->pair.set;
    s->pair.accepted = true;
    store(out, APP_KEY_HOST, o->host);
    store(out, APP_KEY_PORT, o->port);
    store(out, APP_KEY_WIFI_N, p->n_nets_text);
    for (uint8_t i = 0; i < p->n_nets; i++) {
        char key[APP_STORE_KEY_MAX + 1];
        snprintf(key, sizeof(key), "wifi%u_ssid", (unsigned)i);
        store(out, key, p->nets[i].ssid);
        snprintf(key, sizeof(key), "wifi%u_pass", (unsigned)i);
        store(out, key, p->nets[i].pass);
    }
    store(out, APP_KEY_HOST_KEY, o->host_key);
    for (int i = 0; i < OK_TIMES; i++) {
        result(out, NULL);
    }
    app_emit(out, APP_ACT_REBOOT);
}

/* When the BOOT press in progress confirms the offer shown: 1 s after it began, if it began while
 * the offer was shown; APP_NEVER if it doesn't. */
static app_ms_t hold_at(const app_state_t *s)
{
    if (s->pair.state != APP_PAIR_CONFIRMING || !s->pair.press[APP_BTN_BOOT].down ||
        s->pair.press[APP_BTN_BOOT].t_down < s->pair.confirm_at) {
        return APP_NEVER;
    }
    return s->pair.press[APP_BTN_BOOT].t_down + HOLD_MS;
}

/* The hold confirmed the offer: it says so at once, and waits 30 s for the prov_set. */
static void confirm(app_state_t *s, app_ms_t now, app_out_t *out)
{
    s->pair.state = APP_PAIR_CONFIRMED;
    s->pair.until = now + CONFIRM_MS;
    hello(s, now, out);
    s->dirty = true;
}

void pairing_enter(app_state_t *s, const app_boot_t *b, app_ms_t now, app_out_t *out)
{
    s->pair.active = true;
    snprintf(s->pair.pubkey, sizeof(s->pair.pubkey), "%s", b->pubkey != NULL ? b->pubkey : "");
    hello(s, now, out);
    s->dirty = true;
}

/* Another offer, read only to tell a valid one (busy) from an invalid one (which ends the confirmed
 * offer), so the confirmed offer isn't overwritten. Static, as the core's other scratch is. */
static app_prov_offer_t s_other;

/* What a line does in each state: the README's §The device's states. (Confirmed, herdr-pager's code
 * answers any offer busy; its README, the contract, ends the offer on an invalid one, and so does
 * this.) */
void pairing_line(app_state_t *s, const char *data, size_t len, app_ms_t now, app_out_t *out)
{
    if (!s->pair.active || s->pair.accepted) {
        return; /* outside pairing mode, @P lines are ignored */
    }
    app_prov_kind_t kind = codec_prov_kind(data, len);
    if (kind == APP_PROV_PAIR_AGAIN) {
        return; /* unpaired already: pair again asks nothing of it, and its prov_hello goes on (R9.8) */
    }
    switch (s->pair.state) {
    case APP_PAIR_WAITING:
        /* Only an offer: a prov_set here has no confirmed offer (an older llm-bar sends one alone). */
        if (kind != APP_PROV_OFFER || !codec_prov_offer(data, len, &s->pair.offer)) {
            discard(s, "invalid", out);
            return;
        }
        s->pair.state = APP_PAIR_CONFIRMING;
        s->pair.confirm_at = now;
        s->pair.until = now + CONFIRM_MS;
        s->dirty = true;
        break;
    case APP_PAIR_CONFIRMING:
        /* A prov_set before the hold has no confirmed offer, and ends this one; anything else waits
         * its turn: the one shown stays. */
        if (kind == APP_PROV_SET) {
            discard(s, "invalid", out);
        } else {
            result(out, "busy");
        }
        break;
    case APP_PAIR_CONFIRMED:
        if (kind == APP_PROV_OFFER && codec_prov_offer(data, len, &s_other)) {
            result(out, "busy"); /* another valid offer waits its turn: the confirmed offer stays */
        } else if (kind == APP_PROV_SET && codec_prov_set(data, len, &s->pair.set) &&
                   strcmp(s->pair.set.host_key, s->pair.offer.host_key) == 0) {
            accept(s, out);
        } else {
            discard(s, "invalid", out); /* another key, a broken prov_set, or any other line */
        }
        break;
    }
}

void pairing_button(app_state_t *s, app_btn_t btn, bool down, app_ms_t t, app_out_t *out)
{
    if (btn != APP_BTN_BOOT && btn != APP_BTN_PWR) {
        return;
    }
    if (down) {
        s->pair.press[btn].down = true;
        s->pair.press[btn].t_down = t;
        return;
    }
    if (!s->pair.press[btn].down) {
        return;
    }
    s->pair.press[btn].down = false;
    if (s->pair.state == APP_PAIR_WAITING || s->pair.accepted || s->pair.press[btn].t_down < s->pair.confirm_at) {
        return; /* waiting, the buttons do nothing; and a press from before the offer doesn't answer it */
    }
    /* A release, of a press that began after the offer came: PWR cancels, in either state; so does a
     * short BOOT press while the offer is shown (a hold confirmed it already). Confirmed, the hold's
     * own release, and any later BOOT press, do nothing. */
    if (btn == APP_BTN_PWR || s->pair.state == APP_PAIR_CONFIRMING) {
        discard(s, "cancelled", out);
    }
}

void pairing_timers(app_state_t *s, app_ms_t now, app_out_t *out)
{
    if (!s->pair.active || s->pair.accepted) {
        return;
    }
    if (s->pair.state == APP_PAIR_CONFIRMING) {
        app_ms_t hold = hold_at(s);
        if (hold <= now && hold < s->pair.until) { /* held 1 s, inside the 30 s */
            confirm(s, hold, out);
            return;
        }
    }
    if (s->pair.state != APP_PAIR_WAITING && now >= s->pair.until) {
        discard(s, "timeout", out);
    }
    if (now >= s->pair.hello_at) {
        hello(s, now, out);
    }
}

app_ms_t pairing_deadline(const app_state_t *s)
{
    if (!s->pair.active || s->pair.accepted) {
        return APP_NEVER;
    }
    app_ms_t d = s->pair.hello_at;
    if (s->pair.state != APP_PAIR_WAITING && s->pair.until < d) {
        d = s->pair.until;
    }
    if (hold_at(s) < d) {
        d = hold_at(s);
    }
    return d;
}

#define AGAIN_MS 60000 /* PAIR AGAIN? waits this long for the hold, then goes back to the screens */

void again_line(app_state_t *s, const char *data, size_t len, app_ms_t now)
{
    if (s->again.asking || s->again.forgetting || codec_prov_kind(data, len) != APP_PROV_PAIR_AGAIN) {
        return; /* asking already, the request again; or not the request: ignored outside pairing mode */
    }
    s->again.asking = true;
    s->again.asked_at = now;
    s->again.until = now + AGAIN_MS;
    memset(s->again.press, 0, sizeof(s->again.press));
    memset(s->press, 0, sizeof(s->press)); /* a press already down does nothing on the screens after */
    s->dirty = true;
}

/* Back to the screens, nothing forgotten. */
static void again_cancel(app_state_t *s)
{
    s->again.asking = false;
    s->dirty = true;
}

void again_button(app_state_t *s, app_btn_t btn, bool down, app_ms_t t)
{
    if (btn != APP_BTN_BOOT && btn != APP_BTN_PWR) {
        return;
    }
    if (down) {
        s->again.press[btn].down = true;
        s->again.press[btn].t_down = t;
        return;
    }
    bool was = s->again.press[btn].down;
    s->again.press[btn].down = false;
    if (was && s->again.press[btn].t_down >= s->again.asked_at) {
        again_cancel(s); /* a release before the hold, or PWR: no */
    }
}

/* When the BOOT press in progress forgets the pairing: 1 s after it began, if it began after the
 * request; APP_NEVER if it doesn't. */
static app_ms_t again_hold_at(const app_state_t *s)
{
    if (!s->again.asking || !s->again.press[APP_BTN_BOOT].down || s->again.press[APP_BTN_BOOT].t_down < s->again.asked_at) {
        return APP_NEVER;
    }
    return s->again.press[APP_BTN_BOOT].t_down + HOLD_MS;
}

void again_timers(app_state_t *s, app_ms_t now, app_out_t *out)
{
    if (!s->again.asking) {
        return;
    }
    app_ms_t hold = again_hold_at(s);
    if (hold <= now && hold < s->again.until) {
        /* The owner's yes: forget the host, the networks and the device's own key, then restart in
         * pairing mode, where provision goes on with the two steps (R9.7). */
        s->again.asking = false;
        s->again.forgetting = true;
        app_emit(out, APP_ACT_UNPAIR);
        app_emit(out, APP_ACT_REBOOT);
        return;
    }
    if (now >= s->again.until) {
        again_cancel(s);
    }
}

app_ms_t again_deadline(const app_state_t *s)
{
    if (!s->again.asking) {
        return APP_NEVER;
    }
    app_ms_t hold = again_hold_at(s);
    return hold < s->again.until ? hold : s->again.until;
}

/* A key's fingerprint as OpenSSH prints it: "SHA256:" and the unpadded base64 of the SHA-256 of the
 * key's blob. Hashing and base64 are mbedtls's. Adapted from herdr-pager's app/keys.c. */
static bool fingerprint(const char *key, char *out, size_t size)
{
    const char *b64 = strchr(key, ' ');
    if (b64 == NULL) {
        return false;
    }
    b64++;
    unsigned char blob[APP_KEY_MAX], digest[32], enc[48];
    size_t blob_len, enc_len;
    if (mbedtls_base64_decode(blob, sizeof(blob), &blob_len, (const unsigned char *)b64, strlen(b64)) != 0 ||
        mbedtls_sha256(blob, blob_len, digest, 0) != 0 ||
        mbedtls_base64_encode(enc, sizeof(enc), &enc_len, digest, sizeof(digest)) != 0) {
        return false;
    }
    while (enc_len > 0 && enc[enc_len - 1] == '=') {
        enc_len--;
    }
    return snprintf(out, size, "SHA256:%.*s", (int)enc_len, (const char *)enc) < (int)size;
}

void pairing_render(const app_state_t *s, app_render_t *r)
{
    memset(r, 0, sizeof(*r));
    bool shown = s->pair.state != APP_PAIR_WAITING;
    r->screen = shown ? APP_SCREEN_PAIR_CONFIRM : APP_SCREEN_PAIR;
    if (!shown) {
        return;
    }
    /* Confirmed, the same two fingerprints stay up, for the owner to compare with provision's, which
     * asks next. */
    r->pair.confirmed = s->pair.state == APP_PAIR_CONFIRMED;
    /* The host's name is display text: shown as printable ASCII only. */
    size_t n = 0;
    for (const char *c = s->pair.offer.host_name; *c && n < sizeof(r->pair.host_name) - 1; c++) {
        if (*c >= 0x20 && *c <= 0x7e) {
            r->pair.host_name[n++] = *c;
        }
    }
    if (!fingerprint(s->pair.offer.host_key, r->pair.host_fp, sizeof(r->pair.host_fp))) {
        snprintf(r->pair.host_fp, sizeof(r->pair.host_fp), "-");
    }
    if (!fingerprint(s->pair.pubkey, r->pair.dev_fp, sizeof(r->pair.dev_fp))) {
        snprintf(r->pair.dev_fp, sizeof(r->pair.dev_fp), "-");
    }
}
