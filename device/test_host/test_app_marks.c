/* The app core's marks (S1-9): the template marker and stale rows. Through app_handle only. */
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

static void line(const char *text, app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = text, .len = strlen(text)}};
    handle(&ev, now);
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

static void test_app_template_marker_while_template_cards(void)
{
    const app_render_t *r = app_render(&s);
    app_init(&s);
    boot();
    fixture_line("protocol/to-device/valid/time.ndjson", 1000); /* 1793470310 */
    fixture_line("protocol/to-device/valid/card-board.ndjson", 2000); /* template false */
    TEST_ASSERT_FALSE(r->marker);

    /* A template brief: the board shows the marker, though the brief isn't on it. */
    fixture_line("protocol/to-device/valid/card-brief-template.ndjson", 3000);
    TEST_ASSERT_EQUAL(APP_SCREEN_BOARD, r->screen);
    TEST_ASSERT_TRUE(r->marker);

    /* The same brief, now from its op: the marker goes. */
    line("{\"t\":\"card\",\"card\":{\"id\":\"brief:2026-11-02\",\"type\":\"brief\",\"class\":\"show\",\"lines\":[\"op\"],"
         "\"tone\":\"\",\"stale\":false,\"template\":false,\"expires\":1793606100,\"actions\":[]}}",
         4000);
    TEST_ASSERT_FALSE(r->marker);

    /* A template card that's cleared, or expires, takes the marker with it. */
    fixture_line("protocol/to-device/valid/card-brief-template.ndjson", 5000);
    TEST_ASSERT_TRUE(r->marker);
    line("{\"t\":\"clear\",\"id\":\"brief:2026-11-02\"}", 6000);
    TEST_ASSERT_FALSE(r->marker);
    line("{\"t\":\"card\",\"card\":{\"id\":\"t:1\",\"type\":\"board\",\"class\":\"show\",\"lines\":[\"tmpl\"],"
         "\"tone\":\"\",\"stale\":false,\"template\":true,\"expires\":1793470330,\"actions\":[]}}",
         7000); /* expires 20 s after the time line: at 21,000 ms */
    TEST_ASSERT_TRUE(r->marker);
    deadline(21000);
    TEST_ASSERT_FALSE(r->marker);
}

static void test_app_stale_rows_marked(void)
{
    const app_render_t *r = app_render(&s);
    app_init(&s);
    boot();
    fixture_line("protocol/to-device/valid/setup-no-offline.ndjson", 1000); /* board, notice; no credits */
    fixture_row("protocol/to-device/valid/card-board.ndjson", 2000);         /* stale false */
    line("{\"t\":\"card\",\"card\":{\"id\":\"old\",\"type\":\"board\",\"class\":\"show\",\"lines\":[\"old\"],"
         "\"tone\":\"\",\"stale\":true,\"template\":false,\"expires\":1793470370,\"actions\":[]}}",
         3000);
    TEST_ASSERT_EQUAL_UINT8(2, r->n_rows);
    TEST_ASSERT_EQUAL_STRING("arr:LTZ2137", r->rows[0].id);
    TEST_ASSERT_FALSE(r->rows[0].stale);
    TEST_ASSERT_EQUAL_STRING("old", r->rows[1].id);
    TEST_ASSERT_TRUE(r->rows[1].stale);

    /* On another screen too: the notice whose source is failing. */
    fixture_line("protocol/to-device/valid/card-notice-stale.ndjson", 4000);
    app_event_t down = {.kind = APP_EV_BUTTON, .button = {.btn = APP_BTN_PWR, .down = true, .t = 5000}};
    handle(&down, 5000);
    app_event_t up = {.kind = APP_EV_BUTTON, .button = {.btn = APP_BTN_PWR, .down = false, .t = 5100}};
    handle(&up, 5100); /* next: the notice screen */
    TEST_ASSERT_EQUAL(APP_SCREEN_NOTICE, r->screen);
    TEST_ASSERT_EQUAL_STRING("dis:453:a1b2c3", r->rows[0].id);
    TEST_ASSERT_TRUE(r->rows[0].stale);

    /* The source recovers, the host sends the card again, and the row isn't stale. */
    line("{\"t\":\"card\",\"card\":{\"id\":\"dis:453:a1b2c3\",\"type\":\"notice\",\"class\":\"show\","
         "\"lines\":[\"453: diverted via Wigmore Street\"],\"tone\":\"\",\"stale\":false,\"template\":false,"
         "\"expires\":1793471210,\"actions\":[]}}",
         6000);
    TEST_ASSERT_FALSE(r->rows[0].stale);
}

TEST_AREA(app_marks)
{
    RUN_TEST(test_app_template_marker_while_template_cards);
    RUN_TEST(test_app_stale_rows_marked);
}
