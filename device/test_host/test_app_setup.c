/* The app core's setup (S1-9): the button map, NVS, the credits. Through app_handle only. */
#include <string.h>

#include "app.h"
#include "test_registry.h"
#include "test_rig.h"
#include "unity.h"

static app_state_t s;
static app_out_t out;

static void handle(const app_event_t *ev, app_ms_t now)
{
    app_handle(&s, ev, now, &out);
}

/* Feeds testdata/<rel>, one protocol line, at now. */
static void fixture_line(const char *rel, app_ms_t now)
{
    size_t len;
    const char *data = rig_read_fixture(rel, &len);
    app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = data, .len = len}};
    handle(&ev, now);
}

/* Copies testdata/<rel> into buf (the rig's buffer is reused by the next read). */
static const char *fixture_copy(const char *rel, char *buf, size_t size)
{
    size_t len;
    const char *data = rig_read_fixture(rel, &len);
    TEST_ASSERT_TRUE(len < size);
    memcpy(buf, data, len + 1);
    return buf;
}

/* Presses btn at t for held ms; out holds the actions of the release. */
static void press(app_btn_t btn, app_ms_t t, app_ms_t held)
{
    app_event_t down = {.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = true, .t = t}};
    handle(&down, t);
    app_event_t up = {.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = false, .t = t + held}};
    handle(&up, t + held);
}

/* The one line out sends, or NULL. */
static const char *sent(void)
{
    const char *line = NULL;
    for (size_t i = 0; i < out.n; i++) {
        if (out.a[i].kind == APP_ACT_SEND) {
            TEST_ASSERT_NULL_MESSAGE(line, "one line sent");
            line = out.a[i].text;
        }
    }
    return line;
}

static void test_app_setup_maps_buttons(void)
{
    char want[256];
    app_init(&s);
    fixture_line("protocol/to-device/valid/setup.ndjson", 1000); /* BOOT.short act:going, PWR.short next */
    fixture_line("protocol/to-device/valid/card-board.ndjson", 1100);

    press(APP_BTN_BOOT, 5000, 100);
    TEST_ASSERT_EQUAL_STRING(fixture_copy("protocol/to-host/valid/verb-act.ndjson", want, sizeof(want)), sent());
    press(APP_BTN_PWR, 6000, 100);
    TEST_ASSERT_EQUAL_STRING(fixture_copy("protocol/to-host/valid/verb-next.ndjson", want, sizeof(want)), sent());

    /* Another app's map: BOOT.short is ack. */
    fixture_line("protocol/to-device/valid/setup-no-offline.ndjson", 7000);
    press(APP_BTN_BOOT, 8000, 100);
    TEST_ASSERT_EQUAL_STRING(fixture_copy("protocol/to-host/valid/verb-ack.ndjson", want, sizeof(want)), sent());
}

/* The first action of kind in out, or NULL. */
static const app_action_t *find(app_action_kind_t kind)
{
    for (size_t i = 0; i < out.n; i++) {
        if (out.a[i].kind == kind) {
            return &out.a[i];
        }
    }
    return NULL;
}

static void boot(const char *setup, size_t setup_len, app_ms_t now)
{
    app_boot_t b = {.setup = setup, .setup_len = setup_len};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev, now);
}

static void test_app_setup_stored_and_restored(void)
{
    static char stored[APP_LINE_MAX + 1];
    char want[256];
    app_init(&s);
    boot(NULL, 0, 0); /* nothing stored */
    fixture_line("protocol/to-device/valid/setup.ndjson", 1000);
    const app_action_t *w = find(APP_ACT_STORE);
    TEST_ASSERT_NOT_NULL_MESSAGE(w, "setup is written to NVS");
    TEST_ASSERT_EQUAL_STRING("setup", w->key);
    TEST_ASSERT_TRUE(w->len <= APP_LINE_MAX);
    size_t n = w->len;
    memcpy(stored, w->data, n);

    /* A reboot, with no host: the stored setup's map works. */
    app_init(&s);
    boot(stored, n, 0);
    fixture_line("protocol/to-device/valid/card-board.ndjson", 100);
    press(APP_BTN_BOOT, 5000, 100);
    TEST_ASSERT_EQUAL_STRING(fixture_copy("protocol/to-host/valid/verb-act.ndjson", want, sizeof(want)), sent());
}

static int s_stores; /* NVS actions checked by check_stores */

/* Every NVS action in out names namespace llmbar (R9.9), never herdr-pager's pager. */
static void check_stores(void)
{
    for (size_t i = 0; i < out.n; i++) {
        if (out.a[i].kind == APP_ACT_STORE) {
            TEST_ASSERT_EQUAL_STRING("llmbar", out.a[i].ns);
            TEST_ASSERT_NOT_EQUAL(0, strcmp("pager", out.a[i].ns));
            s_stores++;
        }
    }
}

