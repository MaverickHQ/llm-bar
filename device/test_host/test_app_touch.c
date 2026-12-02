/* The app core's touch (S1-9, phase 2's R2): a card's labelled actions as touch buttons, and what a
 * touch may and mayn't do. Through app_handle only. The layout's hit test is the UI's (lane paint):
 * here each touch sample says what's under the finger, as the UI would, from the render model. */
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

/* Copies testdata/<rel> into buf (the rig's buffer is reused by the next read). */
static const char *fixture_copy(const char *rel, char *buf, size_t size)
{
    size_t len;
    const char *data = rig_read_fixture(rel, &len);
    TEST_ASSERT_TRUE(len < size);
    memcpy(buf, data, len + 1);
    return buf;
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

/* Boots, takes setup.ndjson (BOOT short act:going, BOOT held ack, PWR short next, PWR held snooze:30),
 * and waits out its credits. */
static void start(void)
{
    app_init(&s);
    app_boot_t b = {0};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev, 0);
    fixture_line("protocol/to-device/valid/setup.ndjson", 1000);
    deadline(4000);
}

/* card-board.ndjson with its going action labelled: the card and action verb-act.ndjson names. It's a row,
 * class show, as fixture_row() sends card-board.ndjson: an interrupt has the whole screen (phase 2's R7.9). */
static const char *const LABELLED_BOARD =
    "{\"t\":\"card\",\"card\":{\"id\":\"arr:LTZ2137\",\"type\":\"board\",\"class\":\"show\","
    "\"lines\":[\"453 Marylebone  leave now  due 5\"],\"tone\":\"interrupt\",\"stale\":false,\"template\":false,"
    "\"expires\":1793470370,\"actions\":[{\"id\":\"going\",\"verb\":\"act\",\"label\":\"I'm going\"}]}}";

static void test_app_touch_tap_sends_action_verb(void)
{
    char want[256];
    start();
    line(LABELLED_BOARD, 4100);
    uint8_t going = button("I'm going");

    /* The press sends nothing; the lift, on the same button, sends its verb. */
    sample(true, APP_HIT_ACTION, going, 560, 150, 5000);
    TEST_ASSERT_NULL(sent());
    sample(false, APP_HIT_ACTION, going, 560, 150, 5100);
    TEST_ASSERT_EQUAL_STRING(fixture_copy("protocol/to-host/valid/verb-act.ndjson", want, sizeof(want)), sent());
}

/* A sample that sends nothing (a failure names the caller's line). */
#define quiet(...)                                                                 \
    do {                                                                           \
        sample(__VA_ARGS__);                                                       \
        UNITY_TEST_ASSERT_NULL(sent(), __LINE__, "this sample sent a line");       \
    } while (0)

static void test_app_touch_slide_off_sends_nothing(void)
{
    start();
    /* The leave-now card: I'm going (act going) and Dismiss (ack), on board:453. */
    fixture_line("protocol/to-device/valid/card-leave-cells.ndjson", 4100);
    uint8_t going = button("I'm going");
    uint8_t dismiss = button("Dismiss");

    /* Off its button onto nothing, then the lift. */
    quiet(true, APP_HIT_ACTION, going, 500, 150, 5000);
    quiet(true, APP_HIT_NONE, 0, 420, 100, 5030);
    quiet(false, APP_HIT_NONE, 0, 420, 100, 5060);

    /* Off its button onto another, and the lift there. */
    quiet(true, APP_HIT_ACTION, going, 500, 150, 6000);
    quiet(true, APP_HIT_ACTION, dismiss, 580, 150, 6030);
    quiet(false, APP_HIT_ACTION, dismiss, 580, 150, 6060);

    /* Begun on no button, then onto one, and the lift there. */
    quiet(true, APP_HIT_NONE, 0, 420, 100, 7000);
    quiet(true, APP_HIT_ACTION, dismiss, 580, 150, 7030);
    quiet(false, APP_HIT_ACTION, dismiss, 580, 150, 7060);

    /* Off and back onto the button it began in: the lift is inside it, so its verb goes. */
    quiet(true, APP_HIT_ACTION, going, 500, 150, 8000);
    quiet(true, APP_HIT_NONE, 0, 420, 100, 8030);
    quiet(true, APP_HIT_ACTION, going, 500, 150, 8060);
    sample(false, APP_HIT_ACTION, going, 500, 150, 8090);
    TEST_ASSERT_EQUAL_STRING("{\"t\":\"verb\",\"verb\":\"act\",\"card\":\"board:453\",\"action\":\"going\"}", sent());
}

