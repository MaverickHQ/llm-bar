/* The app core's pairing (S1-9, ADR 0004): pairing mode on an unpaired boot, its screens, and the
 * @P lines of `llm-bar provision`, against the copied host side's fixtures
 * (internal/link/testdata/provisioning/, whose README is the contract). Through app_handle only.
 * Two steps since task 17.0g: a prov_offer, confirmed by a 1 s BOOT hold, then its prov_set.
 * Adapted from herdr-pager's firmware/main/app/pairing_test.c at 988a8e9 (device/main/ORIGIN.md). */
#include <dirent.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "app.h"
#include "test_registry.h"
#include "test_rig.h"
#include "unity.h"

/* The fixtures' device key (their README), which the device's hello carries. */
#define DEVICE_KEY "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAnULfN18UYEHFPLj/PhfEMf7NvNdFoELzBJBtMsCVgj"

/* The fixtures' full fingerprints (their README), which the confirm screen shows. */
#define DEVICE_FP "SHA256://a7FlX9Y4t0WSS+W8ANyY4w+5+axSEVbGzNXp6txjY"
#define HOST_FP "SHA256:dsn3PXzY9otII88ZqYD/4URNANyDaFaYUI57pc+mMe0"

#define HOLD_MS 1000     /* a 1 s BOOT hold accepts a prov_set */
#define CONFIRM_MS 30000 /* the README's 30 s, then timeout */

static app_state_t s;
static app_out_t out;

/* Every serial line and store since the last clear_log, across calls: a store's value is copied,
 * since the core's pointer is good only until its next call. */
static struct {
    app_action_kind_t kind;
    char ns[APP_STORE_KEY_MAX + 1];
    char key[APP_STORE_KEY_MAX + 1];
    char text[APP_SEND_MAX + 1];
} s_log[64];
static size_t s_n_log;

static void clear_log(void)
{
    s_n_log = 0;
}

static void handle(const app_event_t *ev, app_ms_t now)
{
    app_handle(&s, ev, now, &out);
    for (size_t i = 0; i < out.n; i++) {
        const app_action_t *a = &out.a[i];
        if (a->kind != APP_ACT_SERIAL && a->kind != APP_ACT_STORE && a->kind != APP_ACT_REBOOT &&
            a->kind != APP_ACT_UNPAIR && a->kind != APP_ACT_SEND) {
            continue;
        }
        TEST_ASSERT_LESS_THAN_size_t(sizeof(s_log) / sizeof(s_log[0]), s_n_log);
        s_log[s_n_log].kind = a->kind;
        memcpy(s_log[s_n_log].ns, a->ns, sizeof(a->ns));
        memcpy(s_log[s_n_log].key, a->key, sizeof(a->key));
        if (a->kind == APP_ACT_STORE) {
            TEST_ASSERT_LESS_THAN_size_t(sizeof(s_log[0].text), a->len);
            memcpy(s_log[s_n_log].text, a->data, a->len);
            s_log[s_n_log].text[a->len] = '\0';
        } else {
            memcpy(s_log[s_n_log].text, a->text, sizeof(a->text));
        }
        s_n_log++;
    }
}

/* The logged serial lines that answer a prov_set: every one but prov_hello. */
static size_t n_results(void)
{
    size_t n = 0;
    for (size_t i = 0; i < s_n_log; i++) {
        n += s_log[i].kind == APP_ACT_SERIAL && strstr(s_log[i].text, "\"prov_hello\"") == NULL;
    }
    return n;
}

/* The last logged answer, or NULL. */
static const char *last_result(void)
{
    for (size_t i = s_n_log; i-- > 0;) {
        if (s_log[i].kind == APP_ACT_SERIAL && strstr(s_log[i].text, "\"prov_hello\"") == NULL) {
            return s_log[i].text;
        }
    }
    return NULL;
}

static size_t n_stores(void)
{
    size_t n = 0;
    for (size_t i = 0; i < s_n_log; i++) {
        n += s_log[i].kind == APP_ACT_STORE;
    }
    return n;
}

/* A @P line from the tool, at now. */
static void prov_line(const char *line, app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_PROV_LINE, .line = {.data = line, .len = strlen(line)}};
    handle(&ev, now);
}

/* A button edge at t, handled at now (the platform may hand one over late). */
static void edge_at(app_btn_t btn, bool down, app_ms_t t, app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = down, .t = t}};
    handle(&ev, now);
}

static void deadline(app_ms_t now);

/* Calls every deadline the core asks for, up to and including t. */
static void run_until(app_ms_t t)
{
    while (out.deadline <= t) {
        deadline(out.deadline);
    }
}

/* A press of btn from t for ms, each edge handled as it happens, and the deadlines between. */
static void press(app_btn_t btn, app_ms_t t, app_ms_t ms)
{
    run_until(t);
    edge_at(btn, true, t, t);
    run_until(t + ms);
    edge_at(btn, false, t + ms, t + ms);
}

/* The provisioning fixture <rel> (under internal/link/testdata/provisioning/), one line without
 * its \n, copied into one of two buffers so two can be compared. */
