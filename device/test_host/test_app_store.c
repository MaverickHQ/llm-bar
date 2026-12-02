/* The app core's card store (S1-9): its limit, expiry by host time, and clear. Through app_handle only. */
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

/* A board card with id and one line, expiring at expires (host Unix seconds). */
static void card(const char *id, const char *text, long long expires, app_ms_t now)
{
    char buf[512];
    snprintf(buf, sizeof(buf),
             "{\"t\":\"card\",\"card\":{\"id\":\"%s\",\"type\":\"board\",\"class\":\"show\",\"lines\":[\"%s\"],"
             "\"tone\":\"\",\"stale\":false,\"template\":false,\"expires\":%lld,\"actions\":[]}}",
             id, text, expires);
    line(buf, now);
}

/* The store holds APP_CARDS_MAX cards (16 until task 9f.3 made it travel-bar's worst case, app.h). */
static void test_app_card_store_limit(void)
{
    char id[8], text[16];
    const int full = APP_CARDS_MAX;
    app_init(&s);
    boot();
    for (int i = 0; i < full; i++) {
        snprintf(id, sizeof(id), "c%d", i);
        snprintf(text, sizeof(text), "row %d", i);
        card(id, text, 1793470370, 1000 + i);
    }
    const app_render_t *r = app_render(&s);
    TEST_ASSERT_EQUAL_UINT8(full, r->n_rows);

    /* One card more takes the place of the first to come. */
    snprintf(id, sizeof(id), "c%d", full);
    card(id, "one more", 1793470370, 2000);
    TEST_ASSERT_EQUAL_UINT8(full, r->n_rows);
    TEST_ASSERT_EQUAL_STRING("c1", r->rows[0].id);
    TEST_ASSERT_EQUAL_STRING(id, r->rows[full - 1].id);

    /* A card whose id is held replaces it where it is. */
    card("c5", "row 5, again", 1793470370, 3000);
    TEST_ASSERT_EQUAL_UINT8(full, r->n_rows);
    TEST_ASSERT_EQUAL_STRING("c5", r->rows[4].id);
    TEST_ASSERT_EQUAL_STRING("row 5, again", r->rows[4].lines[0]);
}

static void deadline(app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_DEADLINE};
    handle(&ev, now);
}

static void time_line(long long unix_s, app_ms_t now)
{
    char buf[64];
    snprintf(buf, sizeof(buf), "{\"t\":\"time\",\"unix\":%lld}", unix_s);
    line(buf, now);
}

static bool out_has(app_action_kind_t kind)
{
    for (size_t i = 0; i < out.n; i++) {
        if (out.a[i].kind == kind) {
            return true;
        }
    }
    return false;
}

static void test_app_card_expires_by_host_time(void)
{
    const app_render_t *r = app_render(&s);
    app_init(&s);
    boot();
    fixture_line("protocol/to-device/valid/time.ndjson", 1000);      /* the host's time: 1793470310 at 1,000 ms */
    fixture_line("protocol/to-device/valid/card-board.ndjson", 2000); /* expires 1793470370: 60 s after it */
    TEST_ASSERT_EQUAL_UINT8(1, r->n_rows);
    TEST_ASSERT_EQUAL_UINT64(61000, out.deadline); /* 1,000 ms + 60 s, not 2,000 ms + 60 s */

    deadline(60999); /* early: it stays */
    TEST_ASSERT_EQUAL_UINT8(1, r->n_rows);
    deadline(61000);
    TEST_ASSERT_TRUE(out_has(APP_ACT_RENDER));
    TEST_ASSERT_EQUAL_UINT8(0, r->n_rows);
    TEST_ASSERT_EQUAL_UINT64(APP_NEVER, out.deadline);

    /* A card already past its expiry isn't shown. */
    card("late", "late", 1793470370, 62000);
    TEST_ASSERT_EQUAL_UINT8(0, r->n_rows);

    /* The host's time, not the device's: a time line 40 s ahead of the device's count brings the
     * expiry 40 s nearer. At 70,000 ms the host's time was 1793470379 by the first line. */
    card("next", "next", 1793470430, 70000); /* 51 s left by the first line: at 121,000 ms */
    TEST_ASSERT_EQUAL_UINT64(121000, out.deadline);
    time_line(1793470419, 70000); /* 11 s left: at 81,000 ms */
    TEST_ASSERT_EQUAL_UINT64(81000, out.deadline);
    deadline(81000);
    TEST_ASSERT_EQUAL_UINT8(0, r->n_rows);
}

static void test_app_clear_removes(void)
{
    const app_render_t *r = app_render(&s);
    app_init(&s);
    boot();
    fixture_row("protocol/to-device/valid/card-board.ndjson", 1000); /* arr:LTZ2137 */
    card("other", "other", 1793470370, 1100);
    TEST_ASSERT_EQUAL_UINT8(2, r->n_rows);

    fixture_line("protocol/to-device/valid/clear.ndjson", 2000); /* clears arr:LTZ2137 */
    TEST_ASSERT_TRUE(out_has(APP_ACT_RENDER));
    TEST_ASSERT_EQUAL_UINT8(1, r->n_rows);
    TEST_ASSERT_EQUAL_STRING("other", r->rows[0].id);

    /* Clearing a card that isn't held changes nothing. */
    fixture_line("protocol/to-device/valid/clear.ndjson", 3000);
    TEST_ASSERT_FALSE(out_has(APP_ACT_RENDER));
    TEST_ASSERT_EQUAL_UINT8(1, r->n_rows);
}

TEST_AREA(app_store)
{
    RUN_TEST(test_app_card_store_limit);
    RUN_TEST(test_app_card_expires_by_host_time);
    RUN_TEST(test_app_clear_removes);
}
