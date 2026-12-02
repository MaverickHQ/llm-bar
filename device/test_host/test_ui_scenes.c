/* The look on the host (seam S2-1): a scene (testdata/screens/<name>.ndjson, their README) goes through
 * the firmware's codec and app core (app_handle), then the layout and the dot painter (device/main/ui/core),
 * and comes out as dot text and touch targets, against the goldens in device/test_host/goldens/<theme>/.
 *
 * The dot text (design §The dot text) is one legend line, then 43 lines of 160 characters, then a line for
 * each touch target:
 *   legend: a=#ffb21e b=#e33a36 ...   each lit colour's letter: a-z then A-Z, given in the order the
 *                                     colours first appear, row by row from the top, left to right
 *   ..aaaa.bbb...                     a row of dots: '.' unlit, else its colour's letter
 *   target: action 0 92,29 22x14      kind (row, action or title), index, x,y and w x h in dots
 *
 * A golden is evidence only once a person has compared it with the approved mockup's sheet. With
 * LLMBAR_WRITE_GOLDENS=1 the harness writes a golden that's missing, or redraws one that differs, for review
 * (git's diff shows each), in place of failing: `make host-test LLMBAR_WRITE_GOLDENS=1`. Without it, when one
 * differs, what the harness drew is left in device/test_host/build/ui-got/<theme>/<name>.txt.
 */
#include <errno.h>
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>

#include "app.h"
#include "cJSON.h"
#include "dotfont.h"
#include "fetch.h"
#include "layout.h"
#include "paint_dot.h"
#include "test_registry.h"
#include "test_rig.h"
#include "theme.h"
#include "unity.h"

#define GOLDENS LLMBAR_TESTDATA "/../device/test_host/goldens"
#define GOT LLMBAR_TESTDATA "/../device/test_host/build/ui-got"
#define SCENE_LINE_MAX (APP_LINE_MAX + 2)
#define DOT_TEXT_MAX (64 + 8 * 52 + UI_GH * (UI_GW + 1) + UI_TARGETS_MAX * 48)

/* The device's public key in a scene that restarts unpaired: made up, of the right form. */
static const char PUBKEY[] = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFakeKeyForTheHostHarnessOnlyNotARealKey00";

/* ---- playing a scene ---- */

static struct {
    app_state_t core;
    app_out_t out;
    app_ms_t now;
    app_ms_t deadline;
    bool clock_known; /* the host's time, from the latest time line: unix_s at the core's at_ms */
    int64_t unix_s;
    app_ms_t at_ms;
    char setup[APP_LINE_MAX]; /* what the core stored, for a restart */
    size_t setup_len;
    ui_layout_t layout;
    ui_dots_t dots;
    char line[SCENE_LINE_MAX];
} S;

static void handle(const app_event_t *ev)
{
    app_handle(&S.core, ev, S.now, &S.out);
    for (size_t i = 0; i < S.out.n; i++) {
        const app_action_t *a = &S.out.a[i];
        if (a->kind == APP_ACT_STORE && strcmp(a->key, APP_KEY_SETUP) == 0 && a->len <= sizeof(S.setup)) {
            memcpy(S.setup, a->data, a->len);
            S.setup_len = a->len;
        }
    }
    S.deadline = S.out.deadline;
}

/* Moves the core's clock to `to`, running every deadline due on the way. */
static void advance(app_ms_t to)
{
    for (int guard = 0; S.deadline != APP_NEVER && S.deadline <= to && guard < 100000; guard++) {
        if (S.deadline > S.now) {
            S.now = S.deadline;
        }
        app_ms_t was = S.deadline;
        app_event_t ev = {.kind = APP_EV_DEADLINE};
        handle(&ev);
        if (S.deadline == was && was <= S.now) {
            break; /* the core asked again for a time it's had: nothing more is due */
        }
    }
    if (to > S.now) {
        S.now = to;
    }
}

static ui_now_t now_of(void)
{
    ui_now_t n = {.clock_known = S.clock_known};
    if (S.clock_known) {
        n.unix_s = S.unix_s + (int64_t)((S.now - S.at_ms) / 1000);
    }
    return n;
}

/* Lays the screen out as it is now. */
static void lay_out(void)
{
    ui_now_t n = now_of();
    ui_layout(app_render(&S.core), &n, &S.layout);
}

static void boot(const char *setup, size_t setup_len, bool unpaired)
{
    app_init(&S.core);
    app_boot_t b = {.setup = setup, .setup_len = setup_len, .fw = "0.1.0", .unpaired = unpaired, .pubkey = PUBKEY};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    S.deadline = APP_NEVER;
    handle(&ev);
    if (!unpaired) {
        app_event_t up = {.kind = APP_EV_LINK, .link = APP_LINK_CONNECTED};
        handle(&up);
    }
}

/* A touch sample on dot (x, y), with what the layout of the screen shown has there (design §The core's
 * touch event): the panel's pixel is the dot's middle. */
static void touch(bool pressed, int x, int y)
{
    static const uint8_t HITS[] = {[UI_TARGET_ROW] = APP_HIT_ROW, [UI_TARGET_ACTION] = APP_HIT_ACTION,
                                   [UI_TARGET_TITLE] = APP_HIT_TITLE};
    lay_out();
    const ui_target_t *t = ui_target_at(&S.layout, x, y);
    app_hit_t hit = {.kind = t != NULL ? HITS[t->kind] : APP_HIT_NONE, .index = t != NULL ? t->index : 0};
    app_event_t ev = {.kind = APP_EV_TOUCH,
                      .touch = {.pressed = pressed,
                                .x = (int16_t)(x * UI_DOT_PX + UI_DOT_PX / 2),
                                .y = (int16_t)(y * UI_DOT_PX + UI_DOT_PX / 2),
                                .hit = hit}};
    handle(&ev);
}

static void button(app_btn_t btn, bool down)
{
    app_event_t ev = {.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = down, .t = S.now}};
    handle(&ev);
}

static int field_int(const cJSON *o, const char *name)
{
    const cJSON *v = cJSON_GetObjectItemCaseSensitive(o, name);
    TEST_ASSERT_TRUE_MESSAGE(cJSON_IsNumber(v), name);
    return v->valueint;
}

/* Plays one scene event (testdata/screens/README.md §Format). */
static void scene_event(const cJSON *o, const char *where)
{
    const cJSON *event = cJSON_GetObjectItemCaseSensitive(o, "event");
    TEST_ASSERT_TRUE_MESSAGE(cJSON_IsString(event), where);
    const char *e = event->valuestring;
    if (strcmp(e, "wait") == 0) {
        advance(S.now + (app_ms_t)field_int(o, "ms"));
    } else if (strcmp(e, "tap") == 0) {
        int x = field_int(o, "x"), y = field_int(o, "y");
        touch(true, x, y);
        advance(S.now + 100);
        touch(false, x, y);
    } else if (strcmp(e, "press") == 0) {
        const cJSON *b = cJSON_GetObjectItemCaseSensitive(o, "button");
        TEST_ASSERT_TRUE_MESSAGE(cJSON_IsString(b), where);
        app_btn_t btn = strcmp(b->valuestring, "BOOT") == 0 ? APP_BTN_BOOT : APP_BTN_PWR;
        button(btn, true);
        advance(S.now + 100);
        button(btn, false);
    } else if (strcmp(e, "link") == 0) {
        app_event_t ev = {.kind = APP_EV_LINK, .link = APP_LINK_DOWN};
        handle(&ev);
    } else if (strcmp(e, "fetch") == 0) {
        const cJSON *rows = cJSON_GetObjectItemCaseSensitive(o, "rows");
        app_event_t ev = {.kind = APP_EV_FETCH, .fetch = {.ok = true}};
        const cJSON *r;
        cJSON_ArrayForEach(r, rows)
        {
            if (cJSON_IsString(r) && ev.fetch.n < APP_OFFLINE_MAX) {
                ev.fetch.rows[ev.fetch.n++] = r->valuestring;
            }
        }
        handle(&ev);
    } else if (strcmp(e, "unpaired") == 0) {
        static char stored[APP_LINE_MAX];
        size_t len = S.setup_len;
        memcpy(stored, S.setup, len);
        boot(len > 0 ? stored : NULL, len, true);
    } else {
        TEST_FAIL_MESSAGE(where);
    }
}

/* Plays testdata/screens/<name>.ndjson from a fresh boot: paired, nothing stored, the link up. With a theme, the
 * scene's setup names it in place of platform. */
static void play_in(const char *name, const char *theme)
{
    char path[512];
    snprintf(path, sizeof(path), "%s/screens/%s.ndjson", LLMBAR_TESTDATA, name);
    FILE *f = fopen(path, "rb");
    TEST_ASSERT_NOT_NULL_MESSAGE(f, path);
    memset(&S.out, 0, sizeof(S.out));
    S.now = 0;
    S.clock_known = false;
    S.setup_len = 0;
    boot(NULL, 0, false);
    int n = 0;
    while (fgets(S.line, sizeof(S.line), f) != NULL) {
        n++;
        size_t len = strlen(S.line);
        while (len > 0 && (S.line[len - 1] == '\n' || S.line[len - 1] == '\r')) {
            S.line[--len] = '\0';
        }
        if (len == 0) {
            continue;
        }
        static const char platform[] = "\"theme\":\"platform\"";
        char *at = theme != NULL ? strstr(S.line, platform) : NULL;
        if (at != NULL) { /* the scene in another theme: its setup names that one */
            static char rest[SCENE_LINE_MAX];
            snprintf(rest, sizeof(rest), "%s", at + sizeof(platform) - 1);
            snprintf(at, sizeof(S.line) - (size_t)(at - S.line), "\"theme\":\"%s\"%s", theme, rest);
            len = strlen(S.line);
        }
        char where[600];
        snprintf(where, sizeof(where), "%s:%d", path, n);
        cJSON *o = cJSON_ParseWithLength(S.line, len);
        TEST_ASSERT_NOT_NULL_MESSAGE(o, where);
        const cJSON *t = cJSON_GetObjectItemCaseSensitive(o, "t");
        TEST_ASSERT_TRUE_MESSAGE(cJSON_IsString(t), where);
        if (strcmp(t->valuestring, "scene") == 0) {
            scene_event(o, where);
        } else {
            if (strcmp(t->valuestring, "time") == 0) {
                const cJSON *u = cJSON_GetObjectItemCaseSensitive(o, "unix");
                S.clock_known = cJSON_IsNumber(u);
                S.unix_s = (int64_t)u->valuedouble;
                S.at_ms = S.now;
            }
            app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = S.line, .len = len}};
            handle(&ev);
        }
        cJSON_Delete(o);
    }
    fclose(f);
}