static const char *prov_fixture(const char *rel)
{
    static char bufs[2][1024];
    static int which;
    char *buf = bufs[which ^= 1];
    char path[256];
    snprintf(path, sizeof(path), "../internal/link/testdata/provisioning/%s", rel);
    size_t len;
    const char *data = rig_read_fixture(path, &len);
    TEST_ASSERT_TRUE(len < sizeof(bufs[0]));
    memcpy(buf, data, len + 1);
    return buf;
}

/* An unpaired boot at now, with the fixtures' device key. */
static void boot_unpaired(app_ms_t now)
{
    static const app_boot_t b = {.fw = "0.1.0", .unpaired = true, .pubkey = DEVICE_KEY};
    app_init(&s);
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev, now);
}

/* The deadline the core asked for, at now. */
static void deadline(app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_DEADLINE};
    handle(&ev, now);
}

/* The one line out writes on the serial console, or NULL. */
static const char *serial(void)
{
    const char *line = NULL;
    for (size_t i = 0; i < out.n; i++) {
        if (out.a[i].kind == APP_ACT_SERIAL) {
            TEST_ASSERT_NULL_MESSAGE(line, "one serial line");
            line = out.a[i].text;
        }
    }
    return line;
}

/* A measure as the UI's fonts would give it, so a hello could be sent if the core chose to. */
static void measure_38(app_caps_t *caps)
{
    caps->lines = 3;
    caps->chars[0] = caps->chars[1] = caps->chars[2] = 38;
}

/* The number of actions of kind in out. */
static int count(app_action_kind_t kind)
{
    int n = 0;
    for (size_t i = 0; i < out.n; i++) {
        n += out.a[i].kind == kind;
    }
    return n;
}

static void test_app_pairing_screen_when_unpaired(void)
{
    app_init(&s);
    app_boot_t b = {.fw = "0.1.0", .measure = measure_38, .unpaired = true};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev, 0);

    /* The pairing screen, drawn at boot. */
    TEST_ASSERT_EQUAL_MESSAGE(1, count(APP_ACT_RENDER), "the pairing screen is drawn at boot");
    TEST_ASSERT_EQUAL(APP_SCREEN_PAIR, app_render(&s)->screen);
    TEST_ASSERT_EQUAL(0, app_render(&s)->n_rows);
    /* No hello: an unpaired device has no host to say it to. */
    TEST_ASSERT_EQUAL(0, count(APP_ACT_SEND));
}

static void test_app_pairing_hello_on_entry(void)
{
    /* Entering pairing mode writes prov_hello at once, waiting, with the device's own key. */
    boot_unpaired(0);
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_hello.txt"), serial());
    TEST_ASSERT_EQUAL_UINT64(2000, out.deadline);

    /* Then every 2 s while in pairing mode (the README's timing): none before, one at 2 s. */
    deadline(1999);
    TEST_ASSERT_NULL(serial());
    deadline(2000);
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_hello.txt"), serial());
    TEST_ASSERT_EQUAL_UINT64(4000, out.deadline);
    deadline(4000);
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_hello.txt"), serial());

    /* A paired boot isn't in pairing mode: no prov_hello. */
    app_init(&s);
    app_boot_t paired = {.fw = "0.1.0", .pubkey = DEVICE_KEY};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &paired};
    handle(&ev, 0);
    TEST_ASSERT_NULL(serial());
    deadline(2000);
    TEST_ASSERT_NULL(serial());
}

