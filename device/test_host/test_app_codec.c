/* The app core's codec (S1-9): every line in testdata/protocol/to-device, valid and invalid, and the
 * 4,097-byte line. Through app_handle only: a line the core takes has an effect, and one it rejects
 * has none. */
#include <dirent.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "app.h"
#include "test_registry.h"
#include "test_rig.h"
#include "unity.h"

static app_state_t s;
static app_out_t out;

#define OVERSIZE "time-4097-bytes.ndjson" /* test_app_oversize_line_dropped's */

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

/* A state in which every valid line has an effect: the link up, the host's time 1793470310 at
 * 1,000 ms, and card-board.ndjson held (expiring 60 s later, at 61,000 ms). So a setup is stored, a
 * card renders, a clear removes that card, and a time line at 3,000 ms moves its expiry. */
static void primed(void)
{
    app_init(&s);
    app_boot_t b = {0};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev, 0);
    app_event_t up = {.kind = APP_EV_LINK, .link = APP_LINK_CONNECTED};
    handle(&up, 500);
    fixture_line("protocol/to-device/valid/time.ndjson", 1000);
    fixture_line("protocol/to-device/valid/card-board.ndjson", 2000);
    TEST_ASSERT_EQUAL_UINT64(61000, out.deadline);
}

/* The fixture names in testdata/protocol/to-device/<dir>, sorted; returns how many. */
static int list(const char *dir, char names[][64], int max)
{
    char path[512];
    snprintf(path, sizeof(path), "%s/protocol/to-device/%s", LLMBAR_TESTDATA, dir);
    DIR *d = opendir(path);
    TEST_ASSERT_NOT_NULL_MESSAGE(d, path);
    int n = 0;
    struct dirent *e;
    while ((e = readdir(d)) != NULL) {
        size_t len = strlen(e->d_name);
        if (len > 7 && strcmp(e->d_name + len - 7, ".ndjson") == 0) {
            TEST_ASSERT_TRUE(n < max && len < 64);
            memcpy(names[n++], e->d_name, len + 1); /* fits: len < 64 */
        }
    }
    closedir(d);
    qsort(names, (size_t)n, sizeof(names[0]), (int (*)(const void *, const void *))strcmp);
    return n;
}

/* The row of the render model that shows the card with id, or NULL. */
static const app_row_t *row_of(const char *id)
{
    const app_render_t *r = app_render(&s);
    for (int i = 0; i < r->n_rows; i++) {
        if (strcmp(r->rows[i].id, id) == 0) {
            return &r->rows[i];
        }
    }
    return NULL;
}

/* What the codec reads of phase 2's look reaches the render model (design §Cells and tracks): the
 * values are card-leave-cells.ndjson's, card-strip-cells.ndjson's, card-tube-screen-cells.ndjson's
 * and setup-display.ndjson's, read by hand. */