/* Plays the scene as it is, in its setup's theme. */
static void play(const char *name)
{
    play_in(name, NULL);
}

/* Feeds one more protocol line from the host, after a scene: one that changes the screen, so the core redraws. */
static void feed(const char *line)
{
    app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = line, .len = strlen(line)}};
    handle(&ev);
    bool rendered = false;
    for (size_t i = 0; i < S.out.n; i++) {
        rendered |= S.out.a[i].kind == APP_ACT_RENDER;
    }
    TEST_ASSERT_TRUE_MESSAGE(rendered, "the core took the line and redrew");
}

/* Lays the screen out as it is now, and paints it in theme into S.dots. */
static void paint(const char *theme)
{
    lay_out();
    ui_paint_dots(&S.layout, ui_theme(theme), &S.dots);
}

/* ---- the dot text ---- */

static const char LETTERS[] = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ";
static const char *const TARGET_KINDS[] = {[UI_TARGET_ROW] = "row", [UI_TARGET_ACTION] = "action", [UI_TARGET_TITLE] = "title"};

/* Paints the screen as it is now in theme, and prints it as dot text into out. */
static void dot_text(const char *theme, char *out, size_t size)
{
    paint(theme);
    uint32_t colours[sizeof(LETTERS) - 1];
    int n_colours = 0;
    char grid[UI_GH][UI_GW + 1];
    for (int y = 0; y < UI_GH; y++) {
        for (int x = 0; x < UI_GW; x++) {
            uint32_t d = S.dots.dot[y][x];
            char ch = '.';
            if (d & UI_LIT) {
                int k = 0;
                while (k < n_colours && colours[k] != (d & 0xffffffu)) {
                    k++;
                }
                if (k == n_colours) {
                    TEST_ASSERT_LESS_THAN_MESSAGE((int)sizeof(LETTERS) - 1, n_colours, "more colours than letters");
                    colours[n_colours++] = d & 0xffffffu;
                }
                ch = LETTERS[k];
            }
            grid[y][x] = ch;
        }
        grid[y][UI_GW] = '\0';
    }
    size_t at = (size_t)snprintf(out, size, "legend:");
    for (int k = 0; k < n_colours; k++) {
        at += (size_t)snprintf(out + at, size - at, " %c=#%06x", LETTERS[k], (unsigned)colours[k]);
    }
    at += (size_t)snprintf(out + at, size - at, "\n");
    for (int y = 0; y < UI_GH; y++) {
        at += (size_t)snprintf(out + at, size - at, "%s\n", grid[y]);
    }
    for (int i = 0; i < S.layout.n_targets; i++) {
        const ui_target_t *t = &S.layout.targets[i];
        at += (size_t)snprintf(out + at, size - at, "target: %s %d %d,%d %dx%d\n", TARGET_KINDS[t->kind], t->index, t->x,
                               t->y, t->w, t->h);
    }
    TEST_ASSERT_LESS_THAN_MESSAGE(size, at, "the dot text is longer than its buffer");
}

/* ---- goldens ---- */

/* Makes every directory up to path's last '/'. */
static void make_dirs(const char *path)
{
    char dir[512];
    snprintf(dir, sizeof(dir), "%s", path);
    for (char *p = dir + 1; *p != '\0'; p++) {
        if (*p == '/') {
            *p = '\0';
            if (mkdir(dir, 0755) != 0 && errno != EEXIST) {
                TEST_FAIL_MESSAGE(dir);
            }
            *p = '/';
        }
    }
}

static void write_file(const char *path, const char *text)
{
    make_dirs(path);
    FILE *f = fopen(path, "wb");
    TEST_ASSERT_NOT_NULL_MESSAGE(f, path);
    fputs(text, f);
    fclose(f);
}

/* The file at path, NUL-terminated, in buf; false if there's none. */
static bool read_file(const char *path, char *buf, size_t size)
{
    FILE *f = fopen(path, "rb");
    if (f == NULL) {
        return false;
    }
    size_t n = fread(buf, 1, size - 1, f);
    TEST_ASSERT_TRUE_MESSAGE(feof(f), path);
    fclose(f);
    buf[n] = '\0';
    return true;
}

/* The scene's dot text in theme equals its golden: device/test_host/goldens/<theme>/<name>.txt. */
static void scene_matches_golden(const char *name, const char *theme)
{
    static char got[DOT_TEXT_MAX], want[DOT_TEXT_MAX];
    char golden[512], got_path[512], msg[1200];
    play(name);
    dot_text(theme, got, sizeof(got));
    snprintf(golden, sizeof(golden), "%s/%s/%s.txt", GOLDENS, theme, name);
    const char *w = getenv("LLMBAR_WRITE_GOLDENS");
    bool write = w != NULL && strcmp(w, "1") == 0;
    bool found = read_file(golden, want, sizeof(want));
    if (found && strcmp(got, want) == 0) {
        return;
    }
    if (write) {
        write_file(golden, got);
        printf("%s %s: it's evidence only once a person has compared it with the mockup\n", found ? "redrew" : "wrote",
               golden);
        return;
    }
    if (!found) {
        snprintf(msg, sizeof(msg), "no golden %s (LLMBAR_WRITE_GOLDENS=1 writes it, for review)", golden);
        TEST_FAIL_MESSAGE(msg);
    }
    snprintf(got_path, sizeof(got_path), "%s/%s/%s.txt", GOT, theme, name);
    write_file(got_path, got);
    int line = 1;
    for (size_t i = 0; got[i] == want[i]; i++) {
        line += got[i] == '\n';
    }
    snprintf(msg, sizeof(msg), "%s differs from its golden at line %d: what was drawn is in %s", golden, line, got_path);
    TEST_FAIL_MESSAGE(msg);
}

/* ---- reading the dots ---- */

#define LIT(rgb) (UI_LIT | (rgb))

/* Whether dot (x, y) is lit in rgb. */
static bool lit_in(int x, int y, uint32_t rgb)
{
    return S.dots.dot[y][x] == LIT(rgb);
}

/* The rightmost (or, with leftmost, the leftmost) dot in rows y0..y1 lit in rgb, or any colour for
 * rgb == ANY; -1 for none. */
#define ANY 0xffffffffu
static int extreme_x(int y0, int y1, uint32_t rgb, bool leftmost)
{
    int found = -1;
    for (int y = y0; y <= y1; y++) {
        for (int x = 0; x < UI_GW; x++) {
            uint32_t d = S.dots.dot[y][x];
            if ((d & UI_LIT) && (rgb == ANY || d == LIT(rgb)) && (found < 0 || (leftmost ? x < found : x > found))) {
                found = x;
            }
        }
    }
    return found;
}

/* The row target for the render model's row `row`, or NULL. */
static const ui_target_t *row_target(int row)
{
    for (int i = 0; i < S.layout.n_targets; i++) {
        if (S.layout.targets[i].kind == UI_TARGET_ROW && S.layout.targets[i].index == row) {
            return &S.layout.targets[i];
        }
    }
    return NULL;
}

/* Whether the render model's row `row` is a card whose first row has a time cell. */
static bool has_time(int row)
{
    const app_render_t *r = app_render(&S.core);
    const app_card_t *c = r->rows[row].card;
    for (int i = 0; c != NULL && c->n_rows > 0 && i < c->rows[0].n_cells; i++) {
        if (c->rows[0].cells[i].style == APP_STYLE_TIME) {
            return true;
        }
    }
    return false;
}

/* ---- tests ---- */

static void test_ui_scene_board_platform(void)
{
    scene_matches_golden("board", "platform");
}

/* Every scene in testdata/screens: one for each screen of R7.8, then the fix group's (their README's tables). */
static const char *const SCENES[] = {"off",     "start", "board",   "board-selected", "leave",   "follow",
                                     "tube",    "notice", "brief",  "answer",         "warn",    "confirm",
                                     "offline", "credits", "pairing", "stale",         "answer-long",
                                     "notice-long", "notice-caps", "brief-long",     "board-follow", "brief-weather",
                                     "tube-three", "follow-near", "action-bar-long", "body-third-row", "cards-many"};
#define N_SCENES (sizeof(SCENES) / sizeof(SCENES[0]))

/* Task 3.5 (R7.8, R9, R11): every scene in Platform matches its golden, reviewed against the mockup's Platform
 * sheet (mockup/shots/sheet-platform.png). */
static void test_ui_scenes_platform(void)
{
    for (size_t i = 0; i < N_SCENES; i++) {
        scene_matches_golden(SCENES[i], "platform");
    }
}

/* Task 3.6 (R6.2, R8.7, D29): design D29's worked examples, lifted for the dot themes: Northern's black, a dark
 * grey, becomes #e6e6e6; a dark magenta, #9B0056 (L 0.30), is raised to L 0.55, #ff1a99; a mid grey, #A0A5A9
 * (L 0.65), is kept. Tracker paints a host's colour lifted, and Map as it came. */
static void test_ui_colour_lift(void)
{
    TEST_ASSERT_EQUAL_HEX32(0xe6e6e6, ui_lift(0x000000));
    TEST_ASSERT_EQUAL_HEX32(0xff1a99, ui_lift(0x9B0056));
    TEST_ASSERT_EQUAL_HEX32(0xa0a5a9, ui_lift(0xA0A5A9));
    ui_ink_t magenta = {.role = UI_INK_RGB, .rgb = 0x9B0056};
    TEST_ASSERT_EQUAL_HEX32(0xff1a99, ui_ink_rgb(ui_theme("tracker"), magenta));
    TEST_ASSERT_EQUAL_HEX32(0x9B0056, ui_ink_rgb(ui_theme("map"), magenta));
}

/* Task 3.7 (R6.1-R6.3, R7.5, D23): every scene's touch targets are the same in platform, tracker and map. Each
 * scene is played with its setup's theme as each, so the render model the layout gets names that theme. */