static void test_app_nvs_namespace_is_llmbar(void)
{
    static const char *const lines[] = {
        "protocol/to-device/valid/setup.ndjson",
        "protocol/to-device/valid/time.ndjson",
        "protocol/to-device/valid/card-board.ndjson",
        "protocol/to-device/valid/card-brief-template.ndjson",
        "protocol/to-device/valid/card-notice-stale.ndjson",
        "protocol/to-device/valid/card-answer.ndjson",
        "protocol/to-device/valid/clear.ndjson",
        "protocol/to-device/valid/setup-no-offline.ndjson",
    };
    s_stores = 0;
    app_init(&s);
    boot(NULL, 0, 0);
    check_stores();
    app_ms_t now = 1000;
    for (size_t i = 0; i < sizeof(lines) / sizeof(lines[0]); i++) {
        fixture_line(lines[i], now);
        check_stores();
        now += 500;
    }
    for (int btn = 0; btn < 2; btn++) {
        app_event_t down = {.kind = APP_EV_BUTTON, .button = {.btn = (app_btn_t)btn, .down = true, .t = now}};
        handle(&down, now);
        check_stores();
        app_event_t up = {.kind = APP_EV_BUTTON, .button = {.btn = (app_btn_t)btn, .down = false, .t = now + 100}};
        handle(&up, now + 100);
        check_stores();
        now += 1000;
    }
    TEST_ASSERT_EQUAL_MESSAGE(2, s_stores, "both setups were written");
}

static void deadline(app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_DEADLINE};
    handle(&ev, now);
}

static void test_app_credits_shown_three_seconds(void)
{
    app_init(&s);
    boot(NULL, 0, 0);
    fixture_line("protocol/to-device/valid/card-board.ndjson", 500);
    fixture_line("protocol/to-device/valid/setup.ndjson", 1000);
    TEST_ASSERT_NOT_NULL(find(APP_ACT_RENDER));
    const app_render_t *r = app_render(&s);
    TEST_ASSERT_EQUAL(APP_SCREEN_CREDITS, r->screen);
    TEST_ASSERT_EQUAL_UINT8(2, r->n_credits);
    TEST_ASSERT_EQUAL_STRING("Powered by TfL Open Data", r->credits[0]);
    TEST_ASSERT_EQUAL_STRING("Weather data by Open-Meteo.com", r->credits[1]);
    TEST_ASSERT_EQUAL_UINT64(4000, out.deadline);

    /* A card in the 3 s doesn't cut them short. */
    fixture_line("protocol/to-device/valid/card-notice-stale.ndjson", 2000);
    TEST_ASSERT_EQUAL(APP_SCREEN_CREDITS, app_render(&s)->screen);
    TEST_ASSERT_EQUAL_UINT64(4000, out.deadline);

    deadline(4000);
    TEST_ASSERT_NOT_NULL(find(APP_ACT_RENDER));
    TEST_ASSERT_EQUAL(APP_SCREEN_BOARD, app_render(&s)->screen);
    TEST_ASSERT_EQUAL_UINT64(APP_NEVER, out.deadline);

    /* A setup with no credits shows none. */
    fixture_line("protocol/to-device/valid/setup-no-offline.ndjson", 5000);
    TEST_ASSERT_EQUAL(APP_SCREEN_BOARD, app_render(&s)->screen);
}

/* While the credits show, after every setup (so after every reconnect), the cards are hidden: a press,
 * short or held, only ends the credits, sending no verb on a card the owner can't see and no click
 * (task 18.1's review, D2). After them, the same press acts. */
static void test_app_press_ends_credits(void)
{
    char want[256];
    app_init(&s);
    boot(NULL, 0, 0);
    fixture_line("protocol/to-device/valid/setup.ndjson", 1000); /* credits until 4000 */
    fixture_line("protocol/to-device/valid/card-board.ndjson", 1100);
    TEST_ASSERT_EQUAL(APP_SCREEN_CREDITS, app_render(&s)->screen);

    press(APP_BTN_BOOT, 2500, 100);
    TEST_ASSERT_NULL(sent());
    TEST_ASSERT_NULL(find(APP_ACT_TONE));
    TEST_ASSERT_EQUAL(APP_SCREEN_BOARD, app_render(&s)->screen);

    fixture_line("protocol/to-device/valid/setup.ndjson", 5000); /* the credits again, until 8000 */
    press(APP_BTN_BOOT, 5500, 1500);                             /* held: ack, were it not for them */
    TEST_ASSERT_NULL(sent());
    TEST_ASSERT_EQUAL(APP_SCREEN_BOARD, app_render(&s)->screen);

    press(APP_BTN_BOOT, 9000, 100);
    TEST_ASSERT_EQUAL_STRING(fixture_copy("protocol/to-host/valid/verb-act.ndjson", want, sizeof(want)), sent());
}

TEST_AREA(app_setup)
{
    RUN_TEST(test_app_press_ends_credits);
    RUN_TEST(test_app_setup_maps_buttons);
    RUN_TEST(test_app_setup_stored_and_restored);
    RUN_TEST(test_app_nvs_namespace_is_llmbar);
    RUN_TEST(test_app_credits_shown_three_seconds);
}