static void test_app_pairing_offer_needs_hold(void)
{
    /* Two steps since task 17.0g: the offer is what's shown and held for; its prov_set follows. */
    char set_line[1024], set[1024];
    snprintf(set_line, sizeof(set_line), "%s", prov_fixture("to-device/valid/prov_offer.txt"));
    snprintf(set, sizeof(set), "%s", prov_fixture("to-device/valid/prov_set.txt"));

    /* A valid prov_offer: the confirm screen, with the host's name and both full fingerprints, and
     * no answer yet. */
    boot_unpaired(0);
    clear_log();
    prov_line(set_line, 1000);
    const app_render_t *r = app_render(&s);
    TEST_ASSERT_EQUAL(APP_SCREEN_PAIR_CONFIRM, r->screen);
    TEST_ASSERT_EQUAL_STRING("studio-mac", r->pair.host_name);
    TEST_ASSERT_EQUAL_STRING(HOST_FP, r->pair.host_fp);
    TEST_ASSERT_EQUAL_STRING(DEVICE_FP, r->pair.dev_fp);
    TEST_ASSERT_EQUAL_size_t(0, n_results());
    /* prov_hello goes on, confirming. */
    run_until(2000);
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_hello-confirming.txt"), s_log[s_n_log - 1].text);

    /* A short BOOT press refuses it: cancelled, nothing stored, and back to PAIR VIA USB. */
    press(APP_BTN_BOOT, 3000, 300);
    TEST_ASSERT_EQUAL_size_t(1, n_results());
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_result-cancelled.txt"), last_result());
    TEST_ASSERT_EQUAL(APP_SCREEN_PAIR, app_render(&s)->screen);

    /* So does a PWR press, held or not. */
    prov_line(set_line, 5000);
    press(APP_BTN_PWR, 5500, 1500);
    TEST_ASSERT_EQUAL_size_t(2, n_results());
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_result-cancelled.txt"), last_result());

    /* A short BOOT press handed over late, after its 1 s had passed, is still short (lane fw's
     * review, item 2). */
    prov_line(set_line, 8000);
    edge_at(APP_BTN_BOOT, true, 8100, 8100);
    edge_at(APP_BTN_BOOT, false, 8400, 9500);
    TEST_ASSERT_EQUAL_size_t(3, n_results());
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_result-cancelled.txt"), last_result());

    /* 30 s with no press: timeout, at exactly 30 s. */
    prov_line(set_line, 10000);
    run_until(10000 + CONFIRM_MS - 1);
    TEST_ASSERT_EQUAL_size_t(3, n_results());
    run_until(10000 + CONFIRM_MS);
    TEST_ASSERT_EQUAL_size_t(4, n_results());
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_result-timeout.txt"), last_result());
    TEST_ASSERT_EQUAL(APP_SCREEN_PAIR, app_render(&s)->screen);

    /* A BOOT press already down when the question comes doesn't answer it, however long it's held. */
    run_until(41000);
    edge_at(APP_BTN_BOOT, true, 41000, 41000);
    prov_line(set_line, 41500);
    run_until(43000);
    edge_at(APP_BTN_BOOT, false, 43000, 43000);
    TEST_ASSERT_EQUAL_size_t(4, n_results());
    TEST_ASSERT_EQUAL(APP_SCREEN_PAIR_CONFIRM, app_render(&s)->screen);
    TEST_ASSERT_EQUAL_size_t(0, n_stores());

    /* A 1 s BOOT hold confirms it, as the hold reaches 1 s, before the release: a confirmed hello,
     * and no answer yet. */
    run_until(44000);
    edge_at(APP_BTN_BOOT, true, 44000, 44000);
    run_until(44000 + HOLD_MS - 1);
    TEST_ASSERT_EQUAL_size_t(4, n_results());
    run_until(44000 + HOLD_MS);
    TEST_ASSERT_EQUAL_size_t(4, n_results());
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_hello-confirmed.txt"), s_log[s_n_log - 1].text);
    edge_at(APP_BTN_BOOT, false, 45500, 45500);
    TEST_ASSERT_EQUAL_size_t(4, n_results());

    /* Its prov_set is taken: ok. It goes out three times, because a USB console the Mac isn't
     * reading can cut a line short (herdr-pager's desk checkpoint, 2026-10-24). */
    prov_line(set, 46000);
    TEST_ASSERT_EQUAL_size_t(7, n_results());
    const char *ok = prov_fixture("to-tool/valid/prov_result-ok.txt");
    size_t oks = 0;
    for (size_t i = 0; i < s_n_log; i++) {
        oks += s_log[i].kind == APP_ACT_SERIAL && strcmp(s_log[i].text, ok) == 0;
    }
    TEST_ASSERT_EQUAL_size_t(3, oks);
}

/* Pairs in two steps: prov_offer.txt shown at 1000, a BOOT hold from 2000, then the provisioning
 * fixture rel, a prov_set, at 3500. */
static void pair_with(const char *rel)
{
    char offer[1024], line[1024];
    snprintf(offer, sizeof(offer), "%s", prov_fixture("to-device/valid/prov_offer.txt"));
    snprintf(line, sizeof(line), "%s", prov_fixture(rel));
    boot_unpaired(0);
    clear_log();
    prov_line(offer, 1000);
    press(APP_BTN_BOOT, 2000, HOLD_MS + 200);
    prov_line(line, 3500);
}

