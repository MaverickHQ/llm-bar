/* The codec (app_internal.h): lines from the host, read with cJSON and checked against the
 * protocol's rules (testdata/protocol/README.md, as kit/protocol checks them on the host), and lines
 * to it. */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "app_internal.h"
#include "cJSON.h"
#include "mbedtls/base64.h"

#define INT_MAX_EXACT 9007199254740991.0 /* 2^53 - 1: the largest integer a double holds exactly */

/* ---- Reading ---- */

static const cJSON *get(const cJSON *o, const char *name)
{
    return cJSON_GetObjectItemCaseSensitive(o, name);
}

/* Copies a JSON string of min to max bytes into dst (max + 1 bytes). */
static bool read_str(const cJSON *v, char *dst, size_t min, size_t max)
{
    if (!cJSON_IsString(v)) {
        return false;
    }
    size_t n = strlen(v->valuestring);
    if (n < min || n > max) {
        return false;
    }
    memcpy(dst, v->valuestring, n + 1);
    return true;
}

static bool read_bool(const cJSON *v, bool *out)
{
    if (!cJSON_IsBool(v)) {
        return false;
    }
    *out = cJSON_IsTrue(v);
    return true;
}

/* Reads a JSON integer of at least min. The line's raw check (raw_ok) has already refused a
 * fraction or an exponent. */
static bool read_int(const cJSON *v, int64_t min, int64_t *out)
{
    if (!cJSON_IsNumber(v) || v->valuedouble > INT_MAX_EXACT || v->valuedouble < -INT_MAX_EXACT) {
        return false;
    }
    *out = (int64_t)v->valuedouble;
    return *out >= min;
}

/* The screens, which are also the card types, by name. */
static const char *const s_screen_names[] = {
    [APP_SCREEN_BOARD] = "board",
    [APP_SCREEN_BRIEF] = "brief",
    [APP_SCREEN_NOTICE] = "notice",
    [APP_SCREEN_ANSWER] = "answer",
};

static bool read_screen(const cJSON *v, uint8_t *out)
{
    if (!cJSON_IsString(v)) {
        return false;
    }
    for (uint8_t i = 0; i < sizeof(s_screen_names) / sizeof(s_screen_names[0]); i++) {
        if (strcmp(v->valuestring, s_screen_names[i]) == 0) {
            *out = i;
            return true;
        }
    }
    return false;
}

/* A tone: "", or up to 16 of a-z, 0-9 and _. */
static bool read_tone(const cJSON *v, char *dst)
{
    if (!read_str(v, dst, 0, APP_TONE_MAX)) {
        return false;
    }
    for (const char *p = dst; *p; p++) {
        if (!((*p >= 'a' && *p <= 'z') || (*p >= '0' && *p <= '9') || *p == '_')) {
            return false;
        }
    }
    return true;
}

/* The length of the valid UTF-8 sequence at p, 1-4 bytes, by Go's rules (no overlong form, no surrogate,
 * nothing over U+10FFFF); 0 when there isn't one. p is NUL-terminated, and no byte past a NUL is read. */
static size_t utf8_len(const unsigned char *p)
{
    unsigned char lo = 0x80, hi = 0xBF; /* the second byte's range */
    size_t n;
    if (p[0] < 0x80) {
        return 1;
    } else if (p[0] >= 0xC2 && p[0] <= 0xDF) {
        n = 2;
    } else if (p[0] >= 0xE0 && p[0] <= 0xEF) {
        n = 3;
        lo = p[0] == 0xE0 ? 0xA0 : 0x80;
        hi = p[0] == 0xED ? 0x9F : 0xBF;
    } else if (p[0] >= 0xF0 && p[0] <= 0xF4) {
        n = 4;
        lo = p[0] == 0xF0 ? 0x90 : 0x80;
        hi = p[0] == 0xF4 ? 0x8F : 0xBF;
    } else {
        return 0;
    }
    if (p[1] < lo || p[1] > hi) {
        return 0;
    }
    for (size_t i = 2; i < n; i++) {
        if ((p[i] & 0xC0) != 0x80) {
            return 0;
        }
    }
    return n;
}

/* How many characters s has, as the Go codec counts them (utf8.RuneCountInString): each valid UTF-8 sequence
 * is one, and so is each byte that doesn't begin one (ADR 0021's decision 16, the security review's S4). */
static size_t chars(const char *s)
{
    size_t n = 0;
    for (const unsigned char *p = (const unsigned char *)s; *p; n++) {
        size_t len = utf8_len(p);
        p += len > 0 ? len : 1;
    }
    return n;
}

/* Copies an optional JSON string of at most max_chars characters into dst (size bytes); "" when it's
 * absent. */
static bool read_text(const cJSON *v, char *dst, size_t size, size_t max_chars)
{
    dst[0] = '\0';
    if (v == NULL) {
        return true;
    }
    if (!cJSON_IsString(v)) {
        return false;
    }
    size_t n = strlen(v->valuestring);
    if (n >= size || chars(v->valuestring) > max_chars) {
        return false;
    }
    memcpy(dst, v->valuestring, n + 1);
    return true;
}

/* Whether s is a name: 1-12 of a-z (a screen's, a theme's or an icon's). */
static bool is_name(const char *s)
{
    size_t n = strlen(s);
    return n >= 1 && n <= APP_NAME_MAX && strspn(s, "abcdefghijklmnopqrstuvwxyz") == n;
}

