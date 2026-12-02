/* The Countdown parser (seam S1-15, fetch_parse in device/main/fetch/fetch.h), on the recorded feed
 * testdata/tfl/countdown.json (task 1.3).
 *
 * The expected rows are worked by hand from the fixture. The feed's time is its first line's,
 * 1793488545073 ms. A row's minutes are (EstimatedTime - that) / 60,000, rounded down, as the
 * host's board template rounds "due" (task 5.2's worked example: 7.5 minutes is "due 7"). The
 * 16 predictions, soonest first, are:
 *   453 Marylebone              1793488558000   12,927 ms   0
 *   12  Oxford Circus           1793488658000  112,927 ms   1
 *   88  Parliament Hill Fields  1793488953000  407,927 ms   6
 *   139 Golders Green           1793489000000  454,927 ms   7
 *   453 Marylebone              1793489004000  458,927 ms   7
 *   22  Oxford Circus           1793489082000  536,927 ms   8
 *   12  Oxford Circus           1793489092000  546,927 ms   9
 *   453 Marylebone              1793489157000  611,927 ms  10
 *   then 15, 16, 17, 17, 19, 23, 23 and 23 minutes.
 */
#include <string.h>

#include "fetch.h"
#include "test_registry.h"
#include "test_rig.h"

#define FORMAT "tfl-countdown"

static void expect_row(const fetch_row_t *row, const char *line, const char *dest, int32_t minutes)
{
    TEST_ASSERT_EQUAL_STRING(line, row->line);
    TEST_ASSERT_EQUAL_STRING(dest, row->dest);
    TEST_ASSERT_EQUAL_INT32(minutes, row->minutes);
}

/* The fixture gives rows with line, destination and minutes: the soonest 8 (the board's offline
 * rows, at most), in order. */
static void test_fetch_countdown_parses_fixture(void)
{
    size_t len;
    const char *body = rig_read_fixture("tfl/countdown.json", &len);
    fetch_row_t rows[8];
    memset(rows, 0, sizeof rows);

    int n = fetch_parse(FORMAT, body, len, rows, 8);

    TEST_ASSERT_EQUAL_INT_MESSAGE(8, n, "the soonest 8 of the feed's 16 predictions");
    expect_row(&rows[0], "453", "Marylebone", 0);
    expect_row(&rows[1], "12", "Oxford Circus", 1);
    expect_row(&rows[2], "88", "Parliament Hill Fields", 6);
    expect_row(&rows[3], "139", "Golders Green", 7);
    expect_row(&rows[4], "453", "Marylebone", 7);
    expect_row(&rows[5], "22", "Oxford Circus", 8);
    expect_row(&rows[6], "12", "Oxford Circus", 9);
    expect_row(&rows[7], "453", "Marylebone", 10);
}

static int parse_text(const char *format, const char *body)
{
    fetch_row_t rows[8];
    return fetch_parse(format, body, strlen(body), rows, 8);
}

/* A body that isn't the feed gives -1, not rows: what a captive portal, a proxy or an error page
 * would serve instead (all written by hand). */
static void test_fetch_countdown_rejects_garbage(void)
{
    TEST_ASSERT_EQUAL_INT_MESSAGE(-1, parse_text(FORMAT, "<!DOCTYPE html>\r\n<html><body>503 Service Unavailable</body></html>"),
                                  "an HTML page");
    TEST_ASSERT_EQUAL_INT_MESSAGE(-1, parse_text(FORMAT, "{\"httpStatusCode\":429,\"message\":\"Too many requests\"}"),
                                  "a JSON object");
    TEST_ASSERT_EQUAL_INT_MESSAGE(-1, parse_text(FORMAT, ""), "an empty body");
    TEST_ASSERT_EQUAL_INT_MESSAGE(-1, parse_text(FORMAT, "[1,\"453\",\"Marylebone\",1793488558000]\r\n"
                                                         "[1,\"12\",\"Oxford Circus\",1793488658000]"),
                                  "predictions with no version line, so no time to count from");
    TEST_ASSERT_EQUAL_INT_MESSAGE(-1, parse_text(FORMAT, "[2,\"1.0\",1793488545073]\r\n[1,\"453\",\"Marylebone\",1793488558000]"),
                                  "a first line that isn't the version array");

    size_t len;
    const char *body = rig_read_fixture("tfl/countdown.json", &len);
    fetch_row_t rows[8];
    TEST_ASSERT_EQUAL_INT_MESSAGE(-1, fetch_parse("countdown-v2", body, len, rows, 8), "a format no parser knows");
}

/* The fixture cut short inside a line gives -1, not the rows before the cut: a fetch that stopped
 * part way. (Cut exactly at a line end, it's a shorter feed, which a parser can't tell apart.) */
