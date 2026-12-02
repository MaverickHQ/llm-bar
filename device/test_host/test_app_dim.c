/* The app core's backlight (S1-9, phase 2's R5 and R2.4): it dims while off, and the first touch or
 * press only brightens it. Through app_handle only. */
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

static void deadline(app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_DEADLINE};
    handle(&ev, now);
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

/* A short press of btn at t, 100 ms down. */
static void press(app_btn_t btn, app_ms_t t)
{
    app_event_t down = {.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = true, .t = t}};
    handle(&down, t);
    app_event_t up = {.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = false, .t = t + 100}};
    handle(&up, t + 100);
}

/* Boots at 0 and takes setup-display.ndjson (bright 80, dim 8) at 1,000; its credits end at 4,000. */
static void start(void)
{
    app_init(&s);
    app_boot_t b = {0};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev, 0);
    fixture_line("protocol/to-device/valid/setup-display.ndjson", 1000);
    deadline(4000);
}

static void test_app_dims_after_60s_while_off(void)
{
    start();
    fixture_line("protocol/to-device/valid/card-off-labelled.ndjson", 4100); /* the off card alone */

    /* No input since boot: it dims at 60 s, and says so to the layout. */
    TEST_ASSERT_EQUAL_UINT64(60000, out.deadline);
    deadline(59999);
    TEST_ASSERT_EQUAL_INT(-1, backlight());
    deadline(60000);
    TEST_ASSERT_EQUAL_INT(8, backlight());
    TEST_ASSERT_TRUE(app_render(&s)->dimmed);
    deadline(200000);
    TEST_ASSERT_EQUAL_INT(-1, backlight()); /* once */

    /* A session starts (the strip card comes): it's on, so it brightens, and stays bright. */
    fixture_line("protocol/to-device/valid/card-strip-cells.ndjson", 201000);
    TEST_ASSERT_EQUAL_INT(80, backlight());
    TEST_ASSERT_FALSE(app_render(&s)->dimmed);
    deadline(400000);
    TEST_ASSERT_EQUAL_INT(-1, backlight());
    TEST_ASSERT_FALSE(app_render(&s)->dimmed);

    /* It ends (the strip card goes): 60 s without input from then, or from the last press. */
    fixture_line("protocol/to-device/valid/card-off-labelled.ndjson", 401000);
    const char *clear = "{\"t\":\"clear\",\"id\":\"session:strip\"}";
    app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = clear, .len = strlen(clear)}};
    handle(&ev, 402000);
    press(APP_BTN_PWR, 440000);
    TEST_ASSERT_EQUAL_UINT64(500100, out.deadline);
    deadline(500099);
    TEST_ASSERT_EQUAL_INT(-1, backlight());
    deadline(500100);
    TEST_ASSERT_EQUAL_INT(8, backlight());
}

/* The one line out sends, or NULL. */
static const char *sent(void)
{
    const char *text = NULL;
    for (size_t i = 0; i < out.n; i++) {
        if (out.a[i].kind == APP_ACT_SEND) {
            TEST_ASSERT_NULL_MESSAGE(text, "one line sent");
            text = out.a[i].text;
        }
    }
    return text;
}

/* A touch sample at now, at panel pixel (x, y), on what the layout has there. */
static void sample(bool pressed, app_hit_kind_t kind, uint8_t index, int16_t x, int16_t y, app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_TOUCH,
                      .touch = {.pressed = pressed, .x = x, .y = y, .hit = {.kind = (uint8_t)kind, .index = index}}};
    handle(&ev, now);
}

/* The index of the strip's button labelled label; the test fails if there's none. */
static uint8_t button(const char *label)
{
    const app_render_t *r = app_render(&s);
    for (uint8_t i = 0; i < r->strip.n_buttons; i++) {
        if (strcmp(r->strip.buttons[i].label, label) == 0) {
            return i;
        }
    }
    TEST_FAIL_MESSAGE("no button with that label in the strip");
    return 0;
}

/* The off card alone (card-off-labelled.ndjson, a notice), shown: PWR's next three times, from the
 * board to setup-display's fourth screen, notice. The last input is at 4,700, so it dims at 64,700. */
static void off_on_notice(void)
{
    start();
    fixture_line("protocol/to-device/valid/card-off-labelled.ndjson", 4100);
    press(APP_BTN_PWR, 4200);
    press(APP_BTN_PWR, 4400);
    press(APP_BTN_PWR, 4600);
    const app_render_t *r = app_render(&s);
    TEST_ASSERT_EQUAL(APP_SCREEN_NOTICE, r->screen);
    TEST_ASSERT_EQUAL_STRING("session:off", r->rows[0].id);
    TEST_ASSERT_EQUAL_UINT64(64700, out.deadline);
    deadline(64700);
    TEST_ASSERT_EQUAL_INT(8, backlight());
}