/* Copies an optional name into dst (APP_NAME_MAX + 1 bytes); "" when it's absent or empty. */
static bool read_opt_name(const cJSON *v, char *dst)
{
    dst[0] = '\0';
    if (v == NULL || (cJSON_IsString(v) && v->valuestring[0] == '\0')) {
        return v == NULL || cJSON_IsString(v);
    }
    if (!cJSON_IsString(v) || !is_name(v->valuestring)) {
        return false;
    }
    memcpy(dst, v->valuestring, strlen(v->valuestring) + 1);
    return true;
}

/* Reads an optional word, one of the n words: its index + 1 into out, or 0 when it's absent or empty. */
static bool read_word(const cJSON *v, const char *const *words, size_t n, uint8_t *out)
{
    *out = 0;
    if (v == NULL) {
        return true;
    }
    if (!cJSON_IsString(v)) {
        return false;
    }
    if (v->valuestring[0] == '\0') {
        return true;
    }
    for (size_t i = 0; i < n; i++) {
        if (strcmp(v->valuestring, words[i]) == 0) {
            *out = (uint8_t)(i + 1);
            return true;
        }
    }
    return false;
}

#define COUNT(a) (sizeof(a) / sizeof((a)[0]))

/* The look's words, in the order of their enums in app.h (each enum's 0 is "none" or the first). */
static const char *const s_styles[] = {"text", "badge", "icon", "time", "chip", "track", "clock"};
static const char *const s_tones[] = {"fg", "dim", "hi", "accent", "warn", "live", "bad"};
static const char *const s_sizes[] = {"small", "big", "huge"};
static const char *const s_seg_kinds[] = {"solid", "dash", "dots"};
static const char *const s_mark_kinds[] = {"tick", "end", "ring", "icon"};

static bool read_opt_bool(const cJSON *v, bool *out)
{
    *out = false;
    return v == NULL || read_bool(v, out);
}

/* An optional colour, #rrggbb in either case. */
static bool read_color(const cJSON *v, app_color_t *c)
{
    memset(c, 0, sizeof(*c));
    if (v == NULL) {
        return true;
    }
    if (!cJSON_IsString(v)) {
        return false;
    }
    const char *s = v->valuestring;
    if (s[0] == '\0') {
        return true;
    }
    if (strlen(s) != 7 || s[0] != '#' || strspn(s + 1, "0123456789abcdefABCDEF") != 6) {
        return false;
    }
    c->on = true;
    c->rgb = (uint32_t)strtoul(s + 1, NULL, 16);
    return true;
}

/* A fraction: a number from 0 to 1. The line's raw check (raw_ok) has refused an exponent. */
static bool read_frac(const cJSON *v, float *out)
{
    if (!cJSON_IsNumber(v) || !(v->valuedouble >= 0.0 && v->valuedouble <= 1.0)) {
        return false;
    }
    *out = (float)v->valuedouble;
    return true;
}

static bool read_seg(const cJSON *o, app_seg_t *g)
{
    uint8_t kind;
    int64_t w = 0;
    const cJSON *wv = get(o, "w");
    if (!cJSON_IsObject(o) || !read_frac(get(o, "to"), &g->to) ||
        !read_word(get(o, "kind"), s_seg_kinds, COUNT(s_seg_kinds), &kind) ||
        (wv != NULL && (!read_int(wv, 0, &w) || w > 3)) || !read_word(get(o, "tone"), s_tones, COUNT(s_tones), &g->tone) ||
        !read_color(get(o, "color"), &g->color) || !read_text(get(o, "label"), g->label, sizeof(g->label), APP_TEXT_CHARS)) {
        return false;
    }
    g->kind = kind == 0 ? (uint8_t)APP_SEG_SOLID : (uint8_t)(kind - 1);
    g->w = (uint8_t)w;
    return true;
}

static bool read_mark(const cJSON *o, app_mark_t *m)
{
    uint8_t kind;
    if (!cJSON_IsObject(o) || !read_frac(get(o, "at"), &m->at) ||
        !read_word(get(o, "kind"), s_mark_kinds, COUNT(s_mark_kinds), &kind) || kind == 0 ||
        !read_opt_name(get(o, "icon"), m->icon) || !read_text(get(o, "label"), m->label, sizeof(m->label), APP_TEXT_CHARS)) {
        return false;
    }
    m->kind = (uint8_t)(kind - 1);
    return true;
}

/* A track: at most 12 segments and 12 marks. */
static bool read_track(const cJSON *o, app_track_t *t)
{
    memset(t, 0, sizeof(*t));
    const cJSON *segs = get(o, "segs");
    const cJSON *marks = get(o, "marks");
    const cJSON *item;
    if (!cJSON_IsObject(o) || (segs != NULL && !cJSON_IsArray(segs)) || (marks != NULL && !cJSON_IsArray(marks))) {
        return false;
    }
    cJSON_ArrayForEach(item, segs)
    {
        if (t->n_segs == APP_SEGS_MAX || !read_seg(item, &t->segs[t->n_segs])) {
            return false;
        }
        t->n_segs++;
    }
    cJSON_ArrayForEach(item, marks)
    {
        if (t->n_marks == APP_MARKS_MAX || !read_mark(item, &t->marks[t->n_marks])) {
            return false;
        }
        t->n_marks++;
    }
    return true;
}

