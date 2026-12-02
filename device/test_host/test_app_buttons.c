/* The app core's buttons and touch (S1-9): the wake press, short and held presses, touch. Through
 * app_handle only. */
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

static void deadline(app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_DEADLINE};
    handle(&ev, now);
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

static void edge(app_btn_t btn, bool down, bool wake, app_ms_t t)
{
    app_event_t ev = {.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = down, .wake = wake, .t = t}};
    handle(&ev, t);
}

/* setup.ndjson (BOOT short act:going, BOOT held ack, PWR short next, PWR held snooze:30), its
 * credits over, and card-board.ndjson on the board, as a row. */
static void setup_with_card(void)
{
    app_init(&s);
    app_boot_t b = {0};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev, 0);
    fixture_line("protocol/to-device/valid/setup.ndjson", 1000);
    deadline(4000);
    fixture_row("protocol/to-device/valid/card-board.ndjson", 4100);
}

static void test_app_wake_press_consumed(void)
{
    char want[256];
    setup_with_card();

    /* BOOT wakes the screen: its release sends nothing. */
    edge(APP_BTN_BOOT, true, true, 5000);
    TEST_ASSERT_NULL(sent());
    edge(APP_BTN_BOOT, false, false, 5100);
    TEST_ASSERT_NULL(sent());

    /* PWR wakes it: no next, so the screen stays. */
    edge(APP_BTN_PWR, true, true, 6000);
    edge(APP_BTN_PWR, false, false, 6100);
    TEST_ASSERT_NULL(sent());
    TEST_ASSERT_EQUAL(APP_SCREEN_BOARD, app_render(&s)->screen);

    /* The next press does what it's mapped to. */
    edge(APP_BTN_BOOT, true, false, 7000);
    edge(APP_BTN_BOOT, false, false, 7100);
    TEST_ASSERT_EQUAL_STRING(fixture_copy("protocol/to-host/valid/verb-act.ndjson", want, sizeof(want)), sent());
}

static void test_app_short_and_hold_map_to_verbs(void)
{
    char want[256];
    app_init(&s);
    app_boot_t b = {0};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev, 0);
    fixture_line("protocol/to-device/valid/setup.ndjson", 1000);
    deadline(4000);
    /* A notice first, so the first card held isn't the board's selected one. */
    fixture_line("protocol/to-device/valid/card-notice-stale.ndjson", 4100);
    fixture_line("protocol/to-device/valid/card-board.ndjson", 4200);

    /* BOOT short: act going on the selected card, the board's first row. */
    edge(APP_BTN_BOOT, true, false, 5000);
    TEST_ASSERT_NULL(sent());
    edge(APP_BTN_BOOT, false, false, 5999);
    TEST_ASSERT_EQUAL_STRING(fixture_copy("protocol/to-host/valid/verb-act.ndjson", want, sizeof(want)), sent());

    /* BOOT held 1 s: ack, when the second is up, and nothing on release. */
    edge(APP_BTN_BOOT, true, false, 7000);
    TEST_ASSERT_EQUAL_UINT64(8000, out.deadline);
    deadline(7999);
    TEST_ASSERT_NULL(sent());
    deadline(8000);
    TEST_ASSERT_EQUAL_STRING(fixture_copy("protocol/to-host/valid/verb-ack.ndjson", want, sizeof(want)), sent());
    edge(APP_BTN_BOOT, false, false, 9500);
    TEST_ASSERT_NULL(sent());

    /* PWR held 1 s: snooze for 30 minutes. A release reported late still counts from its edge. */
    edge(APP_BTN_PWR, true, false, 10000);
    edge(APP_BTN_PWR, false, false, 11200);
    TEST_ASSERT_EQUAL_STRING(fixture_copy("protocol/to-host/valid/verb-snooze.ndjson", want, sizeof(want)), sent());
    edge(APP_BTN_BOOT, true, false, 12000);
    app_event_t late = {.kind = APP_EV_BUTTON, .button = {.btn = APP_BTN_BOOT, .down = false, .t = 12500}};
    handle(&late, 13500); /* released at 12,500, handled at 13,500: a short press */
    TEST_ASSERT_EQUAL_STRING(fixture_copy("protocol/to-host/valid/verb-act.ndjson", want, sizeof(want)), sent());

    /* A held press that woke the screen does nothing. */
    edge(APP_BTN_BOOT, true, true, 14000);
    deadline(15000);
    TEST_ASSERT_NULL(sent());
    edge(APP_BTN_BOOT, false, false, 15500);
    TEST_ASSERT_NULL(sent());
}