static void test_app_touch_one_verb_per_touch(void)
{
    char want[256];
    start();
    line(LABELLED_BOARD, 4100);
    uint8_t going = button("I'm going");

    /* Held on the button for a second, sampled every 30 ms as the kit polls: one verb, on the lift. */
    for (app_ms_t t = 5000; t < 6000; t += 30) {
        quiet(true, APP_HIT_ACTION, going, 560, 150, t);
    }
    sample(false, APP_HIT_ACTION, going, 560, 150, 6000);
    TEST_ASSERT_EQUAL_STRING(fixture_copy("protocol/to-host/valid/verb-act.ndjson", want, sizeof(want)), sent());

    /* The panel goes on saying "released" where the finger was: that's the same touch, so nothing. */
    for (app_ms_t t = 6030; t < 6300; t += 30) {
        quiet(false, APP_HIT_ACTION, going, 560, 150, t);
    }

    /* The next touch is a touch of its own. */
    quiet(true, APP_HIT_ACTION, going, 560, 150, 7000);
    sample(false, APP_HIT_ACTION, going, 560, 150, 7100);
    TEST_ASSERT_EQUAL_STRING(want, sent());
}

/* A press of btn at t, held 1 s: its hold's verb goes then; let_go ends it. */
static void hold(app_btn_t btn, app_ms_t t)
{
    app_event_t down = {.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = true, .t = t}};
    handle(&down, t);
    deadline(t + 1000);
}

static void let_go(app_btn_t btn, app_ms_t t)
{
    app_event_t up = {.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = false, .t = t}};
    handle(&up, t);
}

static void test_app_touch_unlabelled_actions_not_drawn(void)
{
    start();
    /* board:453: going (act, I'm going) and seen (ack, no label). */
    fixture_line("protocol/to-device/valid/card-board-labelled.ndjson", 4100);
    const app_render_t *r = app_render(&s);
    TEST_ASSERT_EQUAL_STRING("board:453", r->strip.card);
    TEST_ASSERT_EQUAL_UINT8(1, r->strip.n_buttons);
    TEST_ASSERT_EQUAL_STRING("I'm going", r->strip.buttons[0].label);
    TEST_ASSERT_EQUAL_STRING("going", r->strip.buttons[0].action);

    /* The unlabelled action is still on the button map: BOOT held is ack (R2.1). */
    hold(APP_BTN_BOOT, 5000);
    TEST_ASSERT_EQUAL_STRING("{\"t\":\"verb\",\"verb\":\"ack\",\"card\":\"board:453\"}", sent());
    let_go(APP_BTN_BOOT, 6100);
    TEST_ASSERT_NULL(sent());

    /* A card with no labelled action draws no button: card-board.ndjson, once board:453 has gone. */
    fixture_line("protocol/to-device/valid/card-board.ndjson", 7000);
    line("{\"t\":\"clear\",\"id\":\"board:453\"}", 7100);
    TEST_ASSERT_EQUAL_STRING("arr:LTZ2137", app_render(&s)->rows[0].id);
    TEST_ASSERT_EQUAL_UINT8(0, app_render(&s)->strip.n_buttons);
}

/* A short press of btn at t, 100 ms down. */
static void press(app_btn_t btn, app_ms_t t)
{
    app_event_t down = {.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = true, .t = t}};
    handle(&down, t);
    TEST_ASSERT_NULL(sent());
    app_event_t up = {.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = false, .t = t + 100}};
    handle(&up, t + 100);
}