/* A cell. Its track, if it has one, goes in its row's (*track); a row has at most one. */
static bool read_cell(const cJSON *o, app_cell_t *c, app_track_t *track, bool *row_has_track)
{
    memset(c, 0, sizeof(*c));
    uint8_t style;
    const cJSON *t = get(o, "track");
    if (!cJSON_IsObject(o) || !read_word(get(o, "style"), s_styles, COUNT(s_styles), &style) || style == 0 ||
        !read_text(get(o, "text"), c->text, sizeof(c->text), APP_TEXT_CHARS) || !read_opt_name(get(o, "icon"), c->icon) ||
        !read_word(get(o, "tone"), s_tones, COUNT(s_tones), &c->tone) ||
        !read_word(get(o, "size"), s_sizes, COUNT(s_sizes), &c->size) || !read_color(get(o, "color"), &c->color) ||
        !read_opt_bool(get(o, "dash"), &c->dash) || !read_opt_bool(get(o, "blink"), &c->blink)) {
        return false;
    }
    c->style = (uint8_t)(style - 1);
    if (t != NULL) {
        if (*row_has_track || !read_track(t, track)) {
            return false; /* a track draws across its row: one a row */
        }
        *row_has_track = c->has_track = true;
    }
    return true;
}

/* A row: 1-6 cells. */
static bool read_row(const cJSON *o, app_card_row_t *r)
{
    memset(r, 0, sizeof(*r));
    const cJSON *cells = get(o, "cells");
    const cJSON *item;
    bool has_track = false;
    if (!cJSON_IsObject(o) || !cJSON_IsArray(cells)) {
        return false;
    }
    cJSON_ArrayForEach(item, cells)
    {
        if (r->n_cells == APP_CELLS_MAX || !read_cell(item, &r->cells[r->n_cells], &r->track, &has_track)) {
            return false;
        }
        r->n_cells++;
    }
    return r->n_cells >= 1;
}

/* A card's action: an id of 1-32 bytes, verb act or ack, and an optional label of 1-12 characters. */
static bool read_action(const cJSON *o, app_card_action_t *a)
{
    const cJSON *verb = get(o, "verb");
    const cJSON *label = get(o, "label");
    if (!cJSON_IsObject(o) || !read_str(get(o, "id"), a->id, 1, APP_ACTION_MAX) || !cJSON_IsString(verb) ||
        !read_text(label, a->label, sizeof(a->label), APP_LABEL_MAX) || (label != NULL && a->label[0] == '\0')) {
        return false;
    }
    if (strcmp(verb->valuestring, "act") == 0) {
        a->verb = APP_VERB_ACT;
    } else if (strcmp(verb->valuestring, "ack") == 0) {
        a->verb = APP_VERB_ACK;
    } else {
        return false;
    }
    return true;
}

#define ORDER_MAX 99 /* a card's order: kit/protocol's MaxOrder */

/* A card's order (ADR 0021's decision 3), optional: where a board row goes among the board's
 * rows, an integer 1 to ORDER_MAX, into out; 0 when it's absent. One that's there but out of range,
 * 0 included, refuses the card, as kit/protocol does. */
static bool read_opt_order(const cJSON *v, uint8_t *out)
{
    int64_t n = 0;
    *out = 0;
    if (v != NULL && (!read_int(v, 1, &n) || n > ORDER_MAX)) {
        return false;
    }
    *out = (uint8_t)n;
    return true;
}

static bool read_card(const cJSON *o, app_card_t *c)
{
    memset(c, 0, sizeof(*c));
    const cJSON *class = get(o, "class");
    const cJSON *lines = get(o, "lines");
    const cJSON *actions = get(o, "actions");
    const cJSON *slot = get(o, "slot");
    const cJSON *rows = get(o, "rows");
    if (!cJSON_IsObject(o) || !read_str(get(o, "id"), c->id, 1, APP_ID_MAX) || !read_screen(get(o, "type"), &c->type) ||
        /* queue, log and drop never leave the host */
        !cJSON_IsString(class) || (strcmp(class->valuestring, "show") != 0 && strcmp(class->valuestring, "interrupt") != 0) ||
        !read_tone(get(o, "tone"), c->tone) || !read_bool(get(o, "stale"), &c->stale) ||
        !read_bool(get(o, "template"), &c->is_template) || !read_int(get(o, "expires"), 1, &c->expires) ||
        !cJSON_IsArray(lines) || !cJSON_IsArray(actions) || cJSON_GetArraySize(actions) > APP_CARD_ACTIONS_MAX ||
        /* phase 2's look, all optional */
        !read_text(get(o, "title"), c->title, sizeof(c->title), APP_TEXT_CHARS) ||
        !read_text(get(o, "note"), c->note, sizeof(c->note), APP_TEXT_CHARS) || !read_opt_name(get(o, "screen"), c->screen) ||
        (slot != NULL && (!cJSON_IsString(slot) || (slot->valuestring[0] != '\0' && strcmp(slot->valuestring, "strip") != 0))) ||
        !read_opt_order(cJSON_GetObjectItem(o, "order"), &c->order) || /* in any ASCII case, as Go's decoder reads it (it has no s or k, which Go folds beyond ASCII) */ (rows != NULL && !cJSON_IsArray(rows))) {
        return false;
    }
    c->strip = slot != NULL && strcmp(slot->valuestring, "strip") == 0;
    c->interrupt = strcmp(class->valuestring, "interrupt") == 0;
    const cJSON *item;
    cJSON_ArrayForEach(item, lines)
    {
        if (c->n_lines == APP_CARD_LINES || !read_str(item, c->lines[c->n_lines], 0, APP_CARD_LINE_MAX)) {
            return false;
        }
        c->n_lines++;
    }
    cJSON_ArrayForEach(item, actions)
    {
        if (!read_action(item, &c->actions[c->n_actions])) {
            return false;
        }
        c->n_actions++;
    }
    cJSON_ArrayForEach(item, rows)
    {
        if (c->n_rows == APP_ROWS_MAX || !read_row(item, &c->rows[c->n_rows])) {
            return false;
        }
        c->n_rows++;
    }
    return c->n_lines >= 1;
}