/* Lane fw's review, item 2 (17.0d): a short press whose down edge is handled more than 1 s late is
 * still a short press, judged when its release comes, not a hold judged by now. A press that really
 * was held, handled late with no release behind it, still holds at its deadline. */
static void test_app_late_down_edge_stays_short(void)
{
    char want[256];
    setup_with_card();

    app_event_t down = {.kind = APP_EV_BUTTON, .button = {.btn = APP_BTN_BOOT, .down = true, .t = 10000}};
    handle(&down, 11500); /* down at 10,000, handled at 11,500 */
    TEST_ASSERT_NULL_MESSAGE(sent(), "no hold before the queued release is seen");
    app_event_t up = {.kind = APP_EV_BUTTON, .button = {.btn = APP_BTN_BOOT, .down = false, .t = 10300}};
    handle(&up, 11600); /* released at 10,300: a short press */
    TEST_ASSERT_EQUAL_STRING(fixture_copy("protocol/to-host/valid/verb-act.ndjson", want, sizeof(want)), sent());

    down.button.t = 20000;
    handle(&down, 21500); /* held, and handled late, with no release behind it */
    TEST_ASSERT_NULL(sent());
    TEST_ASSERT_TRUE(out.deadline <= 21500);
    deadline(21500);
    TEST_ASSERT_EQUAL_STRING(fixture_copy("protocol/to-host/valid/verb-ack.ndjson", want, sizeof(want)), sent());
}

/* A touch sample at now on row (-1: on no row); out holds only renders after it. A touch on a row only
 * browses (phase 2's R7.5); a touch on a labelled action's button is test_app_touch.c's. */
static void touch(bool pressed, int8_t row, app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_TOUCH,
                      .touch = {.pressed = pressed,
                                .hit = {.kind = row >= 0 ? APP_HIT_ROW : APP_HIT_NONE, .index = row >= 0 ? (uint8_t)row : 0}}};
    handle(&ev, now);
    for (size_t i = 0; i < out.n; i++) {
        TEST_ASSERT_EQUAL_MESSAGE(APP_ACT_RENDER, out.a[i].kind, "touch only browses");
    }
}

static void test_app_touch_never_acts(void)
{
    setup_with_card();
    fixture_line("protocol/to-device/valid/card-notice-stale.ndjson", 4200);
    const char *other = "{\"t\":\"card\",\"card\":{\"id\":\"other\",\"type\":\"board\",\"class\":\"show\","
                        "\"lines\":[\"other\"],\"tone\":\"\",\"stale\":false,\"template\":false,"
                        "\"expires\":1793470370,\"actions\":[{\"id\":\"going\",\"verb\":\"act\"}]}}";
    app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = other, .len = strlen(other)}};
    handle(&ev, 4300);
    const app_render_t *r = app_render(&s);
    TEST_ASSERT_EQUAL_UINT8(2, r->n_rows);
    TEST_ASSERT_EQUAL_UINT8(0, r->selected);

    /* A tap on the second row selects it, and sends nothing. */
    touch(true, 1, 5000);
    touch(true, 1, 5020);
    touch(false, 1, 5040);
    TEST_ASSERT_EQUAL_UINT8(1, r->selected);

    /* A swipe across the rows, and touches on no row, send nothing either. */
    for (app_ms_t t = 6000; t < 6400; t += 20) {
        touch(true, (int8_t)((t / 100) % 3) - 1, t);
    }
    touch(false, -1, 6400);
    touch(true, -1, 6500);
    touch(false, -1, 6520);

    /* BOOT acts on the row touch selected: browsing chose it, the button sent it. */
    touch(true, 1, 7000);
    touch(false, 1, 7020);
    edge(APP_BTN_BOOT, true, false, 8000);
    edge(APP_BTN_BOOT, false, false, 8100);
    TEST_ASSERT_EQUAL_STRING("{\"t\":\"verb\",\"verb\":\"act\",\"card\":\"other\",\"action\":\"going\"}", sent());
}

/* The tone out starts, or NULL; fails if there are two. */
static const char *toned(void)
{
    const char *name = NULL;
    for (size_t i = 0; i < out.n; i++) {
        if (out.a[i].kind == APP_ACT_TONE) {
            TEST_ASSERT_NULL_MESSAGE(name, "one tone");
            name = out.a[i].text;
        }
    }
    return name;
}

/* R9.4 amended, ADR 0020's decision 5 (task 17.4e): a BOOT press that sends act or ack clicks, a
 * TONE named "click" with its SEND, so the owner hears the press was taken. The press that only
 * wakes the screen doesn't click, and neither does PWR. setup.ndjson's bindings: BOOT short act
 * going, BOOT held ack, PWR short next. */