static void test_app_touch_buttons_unchanged(void)
{
    char want[256];
    const char *going = "{\"t\":\"verb\",\"verb\":\"act\",\"card\":\"board:453\",\"action\":\"going\"}";
    const char *dismissed = "{\"t\":\"verb\",\"verb\":\"ack\",\"card\":\"board:453\"}";
    start();
    fixture_line("protocol/to-device/valid/card-leave-cells.ndjson", 4100);
    uint8_t dismiss = button("Dismiss");

    /* BOOT short is act:going on the selected card, as setup maps it. */
    press(APP_BTN_BOOT, 5000);
    TEST_ASSERT_EQUAL_STRING(going, sent());

    /* A tap on Dismiss sends its ack; BOOT still sends what it's mapped to. */
    quiet(true, APP_HIT_ACTION, dismiss, 580, 150, 6000);
    sample(false, APP_HIT_ACTION, dismiss, 580, 150, 6100);
    TEST_ASSERT_EQUAL_STRING(dismissed, sent());
    press(APP_BTN_BOOT, 7000);
    TEST_ASSERT_EQUAL_STRING(going, sent());

    /* With a finger on Dismiss, PWR held is snooze:30; the lift then sends Dismiss's ack, and PWR
     * short is next. */
    quiet(true, APP_HIT_ACTION, dismiss, 580, 150, 8000);
    hold(APP_BTN_PWR, 8100);
    TEST_ASSERT_EQUAL_STRING(fixture_copy("protocol/to-host/valid/verb-snooze.ndjson", want, sizeof(want)), sent());
    let_go(APP_BTN_PWR, 9200);
    TEST_ASSERT_NULL(sent());
    sample(false, APP_HIT_ACTION, dismiss, 580, 150, 9300);
    TEST_ASSERT_EQUAL_STRING(dismissed, sent());
    press(APP_BTN_PWR, 9400);
    TEST_ASSERT_EQUAL_STRING(fixture_copy("protocol/to-host/valid/verb-next.ndjson", want, sizeof(want)), sent());
}

/* Two board rows: card-board.ndjson (arr:LTZ2137, act going unlabelled) and card-board-cells.ndjson
 * (board:453, I'm going). */
static void two_rows(void)
{
    start();
    fixture_row("protocol/to-device/valid/card-board.ndjson", 4100);
    fixture_line("protocol/to-device/valid/card-board-cells.ndjson", 4200);
    const app_render_t *r = app_render(&s);
    TEST_ASSERT_EQUAL_UINT8(2, r->n_rows);
    TEST_ASSERT_EQUAL_STRING("arr:LTZ2137", r->rows[0].id);
    TEST_ASSERT_EQUAL_STRING("board:453", r->rows[1].id);
    TEST_ASSERT_EQUAL_UINT8(0, r->selected);
}

static void test_app_touch_row_selects(void)
{
    two_rows();
    const app_render_t *r = app_render(&s);

    /* A tap on the second row selects it when it lifts. */
    quiet(true, APP_HIT_ROW, 1, 320, 60, 5000);
    TEST_ASSERT_EQUAL_UINT8(0, r->selected);
    quiet(false, APP_HIT_ROW, 1, 320, 60, 5100);
    TEST_ASSERT_EQUAL_UINT8(1, r->selected);

    /* A touch that begins on one row and lifts on another selects neither. */
    quiet(true, APP_HIT_ROW, 0, 320, 20, 6000);
    quiet(true, APP_HIT_ROW, 1, 320, 60, 6030);
    quiet(false, APP_HIT_ROW, 1, 320, 60, 6060);
    TEST_ASSERT_EQUAL_UINT8(1, r->selected);
    quiet(true, APP_HIT_ROW, 1, 320, 60, 6100);
    quiet(true, APP_HIT_ROW, 0, 320, 20, 6130);
    quiet(false, APP_HIT_ROW, 0, 320, 20, 6160);
    TEST_ASSERT_EQUAL_UINT8(1, r->selected);

    /* A tap on no row leaves the selection. */
    quiet(true, APP_HIT_NONE, 0, 320, 160, 7000);
    quiet(false, APP_HIT_NONE, 0, 320, 160, 7100);
    TEST_ASSERT_EQUAL_UINT8(1, r->selected);

    /* BOOT short (act:going) acts on the row touch selected. */
    press(APP_BTN_BOOT, 8000);
    TEST_ASSERT_EQUAL_STRING("{\"t\":\"verb\",\"verb\":\"act\",\"card\":\"board:453\",\"action\":\"going\"}", sent());

    /* The first row again. */
    quiet(true, APP_HIT_ROW, 0, 320, 20, 9000);
    quiet(false, APP_HIT_ROW, 0, 320, 20, 9100);
    TEST_ASSERT_EQUAL_UINT8(0, r->selected);
}