/* Setup's display: a theme's name, and bright and dim of 0-100. */
static bool read_display(const cJSON *v, app_display_t *d)
{
    int64_t bright, dim;
    const cJSON *theme = get(v, "theme");
    memset(d, 0, sizeof(*d));
    if (!cJSON_IsObject(v) || !cJSON_IsString(theme) || !is_name(theme->valuestring) ||
        !read_int(get(v, "bright"), 0, &bright) || bright > 100 || !read_int(get(v, "dim"), 0, &dim) || dim > 100) {
        return false;
    }
    memcpy(d->theme, theme->valuestring, strlen(theme->valuestring) + 1);
    d->bright = (uint8_t)bright;
    d->dim = (uint8_t)dim;
    d->on = true;
    return true;
}

/* A button map value: next, ack, act:<action of 1-32 bytes> or snooze:<minutes 1-1440, no sign or
 * leading zero>. */
static bool read_binding(const cJSON *v, app_binding_t *b)
{
    memset(b, 0, sizeof(*b));
    if (!cJSON_IsString(v)) {
        return false;
    }
    const char *s = v->valuestring;
    if (strcmp(s, "next") == 0) {
        b->verb = APP_VERB_NEXT;
    } else if (strcmp(s, "ack") == 0) {
        b->verb = APP_VERB_ACK;
    } else if (strncmp(s, "act:", 4) == 0) {
        size_t n = strlen(s + 4);
        if (n < 1 || n > APP_ACTION_MAX) {
            return false;
        }
        b->verb = APP_VERB_ACT;
        memcpy(b->action, s + 4, n + 1);
    } else if (strncmp(s, "snooze:", 7) == 0) {
        const char *d = s + 7;
        size_t n = strlen(d);
        if (n < 1 || n > 4 || d[0] < '1' || d[0] > '9' || strspn(d, "0123456789") != n || atoi(d) > 1440) {
            return false;
        }
        b->verb = APP_VERB_SNOOZE;
        b->mins = (uint16_t)atoi(d);
    } else {
        return false;
    }
    return true;
}

static const char *const s_button_keys[2][2] = {
    [APP_BTN_BOOT] = {"BOOT.short", "BOOT.hold"},
    [APP_BTN_PWR] = {"PWR.short", "PWR.hold"},
};

/* Whether the device may fetch url: https anywhere; plain http only from the device itself, where a
 * test serves the feed (the emulator's fixtures on 127.0.0.1), or in a test build (F23). */
static bool fetchable(const char *url)
{
    if (strncmp(url, "https://", 8) == 0) {
        return true;
    }
    if (strncmp(url, "http://", 7) != 0) {
        return false;
    }
#ifdef CONFIG_LLMBAR_TEST_HOOKS
    return true;
#else
    const char *host = url + 7;
    if (memchr(host, '@', strcspn(host, "/?#")) != NULL) {
        return false; /* userinfo would put another host after what looks like ours (18.1's review, D3) */
    }
    size_t n = strcspn(host, ":/?#");
    static const char *const loopback[] = {"127.0.0.1", "localhost", "[::1]"};
    if (host[0] == '[') {
        n = strcspn(host, "]") + 1;
    }
    for (size_t i = 0; i < sizeof(loopback) / sizeof(loopback[0]); i++) {
        if (strlen(loopback[i]) == n && strncmp(host, loopback[i], n) == 0) {
            return true;
        }
    }
    return false;
#endif
}

static bool read_offline(const cJSON *v, app_offline_t *o)
{
    int64_t every_s;
    if (!cJSON_IsObject(v) || !read_str(get(v, "url"), o->url, 1, APP_URL_MAX) || !fetchable(o->url) ||
        !read_str(get(v, "format"), o->format, 1, APP_FORMAT_MAX) || !read_int(get(v, "every_s"), 1, &every_s) ||
        every_s > UINT32_MAX) {
        return false;
    }
    o->every_s = (uint32_t)every_s;
    o->on = true;
    return true;
}