static void test_ui_targets_same_in_every_theme(void)
{
    static const char *const themes[] = {"platform", "tracker", "map"};
    static ui_target_t first[UI_TARGETS_MAX];
    for (size_t s = 0; s < N_SCENES; s++) {
        int n_first = 0;
        for (size_t t = 0; t < sizeof(themes) / sizeof(themes[0]); t++) {
            play_in(SCENES[s], themes[t]);
            TEST_ASSERT_EQUAL_INT_MESSAGE(t, app_render(&S.core)->theme, "the scene is played in the theme");
            lay_out();
            char msg[96];
            snprintf(msg, sizeof(msg), "%s in %s: the same targets as in platform", SCENES[s], themes[t]);
            if (t == 0) {
                n_first = S.layout.n_targets;
                memcpy(first, S.layout.targets, sizeof(first));
                continue;
            }
            TEST_ASSERT_EQUAL_INT_MESSAGE(n_first, S.layout.n_targets, msg);
            if (n_first > 0) { /* the off screen, dimmed, has none: the first touch only brightens */
                TEST_ASSERT_EQUAL_MEMORY_MESSAGE(first, S.layout.targets, (size_t)n_first * sizeof(first[0]), msg);
            }
        }
    }
}

/* Task 3.6 (R6.1): every scene in Tracker matches its golden, reviewed against the mockup's Tracker sheet
 * (mockup/shots/sheet-tracker.png). */
static void test_ui_scenes_tracker(void)
{
    for (size_t i = 0; i < N_SCENES; i++) {
        scene_matches_golden(SCENES[i], "tracker");
    }
}

/* Task 3.2: in every scene that shows the board, each row's time cell ends at dot 159 (design §The layout,
 * in dots). The time is the row's rightmost cell, so the rightmost lit dot in its row is the time's last.
 * The rows with a time, from the scenes: the 453's and the 88's on the board (the tube row has none); on the
 * follow board, the follow card alone, whose track row gives it all three rows' room (R7.1). */
#define ROW_SLOT 10 /* a board row's slot: the rows' caps' tops are 10 dots apart (design §The layout, in dots) */
static void test_ui_time_right_aligned(void)
{
    static const struct {
        const char *name;
        int timed; /* the rows drawn with a time cell */
    } scenes[] = {{"board", 2}, {"board-selected", 2}, {"stale", 2}, {"follow", 1}};
    for (size_t s = 0; s < sizeof(scenes) / sizeof(scenes[0]); s++) {
        play(scenes[s].name);
        paint("platform");
        int checked = 0;
        for (int row = 0; row < app_render(&S.core)->n_rows; row++) {
            const ui_target_t *t = row_target(row);
            if (t == NULL || !has_time(row)) {
                continue;
            }
            char msg[96];
            snprintf(msg, sizeof(msg), "%s, row %d: its time ends at dot 159", scenes[s].name, row);
            /* Only the row's first slot: a card with a track has three slots, and its track's labels reach dot 159 too. */
            TEST_ASSERT_EQUAL_INT_MESSAGE(159, extreme_x(t->y, t->y + ROW_SLOT - 1, ANY, false), msg);
            checked++;
        }
        TEST_ASSERT_EQUAL_INT_MESSAGE(scenes[s].timed, checked, scenes[s].name);
    }
}

/* Tracker's fg, hi and live (the mockup's palette): a destination's, the walk icon's and a live time's tones,
 * each its own colour there (in Platform, fg and live are the same amber). */
#define TRACKER_FG 0xf2f2f2u
#define TRACKER_HI 0xffd24au

/* Task 3.2 (R7.6): a 40-character destination is cut at a whole glyph and ends in the ellipsis glyph, and
 * no dot of its tone is lit right of the walk icon's first column. */
static void test_ui_text_cut_with_ellipsis(void)
{
    play("board");
    /* the board's 453, with a destination of 40 characters, the most a cell holds (R8.6) */
    feed("{\"t\":\"card\",\"card\":{\"id\":\"board:453\",\"type\":\"board\",\"class\":\"show\",\"lines\":[\"453\"],"
         "\"tone\":\"\",\"stale\":false,\"template\":false,\"expires\":1793609100,\"actions\":[],\"rows\":[{\"cells\":[{\"style\":\"badge\",\"text\":\"453\",\"color\":"
         "\"#DC241F\"},{\"style\":\"text\",\"text\":\"Marylebone Station via Baker Street Stop\"},{\"style\":\"icon\","
         "\"text\":\"3\",\"icon\":\"walk\",\"tone\":\"hi\"},{\"style\":\"time\",\"text\":\"8 min\",\"tone\":\"live\"}]}]}}");
    paint("tracker");
    const ui_target_t *t = row_target(0); /* the 453's: the strip slot's card is the strip, not a row (D35) */
    TEST_ASSERT_NOT_NULL(t);
    int top = t->y, bottom = t->y + t->h - 1, cap = t->y + 1;
    int walk = extreme_x(top, bottom, TRACKER_HI, true);
    int end = extreme_x(top, bottom, TRACKER_FG, false);
    TEST_ASSERT_GREATER_THAN_INT_MESSAGE(30, walk, "the walk icon is drawn");
    TEST_ASSERT_LESS_THAN_INT_MESSAGE(walk, end, "no dot of the destination's tone right of the walk icon's first column");
    /* The ellipsis (big.txt's U+2026): 5 wide, lit only in its last row, at its 1st, 3rd and 5th dots. */
    for (int i = 0; i < 5; i++) {
        for (int y = cap; y < cap + 7; y++) {
            bool want = y == cap + 6 && i % 2 == 0;
            char msg[64];
            snprintf(msg, sizeof(msg), "the ellipsis's dot %d in its row %d", i, y - cap);
            TEST_ASSERT_EQUAL_MESSAGE(want, lit_in(end - 4 + i, y, TRACKER_FG), msg);
        }
    }
}

/* Bus red, #DC241F, lifted by D29's rule, worked by hand: H 1.6°, S 0.753, L 0.492 raised to 0.55, gives
 * (0.889, 0.229, 0.211), or #e33a36. */
#define BUS_RED_LIFTED 0xe33a36u
/* The lit dots of "453" in the big font, counted by hand in big.txt: 14 + 17 + 14. */
#define DOTS_453 45

/* Task 3.2 (R9.1, D29): in Platform, a badge's text is unlit dots inside a lit block; in Tracker, its text is
 * lit in the badge's colour, with no block. The board's first badge is the 453's, 25 x 9 at (2, 0). */
static void test_ui_badge_text_cut_out(void)
{
    play("board");
    paint("platform");
    int lit = 0, dark = 0;
    for (int y = 0; y < 9; y++) {
        for (int x = 2; x < 27; x++) {
            bool corner = (x == 2 || x == 26) && (y == 0 || y == 8);
            uint32_t d = S.dots.dot[y][x];
            if (corner) {
                TEST_ASSERT_EQUAL_HEX32_MESSAGE(0, d, "a badge's corners are dark");
            } else if (d == 0) {
                dark++;
            } else {
                TEST_ASSERT_EQUAL_HEX32_MESSAGE(LIT(BUS_RED_LIFTED), d, "the block is the badge's colour, lifted");
                lit++;
            }
        }
    }
    TEST_ASSERT_EQUAL_INT_MESSAGE(DOTS_453, dark, "Platform: the text is cut out of the block");
    TEST_ASSERT_EQUAL_INT(25 * 9 - 4 - DOTS_453, lit);

    paint("tracker");
    lit = 0;
    for (int y = 0; y < 9; y++) {
        for (int x = 0; x < 30; x++) {
            uint32_t d = S.dots.dot[y][x];
            if (d != 0) {
                TEST_ASSERT_EQUAL_HEX32_MESSAGE(LIT(BUS_RED_LIFTED), d, "Tracker: the text is in the badge's colour");
                lit++;
            }
        }
    }
    TEST_ASSERT_EQUAL_INT_MESSAGE(DOTS_453, lit, "Tracker: the text alone, with no block");
}

/* Task 3.3 (R7.5, D25): in every scene, every action's target is at least 14 x 14 dots (56 px, the kit's
 * rule), and every target is an action, or a row or the title, which only browse. */
static void test_ui_actions_at_least_56px(void)
{
    for (size_t s = 0; s < sizeof(SCENES) / sizeof(SCENES[0]); s++) {
        play(SCENES[s]);
        lay_out();
        for (int i = 0; i < S.layout.n_targets; i++) {
            const ui_target_t *t = &S.layout.targets[i];
            char msg[96];
            snprintf(msg, sizeof(msg), "%s, target %d: a row, an action or the title", SCENES[s], i);
            TEST_ASSERT_TRUE_MESSAGE(t->kind == UI_TARGET_ROW || t->kind == UI_TARGET_ACTION || t->kind == UI_TARGET_TITLE, msg);
            if (t->kind == UI_TARGET_ACTION) {
                snprintf(msg, sizeof(msg), "%s, action %d: at least 14 x 14 dots", SCENES[s], t->index);
                TEST_ASSERT_TRUE_MESSAGE(t->w >= 14 && t->h >= 14, msg);
            }
        }
    }
}

/* The pre-board review's B3 (12.1): an action bar with four 12-character labels doesn't fit in the big font or
 * the small, so it shares the 158 dots as the session strip's buttons do: each target is inside the 160 dots,
 * at least 14 x 14 (the kit's 56 px), and none overlaps the next. */
static void test_ui_action_bar_fits(void)
{
    play("notice");
    feed("{\"t\":\"card\",\"card\":{\"id\":\"dis:central:a1b2c3\",\"type\":\"notice\",\"class\":\"show\",\"lines\":[\"x\"],"
         "\"tone\":\"\",\"stale\":false,\"template\":false,\"expires\":1793609100,\"actions\":["
         "{\"id\":\"a\",\"verb\":\"act\",\"label\":\"Wwwwwwwwwwww\"},{\"id\":\"b\",\"verb\":\"act\",\"label\":\"Wwwwwwwwwwww\"},"
         "{\"id\":\"c\",\"verb\":\"act\",\"label\":\"Wwwwwwwwwwww\"},{\"id\":\"d\",\"verb\":\"ack\",\"label\":\"Wwwwwwwwwwww\"}],"
         "\"title\":\"Many\",\"rows\":[{\"cells\":[{\"style\":\"text\",\"text\":\"x\"}]}]}}");
    lay_out();
    int n = 0, right = 0;
    for (int i = 0; i < S.layout.n_targets; i++) {
        const ui_target_t *t = &S.layout.targets[i];
        if (t->kind != UI_TARGET_ACTION) {
            continue;
        }
        n++;
        char msg[64];
        snprintf(msg, sizeof(msg), "action %d: %d,%d %dx%d", t->index, t->x, t->y, t->w, t->h);
        TEST_ASSERT_TRUE_MESSAGE(t->x >= 0 && t->x + t->w <= UI_GW, msg);
        TEST_ASSERT_TRUE_MESSAGE(t->w >= 14 && t->h >= 14, msg);
        TEST_ASSERT_TRUE_MESSAGE(t->x >= right, msg); /* the targets come left to right, apart */
        right = t->x + t->w;
    }
    TEST_ASSERT_EQUAL_INT_MESSAGE(4, n, "the four actions are all there");
}

