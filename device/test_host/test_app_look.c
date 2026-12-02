/* The app core's look (S1-9, phase 2's R6.4, R7 and D35): the theme, the strip slot, cards on their
 * screens, and blinking. Through app_handle only. */
#include <stdio.h>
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

static void line(const char *text, app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = text, .len = strlen(text)}};
    handle(&ev, now);
}

static void deadline(app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_DEADLINE};
    handle(&ev, now);
}

static void boot(void)
{
    app_init(&s);
    app_boot_t b = {0};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev, 0);
}

/* A setup with travel-bar's screens and buttons, no credits, and display {theme, 80, 8}. */
static void setup_theme(const char *theme, app_ms_t now)
{
    char text[512];
    snprintf(text, sizeof(text),
             "{\"t\":\"setup\",\"screens\":[\"board\",\"tube\",\"brief\",\"notice\"],\"buttons\":{\"PWR.short\":\"next\"},"
             "\"credits\":[],\"display\":{\"theme\":\"%s\",\"bright\":80,\"dim\":8}}",
             theme);
    line(text, now);
}

static void test_app_theme_from_setup(void)
{
    boot();
    /* Before any setup, and with a setup that has no display: platform, the default (R6.1). */
    TEST_ASSERT_EQUAL(APP_THEME_PLATFORM, app_render(&s)->theme);
    fixture_line("protocol/to-device/valid/setup.ndjson", 1000);
    TEST_ASSERT_EQUAL(APP_THEME_PLATFORM, app_render(&s)->theme);

    /* setup-display.ndjson names tracker. */
    fixture_line("protocol/to-device/valid/setup-display.ndjson", 2000);
    TEST_ASSERT_EQUAL(APP_THEME_TRACKER, app_render(&s)->theme);
    TEST_ASSERT_EQUAL_STRING("tracker", app_render(&s)->display.theme);

    /* Each of the three, then a name the firmware doesn't know: platform (R6.4). */
    setup_theme("map", 3000);
    TEST_ASSERT_EQUAL(APP_THEME_MAP, app_render(&s)->theme);
    setup_theme("platform", 4000);
    TEST_ASSERT_EQUAL(APP_THEME_PLATFORM, app_render(&s)->theme);
    setup_theme("tracker", 5000);
    TEST_ASSERT_EQUAL(APP_THEME_TRACKER, app_render(&s)->theme);
    setup_theme("neon", 6000);
    TEST_ASSERT_EQUAL(APP_THEME_PLATFORM, app_render(&s)->theme);
    TEST_ASSERT_EQUAL_STRING("neon", app_render(&s)->display.theme);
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

/* A short press of btn at t, 100 ms down. */
static void press(app_btn_t btn, app_ms_t t)
{
    app_event_t down = {.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = true, .t = t}};
    handle(&down, t);
    app_event_t up = {.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = false, .t = t + 100}};
    handle(&up, t + 100);
}

/* setup.ndjson (BOOT short act:going), its credits over at 4,000. */
static void start(void)
{
    boot();
    fixture_line("protocol/to-device/valid/setup.ndjson", 1000);
    deadline(4000);
}

static void test_app_strip_slot_pins_card(void)
{
    start();
    /* The strip card first, so it would be the first row. */
    fixture_line("protocol/to-device/valid/card-strip-cells.ndjson", 4100);
    fixture_line("protocol/to-device/valid/card-board-cells.ndjson", 4200);
    const app_render_t *r = app_render(&s);

    /* It's the strip, with its actions; the board's rows are the others. */
    TEST_ASSERT_EQUAL_STRING("session:strip", r->strip.card);
    TEST_ASSERT_NOT_NULL(r->strip.of);
    TEST_ASSERT_TRUE(r->strip.of->strip);
    TEST_ASSERT_EQUAL_UINT8(3, r->strip.n_buttons);
    TEST_ASSERT_EQUAL_UINT8(1, r->n_rows);
    TEST_ASSERT_EQUAL_STRING("board:453", r->rows[0].id);
    TEST_ASSERT_EQUAL_UINT8(0, r->selected);

    /* BOOT acts on the selected row, never on the strip card. */
    press(APP_BTN_BOOT, 5000);
    TEST_ASSERT_EQUAL_STRING("{\"t\":\"verb\",\"verb\":\"act\",\"card\":\"board:453\",\"action\":\"going\"}", sent());

    /* With the strip card alone, the board has no rows, and BOOT has nothing to act on. */
    line("{\"t\":\"clear\",\"id\":\"board:453\"}", 6000);
    TEST_ASSERT_EQUAL_UINT8(0, r->n_rows);
    TEST_ASSERT_EQUAL_STRING("session:strip", r->strip.card);
    press(APP_BTN_BOOT, 7000);
    TEST_ASSERT_NULL(sent());
}

/* The screen shown is screen, named name, with n rows; the first is the card id (when n > 0). */
static void shows(app_screen_t screen, const char *name, uint8_t n, const char *id)
{
    const app_render_t *r = app_render(&s);
    TEST_ASSERT_EQUAL(screen, r->screen);
    TEST_ASSERT_EQUAL_STRING(name, r->screen_name);
    TEST_ASSERT_EQUAL_UINT8(n, r->n_rows);
    if (n > 0) {
        TEST_ASSERT_EQUAL_STRING(id, r->rows[0].id);
    }
}