static void test_app_pairing_writes_llmbar_only(void)
{
    /* Four networks, the most a prov_set holds, so the most stores: each in namespace llmbar, in
     * this order, the host key last (it's what makes the device paired, so a write cut short
     * leaves it unpaired), and all of them before the ok. */
    pair_with("to-device/valid/prov_set-4-networks.txt");
    static const char *const want[][2] = {
        {"host", "studio-mac.local"},
        {"port", "2277"},
        {"wifi_n", "4"},
        {"wifi0_ssid", "HomeNet-2G"},
        {"wifi0_pass", "correct-horse-battery"},
        {"wifi1_ssid", "Sam\xe2\x80\x99s iPhone"},
        {"wifi1_pass", "hotspot-pass-8"},
        {"wifi2_ssid", "Studio"},
        {"wifi2_pass", "3f6a1c0e9b2d47a8c5e1f09b3d7a2c6e8f4b1d0a9c7e5b3f2d1a0c9e8b7f6a5d"},
        {"wifi3_ssid", "Guest"},
        {"wifi3_pass", ""},
        {"host_key", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIITD0UXh5rvWrJ9ECHIk1KDIInpniagO0TKg6w/6c/tO"},
    };
    size_t k = 0, first_ok = s_n_log;
    for (size_t i = 0; i < s_n_log; i++) {
        if (s_log[i].kind == APP_ACT_SERIAL && strstr(s_log[i].text, "\"ok\":true") != NULL && first_ok == s_n_log) {
            first_ok = i;
        }
        if (s_log[i].kind != APP_ACT_STORE) {
            continue;
        }
        TEST_ASSERT_LESS_THAN_size_t_MESSAGE(sizeof(want) / sizeof(want[0]), k, "more stores than the prov_set holds");
        TEST_ASSERT_EQUAL_STRING("llmbar", s_log[i].ns);
        TEST_ASSERT_EQUAL_STRING(want[k][0], s_log[i].key);
        TEST_ASSERT_EQUAL_STRING(want[k][1], s_log[i].text);
        TEST_ASSERT_LESS_THAN_size_t_MESSAGE(first_ok, i, "stored before the ok");
        k++;
    }
    TEST_ASSERT_EQUAL_size_t(sizeof(want) / sizeof(want[0]), k);
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_result-ok.txt"), last_result());

    /* One network: its two keys, and nothing in herdr-pager's namespace, pager (R9.9). */
    pair_with("to-device/valid/prov_set.txt");
    TEST_ASSERT_EQUAL_size_t(6, n_stores());
    for (size_t i = 0; i < s_n_log; i++) {
        if (s_log[i].kind == APP_ACT_STORE) {
            TEST_ASSERT_EQUAL_STRING("llmbar", s_log[i].ns);
            TEST_ASSERT_NOT_EQUAL(0, strcmp("pager", s_log[i].ns));
        }
    }

    /* Refused (a short press), nothing is stored, and the prov_set after it is invalid. */
    char line[1024];
    snprintf(line, sizeof(line), "%s", prov_fixture("to-device/valid/prov_offer.txt"));
    boot_unpaired(0);
    clear_log();
    prov_line(line, 1000);
    press(APP_BTN_BOOT, 2000, 300);
    prov_line(prov_fixture("to-device/valid/prov_set.txt"), 3000);
    run_until(40000);
    TEST_ASSERT_EQUAL_size_t(0, n_stores());
}

/* The index in the log of the last action of kind, or -1. */
static int log_last(app_action_kind_t kind)
{
    for (size_t i = s_n_log; i-- > 0;) {
        if (s_log[i].kind == kind) {
            return (int)i;
        }
    }
    return -1;
}

static void test_app_pairing_restarts_after_ok(void)
{
    /* Accepted, the device restarts, paired: the restart is the last thing, after every store and
     * all three oks, so `llm-bar provision` has its answer first. Four networks, the longest batch,
     * still end in it. */
    pair_with("to-device/valid/prov_set-4-networks.txt");
    int reboot = log_last(APP_ACT_REBOOT);
    TEST_ASSERT_GREATER_OR_EQUAL_INT(0, reboot);
    TEST_ASSERT_EQUAL_INT((int)s_n_log - 1, reboot);
    TEST_ASSERT_GREATER_THAN_INT(log_last(APP_ACT_STORE), reboot);
    TEST_ASSERT_GREATER_THAN_INT(log_last(APP_ACT_SERIAL), reboot);

    /* Refused, it doesn't restart: it goes on waiting. */
    char line[1024];
    snprintf(line, sizeof(line), "%s", prov_fixture("to-device/valid/prov_offer.txt"));
    boot_unpaired(0);
    clear_log();
    prov_line(line, 1000);
    press(APP_BTN_PWR, 2000, 300);
    prov_line(prov_fixture("to-device/valid/prov_set.txt"), 3000);
    run_until(40000);
    TEST_ASSERT_EQUAL_INT(-1, log_last(APP_ACT_REBOOT));
}

/* Two-step pairing (task 17.0g, ADR 0014's decision 10, herdr-pager's ADR 0011): a prov_offer holds
 * nothing secret. It shows the confirm screen; a 1 s BOOT hold confirms it, which the next prov_hello
 * says; a press cancels; and nothing of an offer is ever stored. */
static void test_pairing_offer_then_boot(void)
{
    char offer[1024];
    snprintf(offer, sizeof(offer), "%s", prov_fixture("to-device/valid/prov_offer.txt"));

    /* The offer: the confirm screen, with the Mac's name and both full fingerprints, no answer, and
     * nothing stored. */
    boot_unpaired(0);
    clear_log();
    prov_line(offer, 1000);
    const app_render_t *r = app_render(&s);
    TEST_ASSERT_EQUAL(APP_SCREEN_PAIR_CONFIRM, r->screen);
    TEST_ASSERT_EQUAL_STRING("studio-mac", r->pair.host_name);
    TEST_ASSERT_EQUAL_STRING(HOST_FP, r->pair.host_fp);
    TEST_ASSERT_EQUAL_STRING(DEVICE_FP, r->pair.dev_fp);
    TEST_ASSERT_FALSE(r->pair.confirmed);
    TEST_ASSERT_EQUAL_size_t(0, n_results());
    TEST_ASSERT_EQUAL_size_t(0, n_stores());
    run_until(2000);
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_hello-confirming.txt"), s_log[s_n_log - 1].text);

    /* A 1 s BOOT hold confirms it: a prov_hello in state confirmed as the hold reaches 1 s, and no
     * answer, no store and no restart. The fingerprints stay up. */
    run_until(3000);
    edge_at(APP_BTN_BOOT, true, 3000, 3000);
    run_until(3000 + HOLD_MS - 1);
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_hello-confirming.txt"), s_log[s_n_log - 1].text);
    run_until(3000 + HOLD_MS);
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_hello-confirmed.txt"), s_log[s_n_log - 1].text);
    TEST_ASSERT_EQUAL_size_t(0, n_results());
    TEST_ASSERT_EQUAL_size_t(0, n_stores());
    TEST_ASSERT_EQUAL_INT(-1, log_last(APP_ACT_REBOOT));
    TEST_ASSERT_EQUAL(APP_SCREEN_PAIR_CONFIRM, app_render(&s)->screen);
    TEST_ASSERT_EQUAL_STRING(HOST_FP, app_render(&s)->pair.host_fp);
    TEST_ASSERT_TRUE(app_render(&s)->pair.confirmed); /* the screen says to confirm on the Mac now */
    /* The hold's release does nothing, and the hello every 2 s goes on saying confirmed. */
    edge_at(APP_BTN_BOOT, false, 4500, 4500);
    TEST_ASSERT_EQUAL_size_t(0, n_results());
    run_until(6000);
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_hello-confirmed.txt"), s_log[s_n_log - 1].text);

    /* Confirmed, PWR cancels, and nothing was stored. */
    press(APP_BTN_PWR, 7000, 200);
    TEST_ASSERT_EQUAL_size_t(1, n_results());
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_result-cancelled.txt"), last_result());
    TEST_ASSERT_EQUAL(APP_SCREEN_PAIR, app_render(&s)->screen);
    run_until(9000);
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_hello.txt"), s_log[s_n_log - 1].text);

    /* Before the hold, a BOOT press cancels: the offer is gone, and the next hello is waiting. */
    prov_line(offer, 10000);
    press(APP_BTN_BOOT, 11000, 300);
    TEST_ASSERT_EQUAL_size_t(2, n_results());
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_result-cancelled.txt"), last_result());
    TEST_ASSERT_EQUAL(APP_SCREEN_PAIR, app_render(&s)->screen);

    /* Confirmed and then left 30 s: timeout, and still nothing stored. */
    prov_line(offer, 12000);
    press(APP_BTN_BOOT, 12500, HOLD_MS + 100); /* confirmed at 13500 */
    run_until(13500 + CONFIRM_MS - 1);
    TEST_ASSERT_EQUAL_size_t(2, n_results());
    run_until(13500 + CONFIRM_MS);
    TEST_ASSERT_EQUAL_size_t(3, n_results());
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_result-timeout.txt"), last_result());
    TEST_ASSERT_EQUAL(APP_SCREEN_PAIR, app_render(&s)->screen);
    TEST_ASSERT_EQUAL_size_t(0, n_stores());
    TEST_ASSERT_EQUAL_INT(-1, log_last(APP_ACT_REBOOT));
}

#define CONFIRMED_AT 3000 /* confirm_offer's hold reaches 1 s then */

/* An unpaired boot, then prov_offer.txt at 1000, confirmed by a BOOT hold from 2000 (at
 * CONFIRMED_AT), released at 3200; the log starts after the boot. */
static void confirm_offer(void)
{
    char offer[1024];
    snprintf(offer, sizeof(offer), "%s", prov_fixture("to-device/valid/prov_offer.txt"));
    boot_unpaired(0);
    clear_log();
    prov_line(offer, 1000);
    run_until(2000);
    edge_at(APP_BTN_BOOT, true, 2000, 2000);
    run_until(CONFIRMED_AT);
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_hello-confirmed.txt"), s_log[s_n_log - 1].text);
    edge_at(APP_BTN_BOOT, false, 3200, 3200);
}

/* The prov_set is taken only after a confirmed offer, within 30 s of the hold, and with the offer's
 * host key exactly (task 17.0g). */
static void test_pairing_set_needs_the_offer(void)
{
    char set[1024];
    snprintf(set, sizeof(set), "%s", prov_fixture("to-device/valid/prov_set.txt"));

    /* With the offer's key, 29 s after the hold confirmed it: taken. Its six keys are stored, ok goes
     * out three times, and the device restarts. */
    confirm_offer();
    run_until(CONFIRMED_AT + 29000);
    prov_line(set, CONFIRMED_AT + 29000);
    TEST_ASSERT_EQUAL_size_t(6, n_stores());
    TEST_ASSERT_EQUAL_size_t(3, n_results());
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_result-ok.txt"), last_result());
    TEST_ASSERT_EQUAL_INT((int)s_n_log - 1, log_last(APP_ACT_REBOOT));

    /* 31 s after: the 30 s ran out (timeout), and the prov_set that comes then is invalid. Nothing
     * is stored. */
    confirm_offer();
    run_until(CONFIRMED_AT + 31000);
    prov_line(set, CONFIRMED_AT + 31000);
    TEST_ASSERT_EQUAL_size_t(2, n_results());
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_result-invalid.txt"), last_result());
    TEST_ASSERT_EQUAL_size_t(0, n_stores());
    TEST_ASSERT_EQUAL_INT(-1, log_last(APP_ACT_REBOOT));

    /* With another key than the offer's: invalid, nothing is stored, and the offer is gone, so the
     * right prov_set after it is invalid too. */
    confirm_offer();
    prov_line(prov_fixture("to-device/valid/prov_set-other-host-key.txt"), 4000);
    TEST_ASSERT_EQUAL_size_t(1, n_results());
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_result-invalid.txt"), last_result());
    TEST_ASSERT_EQUAL(APP_SCREEN_PAIR, app_render(&s)->screen);
    prov_line(set, 5000);
    TEST_ASSERT_EQUAL_size_t(2, n_results());
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_result-invalid.txt"), last_result());
    TEST_ASSERT_EQUAL_size_t(0, n_stores());
    TEST_ASSERT_EQUAL_INT(-1, log_last(APP_ACT_REBOOT));

    /* With no offer: invalid, nothing stored, still waiting. */
    boot_unpaired(0);
    clear_log();
    prov_line(set, 1000);
    TEST_ASSERT_EQUAL_size_t(1, n_results());
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_result-invalid.txt"), last_result());
    TEST_ASSERT_EQUAL(APP_SCREEN_PAIR, app_render(&s)->screen);
    /* And with an offer shown but not yet confirmed: invalid, and the offer is gone. */
    prov_line(prov_fixture("to-device/valid/prov_offer.txt"), 2000);
    prov_line(set, 2500);
    TEST_ASSERT_EQUAL_size_t(2, n_results());
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_result-invalid.txt"), last_result());
    TEST_ASSERT_EQUAL(APP_SCREEN_PAIR, app_render(&s)->screen);
    press(APP_BTN_BOOT, 3000, HOLD_MS + 200);
    run_until(40000);
    TEST_ASSERT_EQUAL_size_t(0, n_stores());
    TEST_ASSERT_EQUAL_INT(-1, log_last(APP_ACT_REBOOT));
}

/* The names of the fixtures in provisioning/<dir>, sorted; returns how many. */
static size_t fixture_names(const char *dir, char names[][64], size_t max)
{
    char path[512];
    snprintf(path, sizeof(path), "%s/../internal/link/testdata/provisioning/%s", LLMBAR_TESTDATA, dir);
    DIR *d = opendir(path);
    TEST_ASSERT_NOT_NULL_MESSAGE(d, path);
    size_t n = 0;
    struct dirent *e;
    while ((e = readdir(d)) != NULL) {
        size_t len = strlen(e->d_name);
        if (len > 4 && strcmp(e->d_name + len - 4, ".txt") == 0) {
            TEST_ASSERT_LESS_THAN_size_t(max, n);
            TEST_ASSERT_LESS_THAN_size_t(64, len);
            memcpy(names[n++], e->d_name, len + 1); /* fits: len < 64 */
        }
    }
    closedir(d);
    qsort(names, n, 64, (int (*)(const void *, const void *))strcmp);
    return n;
}

static void test_app_pairing_refuses_invalid(void)
{
    /* Waiting, every invalid prov_offer or prov_set, and every other line the tool might send by
     * mistake, is answered invalid; nothing is stored, a BOOT hold after it pairs nothing, and the
     * device stays in pairing mode, waiting. */
    char names[32][64];
    size_t n = fixture_names("to-device/invalid", names, 32);
    TEST_ASSERT_GREATER_OR_EQUAL_size_t(16, n);
    for (size_t i = 0; i < n; i++) {
        char rel[128], line[1024];
        snprintf(rel, sizeof(rel), "to-device/invalid/%s", names[i]);
        snprintf(line, sizeof(line), "%s", prov_fixture(rel));
        boot_unpaired(0);
        clear_log();
        prov_line(line, 1000);
        TEST_ASSERT_EQUAL_size_t_MESSAGE(1, n_results(), names[i]);
        TEST_ASSERT_EQUAL_STRING_MESSAGE(prov_fixture("to-tool/valid/prov_result-invalid.txt"), last_result(), names[i]);
        TEST_ASSERT_EQUAL_MESSAGE(APP_SCREEN_PAIR, app_render(&s)->screen, names[i]);
        press(APP_BTN_BOOT, 2000, HOLD_MS + 200);
        run_until(40000);
        TEST_ASSERT_EQUAL_size_t_MESSAGE(0, n_stores(), names[i]);
        TEST_ASSERT_EQUAL_size_t_MESSAGE(1, n_results(), names[i]);
        TEST_ASSERT_EQUAL_STRING_MESSAGE(prov_fixture("to-tool/valid/prov_hello.txt"), s_log[s_n_log - 1].text, names[i]);
    }

    /* Confirmed, each of them ends the offer just the same: invalid, nothing stored, no restart. */
    for (size_t i = 0; i < n; i++) {
        char rel[128], line[1024];
        snprintf(rel, sizeof(rel), "to-device/invalid/%s", names[i]);
        snprintf(line, sizeof(line), "%s", prov_fixture(rel));
        confirm_offer();
        prov_line(line, 4000);
        TEST_ASSERT_EQUAL_size_t_MESSAGE(1, n_results(), names[i]);
        TEST_ASSERT_EQUAL_STRING_MESSAGE(prov_fixture("to-tool/valid/prov_result-invalid.txt"), last_result(), names[i]);
        TEST_ASSERT_EQUAL_MESSAGE(APP_SCREEN_PAIR, app_render(&s)->screen, names[i]);
        TEST_ASSERT_EQUAL_size_t_MESSAGE(0, n_stores(), names[i]);
        TEST_ASSERT_EQUAL_INT_MESSAGE(-1, log_last(APP_ACT_REBOOT), names[i]);
    }

    /* While an offer is shown, any other line but a prov_set is answered busy, and the one shown
     * stays; confirmed, so is another valid offer. Its prov_set then stores the confirmed offer's
     * host, not the others'. */
    char offer[1024];
    snprintf(offer, sizeof(offer), "%s", prov_fixture("to-device/valid/prov_offer.txt"));
    boot_unpaired(0);
    clear_log();
    prov_line(offer, 1000);
    prov_line(prov_fixture("to-device/valid/prov_offer-ip-host.txt"), 1500);
    prov_line(prov_fixture("to-device/invalid/malformed.txt"), 1600);
    prov_line(prov_fixture("to-device/invalid/prov_offer-bad-host.txt"), 1700);
    TEST_ASSERT_EQUAL_size_t(3, n_results());
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_result-busy.txt"), last_result());
    TEST_ASSERT_EQUAL(APP_SCREEN_PAIR_CONFIRM, app_render(&s)->screen);
    press(APP_BTN_BOOT, 2000, HOLD_MS + 200);
    prov_line(prov_fixture("to-device/valid/prov_offer-ip-host.txt"), 3500);
    TEST_ASSERT_EQUAL_size_t(4, n_results());
    TEST_ASSERT_EQUAL_STRING(prov_fixture("to-tool/valid/prov_result-busy.txt"), last_result());
    prov_line(prov_fixture("to-device/valid/prov_set.txt"), 4000);
    size_t hosts = 0;
    for (size_t i = 0; i < s_n_log; i++) {
        if (s_log[i].kind == APP_ACT_STORE && strcmp(s_log[i].key, "host") == 0) {
            TEST_ASSERT_EQUAL_STRING("studio-mac.local", s_log[i].text); /* the one confirmed, not 127.0.0.1 */
            hosts++;
        }
    }
    TEST_ASSERT_EQUAL_size_t(1, hosts);

    /* Each valid offer is shown; each valid prov_set, the 512-byte limit included, is taken after a
     * confirmed offer, unless its host key isn't the offer's. */
    n = fixture_names("to-device/valid", names, 32);
    TEST_ASSERT_GREATER_OR_EQUAL_size_t(7, n);
    for (size_t i = 0; i < n; i++) {
        char rel[128], line[1024];
        snprintf(rel, sizeof(rel), "to-device/valid/%s", names[i]);
        snprintf(line, sizeof(line), "%s", prov_fixture(rel));
        if (strncmp(names[i], "pair_again", 10) == 0) {
            continue; /* a paired device's request, not pairing's: test_app_pair_again */
        }
        if (strncmp(names[i], "prov_offer", 10) == 0) {
            boot_unpaired(0);
            clear_log();
            prov_line(line, 1000);
            TEST_ASSERT_EQUAL_size_t_MESSAGE(0, n_results(), names[i]);
            TEST_ASSERT_EQUAL_MESSAGE(APP_SCREEN_PAIR_CONFIRM, app_render(&s)->screen, names[i]);
            continue;
        }
        confirm_offer();
        prov_line(line, 4000);
        const char *want = strcmp(names[i], "prov_set-other-host-key.txt") == 0 ? "to-tool/valid/prov_result-invalid.txt"
                                                                                : "to-tool/valid/prov_result-ok.txt";
        TEST_ASSERT_EQUAL_STRING_MESSAGE(prov_fixture(want), last_result(), names[i]);
    }
}

/* The logged actions of kind. */
static size_t n_kind(app_action_kind_t kind)
{
    size_t n = 0;
    for (size_t i = 0; i < s_n_log; i++) {
        n += s_log[i].kind == kind;
    }
    return n;
}

/* A paired boot at now (a host stored), then setup.ndjson's line (BOOT held is ack) and the board's
 * card, its credits run out. */
static void boot_paired(app_ms_t now)
{
    static const app_boot_t b = {.fw = "0.1.0", .pubkey = DEVICE_KEY};
    app_init(&s);
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev, now);
    const char *rels[] = {"protocol/to-device/valid/setup.ndjson", "protocol/to-device/valid/card-board.ndjson"};
    for (int i = 0; i < 2; i++) {
        size_t len;
        const char *data = rig_read_fixture(rels[i], &len);
        app_event_t line = {.kind = APP_EV_LINE, .line = {.data = data, .len = len}};
        handle(&line, now + 100 * (app_ms_t)(i + 1));
    }
    run_until(now + 4000);
}