/* Platform's dim and accent, the strip's track's two tones (the mockup's palette), and the ring's white. */
#define PLATFORM_DIM 0xa06a12u
#define PLATFORM_ACCENT 0xffb21eu
#define WHITE 0xffffffu

/* Task 3.3 (R9.4, design §The layout, in dots): in the board scene, the strip's track runs from dot 3 to dot
 * 86, its line at y = 39-40, with a tick at each quarter-hour and the ring at now. Worked by hand from the
 * scene: the session runs 07:15-08:45, 90 min, so a quarter-hour at minute m is at 3 + 83 x m / 90:
 * m = 15, 30, 45, 60 and 75 give 16.8, 30.7, 44.5, 58.3 and 72.2, rounded 17, 31, 45, 58 and 72. Now is 07:42,
 * so the ring is at 3 + 83 x 27 / 90 = 27.9, or 28. */
static void test_ui_strip_track(void)
{
    play("board");
    paint("platform");
    const int ring = 28, line = 39;
    for (int x = 0; x < UI_GW; x++) {
        bool in_ring = x >= ring - 2 && x <= ring + 2;
        if (in_ring) {
            continue;
        }
        char msg[48];
        snprintf(msg, sizeof(msg), "the line at dot %d", x);
        uint32_t want = x < 3 || x > 86 ? 0 : LIT(x < ring ? PLATFORM_DIM : PLATFORM_ACCENT);
        if (x < 92) { /* the strip's buttons start at 92 */
            TEST_ASSERT_EQUAL_HEX32_MESSAGE(want, S.dots.dot[line][x], msg);
            TEST_ASSERT_EQUAL_HEX32_MESSAGE(want, S.dots.dot[line + 1][x], msg);
        }
    }
    /* Above the line, two rows of ticks; the ends run from 2 above it to 2 below it. */
    static const int ticks[] = {17, 31, 45, 58, 72};
    for (int x = 3; x <= 86; x++) {
        bool tick = false, end = x == 3 || x == 86, ring_top = x >= ring - 1 && x <= ring + 1;
        for (size_t i = 0; i < sizeof(ticks) / sizeof(ticks[0]); i++) {
            tick |= ticks[i] == x;
        }
        char msg[48];
        snprintf(msg, sizeof(msg), "a tick or not at dot %d", x);
        TEST_ASSERT_EQUAL_MESSAGE(tick || end || ring_top, S.dots.dot[line - 2][x] != 0, msg);
        if (tick || end) {
            TEST_ASSERT_TRUE_MESSAGE(S.dots.dot[line - 1][x] != 0, msg);
        }
        if (end) {
            snprintf(msg, sizeof(msg), "the end at dot %d", x);
            for (int y = line - 2; y <= line + 3; y++) {
                TEST_ASSERT_TRUE_MESSAGE(S.dots.dot[y][x] != 0, msg);
            }
        }
    }
    /* The ring: 5 x 5 about (28, 39), white, dark in the middle and at its corners. */
    for (int j = -2; j <= 2; j++) {
        for (int i = -2; i <= 2; i++) {
            bool edge = (abs(i) == 2) != (abs(j) == 2);
            char msg[48];
            snprintf(msg, sizeof(msg), "the ring at (%d, %d)", ring + i, line + j);
            TEST_ASSERT_EQUAL_HEX32_MESSAGE(edge ? LIT(WHITE) : 0, S.dots.dot[line + j][ring + i], msg);
        }
    }
}

/* The strip's action targets, left to right, into idx (each target's index in the render model's strip
 * buttons); returns how many. Each is checked to be on the strip and at least 14 x 14 dots. */
static int strip_actions(int idx[UI_TARGETS_MAX])
{
    int n = 0;
    for (int i = 0; i < S.layout.n_targets; i++) {
        const ui_target_t *t = &S.layout.targets[i];
        if (t->kind == UI_TARGET_ACTION) {
            TEST_ASSERT_TRUE_MESSAGE(t->y >= 29 && t->w >= 14 && t->h >= 14, "a strip button, at least 14 x 14 dots");
            idx[n++] = t->index;
        }
    }
    return n;
}

/* Task 3.3 (R7.3): the board-selected scene, a tap on the 453's row: the strip shows the row's card's labelled
 * action, I'm going, and the close button, ×, each a target of at least 14 x 14 dots, in place of the
 * session strip's three (+15, Mute, End). After 8 s the session strip's three are back. */
static void test_ui_row_tap_strip(void)
{
    play("board-selected");
    lay_out();
    int idx[UI_TARGETS_MAX];
    TEST_ASSERT_EQUAL_INT_MESSAGE(2, strip_actions(idx), "the strip shows I'm going and x");
    const app_strip_t *strip = &app_render(&S.core)->strip;
    TEST_ASSERT_LESS_THAN_INT(strip->n_buttons, idx[0]);
    TEST_ASSERT_LESS_THAN_INT(strip->n_buttons, idx[1]);
    TEST_ASSERT_EQUAL_STRING("I'm going", strip->buttons[idx[0]].label);
    TEST_ASSERT_EQUAL_STRING("\xC3\x97", strip->buttons[idx[1]].label); /* × */
    TEST_ASSERT_TRUE(strip->buttons[idx[1]].close);

    advance(S.now + 8000);
    lay_out();
    TEST_ASSERT_EQUAL_INT_MESSAGE(3, strip_actions(idx), "after 8 s, +15, Mute and End are back");
}

/* Whether text, in font f, is drawn with its first cap-top dot at (x, y), all in one colour: every dot its
 * glyphs light within the cap is lit in that colour, and no other dot of their cells is. */
static bool text_at(const char *text, const dotfont_t *f, int x, int y)
{
    uint32_t ink = 0;
    const char *s = text;
    uint32_t cp;
    while ((cp = dotfont_next(&s)) != 0) {
        const dotfont_glyph_t *g = dotfont_glyph(f, cp);
        for (int j = 0; j < f->cap; j++) {
            for (int i = 0; i < g->w; i++) {
                if (x + i >= UI_GW || y + j >= UI_GH) {
                    return false;
                }
                uint32_t d = S.dots.dot[y + j][x + i];
                if (!dotfont_lit(f->rows + g->row, j, i)) {
                    if (ink != 0 && d == ink) {
                        return false;
                    }
                } else if (!(d & UI_LIT) || (ink != 0 && d != ink)) {
                    return false;
                } else {
                    ink = d;
                }
            }
        }
        x += g->w + f->gap;
    }
    return ink != 0;
}

/* A label drawn in the small font: its box in dots. */
typedef struct {
    int x0, y0, x1, y1;
} dot_box_t;

/* Where text is drawn in the small font, in any one colour; found is false if it's nowhere. */
static dot_box_t small_text(const char *text, bool *found)
{
    int w = ui_text_w(text, UI_SIZE_SMALL);
    for (int y = 0; y + dotfont_small.cap <= UI_GH; y++) {
        for (int x = 0; x + w <= UI_GW; x++) {
            if (text_at(text, &dotfont_small, x, y)) {
                *found = true;
                return (dot_box_t){x, y, x + w - 1, y + dotfont_small.cap - 1};
            }
        }
    }
    *found = false;
    return (dot_box_t){0};
}

static dot_box_t label(const char *text)
{
    bool found;
    dot_box_t b = small_text(text, &found);
    char msg[64];
    snprintf(msg, sizeof(msg), "the label \"%s\" is drawn", text);
    TEST_ASSERT_TRUE_MESSAGE(found, msg);
    return b;
}

static bool share_a_dot(dot_box_t a, dot_box_t b)
{
    return a.x0 <= b.x1 && b.x0 <= a.x1 && a.y0 <= b.y1 && b.y0 <= a.y1;
}

/* Platform's hi (the mockup's leave): the walk's tone. */
#define PLATFORM_HI 0xfff1cfu

/* Task 3.4 (R11.1, design §Cells and tracks): the leave scene's track, measured in its dots. Its line runs
 * from the first dot of the dotted segment (walk 4 min, hi) to the last of the solid one (due 6 min, bus red);
 * the ring, where they meet, is at 4 / (4 + 6) = 0.4 of that. "WALK 4 MIN" is under the dotted segment, and
 * "STOP RC" over the ring; no two labels share a dot. */