/* The index of the row showing card id; the test fails if none does. */
static uint8_t row_of(const char *id)
{
    const app_render_t *r = app_render(&s);
    for (uint8_t i = 0; i < r->n_rows; i++) {
        if (strcmp(r->rows[i].id, id) == 0) {
            return i;
        }
    }
    TEST_FAIL_MESSAGE("no row shows that card");
    return 0;
}

/* A tap (a press, then a lift 100 ms later) at now, on what the layout has at (x, y); it sends nothing. */
#define quiet_tap(kind, index, x, y, now)                \
    do {                                                 \
        quiet(true, kind, index, x, y, now);             \
        quiet(false, kind, index, x, y, (now) + 100);    \
    } while (0)

/* The strip shows card's buttons, labelled as given ("×" for close), and nothing else. */
static void strip_is(const char *card, uint8_t n, const char *const *labels)
{
    const app_strip_t *st = &app_render(&s)->strip;
    TEST_ASSERT_EQUAL_STRING(card, st->card);
    TEST_ASSERT_EQUAL_UINT8(n, st->n_buttons);
    for (uint8_t i = 0; i < n; i++) {
        TEST_ASSERT_EQUAL_STRING(labels[i], st->buttons[i].label);
        TEST_ASSERT_EQUAL(strcmp(labels[i], "\xC3\x97") == 0, st->buttons[i].close);
    }
}

static const char *const STRIP_LABELS[] = {"+15", "Mute", "End"};
static const char *const ROW_LABELS[] = {"I'm going", "\xC3\x97"};
static const char *const CLOSE_ONLY[] = {"\xC3\x97"};

static void test_app_row_tap_shows_its_actions(void)
{
    start();
    fixture_line("protocol/to-device/valid/card-board-cells.ndjson", 4100);      /* board:453, I'm going */
    fixture_line("protocol/to-device/valid/card-strip-cells.ndjson", 4200);      /* session:strip, slot strip */
    fixture_line("protocol/to-device/valid/card-board-tube-cells.ndjson", 4300); /* board:tube, no actions */

    /* The strip is the strip card's. */
    strip_is("session:strip", 3, STRIP_LABELS);

    /* A tap on the 453's row: its labelled actions, and ×, for 8 s on the core's clock. */
    quiet_tap(APP_HIT_ROW, row_of("board:453"), 320, 20, 5000);
    strip_is("board:453", 2, ROW_LABELS);
    TEST_ASSERT_EQUAL_UINT8(row_of("board:453"), app_render(&s)->selected);
    TEST_ASSERT_EQUAL_UINT64(13100, out.deadline);
    deadline(13099);
    strip_is("board:453", 2, ROW_LABELS);
    deadline(13100);
    strip_is("session:strip", 3, STRIP_LABELS);

    /* Again, then a tap on ×: the strip card's are back, and nothing is sent. */
    quiet_tap(APP_HIT_ROW, row_of("board:453"), 320, 20, 14000);
    strip_is("board:453", 2, ROW_LABELS);
    quiet_tap(APP_HIT_ACTION, 1, 600, 150, 15000);
    strip_is("session:strip", 3, STRIP_LABELS);

    /* Again, then a tap on nothing: another tap ends it too (R7.3). */
    quiet_tap(APP_HIT_ROW, row_of("board:453"), 320, 20, 16000);
    quiet_tap(APP_HIT_NONE, 0, 320, 120, 17000);
    strip_is("session:strip", 3, STRIP_LABELS);

    /* Again, then a tap on I'm going: its verb, and the strip card's are back. */
    quiet_tap(APP_HIT_ROW, row_of("board:453"), 320, 20, 18000);
    quiet(true, APP_HIT_ACTION, 0, 500, 150, 19000);
    sample(false, APP_HIT_ACTION, 0, 500, 150, 19100);
    TEST_ASSERT_EQUAL_STRING("{\"t\":\"verb\",\"verb\":\"act\",\"card\":\"board:453\",\"action\":\"going\"}", sent());
    strip_is("session:strip", 3, STRIP_LABELS);

    /* A row with no labelled action: × alone. A tap on another row moves to its actions. */
    quiet_tap(APP_HIT_ROW, row_of("board:tube"), 320, 100, 20000);
    strip_is("board:tube", 1, CLOSE_ONLY);
    quiet_tap(APP_HIT_ROW, row_of("board:453"), 320, 20, 21000);
    strip_is("board:453", 2, ROW_LABELS);
    TEST_ASSERT_EQUAL_UINT64(29100, out.deadline);
}