static void test_fetch_countdown_rejects_truncated(void)
{
    size_t len;
    const char *body = rig_read_fixture("tfl/countdown.json", &len);
    fetch_row_t rows[8];

    TEST_ASSERT_EQUAL_INT_MESSAGE(-1, fetch_parse(FORMAT, body, len - 1, rows, 8),
                                  "cut before the last line's closing bracket");
    const char *mid = strstr(body, "[1,\"88\",\"Parliament Hill Fields\",1793489496000]");
    TEST_ASSERT_NOT_NULL(mid);
    TEST_ASSERT_EQUAL_INT_MESSAGE(-1, fetch_parse(FORMAT, body, (size_t)(mid - body) + 20, rows, 8),
                                  "cut inside a destination, half way down the feed");
    TEST_ASSERT_EQUAL_INT_MESSAGE(-1, fetch_parse(FORMAT, body, (size_t)(mid - body) + 40, rows, 8),
                                  "cut inside a time, half way down the feed");
    TEST_ASSERT_EQUAL_INT_MESSAGE(-1, fetch_parse(FORMAT, body, 10, rows, 8), "cut inside the version line");
}

/* F29: a time that no integer of the parser's holds, or that's no number at all as C knows it, is
 * refused, not cast (which C leaves undefined): the feed gives -1. And F23: a feed's line is an
 * array of plain values, so one nested deeper than 2 is refused before cJSON reads it. */
static void test_fetch_countdown_rejects_out_of_range(void)
{
    fetch_row_t rows[8];
    const char *bad[] = {
        "[4,\"1.0\",1793488545073]\n[1,\"453\",\"Marylebone\",1e300]\n",
        "[4,\"1.0\",1e300]\n[1,\"453\",\"Marylebone\",1793488558000]\n",
        "[4,\"1.0\",1793488545073]\n[1,\"453\",\"Marylebone\",-1e300]\n",
        "[4,\"1.0\",1793488545073]\n[1,\"453\",\"Marylebone\",9e18]\n",
        "[4,\"1.0\",1793488545073]\n[1,\"453\",[[\"Marylebone\"]],1793488558000]\n",
    };
    for (size_t i = 0; i < sizeof(bad) / sizeof(bad[0]); i++) {
        TEST_ASSERT_EQUAL_INT_MESSAGE(-1, fetch_parse(FORMAT, bad[i], strlen(bad[i]), rows, 8), bad[i]);
    }
    const char *good = "[4,\"1.0\",1793488545073]\n[1,\"453\",\"Marylebone\",1793488558000]\n";
    TEST_ASSERT_EQUAL_INT(1, fetch_parse(FORMAT, good, strlen(good), rows, 8));
    expect_row(&rows[0], "453", "Marylebone", 0);
}

/* ADR 0020's decisions 10 and 4 (task 17.4c): a row's text gives TfL's ", " in a destination as " ",
 * and its time "due now" at 0 minutes or less, as the host's templates do. The feed is written by hand: its
 * time 1793488545073 ms; the 453 to "Victoria, Bus Station" 560,000 ms later, 9 min 20 s, so due 9;
 * and the 88 at the feed's own time, 0 ms, so due now. Soonest first, the 88 comes first. Since ADR 0021's
 * decision 19 the time is a cell of its own, which the board draws two spaces after the text. */
static void test_fetch_countdown_tidies_the_destination(void)
{
    const char *body = "[4,\"1.0\",1793488545073]\r\n"
                       "[1,\"453\",\"Victoria, Bus Station\",1793489105073]\r\n"
                       "[1,\"88\",\"Oxford Circus\",1793488545073]\r\n";
    fetch_row_t rows[8];
    char text[APP_CARD_LINE_MAX + 1], time[APP_OFFLINE_TIME_MAX + 1];
    TEST_ASSERT_EQUAL_INT(2, fetch_parse(FORMAT, body, strlen(body), rows, 8));
    fetch_row_text(&rows[0], text, sizeof text);
    fetch_row_time(&rows[0], time, sizeof time);
    TEST_ASSERT_EQUAL_STRING("88 Oxford Circus", text);
    TEST_ASSERT_EQUAL_STRING("due now", time);
    fetch_row_text(&rows[1], text, sizeof text);
    fetch_row_time(&rows[1], time, sizeof time);
    TEST_ASSERT_EQUAL_STRING("453 Victoria Bus Station", text);
    TEST_ASSERT_EQUAL_STRING("due 9", time);
}

TEST_AREA(fetch_countdown)
{
    RUN_TEST(test_fetch_countdown_parses_fixture);
    RUN_TEST(test_fetch_countdown_rejects_garbage);
    RUN_TEST(test_fetch_countdown_rejects_truncated);
    RUN_TEST(test_fetch_countdown_rejects_out_of_range);
    RUN_TEST(test_fetch_countdown_tidies_the_destination);
}