static void test_ui_track_leave(void)
{
    play("leave");
    paint("platform");

    /* The ring: the white 5 x 5, its middle dark. */
    int rx0 = extreme_x(0, UI_GH - 1, WHITE, true), rx1 = extreme_x(0, UI_GH - 1, WHITE, false);
    TEST_ASSERT_EQUAL_INT_MESSAGE(4, rx1 - rx0, "the ring, 5 dots across");
    int rx = rx0 + 2, ry = -1;
    for (int y = 0; y < UI_GH && ry < 0; y++) {
        ry = lit_in(rx, y, WHITE) ? y + 2 : -1;
    }
    TEST_ASSERT_TRUE_MESSAGE(ry > 0 && lit_in(rx - 2, ry, WHITE) && !lit_in(rx, ry, WHITE), "the ring's middle");

    /* The line, along its top row (the ring's middle row): dotted in hi from its start to the ring, then solid
     * in bus red to its end. */
    int x1 = lit_in(rx - 3, ry, PLATFORM_HI) ? rx - 3 : rx - 4;
    TEST_ASSERT_TRUE_MESSAGE(lit_in(x1, ry, PLATFORM_HI), "the dotted segment reaches the ring");
    while (lit_in(x1 - 2, ry, PLATFORM_HI) && !lit_in(x1 - 1, ry, PLATFORM_HI)) {
        x1 -= 2;
    }
    int x2 = rx + 3;
    TEST_ASSERT_TRUE_MESSAGE(lit_in(x2, ry, BUS_RED_LIFTED), "the solid segment, from the ring");
    while (lit_in(x2 + 1, ry, BUS_RED_LIFTED)) {
        x2++;
    }
    TEST_ASSERT_GREATER_THAN_INT_MESSAGE(60, x2 - x1, "a track across most of the screen");
    char msg[96];
    snprintf(msg, sizeof(msg), "the ring at 0.4 of the track from %d to %d", x1, x2);
    TEST_ASSERT_EQUAL_INT_MESSAGE((int)floor(x1 + (x2 - x1) * 0.4 + 0.5), rx, msg);

    /* The labels. */
    dot_box_t walk = label("walk 4 min"), stop = label("stop rc"), due = label("due 6 min");
    TEST_ASSERT_TRUE_MESSAGE(walk.y0 > ry + 1 && walk.x0 >= x1 && walk.x1 <= rx, "WALK 4 MIN under the dotted segment");
    TEST_ASSERT_TRUE_MESSAGE(stop.y1 < ry - 2, "STOP RC over the ring");
    TEST_ASSERT_INT_WITHIN_MESSAGE(1, rx, (stop.x0 + stop.x1) / 2, "STOP RC centred on the ring");
    TEST_ASSERT_TRUE_MESSAGE(due.y0 > ry + 1 && due.x0 >= rx && due.x1 <= x2, "DUE 6 MIN under the solid segment");
    TEST_ASSERT_FALSE_MESSAGE(share_a_dot(walk, stop) || share_a_dot(walk, due) || share_a_dot(stop, due),
                              "no two labels share a dot");
}

/* Task 3.4 (design §Cells and tracks: "a label that would overlap one already drawn is dropped, in order"): a
 * hand-made track, the whole screen's, with two ticks one dot apart, each labelled: the first label is drawn,
 * and the second, which would share its dots, isn't. On a track of about 150 dots, 0.5 and 0.5066 are a dot
 * apart, which the dots show. */
static void test_ui_track_labels_drop_on_overlap(void)
{
    play("board");
    feed("{\"t\":\"card\",\"card\":{\"id\":\"test:ticks\",\"type\":\"notice\",\"class\":\"interrupt\",\"lines\":[\"ticks\"],"
         "\"tone\":\"\",\"stale\":false,\"template\":false,\"expires\":1793609100,\"actions\":[],\"rows\":[{\"cells\":[{"
         "\"style\":\"track\",\"track\":{\"segs\":[{\"to\":1}],\"marks\":[{\"at\":0.5,\"kind\":\"tick\",\"label\":\"one\"},"
         "{\"at\":0.5066,\"kind\":\"tick\",\"label\":\"two\"}]}}]}]}}");
    paint("platform");

    /* The ticks: the rows above the line where only they are lit, two dots side by side. */
    int tick_rows = 0;
    for (int y = 0; y < UI_GH; y++) {
        int n = 0, first = extreme_x(y, y, ANY, true);
        for (int x = 0; x < UI_GW; x++) {
            n += (S.dots.dot[y][x] & UI_LIT) != 0;
        }
        tick_rows += n == 2 && first >= 0 && (S.dots.dot[y][first + 1] & UI_LIT) != 0;
    }
    TEST_ASSERT_EQUAL_INT_MESSAGE(2, tick_rows, "two ticks one dot apart, two rows tall");

    bool found;
    label("one");
    small_text("two", &found);
    TEST_ASSERT_FALSE_MESSAGE(found, "the second label, which would share the first's dots, is dropped");
}

/* Platform's fg, a line's tone when it names none (the mockup's palette). */
#define PLATFORM_FG 0xffb21eu

/* Task 9b.1 (ADR 0021's decision 1; R6.1, R7.8): an answer's lines are drawn in the small dot font, so a line the
 * host's caps let through shows whole. The answer-long scene's two lines, 31 and 36 characters, each from dot 2, their
 * caps' tops at y = 10 and 17 under the title (task 9f.1's rule: 7 dots apart), whole, in one colour: line 1 in fg,
 * line 2 in dim, as the scene's tones say. Its dot text is a golden of its own. */
static void test_ui_answer_lines_whole_in_small_dots(void)
{
    play("answer-long");
    paint("platform");
    TEST_ASSERT_TRUE_MESSAGE(text_at("To Marylebone: 453 due in 8 min", &dotfont_small, 2, 10),
                             "line 1, whole, in the small dots, its cap at y = 10");
    TEST_ASSERT_TRUE_MESSAGE(lit_in(2, 10, PLATFORM_FG), "line 1 in fg");
    TEST_ASSERT_TRUE_MESSAGE(text_at("Then the 88 at 07:58 if you miss it.", &dotfont_small, 2, 17),
                             "line 2, whole, in the small dots, its cap at y = 17");
    TEST_ASSERT_TRUE_MESSAGE(lit_in(2, 17, PLATFORM_DIM), "line 2 in dim");
    scene_matches_golden("answer-long", "platform");
}

/* A brief's or notice's card line for feed(): the scene's card again, its first row line 1 alone (no icon), or with
 * no rows at all (phase 1's shape: its lines alone). */
#define BRIEF_NO_ICON                                                                                                   \
    "{\"t\":\"card\",\"card\":{\"id\":\"brief:2026-11-02b\",\"type\":\"brief\",\"class\":\"show\",\"lines\":[\"Leave by "  \
    "07:52 for the 453 to Marylebone\"],\"tone\":\"\",\"stale\":false,\"template\":false,\"expires\":1793609100,"         \
    "\"actions\":[{\"id\":\"ok\",\"verb\":\"ack\",\"label\":\"OK\"}],\"title\":\"morning brief\",\"rows\":[{\"cells\":[{"  \
    "\"style\":\"text\",\"text\":\"Leave by 07:52 for the 453 to Marylebone\"}]}]}}"
#define NOTICE_LINES_ONLY                                                                                               \
    "{\"t\":\"card\",\"card\":{\"id\":\"dis:central:d4e5f6\",\"type\":\"notice\",\"class\":\"show\",\"lines\":[\"Signal "  \
    "fault at Marble Arch, 10 min gaps\",\"Your 453 isn't affected this morning.\"],\"tone\":\"\",\"stale\":false,"       \
    "\"template\":false,\"expires\":1793609100,\"actions\":[{\"id\":\"dismiss\",\"verb\":\"ack\",\"label\":\"Dismiss\"}],"  \
    "\"title\":\"central · minor delays\"}}"

/* Task 9b.2 (ADR 0021's decision 1; R6.1, R7.8, R8.2): every notice's, brief's and answer's lines are drawn in the
 * small dot font. In platform, tracker and map, a 40-character notice and a notice in capitals show both lines whole,
 * each from dot 2, their caps' tops at y = 10 and 17 under the title (task 9f.1's rule). The brief's first line, 40 characters, is 153
 * dots in the small dots, so it fits the row's 158 whole; beside the rain icon (7 dots, and the 3-dot gap before a
 * right-hand cell) it has 148, so there, and only there, it's cut at a whole glyph with "…": "...to Maryleb…", 146
 * dots. Its second line is whole. A notice sent as lines alone (phase 1's shape) is drawn the same. A board card's
 * rows stay in the big dots. */
static void test_ui_lines_whole_in_small_dots(void)
{
    static const struct {
        const char *scene, *line1, *line2;
    } cards[] = {
        {"notice-long", "Signal fault at Marble Arch, 10 min gaps", "Your 453 isn't affected this morning."},
        {"notice-caps", "VICTORIA LINE: SEVERE DELAYS, USE A BUS", "Whole line, until further notice."},
        {"brief-long", "Leave by 07:52 for the 453 to Maryleb\xe2\x80\xa6", "Rain from 17:00, 9-10C: take a coat."},
    };
    static const char *const themes[] = {"platform", "tracker", "map"};
    char msg[160];
    for (size_t s = 0; s < sizeof(cards) / sizeof(cards[0]); s++) {
        for (size_t t = 0; t < sizeof(themes) / sizeof(themes[0]); t++) {
            play_in(cards[s].scene, themes[t]);
            paint(themes[t]);
            snprintf(msg, sizeof(msg), "%s in %s: line 1 in the small dots, its cap at y = 10", cards[s].scene, themes[t]);
            TEST_ASSERT_TRUE_MESSAGE(text_at(cards[s].line1, &dotfont_small, 2, 10), msg);
            snprintf(msg, sizeof(msg), "%s in %s: line 2, whole, in the small dots, its cap at y = 17", cards[s].scene,
                     themes[t]);
            TEST_ASSERT_TRUE_MESSAGE(text_at(cards[s].line2, &dotfont_small, 2, 17), msg);
        }
    }

    /* The brief: the icon is at the row's right, past the cut line's last dot (2 + 146 - 1); without it, line 1 is whole. */
    play("brief-long");
    paint("platform");
    TEST_ASSERT_GREATER_THAN_INT_MESSAGE(147, extreme_x(10, 16, PLATFORM_DIM, true), "the rain icon, after line 1");
    feed(BRIEF_NO_ICON);
    paint("platform");
    TEST_ASSERT_TRUE_MESSAGE(text_at("Leave by 07:52 for the 453 to Marylebone", &dotfont_small, 2, 10),
                             "line 1 without the icon: whole, in the small dots");

    /* A notice's lines alone. */
    play("notice-long");
    feed(NOTICE_LINES_ONLY);
    paint("platform");
    TEST_ASSERT_TRUE_MESSAGE(text_at("Signal fault at Marble Arch, 10 min gaps", &dotfont_small, 2, 10),
                             "a notice's lines alone: line 1 in the small dots");
    TEST_ASSERT_TRUE_MESSAGE(text_at("Your 453 isn't affected this morning.", &dotfont_small, 2, 17),
                             "a notice's lines alone: line 2 in the small dots");

    /* The board's rows: their destinations after the 25-dot badge and the 3-dot gap, in the big dots. */
    play("board");
    paint("platform");
    TEST_ASSERT_TRUE_MESSAGE(text_at("Marylebone", &dotfont_big, 30, 1), "the board's row 1 in the big dots");
    TEST_ASSERT_TRUE_MESSAGE(text_at("Camden Town", &dotfont_big, 30, 11), "the board's row 2 in the big dots");
}