static void test_app_cards_go_to_their_screen(void)
{
    /* setup-display.ndjson: board, tube, brief and notice; PWR short is next. */
    boot();
    fixture_line("protocol/to-device/valid/setup-display.ndjson", 1000);
    deadline(4000);
    fixture_line("protocol/to-device/valid/card-board-cells.ndjson", 4100);       /* board:453 */
    fixture_line("protocol/to-device/valid/card-tube-screen-cells.ndjson", 4200); /* a board card on screen tube */
    fixture_line("protocol/to-device/valid/card-notice-cells.ndjson", 4300);      /* dis:453:a1b2c3 */

    /* The board has the 453 alone. */
    shows(APP_SCREEN_BOARD, "board", 1, "board:453");

    /* Next is tube, after board in setup's order: the tube line, with its action. */
    press(APP_BTN_PWR, 5000);
    shows(APP_SCREEN_NAMED, "tube", 1, "tube:central");
    TEST_ASSERT_EQUAL_STRING("tube:central", app_render(&s)->strip.card);
    TEST_ASSERT_EQUAL_STRING("Notice", app_render(&s)->strip.buttons[0].label);
    press(APP_BTN_PWR, 6000);
    shows(APP_SCREEN_BRIEF, "brief", 0, NULL);
    press(APP_BTN_PWR, 7000);
    shows(APP_SCREEN_NOTICE, "notice", 1, "dis:453:a1b2c3");
    press(APP_BTN_PWR, 8000);
    shows(APP_SCREEN_BOARD, "board", 1, "board:453");

    /* A setup without a tube screen (setup.ndjson): the card shows on its type's, the board. */
    fixture_line("protocol/to-device/valid/setup.ndjson", 9000);
    deadline(12000);
    shows(APP_SCREEN_BOARD, "board", 2, "board:453");
    TEST_ASSERT_EQUAL_STRING("tube:central", app_render(&s)->rows[1].id);
}

/* Whether out renders. */
static bool rendered(void)
{
    for (size_t i = 0; i < out.n; i++) {
        if (out.a[i].kind == APP_ACT_RENDER) {
            return true;
        }
    }
    return false;
}

static void test_app_blink_stops_after_10s(void)
{
    char msg[64];
    start();
    const app_render_t *r = app_render(&s);

    /* The leave-now card: its GO blinks, lit as it comes. */
    fixture_line("protocol/to-device/valid/card-leave-cells.ndjson", 5000);
    TEST_ASSERT_FALSE(r->blink_off);
    TEST_ASSERT_EQUAL_UINT64(6000, out.deadline);

    /* Unlit, then lit, each second on the core's clock, and drawn each time. */
    for (int k = 1; k <= 9; k++) {
        snprintf(msg, sizeof(msg), "second %d", k);
        deadline(5000 + (app_ms_t)k * 1000);
        TEST_ASSERT_EQUAL_MESSAGE(k % 2 == 1, r->blink_off, msg);
        TEST_ASSERT_TRUE_MESSAGE(rendered(), msg);
        TEST_ASSERT_EQUAL_UINT64_MESSAGE(5000 + (app_ms_t)(k + 1) * 1000, out.deadline, msg);
    }

    /* At 10 s it holds steady, lit, and asks for no more. */
    deadline(15000);
    TEST_ASSERT_FALSE(r->blink_off);
    TEST_ASSERT_TRUE(rendered());
    TEST_ASSERT_EQUAL_UINT64(APP_NEVER, out.deadline);

    /* The same card again (the host's next poll) doesn't blink again. */
    fixture_line("protocol/to-device/valid/card-leave-cells.ndjson", 30000);
    TEST_ASSERT_FALSE(r->blink_off);
    TEST_ASSERT_EQUAL_UINT64(APP_NEVER, out.deadline);

    /* Changed (due 5 min now), it does: as a tone sounds for a new or changed card only. */
    line("{\"t\":\"card\",\"card\":{\"id\":\"board:453\",\"type\":\"board\",\"class\":\"interrupt\","
         "\"lines\":[\"GO: 453 Marylebone, due 5 min\"],\"tone\":\"leave\",\"stale\":false,\"template\":false,"
         "\"expires\":1793470370,\"actions\":[],\"rows\":[{\"cells\":[{\"style\":\"text\",\"text\":\"GO\","
         "\"tone\":\"warn\",\"size\":\"huge\",\"blink\":true}]}]}}",
         40000);
    TEST_ASSERT_EQUAL_UINT64(41000, out.deadline);
    deadline(41000);
    TEST_ASSERT_TRUE(r->blink_off);

    /* Cleared while it blinks: it stops, lit. */
    line("{\"t\":\"clear\",\"id\":\"board:453\"}", 41500);
    TEST_ASSERT_FALSE(r->blink_off);
    TEST_ASSERT_EQUAL_UINT64(APP_NEVER, out.deadline);
}

TEST_AREA(app_look)
{
    RUN_TEST(test_app_theme_from_setup);
    RUN_TEST(test_app_strip_slot_pins_card);
    RUN_TEST(test_app_cards_go_to_their_screen);
    RUN_TEST(test_app_blink_stops_after_10s);
}