static bool read_setup(const cJSON *root, msg_t *m)
{
    memset(&m->setup, 0, sizeof(m->setup));
    const cJSON *item;
    const cJSON *screens = get(root, "screens");
    if (!cJSON_IsArray(screens)) {
        return false;
    }
    cJSON_ArrayForEach(item, screens)
    {
        /* 1-4 distinct names: a card type's names that type's screen; any other is an app's own */
        uint8_t n = m->setup.n_screens;
        if (n == APP_SCREENS_MAX || !cJSON_IsString(item) || !is_name(item->valuestring)) {
            return false;
        }
        for (uint8_t j = 0; j < n; j++) {
            if (strcmp(m->setup.screen_names[j], item->valuestring) == 0) {
                return false;
            }
        }
        memcpy(m->setup.screen_names[n], item->valuestring, strlen(item->valuestring) + 1);
        uint8_t screen;
        m->setup.screens[n] = read_screen(item, &screen) ? screen : (uint8_t)APP_SCREEN_NAMED;
        m->setup.n_screens++;
    }
    const cJSON *buttons = get(root, "buttons");
    if (m->setup.n_screens == 0 || !cJSON_IsObject(buttons)) {
        return false;
    }
    cJSON_ArrayForEach(item, buttons)
    {
        bool known = false;
        for (int btn = 0; btn < 2; btn++) {
            for (int hold = 0; hold < 2; hold++) {
                if (strcmp(item->string, s_button_keys[btn][hold]) == 0) {
                    known = read_binding(item, &m->setup.buttons[btn][hold]);
                }
            }
        }
        if (!known) {
            return false;
        }
    }
    const cJSON *offline = get(root, "offline");
    if (offline != NULL && !read_offline(offline, &m->setup.offline)) {
        return false;
    }
    const cJSON *credits = get(root, "credits");
    if (!cJSON_IsArray(credits)) {
        return false;
    }
    cJSON_ArrayForEach(item, credits)
    {
        if (m->setup.n_credits == APP_CREDITS_MAX ||
            !read_str(item, m->setup.credits[m->setup.n_credits], 1, APP_CREDIT_LEN_MAX)) {
            return false;
        }
        m->setup.n_credits++;
    }
    const cJSON *display = get(root, "display");
    return display == NULL || read_display(display, &m->setup.display);
}

/* The protocol's deepest nesting (F23; lane fw's review, item 6): with phase 2's look, a track's
 * segment or mark, in the track's segs or marks, in the track, in the cell, in the row's cells, in
 * the row, in the card's rows, in the card, in the line. Phase 1's was 4, a card's action. */
#define MAX_DEPTH 9

/* The next character of the key at *p, folded as Go's decoder folds a key to match it to a field, and *p moved past
 * it: an ASCII letter in lower case; the long s (U+017F, UTF-8 C5 BF) as 's' and the Kelvin sign (U+212A, E2 84 AA) as
 * 'k', the only two runes beyond ASCII that fold to an ASCII letter (TestOnlyLongSAndKelvinFoldToASCII, in Go); any
 * other byte as itself. */
static unsigned char next_folded(const unsigned char **p)
{
    const unsigned char *c = *p;
    if (c[0] == 0xC5 && c[1] == 0xBF) {
        *p += 2;
        return 's';
    }
    if (c[0] == 0xE2 && c[1] == 0x84 && c[2] == 0xAA) {
        *p += 3;
        return 'k';
    }
    *p += 1;
    return (c[0] >= 'A' && c[0] <= 'Z') ? (unsigned char)(c[0] - 'A' + 'a') : c[0];
}

/* Whether the keys a and b are one key to Go's decoder, which matches a key to a field whatever its case, as
 * strings.EqualFold folds it: "order" and "Order", or "stale" and "ſtale". Every field's name is ASCII, so this folds
 * what can fold to ASCII; other letters beyond it are compared as they are, and such keys name no field. */
static bool same_key(const char *a, const char *b)
{
    const unsigned char *pa = (const unsigned char *)a, *pb = (const unsigned char *)b;
    while (*pa != '\0' && *pb != '\0') {
        if (next_folded(&pa) != next_folded(&pb)) {
            return false;
        }
    }
    return *pa == *pb;
}

/* Whether no object in the tree v has a key twice, as Go's codec refuses: Go's decoder reads a key whatever its case
 * (same_key) and keeps the last of two, while the bar reads most keys exactly, and "order" in any ASCII case, so it
 * would read the other (the code review's C9 and C36). The depth is at most MAX_DEPTH, which raw_ok has checked. */
static bool no_key_twice(const cJSON *v)
{
    for (const cJSON *a = v->child; a != NULL; a = a->next) {
        if (cJSON_IsObject(v)) {
            for (const cJSON *b = a->next; b != NULL; b = b->next) {
                if (same_key(a->string, b->string)) {
                    return false;
                }
            }
        }
        if ((cJSON_IsObject(a) || cJSON_IsArray(a)) && !no_key_twice(a)) {
            return false;
        }
    }
    return true;
}

/* What cJSON lets through and the protocol doesn't: a null anywhere, a number with an exponent, a
 * number with a fraction but a segment's to and a mark's at (every other number is an integer), a raw
 * control byte in a string, and nesting deeper than MAX_DEPTH, which would have cJSON recurse that
 * deep on the core's stack. */
