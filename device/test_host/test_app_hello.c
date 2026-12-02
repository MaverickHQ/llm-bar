/* The app core's hello and time (S1-9): hello's caps from the injected measure function, and the
 * host's time in the RTC. Through app_handle only. */
#include <stdio.h>
#include <string.h>

#include "app.h"
#include "layout.h"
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

static void link(app_link_t state, app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_LINK, .link = state};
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

/* Montserrat 20's advances, 0x20 to 0x7E: lv_font_montserrat_20.c's adv_w, in sixteenths of a
 * pixel, each rounded as LVGL rounds them, (adv_w + 8) >> 4, by hand ('W' 360 is 23, 'a' 191 is 12,
 * the space's 86 is 5). They're hello.ndjson's, the board's own (ADR 0020). */
static const uint8_t s_board_advances[APP_N_ADVANCES] = {
    5,  5,  8,  14, 12, 17, 14, 4,  7,  7,  8,  12, 5,  8,  5,  7,  13, 7,  12, 11, 13, 12, 12, 12,
    13, 12, 5,  5,  12, 12, 12, 11, 21, 15, 15, 14, 17, 13, 13, 15, 16, 6,  10, 14, 12, 19, 16, 17,
    14, 17, 15, 12, 12, 16, 14, 23, 13, 13, 13, 7,  7,  7,  12, 10, 12, 12, 14, 11, 14, 12, 7,  14,
    14, 6,  6,  12, 6,  21, 14, 13, 14, 14, 8,  10, 8,  14, 11, 18, 11, 11, 10, 7,  6,  7,  12,
};

/* Measures, as the UI's fonts would give them, counting their calls. */
static int s_measured;

/* The board's: three lines of 616 px, 26 characters of its widest glyph each, and its advances. */
static void measure_board(app_caps_t *caps)
{
    s_measured++;
    caps->lines = 3;
    for (int i = 0; i < 3; i++) {
        caps->chars[i] = 26;
        caps->width_px[i] = 616;
    }
    memcpy(caps->advances, s_board_advances, sizeof s_board_advances);
}

static void measure_38(app_caps_t *caps)
{
    s_measured++;
    caps->lines = 3;
    caps->chars[0] = caps->chars[1] = caps->chars[2] = 38;
}

/* Characters only, with no width: hello has no width_px or advances. */
static void measure_two(app_caps_t *caps)
{
    s_measured++;
    caps->lines = 2;
    caps->chars[0] = 40;
    caps->chars[1] = 31;
}

static void boot(app_measure_fn measure, int64_t rtc_s, app_ms_t now)
{
    app_boot_t b = {.fw = "0.1.0", .measure = measure, .rtc_s = rtc_s};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev, now);
}

static void test_app_hello_sends_caps_from_measure(void)
{
    char want[640];
    app_init(&s);
    s_measured = 0;
    boot(measure_board, 0, 0);
    link(APP_LINK_CONNECTING, 100);
    TEST_ASSERT_NULL(sent());

    /* Connected: hello, with the caps the measure gave, byte for byte the board's own hello,
     * hello-board.ndjson: hello.ndjson's caps (ADR 0020), then phase 2's: it draws cells, in three
     * themes. */
    link(APP_LINK_CONNECTED, 500);
    TEST_ASSERT_EQUAL_STRING(fixture_copy("protocol/to-host/valid/hello-board.ndjson", want, sizeof(want)), sent());
    TEST_ASSERT_EQUAL(1, s_measured);

    /* Each connection says hello again, measured again. */
    link(APP_LINK_DOWN, 10000);
    TEST_ASSERT_NULL(sent());
    link(APP_LINK_CONNECTED, 20000);
    TEST_ASSERT_EQUAL_STRING(want, sent());
    TEST_ASSERT_EQUAL(2, s_measured);

    /* Another measure, other caps: they're the measure's, not the core's. */
    app_init(&s);
    boot(measure_two, 0, 0);
    link(APP_LINK_CONNECTED, 500);
    TEST_ASSERT_EQUAL_STRING("{\"t\":\"hello\",\"fw\":\"0.1.0\",\"caps\":{\"lines\":2,\"chars\":[40,31],"
                             "\"buttons\":[\"BOOT\",\"PWR\"],\"audio\":\"tone\",\"mic\":false,\"cells\":true,"
                             "\"themes\":[\"platform\",\"tracker\",\"map\"]}}",
                             sent());

    /* Characters only, as phase 2's hello-cells.ndjson has them, byte for byte. */
    app_init(&s);
    boot(measure_38, 0, 0);
    link(APP_LINK_CONNECTED, 500);
    TEST_ASSERT_EQUAL_STRING(fixture_copy("protocol/to-host/valid/hello-cells.ndjson", want, sizeof(want)), sent());
}