/* R9.8 amended, ADR 0020's decision 6 (task 17.4g): a paired core given the host's pair_again shows
 * PAIR AGAIN?, and a 1 s BOOT hold then forgets the pairing and restarts, unpaired; the hold sends no
 * ack. No hold for 60 s goes back to the board with nothing forgotten. An unpaired core, in pairing
 * mode already, ignores the request: no answer, and PAIR VIA USB stays. */
static void test_app_pair_again(void)
{
    const char *line = prov_fixture("to-device/valid/pair_again.txt");

    boot_paired(0);
    clear_log();
    prov_line(line, 5000);
    TEST_ASSERT_EQUAL_MESSAGE(APP_SCREEN_PAIR_AGAIN, app_render(&s)->screen, "PAIR AGAIN? shown");
    press(APP_BTN_BOOT, 6000, 1200);
    TEST_ASSERT_EQUAL_MESSAGE(1, n_kind(APP_ACT_UNPAIR), "the hold forgets the pairing");
    TEST_ASSERT_EQUAL_MESSAGE(1, n_kind(APP_ACT_REBOOT), "then restarts");
    TEST_ASSERT_EQUAL_MESSAGE(0, n_kind(APP_ACT_SEND), "the hold isn't an ack");

    boot_paired(0);
    clear_log();
    prov_line(line, 5000);
    run_until(64999);
    TEST_ASSERT_EQUAL_MESSAGE(APP_SCREEN_PAIR_AGAIN, app_render(&s)->screen, "still asking at 59.999 s");
    run_until(65000);
    TEST_ASSERT_EQUAL_MESSAGE(APP_SCREEN_BOARD, app_render(&s)->screen, "back to the board after 60 s");
    TEST_ASSERT_EQUAL_MESSAGE(0, n_kind(APP_ACT_UNPAIR), "nothing forgotten");
    TEST_ASSERT_EQUAL_MESSAGE(0, n_kind(APP_ACT_REBOOT), "no restart");

    boot_unpaired(0);
    clear_log();
    prov_line(line, 1000);
    TEST_ASSERT_EQUAL(APP_SCREEN_PAIR, app_render(&s)->screen);
    TEST_ASSERT_EQUAL_MESSAGE(0, n_results(), "no answer");
    TEST_ASSERT_EQUAL(0, n_kind(APP_ACT_UNPAIR));
}