static void test_app_row_tap_never_sends_a_verb(void)
{
    start();
    fixture_line("protocol/to-device/valid/card-board-cells.ndjson", 4100);      /* board:453, I'm going */
    fixture_line("protocol/to-device/valid/card-strip-cells.ndjson", 4200);      /* session:strip */
    fixture_line("protocol/to-device/valid/card-board-tube-cells.ndjson", 4300); /* board:tube */
    uint8_t row453 = row_of("board:453");

    /* A tap on a row whose card has actions; a tap on it again; a tap on a row with none. */
    quiet_tap(APP_HIT_ROW, row453, 320, 20, 5000);
    quiet_tap(APP_HIT_ROW, row453, 320, 20, 6000);
    quiet_tap(APP_HIT_ROW, row_of("board:tube"), 320, 100, 7000);

    /* A long press on a row: held 3 s, with the core's deadlines on the way. */
    quiet(true, APP_HIT_ROW, row453, 320, 20, 8000);
    deadline(9000);
    TEST_ASSERT_NULL(sent());
    deadline(10000);
    TEST_ASSERT_NULL(sent());
    quiet(false, APP_HIT_ROW, row453, 320, 20, 11000);

    /* Begun on the row, lifted on its own action's button, now in the strip. */
    TEST_ASSERT_TRUE(app_render(&s)->strip.row);
    quiet(true, APP_HIT_ROW, row453, 320, 20, 12000);
    quiet(true, APP_HIT_ACTION, 0, 500, 150, 12030);
    quiet(false, APP_HIT_ACTION, 0, 500, 150, 12060);
}

/* The screen shows screen, its one row the card id. */
static void shows(app_screen_t screen, const char *id)
{
    const app_render_t *r = app_render(&s);
    TEST_ASSERT_EQUAL(screen, r->screen);
    TEST_ASSERT_EQUAL_UINT8(1, r->n_rows);
    TEST_ASSERT_EQUAL_STRING(id, r->rows[0].id);
}

/* setup.ndjson's screens (board, brief, notice), with a card on each. */
static void three_screens(void)
{
    start();
    fixture_row("protocol/to-device/valid/card-board.ndjson", 4100);
    fixture_line("protocol/to-device/valid/card-brief-template.ndjson", 4200);
    fixture_line("protocol/to-device/valid/card-notice-stale.ndjson", 4300);
    shows(APP_SCREEN_BOARD, "arr:LTZ2137");
}

