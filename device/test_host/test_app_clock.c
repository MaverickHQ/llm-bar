/* The app core's clock (S1-9, ADR 0021's decision 12, C6): while a clock is shown and the time is known, the
 * core asks for a deadline at the next minute's boundary, and redraws then. Through app_handle only. */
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

static int count(app_action_kind_t kind)
{
    int n = 0;
    for (size_t i = 0; i < out.n; i++) {
        n += out.a[i].kind == kind;
    }
    return n;
}

/* Boots at 0, takes testdata/protocol/to-device/valid/<setup> at 1,000, and its credits end at 4,000. Then the
 * host's time at 4,050: 1793466010, 10 s past a minute, so the minutes turn at 54,050, 114,050 and so on. */
static void start(const char *setup)
{
    char rel[128];
    app_init(&s);
    app_boot_t b = {0};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev, 0);
    strcpy(rel, "protocol/to-device/valid/");
    strcat(rel, setup);
    fixture_line(rel, 1000);
    deadline(4000);
    line("{\"t\":\"time\",\"unix\":1793466010}", 4050);
}

/* packs/session's off card (testdata/screens/off.ndjson), with its huge clock; it expires 7,900 s after the time. */
static const char off_card[] =
    "{\"t\":\"card\",\"card\":{\"id\":\"session:off\",\"type\":\"notice\",\"class\":\"interrupt\","
    "\"lines\":[\"travel-bar is off\"],\"tone\":\"\",\"stale\":false,\"template\":false,\"expires\":1793473910,"
    "\"actions\":[{\"id\":\"start:1h\",\"verb\":\"act\",\"label\":\"1 h\"}],\"title\":\"start travel-bar for\","
    "\"rows\":[{\"cells\":[{\"style\":\"clock\",\"size\":\"huge\"},{\"style\":\"text\",\"text\":\"travel-bar is off\"}]}]}}";

/* The off card's huge clock, dimmed, is redrawn at each minute's boundary: the review's probe counted the
 * renders in the hour after the dim, and found 0. */
static void test_app_off_clock_ticks_while_dimmed(void)
{
    start("setup-display.ndjson");
    line(off_card, 4100);
    TEST_ASSERT_EQUAL_UINT64_MESSAGE(54050, out.deadline, "the next minute's boundary");
    deadline(54050);
    TEST_ASSERT_EQUAL_INT_MESSAGE(1, count(APP_ACT_RENDER), "redrawn as the minute turns");
    TEST_ASSERT_EQUAL_UINT64_MESSAGE(60000, out.deadline, "then the dim, 60 s from boot with no input");
    deadline(60000);
    TEST_ASSERT_TRUE(app_render(&s)->dimmed);

    int renders = 0, backlights = 0;
    app_ms_t next = 114050;
    while (out.deadline < 60000 + 3600000) {
        TEST_ASSERT_EQUAL_UINT64_MESSAGE(next, out.deadline, "each minute's boundary");
        deadline(out.deadline);
        renders += count(APP_ACT_RENDER);
        backlights += count(APP_ACT_BACKLIGHT);
        next += 60000;
    }
    TEST_ASSERT_EQUAL_INT_MESSAGE(60, renders, "renders in the next hour");
    TEST_ASSERT_EQUAL_INT_MESSAGE(0, backlights, "it stays dimmed");
    TEST_ASSERT_TRUE(app_render(&s)->dimmed);
}

/* A board row with no clock (card-board-cells.ndjson; setup.ndjson has no display, so nothing dims): the core
 * asks for no minute's deadline, only the card's expiry, 4,360 s after the time. With the off card's clock but
 * the time unknown, none at all. */
static void test_app_no_clock_no_tick(void)
{
    start("setup.ndjson");
    fixture_line("protocol/to-device/valid/card-board-cells.ndjson", 4100);
    TEST_ASSERT_EQUAL_UINT64_MESSAGE(4050 + 4360000, out.deadline, "the card's expiry, no minute's boundary");

    app_init(&s);
    app_boot_t b = {0};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev, 0);
    fixture_line("protocol/to-device/valid/setup.ndjson", 1000);
    deadline(4000);
    line(off_card, 4100);
    TEST_ASSERT_EQUAL_UINT64_MESSAGE(APP_NEVER, out.deadline, "a clock shown, but the time unknown");
}

/* A time line moves the tick to the new time's minutes: the host's time 1793466050, 50 s past a minute, at 10,000, so the
 * next boundary is 20,000, not the old time's 54,050; it redraws then, and asks for 80,000. setup.ndjson has no display,
 * so nothing dims. (Lane fwfix's review: a coverage test for the tick's reset on a time line.) */
static void test_app_time_line_moves_the_tick(void)
{
    start("setup.ndjson");
    line(off_card, 4100);
    TEST_ASSERT_EQUAL_UINT64_MESSAGE(54050, out.deadline, "the first time's minute");
    line("{\"t\":\"time\",\"unix\":1793466050}", 10000);
    TEST_ASSERT_EQUAL_UINT64_MESSAGE(20000, out.deadline, "the new time's minute");
    deadline(20000);
    TEST_ASSERT_EQUAL_INT_MESSAGE(1, count(APP_ACT_RENDER), "redrawn as its minute turns");
    TEST_ASSERT_EQUAL_UINT64(80000, out.deadline);
}

TEST_AREA(app_clock)
{
    RUN_TEST(test_app_off_clock_ticks_while_dimmed);
    RUN_TEST(test_app_no_clock_no_tick);
    RUN_TEST(test_app_time_line_moves_the_tick);
}