/* The level of the one backlight action in out, or -1 when there's none. */
static int backlight(void)
{
    int level = -1;
    for (size_t i = 0; i < out.n; i++) {
        if (out.a[i].kind == APP_ACT_BACKLIGHT) {
            TEST_ASSERT_EQUAL_INT_MESSAGE(-1, level, "one backlight action");
            level = out.a[i].level;
        }
    }
    return level;
}

/* A paired boot at 0, setup-display.ndjson at 100 (bright 80, dim 8), its credits run out, and the off card
 * (card-off-labelled.ndjson): the app is off, with no input since boot, so it dims at 60 s. */
static void boot_paired_off(void)
{
    static const app_boot_t b = {.fw = "0.1.0", .pubkey = DEVICE_KEY};
    app_init(&s);
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev, 0);
    const char *rels[] = {"protocol/to-device/valid/setup-display.ndjson", "protocol/to-device/valid/card-off-labelled.ndjson"};
    for (int i = 0; i < 2; i++) {
        size_t len;
        const char *data = rig_read_fixture(rels[i], &len);
        app_event_t line = {.kind = APP_EV_LINE, .line = {.data = data, .len = len}};
        handle(&line, 100 * (app_ms_t)(i + 1));
    }
    run_until(4000);
}

/* ADR 0021's decision 13 (C12): PAIR AGAIN? brightens a dimmed bar as it shows, so the BOOT hold that answers it
 * is a press on a bright screen, as R2.4 allows; and the bar doesn't dim during its 60 s. */