static void test_app_touch_title_next_screen(void)
{
    three_screens();

    /* Each tap on the title: the next screen, in setup's order, and no verb. */
    quiet_tap(APP_HIT_TITLE, 0, 320, 12, 5000);
    shows(APP_SCREEN_BRIEF, "brief:2026-11-02");
    quiet_tap(APP_HIT_TITLE, 0, 320, 12, 6000);
    shows(APP_SCREEN_NOTICE, "dis:453:a1b2c3");
    quiet_tap(APP_HIT_TITLE, 0, 320, 12, 7000);
    shows(APP_SCREEN_BOARD, "arr:LTZ2137");

    /* A touch that begins on the title and lifts off it does nothing. */
    quiet(true, APP_HIT_TITLE, 0, 320, 12, 8000);
    quiet(false, APP_HIT_ROW, 0, 320, 60, 8100);
    shows(APP_SCREEN_BOARD, "arr:LTZ2137");

    /* An answer shows over the screen: a tap on its title puts it away, as next does. */
    fixture_line("protocol/to-device/valid/card-answer.ndjson", 9000);
    shows(APP_SCREEN_ANSWER, "answer");
    quiet_tap(APP_HIT_TITLE, 0, 320, 12, 10000);
    shows(APP_SCREEN_BOARD, "arr:LTZ2137");
}

static void test_app_touch_swipe_next_screen(void)
{
    three_screens();

    /* Leftwards across the board's row, 120 px: the next screen. */
    quiet(true, APP_HIT_ROW, 0, 400, 20, 5000);
    quiet(true, APP_HIT_ROW, 0, 340, 22, 5030);
    quiet(true, APP_HIT_NONE, 0, 280, 24, 5060);
    quiet(false, APP_HIT_NONE, 0, 280, 24, 5090);
    shows(APP_SCREEN_BRIEF, "brief:2026-11-02");

    /* Rightwards, 100 px: the next screen too (R2.3). */
    quiet(true, APP_HIT_NONE, 0, 100, 80, 6000);
    quiet(false, APP_HIT_NONE, 0, 200, 80, 6100);
    shows(APP_SCREEN_NOTICE, "dis:453:a1b2c3");

    /* 49 px across isn't a swipe; 50 px is (LVGL's own gesture limit). */
    quiet(true, APP_HIT_NONE, 0, 300, 80, 7000);
    quiet(false, APP_HIT_NONE, 0, 349, 80, 7100);
    shows(APP_SCREEN_NOTICE, "dis:453:a1b2c3");
    quiet(true, APP_HIT_NONE, 0, 300, 80, 8000);
    quiet(false, APP_HIT_NONE, 0, 250, 80, 8100);
    shows(APP_SCREEN_BOARD, "arr:LTZ2137");

    /* More down than across isn't a swipe. */
    quiet(true, APP_HIT_NONE, 0, 300, 20, 9000);
    quiet(false, APP_HIT_NONE, 0, 360, 160, 9100);
    shows(APP_SCREEN_BOARD, "arr:LTZ2137");

    /* Across one wide button, begun and lifted inside it: a swipe, so no verb. */
    line(LABELLED_BOARD, 9500);
    uint8_t going = button("I'm going");
    quiet(true, APP_HIT_ACTION, going, 420, 150, 10000);
    quiet(true, APP_HIT_ACTION, going, 450, 150, 10030);
    quiet(false, APP_HIT_ACTION, going, 480, 150, 10060);
    shows(APP_SCREEN_BRIEF, "brief:2026-11-02");
}

TEST_AREA(app_touch)
{
    RUN_TEST(test_app_touch_tap_sends_action_verb);
    RUN_TEST(test_app_touch_slide_off_sends_nothing);
    RUN_TEST(test_app_touch_one_verb_per_touch);
    RUN_TEST(test_app_touch_unlabelled_actions_not_drawn);
    RUN_TEST(test_app_touch_buttons_unchanged);
    RUN_TEST(test_app_touch_row_selects);
    RUN_TEST(test_app_row_tap_shows_its_actions);
    RUN_TEST(test_app_row_tap_never_sends_a_verb);
    RUN_TEST(test_app_touch_title_next_screen);
    RUN_TEST(test_app_touch_swipe_next_screen);
}
