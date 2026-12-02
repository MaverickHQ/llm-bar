/* The app core's screens (S1-9): setup's screens, next, and the answer on top. Through app_handle only. */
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

/* Feeds testdata/<rel>, a card of class interrupt, as a row: the same line with class show, at now. An
 * interrupt has the whole screen (phase 2's R7.9, test_app_interrupt.c); this test needs the card as one
 * row among others, as phase 1's core showed every card. */
static void fixture_row(const char *rel, app_ms_t now)
{
    static char buf[RIG_FIXTURE_MAX];
    static const char from[] = "\"class\":\"interrupt\"", to[] = "\"class\":\"show\"";
    size_t len;
    const char *data = rig_read_fixture(rel, &len);
    const char *at = strstr(data, from);
    TEST_ASSERT_NOT_NULL_MESSAGE(at, "the fixture is an interrupt");
    size_t head = (size_t)(at - data), tail = len - head - (sizeof(from) - 1);
    memcpy(buf, data, head);
    memcpy(buf + head, to, sizeof(to) - 1);
    memcpy(buf + head + sizeof(to) - 1, at + sizeof(from) - 1, tail);
    app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = buf, .len = head + sizeof(to) - 1 + tail}};
    handle(&ev, now);
}

static void boot(void)
{
    app_boot_t b = {0};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev, 0);
}

static void deadline(app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_DEADLINE};
    handle(&ev, now);
}

/* A short press of btn at t. */
static void press(app_btn_t btn, app_ms_t t)
{
    app_event_t down = {.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = true, .t = t}};
    handle(&down, t);
    app_event_t up = {.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = false, .t = t + 100}};
    handle(&up, t + 100);
}

/* The screen shows screen, with one row: the card id. */
static void shows(app_screen_t screen, const char *id)
{
    const app_render_t *r = app_render(&s);
    TEST_ASSERT_EQUAL(screen, r->screen);
    TEST_ASSERT_EQUAL_UINT8(1, r->n_rows);
    TEST_ASSERT_EQUAL_STRING(id, r->rows[0].id);
}

/* setup.ndjson (screens board, brief, notice; PWR.short next), its credits over, and a card of
 * each of those types. */
static void setup_with_cards(void)
{
    app_init(&s);
    boot();
    fixture_line("protocol/to-device/valid/setup.ndjson", 1000);
    deadline(4000);
    fixture_row("protocol/to-device/valid/card-board.ndjson", 4100);
    fixture_line("protocol/to-device/valid/card-brief-template.ndjson", 4200);
    fixture_line("protocol/to-device/valid/card-notice-stale.ndjson", 4300);
}

static void test_app_next_cycles_screens(void)
{
    setup_with_cards();
    shows(APP_SCREEN_BOARD, "arr:LTZ2137");
    press(APP_BTN_PWR, 5000);
    shows(APP_SCREEN_BRIEF, "brief:2026-11-02");
    press(APP_BTN_PWR, 6000);
    shows(APP_SCREEN_NOTICE, "dis:453:a1b2c3");
    press(APP_BTN_PWR, 7000);
    shows(APP_SCREEN_BOARD, "arr:LTZ2137");

    /* Another setup's screens: board and notice. A new setup starts at its first. */
    press(APP_BTN_PWR, 8000);
    fixture_line("protocol/to-device/valid/setup-no-offline.ndjson", 9000);
    shows(APP_SCREEN_BOARD, "arr:LTZ2137");
    press(APP_BTN_PWR, 10000);
    shows(APP_SCREEN_NOTICE, "dis:453:a1b2c3");
    press(APP_BTN_PWR, 11000);
    shows(APP_SCREEN_BOARD, "arr:LTZ2137");
}

static void line(const char *text, app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = text, .len = strlen(text)}};
    handle(&ev, now);
}

static void test_app_answer_card_on_top(void)
{
    setup_with_cards(); /* answer isn't one of its screens */
    press(APP_BTN_PWR, 5000);
    shows(APP_SCREEN_BRIEF, "brief:2026-11-02");

    fixture_line("protocol/to-device/valid/card-answer.ndjson", 6000);
    shows(APP_SCREEN_ANSWER, "answer");
    const app_render_t *r = app_render(&s);
    TEST_ASSERT_EQUAL_UINT8(2, r->rows[0].n_lines);
    TEST_ASSERT_EQUAL_STRING("To King's Cross St Pancras:", r->rows[0].lines[0]);

    /* next puts it away, back to the screen under it. */
    press(APP_BTN_PWR, 7000);
    shows(APP_SCREEN_BRIEF, "brief:2026-11-02");

    /* It comes back on top when it comes again, and goes when it's cleared. */
    fixture_line("protocol/to-device/valid/card-answer.ndjson", 8000);
    shows(APP_SCREEN_ANSWER, "answer");
    line("{\"t\":\"clear\",\"id\":\"answer\"}", 9000);
    shows(APP_SCREEN_BRIEF, "brief:2026-11-02");
}

TEST_AREA(app_screens)
{
    RUN_TEST(test_app_next_cycles_screens);
    RUN_TEST(test_app_answer_card_on_top);
}