static bool raw_ok(const char *data, size_t len)
{
    bool in_str = false;
    int depth = 0;
    size_t str = 0, str_len = 0; /* the latest string's bytes, without its quotes */
    size_t key = 0, key_len = 0; /* the key of the value being read: the string before the latest : */
    for (size_t i = 0; i < len; i++) {
        unsigned char c = (unsigned char)data[i];
        if (in_str) {
            if (c == '\\') {
                i++; /* the escaped byte */
            } else if (c == '"') {
                in_str = false;
                str_len = i - str;
            } else if (c < 0x20) {
                return false;
            }
        } else if (c == '"') {
            in_str = true;
            str = i + 1;
        } else if (c == '{' || c == '[') {
            if (++depth > MAX_DEPTH) {
                return false;
            }
        } else if (c == '}' || c == ']') {
            depth--;
        } else if (c == ':') {
            key = str;
            key_len = str_len;
        } else if (c == '0' && i + 1 < len && data[i + 1] >= '0' && data[i + 1] <= '9' &&
                   !(i > 0 && ((data[i - 1] >= '0' && data[i - 1] <= '9') || data[i - 1] == '.'))) {
            return false; /* a number has no leading zero (JSON's rule, which cJSON lets through) */
        } else if (c == 'n' || ((c == 'e' || c == 'E') && i > 0 && data[i - 1] >= '0' && data[i - 1] <= '9')) {
            return false; /* outside strings, n begins only null, and a digit's e only an exponent */
        } else if (c == '.' && !(key_len == 2 && (memcmp(data + key, "to", 2) == 0 || memcmp(data + key, "at", 2) == 0))) {
            return false; /* outside strings, . is only a number's: a fraction is only a to's or an at's */
        }
    }
    return true;
}

/* A time line's optional utc_offset_s (the code review's C2): whole minutes within 14 h either way, or 0 when it's
 * absent, as Go's codec has it. */
static bool read_utc_offset(const cJSON *v, int32_t *out)
{
    *out = 0;
    if (v == NULL) {
        return true;
    }
    int64_t off;
    if (!read_int(v, -APP_UTC_OFFSET_MAX, &off) || off > APP_UTC_OFFSET_MAX || off % 60 != 0) {
        return false;
    }
    *out = (int32_t)off;
    return true;
}

bool codec_read(const char *data, size_t len, msg_t *m)
{
    if (len > APP_LINE_MAX || !raw_ok(data, len)) {
        return false; /* a longer line is dropped whole, before it's parsed (R9.1) */
    }
    const char *end = NULL;
    cJSON *root = cJSON_ParseWithLengthOpts(data, len, &end, false);
    if (root == NULL) {
        return false;
    }
    bool ok = cJSON_IsObject(root) && no_key_twice(root);
    for (const char *p = end; ok && p < data + len; p++) {
        ok = *p == ' ' || *p == '\t' || *p == '\r' || *p == '\n'; /* one object, and nothing after it */
    }
    const cJSON *t = get(root, "t");
    if (!ok || !cJSON_IsString(t)) {
        ok = false;
    } else if (strcmp(t->valuestring, "card") == 0) {
        m->kind = MSG_CARD;
        ok = read_card(get(root, "card"), &m->card);
    } else if (strcmp(t->valuestring, "setup") == 0) {
        m->kind = MSG_SETUP;
        ok = read_setup(root, m);
    } else if (strcmp(t->valuestring, "time") == 0) {
        m->kind = MSG_TIME;
        ok = read_int(get(root, "unix"), 1, &m->unix_s) && read_utc_offset(get(root, "utc_offset_s"), &m->utc_offset_s);
    } else if (strcmp(t->valuestring, "clear") == 0) {
        m->kind = MSG_CLEAR;
        ok = read_str(get(root, "id"), m->card.id, 1, APP_ID_MAX);
    } else {
        ok = false;
    }
    cJSON_Delete(root);
    return ok;
}

/* ---- Pairing's prov_set (internal/link/testdata/provisioning/README.md's rules) ---- */

#define PROV_LINE_MAX 512 /* a @P line's bytes, "@P " included */
#define NAME_MAX_LEN 24   /* the device's name */
#define ALNUM "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

/* Whether every byte of s is in set. */
static bool all_in(const char *s, const char *set)
{
    return strspn(s, set) == strlen(s);
}

/* No two members of object o share a name: Go keeps the last of two and cJSON the first. */
static bool unique_keys(const cJSON *o)
{
    for (const cJSON *a = o->child; a != NULL; a = a->next) {
        for (const cJSON *b = a->next; b != NULL; b = b->next) {
            if (strcmp(a->string, b->string) == 0) {
                return false;
            }
        }
    }
    return true;
}

/* An OpenSSH ed25519 public key and nothing else: "ssh-ed25519 <base64>", whose blob is the type and
 * a 32-byte key (design D4). Adapted from herdr-pager's pairing.c. */
static bool ed25519_public(const char *key)
{
    static const char prefix[] = "ssh-ed25519 ";
    static const unsigned char want[] = {0, 0, 0, 11, 's', 's', 'h', '-', 'e', 'd', '2', '5', '5', '1', '9', 0, 0, 0, 32};
    if (strncmp(key, prefix, sizeof(prefix) - 1) != 0) {
        return false;
    }
    const char *b64 = key + sizeof(prefix) - 1;
    unsigned char blob[64];
    size_t n;
    return *b64 != '\0' && all_in(b64, ALNUM "+/=") &&
           mbedtls_base64_decode(blob, sizeof(blob), &n, (const unsigned char *)b64, strlen(b64)) == 0 &&
           n == sizeof(want) + 32 && memcmp(blob, want, sizeof(want)) == 0;
}