/* Task 9b.4 (ADR 0021's decision 5, the code review's C1; R7.3, R11.3): no board row is dropped. On the board-follow
 * scene the 453's bus row, the 88's follow card with stops away (cells and a track) and the tube row each get one slot:
 * three rows, three row targets 10 dots tall from y = 0, 10 and 20 (each from its cap's top less 1). The follow card's
 * first row of cells is drawn in its slot: "3 stops away" after the badge (2 + 25 + 3 = dot 30) at its cap's top, y = 11,
 * and its time ending at dot 159; the tube row's "Vic" after its chip (2 + 3 + 2 = dot 7) at y = 21. On row 1 with the
 * others empty (the follow scene), it has its track: one row target over all three slots, 30 dots, and the track's dots
 * under its first row. */
static void test_ui_no_board_row_dropped(void)
{
    play("board-follow");
    paint("platform");
    int rows = 0;
    for (int i = 0; i < S.layout.n_targets; i++) {
        rows += S.layout.targets[i].kind == UI_TARGET_ROW;
    }
    TEST_ASSERT_EQUAL_INT_MESSAGE(3, rows, "three row targets");
    for (int row = 0; row < 3; row++) {
        const ui_target_t *t = row_target(row);
        char msg[64];
        snprintf(msg, sizeof(msg), "row %d's target, one slot from y = %d", row, row * 10);
        TEST_ASSERT_NOT_NULL_MESSAGE(t, msg);
        TEST_ASSERT_EQUAL_INT_MESSAGE(row * 10, t->y, msg);
        TEST_ASSERT_EQUAL_INT_MESSAGE(10, t->h, msg);
    }
    TEST_ASSERT_TRUE_MESSAGE(text_at("Marylebone", &dotfont_big, 30, 1), "row 1: the 453's destination");
    TEST_ASSERT_TRUE_MESSAGE(text_at("3 stops away", &dotfont_big, 30, 11), "row 2: the follow card's first row of cells");
    TEST_ASSERT_EQUAL_INT_MESSAGE(159, extreme_x(10, 19, ANY, false), "row 2: the follow card's time ends at dot 159");
    TEST_ASSERT_TRUE_MESSAGE(text_at("Vic", &dotfont_big, 7, 21), "row 3: the tube row");

    play("follow");
    paint("platform");
    const ui_target_t *t = row_target(0);
    TEST_ASSERT_NOT_NULL_MESSAGE(t, "the follow card's row target");
    TEST_ASSERT_EQUAL_INT_MESSAGE(30, t->h, "the follow card alone: all three slots");
    TEST_ASSERT_GREATER_OR_EQUAL_INT_MESSAGE(0, extreme_x(12, 28, ANY, true), "the follow card alone: its track");
}

/* The tube scene's second card again (its id), now in the follow card's shape: its first row of cells, then a track
 * row (the board-follow scene's 88). */
#define FOLLOW_ON_TUBE                                                                                                  \
    "{\"t\":\"card\",\"card\":{\"id\":\"tube:central\",\"type\":\"board\",\"class\":\"show\",\"lines\":[\"88 Camden "     \
    "Town: 3 stops away, due 14 min\"],\"tone\":\"\",\"stale\":false,\"template\":false,\"expires\":1793609100,"         \
    "\"actions\":[],\"title\":\"tube · your lines\",\"screen\":\"tube\",\"rows\":[{\"cells\":[{\"style\":\"badge\","    \
    "\"text\":\"88\",\"color\":\"#DC241F\"},{\"style\":\"text\",\"text\":\"3 stops away\"},{\"style\":\"time\","        \
    "\"text\":\"due 14 min\",\"tone\":\"live\"}]},{\"cells\":[{\"style\":\"track\",\"track\":{\"segs\":[{\"to\":0.5,"   \
    "\"tone\":\"dim\"},{\"to\":1,\"color\":\"#DC241F\"}],\"marks\":[{\"at\":0.5,\"kind\":\"icon\",\"icon\":\"bus\"},"   \
    "{\"at\":1,\"kind\":\"ring\"}]}}]}]}}"

/* The lane's review (9b.4's rule on a screen of two slots; ADR 0021's decision 5): on an app's own screen, tube, under
 * its title, a card with a track wants three slots and finds none free. Before 9b.4 it was dropped; now it draws its
 * first row of cells in its one slot: row 1's target 10 dots tall from y = 19, and "3 stops away" after the badge, at
 * dot 30, its cap's top at y = 20 (the body's rows at 10 and 20). The first card's row is unchanged. */
static void test_ui_follow_card_on_two_slots(void)
{
    play("tube");
    feed(FOLLOW_ON_TUBE);
    paint("platform");
    const ui_target_t *t0 = row_target(0), *t1 = row_target(1);
    TEST_ASSERT_NOT_NULL_MESSAGE(t0, "row 0's target");
    TEST_ASSERT_EQUAL_INT_MESSAGE(9, t0->y, "row 0's target, one slot from y = 9");
    TEST_ASSERT_EQUAL_INT_MESSAGE(10, t0->h, "row 0's target, one slot");
    TEST_ASSERT_NOT_NULL_MESSAGE(t1, "the follow card's row target: it isn't dropped");
    TEST_ASSERT_EQUAL_INT_MESSAGE(19, t1->y, "the follow card's target, one slot from y = 19");
    TEST_ASSERT_EQUAL_INT_MESSAGE(10, t1->h, "the follow card's target, one slot");
    TEST_ASSERT_TRUE_MESSAGE(text_at("3 stops away", &dotfont_big, 30, 20), "the follow card's first row of cells");
}

/* Where text is drawn in the big font, in any one colour; found is false if it's nowhere. */
static dot_box_t big_text(const char *text, bool *found)
{
    int w = ui_text_w(text, UI_SIZE_BIG);
    for (int y = 0; y + dotfont_big.cap <= UI_GH; y++) {
        for (int x = 0; x + w <= UI_GW; x++) {
            if (text_at(text, &dotfont_big, x, y)) {
                *found = true;
                return (dot_box_t){x, y, x + w - 1, y + dotfont_big.cap - 1};
            }
        }
    }
    *found = false;
    return (dot_box_t){0};
}

/* ADR 0021's decision 19 (MOVE.md's offline "due n…"): an offline row's time is a cell of its own, so it stays whole.
 * After the offline scene, a fetch whose Countdown feed has the 453 to Marylebone due at the feed's own time, through
 * the device's own parser: "453 Marylebone  due now" is wider than the room beside the row's OFFLINE marker, so the
 * destination gives way, and "due now" is drawn whole in the big dots, on the first row, before the marker. */
static void test_ui_offline_time_whole(void)
{
    static fetch_result_t res;
    static const char body[] = "[4,\"1.0\",1793488545073]\r\n[1,\"453\",\"Marylebone\",1793488545073]\r\n";
    fetch_row_t rows[APP_OFFLINE_MAX];
    play("offline");
    int n = fetch_parse("tfl-countdown", body, strlen(body), rows, APP_OFFLINE_MAX);
    TEST_ASSERT_EQUAL_INT(1, n);
    fetch_fill(rows, n, &res);
    handle(&res.ev);
    paint("platform");

    bool found;
    dot_box_t due = big_text("due now", &found);
    TEST_ASSERT_TRUE_MESSAGE(found, "\"due now\" whole, in the big dots");
    const ui_target_t *t = row_target(0);
    TEST_ASSERT_NOT_NULL(t);
    TEST_ASSERT_TRUE_MESSAGE(due.y0 >= t->y && due.y1 < t->y + t->h, "on the first row");
    dot_box_t tag = label("offline");
    TEST_ASSERT_TRUE_MESSAGE(tag.y0 >= t->y && tag.y1 < t->y + t->h, "the first row's marker");
    TEST_ASSERT_LESS_THAN_INT_MESSAGE(tag.x0, due.x1, "before the marker");
    TEST_ASSERT_TRUE_MESSAGE(text_at("453", &dotfont_big, 2, due.y0), "the row's line first");
}

/* The brief scene's card again (its id), as serve sends it with ops.brief.add_lines (cmd/llm-bar/serve_ops.go, ADR
 * 0019): the model's two lines, then the weather's (weather.brief's form), each a row of one text cell, the first plain
 * and the rest dim, as the pipeline's textRows makes them. */
#define BRIEF_THREE_LINES                                                                                              \
    "{\"t\":\"card\",\"card\":{\"id\":\"brief:2026-11-02\",\"type\":\"brief\",\"class\":\"show\",\"lines\":[\"Leave by "   \
    "07:52 for the 453.\",\"Then the 88 at 07:58 if you miss it.\",\"9-10C, rain 80% at 17:00\"],\"tone\":\"\","          \
    "\"stale\":false,\"template\":false,\"expires\":1793609100,\"actions\":[{\"id\":\"ok\",\"verb\":\"ack\",\"label\":"   \
    "\"OK\"}],\"title\":\"morning brief · 07:35\",\"note\":\"brief by minimax m3\",\"rows\":[{\"cells\":[{\"style\":"     \
    "\"text\",\"text\":\"Leave by 07:52 for the 453.\"}]},{\"cells\":[{\"style\":\"text\",\"text\":\"Then the 88 at "     \
    "07:58 if you miss it.\",\"tone\":\"dim\"}]},{\"cells\":[{\"style\":\"text\",\"text\":\"9-10C, rain 80% at "         \
    "17:00\",\"tone\":\"dim\"}]}]}}"

/* The strip's first row (layout.c's STRIP_Y): a body's text ends above it. */
#define STRIP_TOP 29

/* Task 9f.1 (the owner's choice for the review's B1, 2026-11-16; R6.1, R7.8, R8.2): a brief with a title and three
 * lines, the model's two and the weather's, shows all three, whole, in the small dots, in platform, tracker and map:
 * a titled notice's, brief's or answer's lines are 7 dots apart, their caps' tops at y = 10, 17 and 24 under the title,
 * so the third, 5 dots tall, ends at y = 28, above the strip. */