/* The small dot font's advances, 0x20 to 0x7E, in px: each glyph's dots across (device/main/ui/fonts/small.txt) and
 * the font's 1-dot gap, times 4 px a dot, by hand. Most glyphs are 3 dots, 16 px; the space and ( ) , are 2 (12),
 * ! ' . : are 1 (8), N and ~ are 4 (20), M and W are 5 (24). The font draws capitals, so a-z take A-Z's; a character
 * it lacks (" # * ; @ [ \ ] ^ _ ` { | }) draws its fallback, ?, 3 dots. */
static const uint8_t s_small_advances[APP_N_ADVANCES] = {
    12, 8,  16, 16, 16, 16, 16, 8,  12, 12, 16, 16, 12, 16, 8,  16, /* 0x20 */
    16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 8,  16, 16, 16, 16, 16, /* 0x30 */
    16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 24, 20, 16, /* 0x40 */
    16, 16, 16, 16, 16, 16, 16, 24, 16, 16, 16, 16, 16, 16, 16, 16, /* 0x50 */
    16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 24, 20, 16, /* 0x60 */
    16, 16, 16, 16, 16, 16, 16, 24, 16, 16, 16, 16, 16, 16, 20,     /* 0x70 */
};

/* Task 9b.3 (ADR 0021's decision 2; R9.1): hello's caps describe the font a notice's, brief's and answer's lines are
 * drawn in, the small dots (9b.1, 9b.2). The UI's measure gives three lines of 632 px, a card row's 158 dots; the 95
 * advances above; and 632 / 24 = 26 characters of its widest glyph (M and W) a line. */
static void test_app_hello_caps_are_the_small_dots(void)
{
    char want[700];
    size_t at = (size_t)snprintf(want, sizeof want,
                                 "{\"t\":\"hello\",\"fw\":\"0.1.0\",\"caps\":{\"lines\":3,\"chars\":[26,26,26],"
                                 "\"width_px\":[632,632,632],\"advances\":[");
    for (int i = 0; i < APP_N_ADVANCES; i++) {
        at += (size_t)snprintf(want + at, sizeof want - at, i == 0 ? "%u" : ",%u", s_small_advances[i]);
    }
    snprintf(want + at, sizeof want - at,
             "],\"buttons\":[\"BOOT\",\"PWR\"],\"audio\":\"tone\",\"mic\":false,\"cells\":true,"
             "\"themes\":[\"platform\",\"tracker\",\"map\"]}}");
    app_init(&s);
    boot(ui_measure_dots, 0, 0);
    link(APP_LINK_CONNECTED, 500);
    TEST_ASSERT_EQUAL_STRING(want, sent());
}

/* The one RTC write in out; fails if there's none. */
static int64_t rtc_set(void)
{
    const app_action_t *rtc = NULL;
    for (size_t i = 0; i < out.n; i++) {
        if (out.a[i].kind == APP_ACT_RTC) {
            TEST_ASSERT_NULL_MESSAGE(rtc, "one RTC write");
            rtc = &out.a[i];
        }
    }
    TEST_ASSERT_NOT_NULL_MESSAGE(rtc, "an RTC write");
    return rtc->unix_s;
}

static void test_app_time_sets_rtc(void)
{
    app_init(&s);
    boot(measure_38, 0, 0);
    link(APP_LINK_CONNECTED, 500);
    fixture_line("protocol/to-device/valid/time.ndjson", 1000);
    TEST_ASSERT_EQUAL_INT64(1793470310, rtc_set());

    /* Every time line, as the host sends one every 10 min. */
    const char *later = "{\"t\":\"time\",\"unix\":1793470910}";
    app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = later, .len = strlen(later)}};
    handle(&ev, 601000);
    TEST_ASSERT_EQUAL_INT64(1793470910, rtc_set());

    /* A reboot, the host away: the RTC's time is the host's until a time line comes. Booted at 0 ms
     * with the RTC at 1793470310, card-board.ndjson (expires 1793470370) goes at 60,000 ms. */
    app_init(&s);
    boot(measure_38, 1793470310, 0);
    fixture_line("protocol/to-device/valid/card-board.ndjson", 1000);
    TEST_ASSERT_EQUAL_UINT64(60000, out.deadline);

    /* With no time in the RTC, nothing can expire until a time line comes. */
    app_init(&s);
    boot(measure_38, 0, 0);
    fixture_line("protocol/to-device/valid/card-board.ndjson", 1000);
    TEST_ASSERT_EQUAL_UINT64(APP_NEVER, out.deadline);
}

TEST_AREA(app_hello)
{
    RUN_TEST(test_app_hello_sends_caps_from_measure);
    RUN_TEST(test_app_hello_caps_are_the_small_dots);
    RUN_TEST(test_app_time_sets_rtc);
}