/* A network's password: empty (open), a passphrase of 8-63 printable ASCII, or 64 hex digits. */
static bool valid_pass(const char *p)
{
    size_t len = strlen(p);
    if (len == 64) {
        return all_in(p, "0123456789abcdefABCDEF");
    }
    if (len != 0 && (len < 8 || len > 63)) {
        return false;
    }
    for (; *p; p++) {
        if (*p < 0x20 || *p > 0x7e) {
            return false;
        }
    }
    return true;
}

static bool read_net(const cJSON *net, app_prov_set_t *p)
{
    return cJSON_IsObject(net) && unique_keys(net) &&
           read_str(get(net, "ssid"), p->nets[p->n_nets].ssid, 1, APP_SSID_MAX) &&
           read_str(get(net, "pass"), p->nets[p->n_nets].pass, 0, APP_PASS_MAX) && valid_pass(p->nets[p->n_nets].pass);
}

/* A prov_offer's keys, every one but t (task 17.0g): nothing secret. */
static bool read_prov_offer(const cJSON *root, app_prov_offer_t *o)
{
    char name[NAME_MAX_LEN + 1];
    int64_t port;
    if (!read_str(get(root, "name"), name, 1, NAME_MAX_LEN) || !all_in(name, ALNUM "._-") || !strchr(ALNUM, name[0]) ||
        !read_str(get(root, "host"), o->host, 1, APP_HOST_NAME_MAX) || !all_in(o->host, ALNUM ".:-") ||
        !read_int(get(root, "port"), 1, &port) || port > 65535 ||
        !read_str(get(root, "host_key"), o->host_key, 1, APP_KEY_MAX) || !ed25519_public(o->host_key) ||
        !read_str(get(root, "host_name"), o->host_name, 1, APP_HOST_NAME_MAX)) {
        return false;
    }
    snprintf(o->port, sizeof(o->port), "%u", (unsigned)(uint16_t)port);
    return true;
}

/* A prov_set's keys, every one but t: the host key, and the networks. */
static bool read_prov_set(const cJSON *root, app_prov_set_t *p)
{
    const cJSON *wifi = get(root, "wifi");
    if (!read_str(get(root, "host_key"), p->host_key, 1, APP_KEY_MAX) || !ed25519_public(p->host_key) ||
        !cJSON_IsArray(wifi) || cJSON_GetArraySize(wifi) < 1 || cJSON_GetArraySize(wifi) > APP_NETS_MAX) {
        return false;
    }
    const cJSON *net;
    cJSON_ArrayForEach(net, wifi)
    {
        if (!read_net(net, p)) {
            return false;
        }
        p->n_nets++;
    }
    p->n_nets_text[0] = (char)('0' + p->n_nets); /* 1-4: one digit */
    p->n_nets_text[1] = '\0';
    return true;
}

/* Parses a @P line from the tool: one JSON object with no key twice, in at most 512 bytes, and
 * nothing after it. NULL if it isn't one; else the caller deletes it. */
static cJSON *parse_prov(const char *data, size_t len)
{
    if (len > PROV_LINE_MAX || len < 3 || memcmp(data, "@P ", 3) != 0 || !raw_ok(data + 3, len - 3)) {
        return NULL;
    }
    const char *end = NULL;
    cJSON *root = cJSON_ParseWithLengthOpts(data + 3, len - 3, &end, false);
    if (root == NULL) {
        return NULL;
    }
    bool ok = cJSON_IsObject(root) && unique_keys(root);
    for (const char *c = end; ok && c < data + len; c++) {
        ok = *c == ' ' || *c == '\t' || *c == '\r' || *c == '\n'; /* one object, and nothing after it */
    }
    if (!ok) {
        cJSON_Delete(root);
        return NULL;
    }
    return root;
}

/* Whether root's t is the string want. */
static bool prov_t_is(const cJSON *root, const char *want)
{
    const cJSON *t = get(root, "t");
    return cJSON_IsString(t) && strcmp(t->valuestring, want) == 0;
}

app_prov_kind_t codec_prov_kind(const char *data, size_t len)
{
    cJSON *root = parse_prov(data, len);
    app_prov_kind_t kind = root == NULL                   ? APP_PROV_OTHER
                           : prov_t_is(root, "prov_offer") ? APP_PROV_OFFER
                           : prov_t_is(root, "prov_set")   ? APP_PROV_SET
                           : prov_t_is(root, "pair_again") ? APP_PROV_PAIR_AGAIN
                                                           : APP_PROV_OTHER;
    cJSON_Delete(root);
    return kind;
}

bool codec_prov_offer(const char *data, size_t len, app_prov_offer_t *o)
{
    memset(o, 0, sizeof(*o));
    cJSON *root = parse_prov(data, len);
    bool ok = root != NULL && prov_t_is(root, "prov_offer") && read_prov_offer(root, o);
    if (!ok) {
        memset(o, 0, sizeof(*o));
    }
    cJSON_Delete(root);
    return ok;
}

bool codec_prov_set(const char *data, size_t len, app_prov_set_t *p)
{
    memset(p, 0, sizeof(*p));
    cJSON *root = parse_prov(data, len);
    bool ok = root != NULL && prov_t_is(root, "prov_set") && read_prov_set(root, p);
    if (!ok) {
        memset(p, 0, sizeof(*p)); /* no password of a refused line is kept */
    }
    cJSON_Delete(root);
    return ok;
}

