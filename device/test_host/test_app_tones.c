/* The app core's tones (S1-9): a card's tone starts within 500 ms; no tone, no sound. Through
 * app_handle only. */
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

/* The tone out starts, or NULL. */
static const char *tone(void)
{
    const char *t = NULL;
    for (size_t i = 0; i < out.n; i++) {
        if (out.a[i].kind == APP_ACT_TONE) {
            TEST_ASSERT_NULL_MESSAGE(t, "one tone");
            t = out.a[i].text;
        }
    }
    return t;
}

/* Waits on the core's deadlines up to now + ms, and returns the tone started on the way, if any. */
static const char *tone_within(app_ms_t now, app_ms_t ms)
{
    const char *t = tone();
    while (t == NULL && out.deadline <= now + ms) {
        deadline(out.deadline);
        t = tone();
    }
    return t;
}

static void test_app_tone_within_500ms(void)
{
    app_init(&s);
    boot();
    fixture_line("protocol/to-device/valid/time.ndjson", 1000);
    fixture_line("protocol/to-device/valid/card-board.ndjson", 2000); /* tone "interrupt" */
    TEST_ASSERT_EQUAL_STRING("interrupt", tone_within(2000, 500));

    /* During the credits too: they're on the screen, and the sound doesn't wait for them. */
    fixture_line("protocol/to-device/valid/setup.ndjson", 3000);
    line("{\"t\":\"card\",\"card\":{\"id\":\"n:1\",\"type\":\"notice\",\"class\":\"interrupt\",\"lines\":[\"urgent\"],"
         "\"tone\":\"urgent\",\"stale\":false,\"template\":false,\"expires\":1793470370,\"actions\":[]}}",
         3500);
    TEST_ASSERT_EQUAL(APP_SCREEN_CREDITS, app_render(&s)->screen);
    TEST_ASSERT_EQUAL_STRING("urgent", tone_within(3500, 500));
}

static void test_app_no_tone_field_no_tone(void)
{
    app_init(&s);
    boot();
    fixture_line("protocol/to-device/valid/time.ndjson", 1000);

    /* tone "": the card shows, silently. */
    fixture_line("protocol/to-device/valid/card-brief-template.ndjson", 2000);
    TEST_ASSERT_NULL(tone_within(2000, 500));

    /* No tone field at all: no tone, whether or not the card is taken. */
    line("{\"t\":\"card\",\"card\":{\"id\":\"n:2\",\"type\":\"notice\",\"class\":\"interrupt\",\"lines\":[\"quiet\"],"
         "\"stale\":false,\"template\":false,\"expires\":1793470370,\"actions\":[]}}",
         3000);
    TEST_ASSERT_NULL(tone_within(3000, 500));

    /* Nor do the other messages sound. */
    fixture_line("protocol/to-device/valid/setup.ndjson", 4000);
    TEST_ASSERT_NULL(tone_within(4000, 500));
    fixture_line("protocol/to-device/valid/clear.ndjson", 5000);
    TEST_ASSERT_NULL(tone_within(5000, 500));
}

/* card-board.ndjson's card, with its lines and tone given. */
static void board_card(const char *text, const char *tone_name, app_ms_t now)
{
    char buf[512];
    snprintf(buf, sizeof(buf),
             "{\"t\":\"card\",\"card\":{\"id\":\"arr:LTZ2137\",\"type\":\"board\",\"class\":\"interrupt\",\"lines\":[\"%s\"],"
             "\"tone\":\"%s\",\"stale\":false,\"template\":false,\"expires\":1793470370,\"actions\":[{\"id\":\"going\","
             "\"verb\":\"act\"}]}}",
             text, tone_name);
    line(buf, now);
}

/* A card's tone sounds once (task 15.13, review F3): the same card line again, as the host's resends
 * and its next poll give it, starts no tone. A changed line, or a changed tone, starts another. */
static void test_app_tone_once_per_card(void)
{
    app_init(&s);
    boot();
    fixture_line("protocol/to-device/valid/time.ndjson", 1000);
    fixture_line("protocol/to-device/valid/card-board.ndjson", 2000); /* tone "interrupt" */
    TEST_ASSERT_EQUAL_STRING("interrupt", tone_within(2000, 500));

    fixture_line("protocol/to-device/valid/card-board.ndjson", 3000); /* the same line again */
    TEST_ASSERT_NULL_MESSAGE(tone_within(3000, 500), "the same card line sounds once");

    board_card("453 Marylebone  leave now  due 4", "interrupt", 4000); /* its line changed */
    TEST_ASSERT_EQUAL_STRING_MESSAGE("interrupt", tone_within(4000, 500), "a changed line sounds again");

    board_card("453 Marylebone  leave now  due 4", "urgent", 5000); /* its tone changed */
    TEST_ASSERT_EQUAL_STRING_MESSAGE("urgent", tone_within(5000, 500), "a changed tone sounds again");

    board_card("453 Marylebone  leave now  due 4", "urgent", 6000);
    TEST_ASSERT_NULL_MESSAGE(tone_within(6000, 500), "and that card again doesn't");
}

/* A card that has expired by the time it comes (task 15.13, review F3), such as one the host sends
 * again after a reconnect, starts no tone and isn't shown. */
static void test_app_no_tone_for_expired_card(void)
{
    app_init(&s);
    boot();
    fixture_line("protocol/to-device/valid/time.ndjson", 1000); /* the host's time 1793470310 at 1 s */

    /* Expiring at 1793470300, 11 s before the host's time at 2 s. */
    line("{\"t\":\"card\",\"card\":{\"id\":\"arr:LTZ0001\",\"type\":\"board\",\"class\":\"interrupt\","
         "\"lines\":[\"453 Marylebone  leave now  due 5\"],\"tone\":\"interrupt\",\"stale\":false,\"template\":false,"
         "\"expires\":1793470300,\"actions\":[]}}",
         2000);
    TEST_ASSERT_NULL_MESSAGE(tone_within(2000, 500), "an expired card sounds no tone");
    const app_render_t *r = app_render(&s);
    for (uint8_t i = 0; i < r->n_rows; i++) {
        TEST_ASSERT_FALSE_MESSAGE(strcmp(r->rows[i].id, "arr:LTZ0001") == 0, "an expired card isn't shown");
    }
}

TEST_AREA(app_tones)
{
    RUN_TEST(test_app_tone_within_500ms);
    RUN_TEST(test_app_no_tone_field_no_tone);
    RUN_TEST(test_app_tone_once_per_card);
    RUN_TEST(test_app_no_tone_for_expired_card);
}