static void check_look_decoded(void)
{
    primed();
    fixture_line("protocol/to-device/valid/card-leave-cells.ndjson", 3000);
    const app_row_t *row = row_of("board:453");
    TEST_ASSERT_NOT_NULL(row);
    const app_card_t *c = row->card;
    TEST_ASSERT_NOT_NULL(c);
    TEST_ASSERT_EQUAL_STRING("tone 1 of 4", c->note);
    TEST_ASSERT_EQUAL_STRING("", c->title);
    TEST_ASSERT_EQUAL_STRING("", c->screen);
    TEST_ASSERT_FALSE(c->strip);
    TEST_ASSERT_TRUE(c->interrupt); /* class interrupt: it has the whole screen (phase 2's R7.9) */
    TEST_ASSERT_EQUAL(2, c->n_actions);
    TEST_ASSERT_EQUAL_STRING("going", c->actions[0].id);
    TEST_ASSERT_EQUAL(APP_VERB_ACT, c->actions[0].verb);
    TEST_ASSERT_EQUAL_STRING("I'm going", c->actions[0].label);
    TEST_ASSERT_EQUAL_STRING("dismiss", c->actions[1].id);
    TEST_ASSERT_EQUAL(APP_VERB_ACK, c->actions[1].verb);
    TEST_ASSERT_EQUAL_STRING("Dismiss", c->actions[1].label);
    TEST_ASSERT_EQUAL(2, c->n_rows);

    /* GO, huge, warn and blinking; the badge in bus red; the destination. */
    const app_card_row_t *r0 = &c->rows[0];
    TEST_ASSERT_EQUAL(3, r0->n_cells);
    TEST_ASSERT_EQUAL(APP_STYLE_TEXT, r0->cells[0].style);
    TEST_ASSERT_EQUAL_STRING("GO", r0->cells[0].text);
    TEST_ASSERT_EQUAL(APP_CELL_TONE_WARN, r0->cells[0].tone);
    TEST_ASSERT_EQUAL(APP_SIZE_HUGE, r0->cells[0].size);
    TEST_ASSERT_TRUE(r0->cells[0].blink);
    TEST_ASSERT_FALSE(r0->cells[0].dash);
    TEST_ASSERT_EQUAL(APP_STYLE_BADGE, r0->cells[1].style);
    TEST_ASSERT_EQUAL_STRING("453", r0->cells[1].text);
    TEST_ASSERT_TRUE(r0->cells[1].color.on);
    TEST_ASSERT_EQUAL_HEX32(0xDC241F, r0->cells[1].color.rgb);
    TEST_ASSERT_EQUAL(APP_CELL_TONE_NONE, r0->cells[1].tone);
    TEST_ASSERT_EQUAL(APP_SIZE_NONE, r0->cells[1].size);
    TEST_ASSERT_EQUAL_STRING("Marylebone", r0->cells[2].text);
    TEST_ASSERT_FALSE(r0->cells[2].color.on);

    /* The track: walk 4 min dotted to 0.4, due 6 min in bus red to 1; walk at 0, the stop's ring at
     * 0.4, the bus at 1. */
    const app_card_row_t *r1 = &c->rows[1];
    TEST_ASSERT_EQUAL(1, r1->n_cells);
    TEST_ASSERT_EQUAL(APP_STYLE_TRACK, r1->cells[0].style);
    TEST_ASSERT_TRUE(r1->cells[0].has_track);
    const app_track_t *t = &r1->track;
    TEST_ASSERT_EQUAL(2, t->n_segs);
    TEST_ASSERT_EQUAL_FLOAT(0.4f, t->segs[0].to);
    TEST_ASSERT_EQUAL(APP_SEG_DOTS, t->segs[0].kind);
    TEST_ASSERT_EQUAL(0, t->segs[0].w);
    TEST_ASSERT_EQUAL(APP_CELL_TONE_HI, t->segs[0].tone);
    TEST_ASSERT_EQUAL_STRING("walk 4 min", t->segs[0].label);
    TEST_ASSERT_EQUAL_FLOAT(1.0f, t->segs[1].to);
    TEST_ASSERT_EQUAL(APP_SEG_SOLID, t->segs[1].kind);
    TEST_ASSERT_TRUE(t->segs[1].color.on);
    TEST_ASSERT_EQUAL_HEX32(0xDC241F, t->segs[1].color.rgb);
    TEST_ASSERT_EQUAL_STRING("due 6 min", t->segs[1].label);
    TEST_ASSERT_EQUAL(3, t->n_marks);
    TEST_ASSERT_EQUAL_FLOAT(0.0f, t->marks[0].at);
    TEST_ASSERT_EQUAL(APP_MARK_ICON, t->marks[0].kind);
    TEST_ASSERT_EQUAL_STRING("walk", t->marks[0].icon);
    TEST_ASSERT_EQUAL_FLOAT(0.4f, t->marks[1].at);
    TEST_ASSERT_EQUAL(APP_MARK_RING, t->marks[1].kind);
    TEST_ASSERT_EQUAL_STRING("stop rc", t->marks[1].label);
    TEST_ASSERT_EQUAL(APP_MARK_ICON, t->marks[2].kind);
    TEST_ASSERT_EQUAL_STRING("bus", t->marks[2].icon);

    /* The strip's slot; the tube card's title, screen and 3-dot dashed track. The interrupts go first,
     * leave now's and primed()'s card-board.ndjson, so the board's rows and strip show. */
    static const char *const clears[] = {"{\"t\":\"clear\",\"id\":\"board:453\"}", "{\"t\":\"clear\",\"id\":\"arr:LTZ2137\"}"};
    for (size_t i = 0; i < sizeof(clears) / sizeof(clears[0]); i++) {
        app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = clears[i], .len = strlen(clears[i])}};
        handle(&ev, 3000);
    }
    TEST_ASSERT_FALSE(app_render(&s)->interrupt);
    fixture_line("protocol/to-device/valid/card-strip-cells.ndjson", 3000);
    const app_card_t *strip = app_render(&s)->strip.of; /* the strip, not a row (phase 2's D35) */
    TEST_ASSERT_NULL(row_of("session:strip"));
    TEST_ASSERT_FALSE(strip != NULL && strip->interrupt); /* class show */
    TEST_ASSERT_NOT_NULL(strip);
    TEST_ASSERT_EQUAL_STRING("session:strip", strip->id);
    TEST_ASSERT_TRUE(strip->strip);
    TEST_ASSERT_EQUAL(APP_CELL_TONE_ACCENT, strip->rows[1].track.segs[1].tone);
    TEST_ASSERT_EQUAL(APP_STYLE_CLOCK, strip->rows[0].cells[1].style);
    TEST_ASSERT_EQUAL(APP_SIZE_SMALL, strip->rows[0].cells[1].size);
    fixture_line("protocol/to-device/valid/card-tube-screen-cells.ndjson", 3000);
    const app_row_t *tube = row_of("tube:central"); /* on the board: before any setup there's no tube screen */
    TEST_ASSERT_NOT_NULL(tube);
    TEST_ASSERT_EQUAL_STRING("Tube", tube->card->title);
    TEST_ASSERT_EQUAL_STRING("tube", tube->card->screen);
    TEST_ASSERT_EQUAL(3, tube->card->rows[0].track.segs[0].w);
    TEST_ASSERT_EQUAL(APP_SEG_DASH, tube->card->rows[0].track.segs[0].kind);
    TEST_ASSERT_EQUAL(0, tube->card->rows[0].track.n_marks);
    TEST_ASSERT_EQUAL(APP_SIZE_BIG, tube->card->rows[0].cells[1].size);

    /* Setup's display, and its screens by name. */
    fixture_line("protocol/to-device/valid/setup-display.ndjson", 4000);
    const app_render_t *r = app_render(&s);
    TEST_ASSERT_TRUE(r->display.on);
    TEST_ASSERT_EQUAL_STRING("tracker", r->display.theme);
    TEST_ASSERT_EQUAL(80, r->display.bright);
    TEST_ASSERT_EQUAL(8, r->display.dim);
    TEST_ASSERT_EQUAL_STRING("board", r->screen_name);
}