/* ---- Writing ---- */

typedef struct {
    char *buf;
    size_t size, len;
    bool full;
} writer_t;

static void put(writer_t *w, const char *s, size_t n)
{
    if (w->full || w->len + n >= w->size) {
        w->full = true;
        return;
    }
    memcpy(w->buf + w->len, s, n);
    w->len += n;
    w->buf[w->len] = '\0';
}

static void put_raw(writer_t *w, const char *s)
{
    put(w, s, strlen(s));
}

/* A JSON string, quoted: " and \ escaped, control bytes as \n, \r, \t or \u00XX, the rest as is. */
static void put_str(writer_t *w, const char *s)
{
    put(w, "\"", 1);
    for (; *s; s++) {
        unsigned char c = (unsigned char)*s;
        char esc[8];
        if (c == '"' || c == '\\') {
            esc[0] = '\\';
            esc[1] = (char)c;
            put(w, esc, 2);
        } else if (c == '\n') {
            put(w, "\\n", 2);
        } else if (c == '\r') {
            put(w, "\\r", 2);
        } else if (c == '\t') {
            put(w, "\\t", 2);
        } else if (c < 0x20) {
            snprintf(esc, sizeof(esc), "\\u%04x", c);
            put(w, esc, 6);
        } else {
            put(w, (const char *)s, 1);
        }
    }
    put(w, "\"", 1);
}

size_t codec_verb(const app_binding_t *b, const char *card, char *buf, size_t size)
{
    writer_t w = {.buf = buf, .size = size};
    char mins[8];
    switch ((app_verb_t)b->verb) {
    case APP_VERB_NEXT:
        put_raw(&w, "{\"t\":\"verb\",\"verb\":\"next\"}");
        break;
    case APP_VERB_ACK:
        put_raw(&w, "{\"t\":\"verb\",\"verb\":\"ack\",\"card\":");
        put_str(&w, card);
        put_raw(&w, "}");
        break;
    case APP_VERB_ACT:
        put_raw(&w, "{\"t\":\"verb\",\"verb\":\"act\",\"card\":");
        put_str(&w, card);
        put_raw(&w, ",\"action\":");
        put_str(&w, b->action);
        put_raw(&w, "}");
        break;
    case APP_VERB_SNOOZE:
        snprintf(mins, sizeof(mins), "%u", (unsigned)b->mins);
        put_raw(&w, "{\"t\":\"verb\",\"verb\":\"snooze\",\"mins\":");
        put_raw(&w, mins);
        put_raw(&w, "}");
        break;
    case APP_VERB_NONE:
        return 0;
    }
    return w.full ? 0 : w.len;
}

size_t codec_hello(const char *fw, const app_caps_t *caps, char *buf, size_t size)
{
    writer_t w = {.buf = buf, .size = size};
    char num[8];
    put_raw(&w, "{\"t\":\"hello\",\"fw\":");
    put_str(&w, fw);
    snprintf(num, sizeof(num), "%u", (unsigned)caps->lines);
    put_raw(&w, ",\"caps\":{\"lines\":");
    put_raw(&w, num);
    put_raw(&w, ",\"chars\":[");
    for (uint8_t i = 0; i < caps->lines; i++) {
        snprintf(num, sizeof(num), i == 0 ? "%u" : ",%u", (unsigned)caps->chars[i]);
        put_raw(&w, num);
    }
    if (caps->width_px[0] != 0) { /* the real width: both, or neither (ADR 0020) */
        put_raw(&w, "],\"width_px\":[");
        for (uint8_t i = 0; i < caps->lines; i++) {
            snprintf(num, sizeof(num), i == 0 ? "%u" : ",%u", (unsigned)caps->width_px[i]);
            put_raw(&w, num);
        }
        put_raw(&w, "],\"advances\":[");
        for (int i = 0; i < APP_N_ADVANCES; i++) {
            snprintf(num, sizeof(num), i == 0 ? "%u" : ",%u", (unsigned)caps->advances[i]);
            put_raw(&w, num);
        }
    }
    /* Phase 2: it draws a card's rows, in the three themes built into it (its design D30). */
    put_raw(&w, "],\"buttons\":[\"BOOT\",\"PWR\"],\"audio\":\"tone\",\"mic\":false,\"cells\":true,"
                "\"themes\":[\"platform\",\"tracker\",\"map\"]}}");
    return w.full ? 0 : w.len;
}

size_t codec_status(uint32_t heap, int8_t rssi, bool offline, char *buf, size_t size)
{
    int n = snprintf(buf, size, "{\"t\":\"status\",\"heap\":%lu,\"rssi\":%d,\"offline\":%s}", (unsigned long)heap,
                     (int)rssi, offline ? "true" : "false");
    return n < 0 || (size_t)n >= size ? 0 : (size_t)n;
}

size_t codec_prov_hello(const char *fw, const char *pubkey, const char *state, char *buf, size_t size)
{
    writer_t w = {.buf = buf, .size = size};
    put_raw(&w, "@P {\"t\":\"prov_hello\",\"fw\":");
    put_str(&w, fw);
    put_raw(&w, ",\"pubkey\":");
    put_str(&w, pubkey);
    put_raw(&w, ",\"state\":");
    put_str(&w, state);
    put_raw(&w, "}");
    return w.full ? 0 : w.len;
}