static void test_app_boot_verb_clicks(void)
{
    char want[256];
    setup_with_card();

    /* The wake press: neither a verb nor a click. */
    edge(APP_BTN_BOOT, true, true, 5000);
    edge(APP_BTN_BOOT, false, false, 5100);
    TEST_ASSERT_NULL(sent());
    TEST_ASSERT_NULL(toned());

    /* A short BOOT on the card, which has an action: act going, and the click. */
    edge(APP_BTN_BOOT, true, false, 6000);
    edge(APP_BTN_BOOT, false, false, 6100);
    TEST_ASSERT_EQUAL_STRING(fixture_copy("protocol/to-host/valid/verb-act.ndjson", want, sizeof(want)), sent());
    TEST_ASSERT_EQUAL_STRING("click", toned());

    /* PWR's next: no click. */
    edge(APP_BTN_PWR, true, false, 7000);
    edge(APP_BTN_PWR, false, false, 7100);
    TEST_ASSERT_NULL(toned());

    /* BOOT held: ack and the click at the hold, when the second is up. Two more nexts first: from
     * the brief, past the notice, back to the board, setup's third screen after it. */
    edge(APP_BTN_PWR, true, false, 8000);
    edge(APP_BTN_PWR, false, false, 8100);
    edge(APP_BTN_PWR, true, false, 8200);
    edge(APP_BTN_PWR, false, false, 8300);
    TEST_ASSERT_EQUAL(APP_SCREEN_BOARD, app_render(&s)->screen);
    edge(APP_BTN_BOOT, true, false, 9000);
    TEST_ASSERT_NULL(toned());
    deadline(10000);
    TEST_ASSERT_EQUAL_STRING(fixture_copy("protocol/to-host/valid/verb-ack.ndjson", want, sizeof(want)), sent());
    TEST_ASSERT_EQUAL_STRING("click", toned());
    edge(APP_BTN_BOOT, false, false, 10500);
    TEST_ASSERT_NULL(toned());
}

/* ADR 0021's decision 9 (C9): with no row to act on, act goes to the strip card, so a PWR hold's End, which
 * R3.2 asks before, isn't dropped (R3.4). setup-display.ndjson maps PWR.hold to act:end, PWR.short to next
 * and BOOT.short to act:going; card-strip-cells.ndjson is the strip, with +15, Mute and End. */
static void test_app_pwr_hold_with_no_rows_ends(void)
{
    static const char end[] = "{\"t\":\"verb\",\"verb\":\"act\",\"card\":\"session:strip\",\"action\":\"end\"}";
    app_init(&s);
    app_boot_t b = {0};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev, 0);
    fixture_line("protocol/to-device/valid/setup-display.ndjson", 1000);
    deadline(4000);
    fixture_line("protocol/to-device/valid/card-strip-cells.ndjson", 4100);
    TEST_ASSERT_EQUAL_UINT8_MESSAGE(0, app_render(&s)->n_rows, "the strip held, and no rows");

    /* PWR held 1 s on the board: act end on the strip card, when the second is up. */
    edge(APP_BTN_PWR, true, false, 5000);
    TEST_ASSERT_NULL(sent());
    deadline(6000);
    TEST_ASSERT_EQUAL_STRING(end, sent());
    edge(APP_BTN_PWR, false, false, 6500);
    TEST_ASSERT_NULL(sent());

    /* On another screen with no cards, tube, the same. */
    edge(APP_BTN_PWR, true, false, 7000);
    edge(APP_BTN_PWR, false, false, 7100);
    TEST_ASSERT_EQUAL_STRING("{\"t\":\"verb\",\"verb\":\"next\"}", sent());
    edge(APP_BTN_PWR, true, false, 8000);
    deadline(9000);
    TEST_ASSERT_EQUAL_STRING(end, sent());
    edge(APP_BTN_PWR, false, false, 9500);

    /* BOOT's act:going isn't one of the strip card's actions: nothing is sent, and nothing clicks. */
    edge(APP_BTN_BOOT, true, false, 10000);
    edge(APP_BTN_BOOT, false, false, 10100);
    TEST_ASSERT_NULL(sent());
    TEST_ASSERT_NULL(toned());
}

TEST_AREA(app_buttons)
{
    RUN_TEST(test_app_pwr_hold_with_no_rows_ends);
    RUN_TEST(test_app_wake_press_consumed);
    RUN_TEST(test_app_short_and_hold_map_to_verbs);
    RUN_TEST(test_app_late_down_edge_stays_short);
    RUN_TEST(test_app_touch_never_acts);
    RUN_TEST(test_app_boot_verb_clicks);
}