/* Nothing but the screen as it was: the notice screen, its strip the off card's. */
static void still_off_card(void)
{
    const app_render_t *r = app_render(&s);
    TEST_ASSERT_EQUAL(APP_SCREEN_NOTICE, r->screen);
    TEST_ASSERT_EQUAL_STRING("session:off", r->rows[0].id);
    TEST_ASSERT_FALSE(r->strip.row);
}

static void test_app_brightening_touch_does_nothing_else(void)
{
    off_on_notice();
    uint8_t one_h = button("1 h");

    /* The first touch, a tap on 1 h: it brightens on the press, and sends nothing, pressed or lifted. */
    sample(true, APP_HIT_ACTION, one_h, 300, 150, 70000);
    TEST_ASSERT_EQUAL_INT(80, backlight());
    TEST_ASSERT_NULL(sent());
    TEST_ASSERT_FALSE(app_render(&s)->dimmed);
    sample(false, APP_HIT_ACTION, one_h, 300, 150, 70100);
    TEST_ASSERT_NULL(sent());
    TEST_ASSERT_EQUAL_INT(-1, backlight());

    /* The next tap on it sends its verb: the design's start:1h. */
    sample(true, APP_HIT_ACTION, one_h, 300, 150, 71000);
    TEST_ASSERT_EQUAL_INT(-1, backlight());
    sample(false, APP_HIT_ACTION, one_h, 300, 150, 71100);
    TEST_ASSERT_EQUAL_STRING("{\"t\":\"verb\",\"verb\":\"act\",\"card\":\"session:off\",\"action\":\"start:1h\"}", sent());

    /* Dimmed again 60 s after that lift, a swipe brightens it, and doesn't change the screen. */
    deadline(131100);
    TEST_ASSERT_EQUAL_INT(8, backlight());
    sample(true, APP_HIT_NONE, 0, 400, 80, 140000);
    TEST_ASSERT_EQUAL_INT(80, backlight());
    sample(true, APP_HIT_NONE, 0, 300, 80, 140030);
    sample(false, APP_HIT_NONE, 0, 200, 80, 140060);
    TEST_ASSERT_NULL(sent());
    still_off_card();

    /* And again: a tap on the title brightens it, and doesn't change the screen; nor does a tap on a
     * row select it and put its actions in the strip. */
    deadline(200060);
    TEST_ASSERT_EQUAL_INT(8, backlight());
    sample(true, APP_HIT_TITLE, 0, 320, 12, 210000);
    sample(false, APP_HIT_TITLE, 0, 320, 12, 210100);
    still_off_card();
    deadline(270100);
    TEST_ASSERT_EQUAL_INT(8, backlight());
    sample(true, APP_HIT_ROW, 0, 320, 60, 280000);
    sample(false, APP_HIT_ROW, 0, 320, 60, 280100);
    TEST_ASSERT_NULL(sent());
    still_off_card();
}

static void edge(app_btn_t btn, bool down, app_ms_t t)
{
    app_event_t ev = {.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = down, .t = t}};
    handle(&ev, t);
}

static void test_app_brightening_press_does_nothing_else(void)
{
    off_on_notice();

    /* BOOT short (act:going): it brightens on the press, and sends nothing. */
    edge(APP_BTN_BOOT, true, 70000);
    TEST_ASSERT_EQUAL_INT(80, backlight());
    TEST_ASSERT_FALSE(app_render(&s)->dimmed);
    edge(APP_BTN_BOOT, false, 70100);
    TEST_ASSERT_NULL(sent());

    /* The next does what it's mapped to. */
    press(APP_BTN_BOOT, 71000);
    TEST_ASSERT_EQUAL_STRING("{\"t\":\"verb\",\"verb\":\"act\",\"card\":\"session:off\",\"action\":\"going\"}", sent());

    /* Dimmed again, PWR short (next): it brightens, with no verb and no next screen. */
    deadline(131100);
    TEST_ASSERT_EQUAL_INT(8, backlight());
    edge(APP_BTN_PWR, true, 140000);
    TEST_ASSERT_EQUAL_INT(80, backlight());
    edge(APP_BTN_PWR, false, 140100);
    TEST_ASSERT_NULL(sent());
    still_off_card();

    /* And again, PWR held (act:end): it brightens, and the hold sends nothing. */
    deadline(200100);
    TEST_ASSERT_EQUAL_INT(8, backlight());
    edge(APP_BTN_PWR, true, 210000);
    TEST_ASSERT_EQUAL_INT(80, backlight());
    deadline(211000);
    TEST_ASSERT_NULL(sent());
    edge(APP_BTN_PWR, false, 211500);
    TEST_ASSERT_NULL(sent());
    still_off_card();
}

static void line(const char *text, app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = text, .len = strlen(text)}};
    handle(&ev, now);
}

