/* The offline parsers (fetch.h). */
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>

#include "cJSON.h"
#include "fetch.h"

/* Countdown's array types (the feed's first element). */
#define COUNTDOWN_VERSION 4    /* [4,"<version>",<ms>]: the feed's version and time */
#define COUNTDOWN_PREDICTION 1 /* [1,"<line>","<destination>",<EstimatedTime ms>] */

/* The feed's lines are arrays of plain values: one nested deeper than this is refused before cJSON
 * reads it, so it can't recurse deep on the fetch task's stack (F23). */
#define FEED_MAX_DEPTH 2

/* The most a feed's time may be, in ms either side of 0: 2^53, the largest integer a double holds
 * exactly, about 285,000 years (F29). */
#define FEED_MAX_MS 9007199254740992.0

static bool shallow(const char *s, size_t len)
{
    bool in_str = false;
    int depth = 0;
    for (size_t i = 0; i < len; i++) {
        char c = s[i];
        if (in_str) {
            if (c == '\\') {
                i++;
            } else if (c == '"') {
                in_str = false;
            }
        } else if (c == '"') {
            in_str = true;
        } else if (c == '[' || c == '{') {
            if (++depth > FEED_MAX_DEPTH) {
                return false;
            }
        } else if (c == ']' || c == '}') {
            depth--;
        }
    }
    return true;
}

/* A feed's time in ms, if v is a number in range: casting one that isn't is undefined (F29). */
static bool feed_ms_of(const cJSON *v, int64_t *out)
{
    if (!cJSON_IsNumber(v)) {
        return false;
    }
    double d = v->valuedouble;
    if (!(d > -FEED_MAX_MS && d < FEED_MAX_MS)) { /* NaN fails too */
        return false;
    }
    *out = (int64_t)d;
    return true;
}

static bool is_type(const cJSON *arr, int size, int type)
{
    const cJSON *t = cJSON_GetArrayItem(arr, 0);
    return cJSON_IsArray(arr) && cJSON_GetArraySize(arr) == size && cJSON_IsNumber(t) && t->valuedouble == type;
}

/* Puts r among the soonest max rows of rows[0..*n), kept in order of due_ms; a tie goes after. */
static void keep_soonest(fetch_row_t *rows, int *n, int max, const fetch_row_t *r)
{
    int i = *n;
    while (i > 0 && rows[i - 1].due_ms > r->due_ms) {
        i--;
    }
    if (i >= max) {
        return;
    }
    int last = *n < max ? *n : max - 1; /* the row that moves off the end, if the rows are full */
    memmove(&rows[i + 1], &rows[i], (size_t)(last - i) * sizeof rows[0]);
    rows[i] = *r;
    if (*n < max) {
        (*n)++;
    }
}

static int parse_countdown(const char *bytes, size_t len, fetch_row_t *rows, int max)
{
    bool have_time = false;
    int64_t feed_ms = 0;
    int n = 0;
    size_t start = 0;
    while (start < len) {
        const char *nl = memchr(bytes + start, '\n', len - start);
        size_t end = nl ? (size_t)(nl - bytes) : len;
        size_t line_len = end - start;
        if (line_len > 0 && bytes[end - 1] == '\r') {
            line_len--;
        }
        if (!shallow(bytes + start, line_len)) {
            return -1;
        }
        cJSON *arr = cJSON_ParseWithLength(bytes + start, line_len);
        if (!have_time) {
            /* The first line is the version array, whose time the minutes count from: else it isn't the feed. */
            if (!is_type(arr, 3, COUNTDOWN_VERSION) || !feed_ms_of(cJSON_GetArrayItem(arr, 2), &feed_ms)) {
                cJSON_Delete(arr);
                return -1;
            }
            have_time = true;
        } else {
            /* Every later line is a prediction: one that isn't was cut short, or isn't the feed. */
            const cJSON *line = cJSON_GetArrayItem(arr, 1), *dest = cJSON_GetArrayItem(arr, 2);
            fetch_row_t r;
            if (!is_type(arr, 4, COUNTDOWN_PREDICTION) || !cJSON_IsString(line) || !cJSON_IsString(dest) ||
                !feed_ms_of(cJSON_GetArrayItem(arr, 3), &r.due_ms)) {
                cJSON_Delete(arr);
                return -1;
            }
            int64_t minutes = (r.due_ms - feed_ms) / 60000;
            if (minutes < INT32_MIN || minutes > INT32_MAX) {
                cJSON_Delete(arr);
                return -1;
            }
            snprintf(r.line, sizeof r.line, "%s", line->valuestring);
            snprintf(r.dest, sizeof r.dest, "%s", dest->valuestring);
            r.minutes = (int32_t)minutes;
            keep_soonest(rows, &n, max, &r);
        }
        cJSON_Delete(arr);
        start = end + 1;
    }
    return have_time ? n : -1;
}

void fetch_row_text(const fetch_row_t *row, char *buf, size_t cap)
{
    /* The destination with ", " as " " ("Victoria, Bus Station" reads "Victoria Bus Station"), as the
     * host's templates word it (ADR 0020's decision 10). */
    char dest[FETCH_DEST_MAX + 1];
    size_t n = 0;
    for (const char *p = row->dest; *p != '\0' && n < sizeof dest - 1; p++) {
        if (!(p[0] == ',' && p[1] == ' ')) {
            dest[n++] = *p;
        }
    }
    dest[n] = '\0';
    snprintf(buf, cap, "%s %s", row->line, dest);
}

void fetch_row_time(const fetch_row_t *row, char *buf, size_t cap)
{
    if (row->minutes <= 0) { /* never "due -1" (ADR 0020's decision 4) */
        snprintf(buf, cap, "due now");
    } else {
        snprintf(buf, cap, "due %ld", (long)row->minutes);
    }
}

void fetch_fill(const fetch_row_t *rows, int n, fetch_result_t *res)
{
    memset(&res->ev, 0, sizeof res->ev);
    res->ev.kind = APP_EV_FETCH;
    for (int i = 0; i < n && i < APP_OFFLINE_MAX; i++) {
        fetch_row_text(&rows[i], res->text[i], sizeof res->text[i]);
        fetch_row_time(&rows[i], res->time[i], sizeof res->time[i]);
        res->ev.fetch.rows[i] = res->text[i];
        res->ev.fetch.times[i] = res->time[i];
        res->ev.fetch.n++;
    }
    res->ev.fetch.ok = true;
}

int fetch_parse(const char *format, const char *bytes, size_t len, fetch_row_t *rows, int max)
{
    if (format == NULL || bytes == NULL || rows == NULL || max < 0) {
        return -1;
    }
    if (strcmp(format, "tfl-countdown") == 0) {
        return parse_countdown(bytes, len, rows, max);
    }
    return -1;
}