static void test_app_codec_reads_fixtures(void)
{
    static char names[56][64];
    static app_render_t before;
    char rel[160], msg[200];

    /* Valid: each has an effect, but pong. The device ignores a pong (the README): its bytes only keep
     * the SSH link's silence check from firing, so it changes nothing, as an invalid line doesn't. */
    int n = list("valid", names, 56);
    TEST_ASSERT_EQUAL_MESSAGE(22, n, "the README's 22 valid lines");
    for (int i = 0; i < n; i++) {
        snprintf(rel, sizeof(rel), "protocol/to-device/valid/%s", names[i]);
        primed();
        if (strncmp(names[i], "pong", 4) == 0) {
            snprintf(msg, sizeof(msg), "%s changes nothing", names[i]);
            memcpy(&before, app_render(&s), sizeof(before));
            fixture_line(rel, 3000);
            TEST_ASSERT_EQUAL_MESSAGE(0, out.n, msg);
            TEST_ASSERT_EQUAL_UINT64_MESSAGE(61000, out.deadline, msg);
            TEST_ASSERT_EQUAL_MEMORY_MESSAGE(&before, app_render(&s), sizeof(before), msg);
            continue;
        }
        snprintf(msg, sizeof(msg), "%s is taken", names[i]);
        fixture_line(rel, 3000);
        TEST_ASSERT_TRUE_MESSAGE(out.n > 0 || out.deadline != 61000, msg);
    }

    /* Invalid: each has none. No action, the same render model, the same deadline. */
    n = list("invalid", names, 56);
    TEST_ASSERT_EQUAL_MESSAGE(48, n, "the README's 48 invalid lines");
    for (int i = 0; i < n; i++) {
        if (strcmp(names[i], OVERSIZE) == 0) {
            continue;
        }
        snprintf(rel, sizeof(rel), "protocol/to-device/invalid/%s", names[i]);
        snprintf(msg, sizeof(msg), "%s is rejected", names[i]);
        primed();
        memcpy(&before, app_render(&s), sizeof(before));
        fixture_line(rel, 3000);
        TEST_ASSERT_EQUAL_MESSAGE(0, out.n, msg);
        TEST_ASSERT_EQUAL_UINT64_MESSAGE(61000, out.deadline, msg);
        TEST_ASSERT_EQUAL_MEMORY_MESSAGE(&before, app_render(&s), sizeof(before), msg);
    }

    check_look_decoded();
}

static void test_app_oversize_line_dropped(void)
{
    static app_render_t before;
    static char line[APP_LINE_MAX + 1];

    /* 4,097 bytes: a valid time padded with spaces before its }, so only its length rejects it. It
     * would have moved the card's expiry. */
    primed();
    memcpy(&before, app_render(&s), sizeof(before));
    size_t len;
    rig_read_fixture("protocol/to-device/invalid/" OVERSIZE, &len);
    TEST_ASSERT_EQUAL(4097, len);
    fixture_line("protocol/to-device/invalid/" OVERSIZE, 3000);
    TEST_ASSERT_EQUAL(0, out.n);
    TEST_ASSERT_EQUAL_UINT64(61000, out.deadline);
    TEST_ASSERT_EQUAL_MEMORY(&before, app_render(&s), sizeof(before));

    /* The core goes on: the next line is taken. */
    fixture_line("protocol/to-device/valid/time.ndjson", 4000);
    TEST_ASSERT_EQUAL_UINT64(64000, out.deadline);

    /* 4,096 bytes, the limit, is a line: the same time padded to it. */
    const char *head = "{\"t\":\"time\",\"unix\":1793470310";
    memset(line, ' ', APP_LINE_MAX);
    memcpy(line, head, strlen(head));
    line[APP_LINE_MAX - 1] = '}';
    app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = line, .len = 4096}};
    handle(&ev, 5000);
    TEST_ASSERT_EQUAL_UINT64(65000, out.deadline);
}