static void test_ui_brief_three_lines(void)
{
    static const char *const lines[] = {"Leave by 07:52 for the 453.", "Then the 88 at 07:58 if you miss it.",
                                        "9-10C, rain 80% at 17:00"};
    static const int tops[] = {10, 17, 24};
    static const char *const themes[] = {"platform", "tracker", "map"};
    char msg[160];
    for (size_t t = 0; t < sizeof(themes) / sizeof(themes[0]); t++) {
        play_in("brief", themes[t]);
        feed(BRIEF_THREE_LINES);
        paint(themes[t]);
        for (int i = 0; i < 3; i++) {
            snprintf(msg, sizeof(msg), "%s: line %d, whole, in the small dots, its cap's top at y = %d", themes[t], i + 1,
                     tops[i]);
            TEST_ASSERT_TRUE_MESSAGE(text_at(lines[i], &dotfont_small, 2, tops[i]), msg);
            snprintf(msg, sizeof(msg), "%s: line %d ends above the strip", themes[t], i + 1);
            TEST_ASSERT_LESS_THAN_INT_MESSAGE(STRIP_TOP, tops[i] + dotfont_small.cap - 1, msg);
        }
    }
}

/* A brief with a title and three rows, the third (its cap's top at y = 24) holding THIRD's cells; no actions, so no
 * strip is drawn and nothing of the body may be lit from y = 29 down. */
#define BRIEF_THIRD_ROW(THIRD)                                                                                         \
    "{\"t\":\"card\",\"card\":{\"id\":\"brief:2026-11-02\",\"type\":\"brief\",\"class\":\"show\",\"lines\":[\"One\"],"   \
    "\"tone\":\"\",\"stale\":false,\"template\":false,\"expires\":1793609100,\"actions\":[],\"title\":\"morning brief\"," \
    "\"rows\":[{\"cells\":[{\"style\":\"text\",\"text\":\"Row one\"}]},{\"cells\":[{\"style\":\"text\",\"text\":\"Row "   \
    "two\"}]},{\"cells\":[" THIRD "]}]}}"

/* The first lit dot's y at or below `from`, or -1. */
static int lit_below(int from)
{
    for (int y = from; y < UI_GH; y++) {
        for (int x = 0; x < UI_GW; x++) {
            if (S.dots.dot[y][x] & UI_LIT) {
                return y;
            }
        }
    }
    return -1;
}

/* The pre-board review's preboard (a) (12.1): under a title, a small-dot body's third row has its cap's top at y = 24,
 * where the big dots (7 tall) would end at 30, in the strip. Following F10's three tube rows, "every cell in the small
 * dots", a time, an icon or text on that row is drawn in the small dots, 5 tall, ending at y = 28, and the time at
 * dot 159 as on the other rows. A cell with a shape of its own, a badge, a chip or a track, can't shrink, so the
 * row isn't drawn: it's recorded as a cut with no room (the body's rule for a row below the strip). */
static void test_ui_body_third_row_stays_above_the_strip(void)
{
    play("brief");
    feed(BRIEF_THIRD_ROW("{\"style\":\"text\",\"text\":\"Next 88\"},{\"style\":\"icon\",\"text\":\"3\",\"icon\":\"walk\","
                         "\"tone\":\"hi\"},{\"style\":\"time\",\"text\":\"9 min\"}"));
    paint("platform");
    bool found;
    dot_box_t time = small_text("9 min", &found);
    TEST_ASSERT_TRUE_MESSAGE(found, "the time, in the small dots");
    TEST_ASSERT_EQUAL_INT_MESSAGE(24, time.y0, "its cap's top at y = 24");
    TEST_ASSERT_EQUAL_INT_MESSAGE(159, time.x1, "ending at dot 159");
    TEST_ASSERT_TRUE_MESSAGE(text_at("Next 88", &dotfont_small, 2, 24), "the row's text, in the small dots, whole");
    TEST_ASSERT_EQUAL_INT_MESSAGE(-1, lit_below(STRIP_TOP), "nothing of the row is lit in the strip's dots");
    TEST_ASSERT_EQUAL_INT(0, S.layout.n_cuts);

    play("brief");
    feed(BRIEF_THIRD_ROW("{\"style\":\"badge\",\"text\":\"88\",\"color\":\"#DC241F\"},{\"style\":\"text\",\"text\":"
                         "\"Camden Town\"}"));
    paint("platform");
    TEST_ASSERT_EQUAL_INT_MESSAGE(-1, lit_below(STRIP_TOP), "a badge doesn't run into the strip's dots");
    TEST_ASSERT_EQUAL_INT_MESSAGE(1, S.layout.n_cuts, "the row with a badge is a cut");
    TEST_ASSERT_EQUAL_INT_MESSAGE(0, S.layout.cuts[0].room, "it had no room");
}

/* An interrupt of the board's type with a title and three rows of text, in the big dots, 10 apart under the title (y =
 * 10, 20 and 30): the third would start below the strip's top. */
#define BOARD_THREE_ROWS                                                                                               \
    "{\"t\":\"card\",\"card\":{\"id\":\"test:rows\",\"type\":\"board\",\"class\":\"interrupt\",\"lines\":[\"Row one\"],"  \
    "\"tone\":\"\",\"stale\":false,\"template\":false,\"expires\":1793609100,\"actions\":[],\"title\":\"three rows\","    \
    "\"rows\":[{\"cells\":[{\"style\":\"text\",\"text\":\"Row one\"}]},{\"cells\":[{\"style\":\"text\",\"text\":"         \
    "\"Row two\"}]},{\"cells\":[{\"style\":\"text\",\"text\":\"Row three\"}]}]}}"

/* "Row three" in the big dots, counted by hand in big.txt: R, o, w, t's 5, 5, 5, 4; h, r, e, e's 5 each; the space's 3;
 * and a dot between each of the nine glyphs: 42 + 8. */
#define ROW_THREE_W 50

/* Task 9f.1 (R7.8): a body row that still doesn't fit isn't dropped silently: it's recorded in the layout's cuts, as a
 * cut line is, so the firmware logs it (ui.c, ADR 0020). It had no room at all, so its room is 0 and the whole row, 50
 * dots, runs over. The two rows that fit are drawn, in the big dots, and aren't cuts. */
static void test_ui_body_row_without_room_is_cut(void)
{
    play("board");
    feed(BOARD_THREE_ROWS);
    paint("platform");
    TEST_ASSERT_TRUE_MESSAGE(text_at("Row one", &dotfont_big, 2, 10), "row 1, in the big dots, at y = 10");
    TEST_ASSERT_TRUE_MESSAGE(text_at("Row two", &dotfont_big, 2, 20), "row 2, in the big dots, at y = 20");
    TEST_ASSERT_EQUAL_INT_MESSAGE(1, S.layout.n_cuts, "the third row, recorded as a cut");
    TEST_ASSERT_EQUAL_INT_MESSAGE(0, S.layout.cuts[0].room, "it had no room");
    TEST_ASSERT_EQUAL_INT_MESSAGE(ROW_THREE_W, S.layout.cuts[0].over, "the whole row runs over");
}

/* The colour of the first lit dot in b, or 0. */
static uint32_t ink_in(dot_box_t b)
{
    for (int y = b.y0; y <= b.y1; y++) {
        for (int x = b.x0; x <= b.x1; x++) {
            if (S.dots.dot[y][x] & UI_LIT) {
                return S.dots.dot[y][x];
            }
        }
    }
    return 0;
}

/* F10 (the owner's checkpoint, task 11.2, row C15; R9.3, the owner's P2 choice of three tube lines at most): the tube
 * screen has a row for each of three tube lines, in the profile's order, whatever order their cards came in: the
 * tube-three scene sends Bakerloo's (order 3) first, then Central's (2), then Victoria's (1). Under the title the rows
 * are 7 dots apart, their caps' tops at y = 10, 17 and 24, as a brief's three lines are (task 9f.1, the owner's B1
 * choice), in the small dots, so the third's caps end at y = 28, above the strip (y = 29). Each name is after its 23-dot
 * track from dot 2 and the 3-dot gap, at dot 2 + 23 + 3 = 28, and each status ends at dot 159; a disrupted line's warn
 * icon is before its status. Three row targets, each from its cap's top less 1 and 7 dots tall: y = 9, 16 and 23. The
 * scene's tap on row 3 (dot 80, 26) selects Bakerloo's, so its Notice is the action bar (R7.4); every dot lit on the
 * strip's first row is the button's, and no dot in Bakerloo's or Central's warn is lit on the strip at all. In every
 * theme. */