static void test_app_pair_again_is_bright(void)
{
    const char *line = prov_fixture("to-device/valid/pair_again.txt");

    boot_paired_off();
    deadline(60000);
    TEST_ASSERT_EQUAL_INT_MESSAGE(8, backlight(), "dimmed: the app off, 60 s without input");
    clear_log();
    prov_line(line, 70000);
    TEST_ASSERT_EQUAL_MESSAGE(APP_SCREEN_PAIR_AGAIN, app_render(&s)->screen, "PAIR AGAIN? shown");
    TEST_ASSERT_EQUAL_INT_MESSAGE(80, backlight(), "it brightens as it shows");
    TEST_ASSERT_FALSE(app_render(&s)->dimmed);
    press(APP_BTN_BOOT, 71000, 1200);
    TEST_ASSERT_EQUAL_MESSAGE(1, n_kind(APP_ACT_UNPAIR), "the hold, on a bright screen, forgets the pairing");
    TEST_ASSERT_EQUAL_MESSAGE(1, n_kind(APP_ACT_REBOOT), "then restarts");

    /* Asked at 30 s, bright, with no input since boot: no dim at 60 s, nor until the question goes at 90 s. */
    boot_paired_off();
    prov_line(line, 30000);
    while (out.deadline < 90000) {
        deadline(out.deadline);
        TEST_ASSERT_EQUAL_INT_MESSAGE(-1, backlight(), "no dim while it asks");
        TEST_ASSERT_EQUAL(APP_SCREEN_PAIR_AGAIN, app_render(&s)->screen);
    }
    TEST_ASSERT_EQUAL_UINT64_MESSAGE(90000, out.deadline, "the question's 60 s");
}

TEST_AREA(app_pairing)
{
    RUN_TEST(test_app_pair_again_is_bright);
    RUN_TEST(test_app_pairing_screen_when_unpaired);
    RUN_TEST(test_app_pairing_hello_on_entry);
    RUN_TEST(test_app_pairing_offer_needs_hold);
    RUN_TEST(test_app_pairing_writes_llmbar_only);
    RUN_TEST(test_app_pairing_refuses_invalid);
    RUN_TEST(test_app_pairing_restarts_after_ok);
    RUN_TEST(test_pairing_offer_then_boot);
    RUN_TEST(test_pairing_set_needs_the_offer);
    RUN_TEST(test_app_pair_again);
}