static void test_app_backlight_levels_from_setup(void)
{
    char stored[1024];
    size_t len;

    /* setup.ndjson has no display: the core never sets the backlight, and never dims it. */
    app_init(&s);
    app_boot_t b = {0};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev, 0);
    fixture_line("protocol/to-device/valid/setup.ndjson", 1000);
    TEST_ASSERT_EQUAL_INT(-1, backlight());
    fixture_line("protocol/to-device/valid/card-off-labelled.ndjson", 4100);
    deadline(200000);
    TEST_ASSERT_EQUAL_INT(-1, backlight());
    TEST_ASSERT_FALSE(app_render(&s)->dimmed);

    /* setup-display.ndjson: bright 80 at once, and dim 8 while off. */
    app_init(&s);
    handle(&ev, 0);
    fixture_line("protocol/to-device/valid/setup-display.ndjson", 1000);
    TEST_ASSERT_EQUAL_INT(80, backlight());
    fixture_line("protocol/to-device/valid/card-off-labelled.ndjson", 4100);
    deadline(60000);
    TEST_ASSERT_EQUAL_INT(8, backlight());

    /* A setup that comes while dimmed applies its dim; then its bright. A dim of 0 is kept at 1: at 0
     * the kit reads no touch, and a tap must always reach the host (R5.2). */
    line("{\"t\":\"setup\",\"screens\":[\"board\",\"tube\",\"brief\",\"notice\"],\"buttons\":{\"BOOT.hold\":\"ack\","
         "\"BOOT.short\":\"act:going\",\"PWR.hold\":\"act:end\",\"PWR.short\":\"next\"},\"credits\":[],"
         "\"display\":{\"theme\":\"map\",\"bright\":50,\"dim\":0}}",
         70000);
    TEST_ASSERT_EQUAL_INT(1, backlight());
    TEST_ASSERT_TRUE(app_render(&s)->dimmed);
    edge(APP_BTN_PWR, true, 80000);
    TEST_ASSERT_EQUAL_INT(50, backlight());
    TEST_ASSERT_FALSE(app_render(&s)->dimmed);
    edge(APP_BTN_PWR, false, 80100);
    TEST_ASSERT_EQUAL_INT(-1, backlight());

    /* The setup stored at boot sets the backlight at once: setup-display's 80. */
    const char *data = rig_read_fixture("protocol/to-device/valid/setup-display.ndjson", &len);
    TEST_ASSERT_TRUE(len < sizeof(stored));
    memcpy(stored, data, len + 1);
    app_init(&s);
    app_boot_t stored_boot = {.setup = stored, .setup_len = len};
    app_event_t boot = {.kind = APP_EV_BOOT, .boot = &stored_boot};
    handle(&boot, 0);
    TEST_ASSERT_EQUAL_INT(80, backlight());
}

/* ADR 0021's decision 7 (C3): the host keeps the strip card while the End question asks, and the question is an
 * interrupt over it, as packs/session's confirm card (testdata/screens/confirm.ndjson). A session runs, so the
 * bar doesn't dim, and the question keeps its buttons. */
static void test_app_end_question_stays_bright(void)
{
    static const char confirm[] =
        "{\"t\":\"card\",\"card\":{\"id\":\"session:confirm\",\"type\":\"notice\",\"class\":\"interrupt\","
        "\"lines\":[\"End travel-bar now? 63 min left; it would end at 08:45\"],\"tone\":\"\",\"stale\":false,"
        "\"template\":false,\"expires\":1793473910,\"actions\":[{\"id\":\"cancel\",\"verb\":\"act\",\"label\":\"No\"},"
        "{\"id\":\"confirm:end\",\"verb\":\"act\",\"label\":\"Yes, end\"}],"
        "\"rows\":[{\"cells\":[{\"style\":\"text\",\"text\":\"End travel-bar now?\"}]}]}}";
    start();
    fixture_line("protocol/to-device/valid/card-strip-cells.ndjson", 4100);
    press(APP_BTN_PWR, 5000); /* the last input: a next, as the owner's End came by touch */
    line(confirm, 6000);
    const app_render_t *r = app_render(&s);
    TEST_ASSERT_TRUE(r->interrupt);
    TEST_ASSERT_EQUAL_STRING("session:confirm", r->rows[0].id);

    /* 70 s with no answer: bright, and still asking with its buttons. */
    TEST_ASSERT_TRUE_MESSAGE(out.deadline > 76000, "no deadline to dim by");
    deadline(76000);
    TEST_ASSERT_EQUAL_INT(-1, backlight());
    TEST_ASSERT_FALSE(r->dimmed);
    TEST_ASSERT_EQUAL_STRING("session:confirm", r->rows[0].id);
    TEST_ASSERT_EQUAL_UINT8(2, r->strip.n_buttons);
    TEST_ASSERT_EQUAL_STRING("No", r->strip.buttons[button("No")].label);
    TEST_ASSERT_EQUAL_STRING("Yes, end", r->strip.buttons[button("Yes, end")].label);
}

TEST_AREA(app_dim)
{
    RUN_TEST(test_app_end_question_stays_bright);
    RUN_TEST(test_app_dims_after_60s_while_off);
    RUN_TEST(test_app_brightening_touch_does_nothing_else);
    RUN_TEST(test_app_brightening_press_does_nothing_else);
    RUN_TEST(test_app_backlight_levels_from_setup);
}