/* ADR 0021's decision 16: a label's characters are counted as Go's utf8.RuneCountInString counts them, so the codec
 * takes the labels kit/protocol takes. By Go's rules (its utf8 package, after Unicode's table 3-7), a sequence is one
 * character only in its valid ranges, and every byte of an erroneous or short one is a character of its own. Each
 * label is unit n times, then tail: the invalid ones are 13 by those rules, over the 12 allowed, though they'd be 12 or
 * fewer if read as sequences; the valid ones are 12 at the edges of their ranges, up to 48 bytes. The line is
 * card-label-12-chars.ndjson's. (Lane fwfix's review: coverage of utf8_len's ranges, past the fixture's 0x80 bytes.) */
static void test_app_codec_counts_as_go_counts(void)
{
    static const struct {
        const char *unit;
        int n;
        const char *tail;
        bool taken;
    } cases[] = {
        {"\xC0\x80", 6, "A", false},         /* an overlong form of U+0000: C0 begins nothing */
        {"\xE0\x80\x80", 4, "A", false},     /* overlong, 3 bytes: E0 needs A0-BF next */
        {"\xED\xA0\x80", 4, "A", false},     /* the surrogate U+D800: ED needs 80-9F next */
        {"\xF0\x80\x80\x80", 3, "A", false}, /* overlong, 4 bytes: F0 needs 90-BF next */
        {"\xF4\x90\x80\x80", 3, "A", false}, /* over U+10FFFF: F4 needs 80-8F next */
        {"\xF5\x80\x80\x80", 3, "A", false}, /* F5 begins nothing */
        {"\xE2\x82", 6, "A", false},         /* cut short: a 3-byte sequence's first two bytes */
        {"\xE2\x82\xAC", 13, "", false},     /* 13 euro signs, valid: over by count, not bytes */
        {"\xC2\x80", 12, "", true},          /* U+0080 */
        {"\xE0\xA0\x80", 12, "", true},      /* U+0800 */
        {"\xED\x9F\xBF", 12, "", true},      /* U+D7FF */
        {"\xF0\x90\x80\x80", 12, "", true},  /* U+10000, 48 bytes */
        {"\xF4\x8F\xBF\xBF", 12, "", true},  /* U+10FFFF, 48 bytes */
    };
    static const char head[] = "{\"t\":\"card\",\"card\":{\"id\":\"answer\",\"type\":\"answer\",\"class\":\"show\","
                               "\"lines\":[\"To King's Cross St Pancras:\",\"453 in 4 min, then 12 min walk\"],\"tone\":\"\","
                               "\"stale\":false,\"template\":false,\"expires\":1793470610,\"actions\":[{\"id\":\"more\","
                               "\"verb\":\"act\",\"label\":\"";
    static const char foot[] = "\"},{\"id\":\"done\",\"verb\":\"ack\",\"label\":\"OK\"}]}}";
    static app_render_t before;
    char line[512], msg[64];
    for (size_t c = 0; c < sizeof(cases) / sizeof(cases[0]); c++) {
        size_t len = 0;
        len += (size_t)snprintf(line + len, sizeof(line) - len, "%s", head);
        for (int i = 0; i < cases[c].n; i++) {
            len += (size_t)snprintf(line + len, sizeof(line) - len, "%s", cases[c].unit);
        }
        len += (size_t)snprintf(line + len, sizeof(line) - len, "%s%s", cases[c].tail, foot);
        TEST_ASSERT_TRUE(len < sizeof(line));
        snprintf(msg, sizeof(msg), "case %zu: %s", c, cases[c].taken ? "taken" : "refused");
        primed();
        memcpy(&before, app_render(&s), sizeof(before));
        app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = line, .len = len}};
        handle(&ev, 3000);
        if (cases[c].taken) {
            TEST_ASSERT_TRUE_MESSAGE(out.n > 0, msg);
        } else {
            TEST_ASSERT_EQUAL_MESSAGE(0, out.n, msg);
            TEST_ASSERT_EQUAL_MEMORY_MESSAGE(&before, app_render(&s), sizeof(before), msg);
        }
    }
}

TEST_AREA(app_codec)
{
    RUN_TEST(test_app_codec_reads_fixtures);
    RUN_TEST(test_app_oversize_line_dropped);
    RUN_TEST(test_app_codec_counts_as_go_counts);
}