static void test_ui_tube_three_lines(void)
{
    static const char *const names[] = {"Victoria", "Central", "Bakerloo"};
    static const char *const statuses[] = {"Good service", "Minor delays", "Severe delays"};
    static const int tops[] = {10, 17, 24};
    static const char *const themes[] = {"platform", "tracker", "map"};
    char msg[160];
    for (size_t t = 0; t < sizeof(themes) / sizeof(themes[0]); t++) {
        play_in("tube-three", themes[t]);
        paint(themes[t]);
        int rows = 0;
        for (int i = 0; i < S.layout.n_targets; i++) {
            rows += S.layout.targets[i].kind == UI_TARGET_ROW;
        }
        snprintf(msg, sizeof(msg), "%s: three row targets, one for each tube line", themes[t]);
        TEST_ASSERT_EQUAL_INT_MESSAGE(3, rows, msg);
        uint32_t warn = 0;
        for (int i = 0; i < 3; i++) {
            const ui_target_t *rt = row_target(i);
            snprintf(msg, sizeof(msg), "%s: row %d's target, 7 dots from y = %d", themes[t], i + 1, tops[i] - 1);
            TEST_ASSERT_NOT_NULL_MESSAGE(rt, msg);
            TEST_ASSERT_EQUAL_INT_MESSAGE(tops[i] - 1, rt->y, msg);
            TEST_ASSERT_EQUAL_INT_MESSAGE(7, rt->h, msg);
            snprintf(msg, sizeof(msg), "%s: row %d is %s, in the small dots from dot 28, its cap's top at y = %d", themes[t],
                     i + 1, names[i], tops[i]);
            TEST_ASSERT_TRUE_MESSAGE(text_at(names[i], &dotfont_small, 28, tops[i]), msg);
            bool found;
            dot_box_t st = small_text(statuses[i], &found);
            snprintf(msg, sizeof(msg), "%s: row %d's status, \"%s\", in the small dots at y = %d, ending at dot 159",
                     themes[t], i + 1, statuses[i], tops[i]);
            TEST_ASSERT_TRUE_MESSAGE(found && st.y0 == tops[i] && st.x1 == 159, msg);
            if (i > 0) { /* Central's and Bakerloo's are disrupted: the warn icon, in their status's ink, before it */
                warn = ink_in(st);
                int icon = extreme_x(tops[i] - 2, tops[i] + 4, warn & 0xffffffu, true);
                snprintf(msg, sizeof(msg), "%s: row %d's warn icon before its status", themes[t], i + 1);
                TEST_ASSERT_TRUE_MESSAGE(icon >= 0 && icon < st.x0 - 2, msg);
            }
        }
        const app_render_t *r = app_render(&S.core);
        snprintf(msg, sizeof(msg), "%s: the tap on row 3 selects Bakerloo's", themes[t]);
        TEST_ASSERT_EQUAL_STRING_MESSAGE("tube:bakerloo", r->rows[r->selected].id, msg);
        int idx[UI_TARGETS_MAX];
        snprintf(msg, sizeof(msg), "%s: the strip shows Bakerloo's Notice", themes[t]);
        TEST_ASSERT_EQUAL_INT_MESSAGE(1, strip_actions(idx), msg);
        TEST_ASSERT_EQUAL_STRING_MESSAGE("Notice", r->strip.buttons[idx[0]].label, msg);
        for (int x = 0; x < UI_GW; x++) {
            const ui_target_t *on = ui_target_at(&S.layout, x, STRIP_TOP);
            snprintf(msg, sizeof(msg), "%s: dot %d of the strip's first row is lit only in a button", themes[t], x);
            TEST_ASSERT_TRUE_MESSAGE(!(S.dots.dot[STRIP_TOP][x] & UI_LIT) || (on != NULL && on->kind == UI_TARGET_ACTION),
                                     msg);
            for (int y = STRIP_TOP; y < UI_GH; y++) {
                snprintf(msg, sizeof(msg), "%s: no dot in the lines' warn on the strip, at (%d, %d)", themes[t], x, y);
                TEST_ASSERT_NOT_EQUAL_MESSAGE(warn, S.dots.dot[y][x], msg);
            }
        }
    }
}

/* F2 and F4 (the owner's checkpoint, task 11.2, row C8; R11.2): the follow card as tfl.follow makes it at 2 stops away
 * (the follow-near scene): the bus at half a stop, 1/6, so the dim segment it ends, labelled "following", is about 26
 * dots; and "your stop" on the ring at the track's right end. A label is kept whole on screen, in the row's room (dots
 * 2 to 159): "following" is drawn whole, under the line, from dot 2 at the least; "your stop" is drawn whole over the
 * ring, ending at dot 159 at the most and over the ring's columns. The ring is the white 5 x 5 (Platform's now). In
 * every theme each label is whole. */
static void test_ui_follow_labels_whole(void)
{
    static const char *const themes[] = {"platform", "tracker", "map"};
    char msg[160];
    for (size_t t = 0; t < sizeof(themes) / sizeof(themes[0]); t++) {
        play_in("follow-near", themes[t]);
        paint(themes[t]);
        bool found;
        dot_box_t following = small_text("following", &found);
        snprintf(msg, sizeof(msg), "%s: \"following\" whole, in the row's room (dots 2 to 159)", themes[t]);
        TEST_ASSERT_TRUE_MESSAGE(found && following.x0 >= 2 && following.x1 <= 159, msg);
        dot_box_t stop = small_text("your stop", &found);
        snprintf(msg, sizeof(msg), "%s: \"your stop\" whole, in the row's room (dots 2 to 159)", themes[t]);
        TEST_ASSERT_TRUE_MESSAGE(found && stop.x0 >= 2 && stop.x1 <= 159, msg);
        TEST_ASSERT_FALSE_MESSAGE(share_a_dot(following, stop), "no two labels share a dot");
    }
    play("follow-near");
    paint("platform");
    /* the follow track's ring, above the strip (whose own ring is the session's now) */
    int rx0 = extreme_x(0, STRIP_TOP - 1, WHITE, true), rx1 = extreme_x(0, STRIP_TOP - 1, WHITE, false), ry0 = -1;
    for (int y = 0; y < STRIP_TOP && ry0 < 0; y++) {
        ry0 = extreme_x(y, y, WHITE, true) >= 0 ? y : -1;
    }
    TEST_ASSERT_EQUAL_INT_MESSAGE(4, rx1 - rx0, "the ring, 5 dots across");
    dot_box_t stop = label("your stop"), following = label("following");
    TEST_ASSERT_TRUE_MESSAGE(stop.x1 >= rx0 && stop.x0 <= rx1, "\"your stop\" over the ring's columns");
    TEST_ASSERT_LESS_THAN_INT_MESSAGE(ry0, stop.y1, "\"your stop\" over the ring");
    TEST_ASSERT_GREATER_THAN_INT_MESSAGE(ry0 + 4, following.y0, "\"following\" under the line");
}

/* Phase 3's 4.4 (R5.4, D46): the unpaired screen (the pairing scene, a bar restarted unpaired) sends a newcomer to
 * the setup page, which pairs it: it reads "pair via usb" in the big dots, and "run llm-bar setup on the mac" in the
 * small ones, both whole, in each theme. Phase 1's "run llm-bar provision on the mac" is gone. */
static void test_ui_unpaired_says_setup(void)
{
    static const char *const themes[] = {"platform", "tracker", "map"};
    char msg[160];
    for (size_t t = 0; t < sizeof(themes) / sizeof(themes[0]); t++) {
        play_in("pairing", themes[t]);
        paint(themes[t]);
        bool found;
        big_text("pair via usb", &found);
        snprintf(msg, sizeof(msg), "%s: \"pair via usb\" whole, in the big dots", themes[t]);
        TEST_ASSERT_TRUE_MESSAGE(found, msg);
        small_text("run llm-bar setup on the mac", &found);
        snprintf(msg, sizeof(msg), "%s: \"run llm-bar setup on the mac\" whole, in the small dots", themes[t]);
        TEST_ASSERT_TRUE_MESSAGE(found, msg);
        small_text("run llm-bar provision on the mac", &found);
        snprintf(msg, sizeof(msg), "%s: phase 1's \"run llm-bar provision on the mac\" is gone", themes[t]);
        TEST_ASSERT_FALSE_MESSAGE(found, msg);
    }
}

/* How many of the layout's boxes read text exactly. */
static int boxes_reading(const char *text)
{
    int n = 0;
    for (int i = 0; i < S.layout.n_boxes; i++) {
        n += strcmp(S.layout.boxes[i].text, text) == 0;
    }
    return n;
}

/* The code review's C2: the clocks read the host's local time. time-utc-offset.ndjson is 07:45 in London on 2027-07-01,
 * in British Summer Time: 06:45 UTC, utc_offset_s 3600. After it, the off card (off.ndjson's, expiring an hour after
 * that time) on the dimmed off screen, where the scene ends, shows 07:45 in its huge clock, and 06:45 nowhere; and a
 * minute on, 07:46. */
static void test_ui_clock_reads_local_time(void)
{
    static const char off_card[] =
        "{\"t\":\"card\",\"card\":{\"id\":\"session:off\",\"type\":\"notice\",\"class\":\"interrupt\","
        "\"lines\":[\"travel-bar is off\"],\"tone\":\"\",\"stale\":false,\"template\":false,\"expires\":1814427900,"
        "\"actions\":[{\"id\":\"start:1h\",\"verb\":\"act\",\"label\":\"1 h\"}],\"title\":\"start travel-bar for\","
        "\"rows\":[{\"cells\":[{\"style\":\"clock\",\"size\":\"huge\"},{\"style\":\"text\",\"text\":\"travel-bar is off\"}]}]}}";
    play("off");
    size_t len;
    const char *t = rig_read_fixture("protocol/to-device/valid/time-utc-offset.ndjson", &len);
    app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = t, .len = len}};
    handle(&ev);
    S.clock_known = true; /* as the glue sets the RTC to the line's unix */
    S.unix_s = 1814424300;
    S.at_ms = S.now;
    feed(off_card);
    lay_out();
    TEST_ASSERT_TRUE_MESSAGE(app_render(&S.core)->dimmed, "the dimmed off screen, with no title row");
    TEST_ASSERT_EQUAL_INT_MESSAGE(1, boxes_reading("07:45"), "the huge clock reads 07:45");
    TEST_ASSERT_EQUAL_INT_MESSAGE(0, boxes_reading("06:45"), "no clock reads UTC");
    advance(S.now + 60000);
    lay_out();
    TEST_ASSERT_EQUAL_INT_MESSAGE(1, boxes_reading("07:46"), "a minute on, it reads 07:46");
}

TEST_AREA(ui_scenes)
{
    RUN_TEST(test_ui_clock_reads_local_time);
    RUN_TEST(test_ui_unpaired_says_setup);
    RUN_TEST(test_ui_follow_labels_whole);
    RUN_TEST(test_ui_tube_three_lines);
    RUN_TEST(test_ui_brief_three_lines);
    RUN_TEST(test_ui_body_row_without_room_is_cut);
    RUN_TEST(test_ui_body_third_row_stays_above_the_strip);
    RUN_TEST(test_ui_offline_time_whole);
    RUN_TEST(test_ui_scene_board_platform);
    RUN_TEST(test_ui_time_right_aligned);
    RUN_TEST(test_ui_text_cut_with_ellipsis);
    RUN_TEST(test_ui_badge_text_cut_out);
    RUN_TEST(test_ui_actions_at_least_56px);
    RUN_TEST(test_ui_action_bar_fits);
    RUN_TEST(test_ui_strip_track);
    RUN_TEST(test_ui_row_tap_strip);
    RUN_TEST(test_ui_track_leave);
    RUN_TEST(test_ui_track_labels_drop_on_overlap);
    RUN_TEST(test_ui_answer_lines_whole_in_small_dots);
    RUN_TEST(test_ui_lines_whole_in_small_dots);
    RUN_TEST(test_ui_no_board_row_dropped);
    RUN_TEST(test_ui_follow_card_on_two_slots);
    RUN_TEST(test_ui_scenes_platform);
    RUN_TEST(test_ui_colour_lift);
    RUN_TEST(test_ui_scenes_tracker);
    RUN_TEST(test_ui_targets_same_in_every_theme);
}
