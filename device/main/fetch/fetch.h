/* The offline parsers (design D6, seam S1-15):
 *
 *     n = fetch_parse(format, bytes, len, rows, max);
 *
 * What the device shows while the link is down (R9.6): setup's offline spec names a URL and a
 * format, the fetcher (task 9.5) GETs the URL, and the format's parser turns the body into rows.
 * Parsers are pure C, so the host tests (device/test_host/test_fetch_*.c) run them on the fixtures.
 * They are the firmware's one exception to knowing an app (D6): they live here, outside the app
 * core (device/main/app), which only ever sees the rows as text.
 *
 * Formats:
 *   "tfl-countdown"  TfL's Countdown instant_V1 feed with ReturnList=LineName,DestinationName,
 *                    EstimatedTime: one JSON array per line, \r\n between lines. The first is the
 *                    feed's version and time, [4,"<version>",<ms>]; each other is a prediction,
 *                    [1,"<line>","<destination>",<EstimatedTime ms>] (testdata/README.md).
 */
#pragma once

#include <stddef.h>
#include <stdint.h>

#include "app.h"

#ifdef __cplusplus
extern "C" {
#endif

#define FETCH_LINE_MAX 15 /**< a row's line (route) name, bytes */
#define FETCH_DEST_MAX 63 /**< a row's destination, bytes */

/** One row: a vehicle, where it's going, and how soon. */
typedef struct {
    char line[FETCH_LINE_MAX + 1];
    char dest[FETCH_DEST_MAX + 1];
    int32_t minutes; /**< whole minutes until it's due, from the feed's own time (the remainder dropped) */
    int64_t due_ms;  /**< when it's due, Unix ms, as the feed gives it */
} fetch_row_t;

/**
 * Parses len bytes of a body in format into at most max rows, soonest first. Returns the rows
 * written (0 for a valid body with none), or -1 when the body isn't the format (garbage, or cut
 * short) or the format is unknown: then the rows are unspecified.
 */
int fetch_parse(const char *format, const char *bytes, size_t len, fetch_row_t *rows, int max);

/** Writes row's text as the board shows it, "<line> <destination>", into buf: the destination's ", " as
 * " " (ADR 0020's decision 10). Its time is fetch_row_time's, a cell of its own. */
void fetch_row_text(const fetch_row_t *row, char *buf, size_t cap);

/** Writes row's time as the board shows it, "due <minutes>", or "due now" at 0 minutes or less (ADR 0020's
 * decision 4), into buf: a cell of its own, which the board keeps whole (ADR 0021's decision 19). The board
 * draws it two spaces after the text, "<line> <destination>  due <minutes>". */
void fetch_row_time(const fetch_row_t *row, char *buf, size_t cap);

/** A fetch's result: an APP_EV_FETCH for the app core, its rows pointing into text, and their times into time. */
typedef struct {
    app_event_t ev;
    char text[APP_OFFLINE_MAX][APP_CARD_LINE_MAX + 1];
    char time[APP_OFFLINE_MAX][APP_OFFLINE_TIME_MAX + 1];
} fetch_result_t;

/** Fills res->ev as a good fetch's event: rows[0..n), n at most APP_OFFLINE_MAX, as the board shows them. */
void fetch_fill(const fetch_row_t *rows, int n, fetch_result_t *res);

#define FETCH_BODY_MAX 8192    /**< the longest body taken; a longer one is refused as cut short */
#define FETCH_TIMEOUT_MS 10000 /**< for the connection and each read */

/**
 * The offline fetcher (R9.6): GETs url with esp_http_client, verifying an https server against
 * ESP-IDF's certificate bundle, parses a 200's whole body as format, and fills res->ev as the
 * fetch-result event: ok with the soonest APP_OFFLINE_MAX rows as text, or not ok with none when
 * the fetch fails, isn't a 200, is cut short or doesn't parse. Blocks for the fetch. Built on the
 * firmware's targets only (device/main/fetch/requires.cmake), not in the host tests.
 */
void fetch_run(const char *url, const char *format, fetch_result_t *res);

#ifdef __cplusplus
}
#endif
