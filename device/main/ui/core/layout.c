/* The layout (layout.h): the render model into boxes in dots, after the approved mockup's screens
 * (mockup/assets/bar.js) and design §The layout, in dots.
 *
 * The board: up to three rows, their caps' tops at y = 1, 11 and 21, from x = 2 to 159, over the strip
 * (y = 29-42). A row's cells go left to right; its trailing time, clock and icon cells go right to left
 * from the right edge, so a time ends at dot 159, and text that doesn't fit before them is cut with an
 * ellipsis. The strip holds the strip slot's card: its first row in small type and its track at
 * x = 2-87, its labelled actions as buttons at the right. A tapped row's actions and × take the strip as
 * an action bar, the row's card's note on its left. The buttons are the render model's (app_strip_t).
 */
#include "layout.h"

#include <math.h>
#include <stdio.h>
#include <string.h>

#include "dotfont.h"

#define ROW_X0 2      /* a board row's first dot */
#define ROW_X1 160    /* ... and the dot after its last: a time ends at 159 */
#define ROW_Y0 1      /* the first row's cap top */
#define ROW_PITCH 10  /* rows' cap tops are 10 dots apart */
#define ROWS_MAX 3
#define STRIP_Y 29
#define STRIP_H 14    /* 56 px: the kit's touch target */
#define STRIP_X1 88   /* the strip's text ends before it (design: x = 2-88) */
#define STRIP_BTN_X0 89 /* the strip's buttons start no further left */
#define STRIP_TRACK_X1 3
#define STRIP_TRACK_X2 86
#define BADGE_W 25
#define BADGE_H 9
#define CHIP_W 3
#define CHIP_H 9
#define GAP 3         /* between cells */
#define GAP_CHIP 7    /* before a chip that isn't first: it starts a group */
#define GAP_AFTER_CHIP 2
#define GAP_RIGHT 5   /* between the right-hand cells */
#define GAP_ICON 2    /* between an icon and its text */
#define STRIP_BTN_W 22 /* a strip button's narrowest */
#define STRIP_BTN_GAP 1
#define ACTION_BTN_W 30 /* an action bar's button's narrowest, in the big font */
#define ACTION_BTN_GAP 2
#define CLOSE_BTN_W 18  /* ×, in the big font: the mockup's */
#define SEG_W 2       /* a segment's default width */
#define TITLE_Y 1     /* the title row's cap top (y = 0-7, other screens) */
#define TITLE_H 8
#define BODY_Y 10     /* the body's first cap top under a title (design: 10 and 20) */
#define BODY_Y_BARE 1 /* ... and on a screen with no title row: an interrupt's without a title (the mockup's leave) */
#define HUGE_GAP 6    /* after a huge cell, which takes the body's rows on the left: the rest take the column after */
#define TRACK_LINE 6  /* a track's line is this far under its row's cap top: its marks' labels go over it */
#define TRACK_INSET 2 /* a track's ends are this far in from its room, so an end mark or a ring fits */
#define TRACK_END_GAP 2 /* between an icon at a track's end and the line: it's beside the line, not on it */
#define INLINE_TRACK_W 23 /* a track among other cells: a short line (the mockup's tube lines, x = 2-24) */
#define INLINE_TRACK_LINE 2 /* ... its line this far under the row's cap top */
#define CREDITS_Y 13  /* the credits after the first, small, 7 apart (the mockup's credits) */
#define CREDITS_PITCH 7
#define NOTE_Y (STRIP_Y + 4) /* a note in the action bar, small */
#define SMALL_LINE_DROP 1 /* a line in the small dots, in a body with no title: its cap this far under its row's (ADR
                             0021's decision 1) */
#define SMALL_LINE_PITCH 7 /* ... and under a title: the lines' caps' tops 7 apart, at 10, 17 and 24, so a card's
                              three fit above the strip (the owner's choice for the pre-board review's B1, 2026-11-16) */

/* A blinking cell is unlit in the blink's unlit seconds (R7.7): the render model's blink_off, for this layout. */
static bool s_blink_off;
/* The host's offset from UTC, the render model's utc_offset_s, for this layout: a clock reads local time (C2). */
static int32_t s_utc_offset_s;
/* The body being laid out is a notice's, brief's or answer's: its lines, the text cells of the body's own (big) size or
 * the card's lines when it has no rows, are drawn in the small dot font (ADR 0021's decision 1), so a line hello's caps
 * let through fits whole. */
static bool s_small_lines;
/* ... each line's cap this far under its row's: SMALL_LINE_DROP, or 0 under a title, where the lines are
 * SMALL_LINE_PITCH apart. */
static int s_small_drop;
/* The rows being laid out are an app's own screen's three (lay_list_screen): every cell in the small dots, and an icon
 * with its foot on theirs (icon_y), so each row stays in its SMALL_LINE_PITCH and the third above the strip (F10). */
static bool s_small_rows;
/* A row less a cell, or with its tones or sizes changed: 5,484 bytes, too big for the stack of the task that
 * renders (the glue's llmbar_app, 8 KB), so every copy of a row is this one. */
static app_card_row_t s_row;

static const char ELLIPSIS[] = "\xe2\x80\xa6"; /* U+2026 */

/* ---- text ---- */

static const dotfont_t *font_of(ui_size_t size)
{
    return size == UI_SIZE_SMALL ? &dotfont_small : &dotfont_big;
}

int ui_text_w(const char *text, ui_size_t size)
{
    const dotfont_t *f = font_of(size);
    int k = size == UI_SIZE_HUGE ? 2 : 1, w = 0;
    uint32_t cp;
    while ((cp = dotfont_next(&text)) != 0) {
        w += (dotfont_glyph(f, cp)->w + f->gap) * k;
    }
    return w > 0 ? w - f->gap * k : 0;
}

int ui_icon_w(const char *name)
{
    const dotfont_icon_t *ic = name[0] != '\0' ? dotfont_icon(name) : NULL;
    return ic != NULL ? ic->w : 0;
}

void ui_measure_dots(app_caps_t *caps)
{
    int widest = 0;
    for (uint32_t c = 0x20; c < 0x20 + APP_N_ADVANCES; c++) {
        int adv = (dotfont_glyph(&dotfont_small, c)->w + dotfont_small.gap) * UI_DOT_PX;
        caps->advances[c - 0x20] = (uint8_t)adv;
        widest = adv > widest ? adv : widest;
    }
    int width = (ROW_X1 - ROW_X0) * UI_DOT_PX; /* a card row's room: 158 dots, 632 px */
    caps->lines = APP_CARD_LINES;
    for (int i = 0; i < APP_CARD_LINES; i++) {
        caps->chars[i] = (uint8_t)(widest > 0 ? width / widest : 0);
        caps->width_px[i] = (uint16_t)width;
    }
}

/* Copies text into out (APP_TEXT_MAX + 1 bytes), cut to fit max_w dots in size: whole glyphs come off the
 * end until what's left, with an ellipsis, fits; then trailing spaces go, and the ellipsis is added. Not
 * even an ellipsis fitting gives "". Returns its width. */
static int fit(const char *text, ui_size_t size, int max_w, char out[APP_TEXT_MAX + 1])
{
    snprintf(out, APP_TEXT_MAX + 1, "%s", text);
    int w = ui_text_w(out, size);
    if (w <= max_w) {
        return w;
    }
    char buf[APP_TEXT_MAX + sizeof(ELLIPSIS)];
    size_t len = strlen(out);
    while (len > 0) {
        do { /* off with the last code point */
            len--;
        } while (len > 0 && ((unsigned char)out[len] & 0xc0) == 0x80);
        memcpy(buf, out, len);
        memcpy(buf + len, ELLIPSIS, sizeof(ELLIPSIS));
        /* it must fit out's bytes too: a text of APP_TEXT_MAX bytes less one ASCII glyph has no room for "…" */
        if (len + sizeof(ELLIPSIS) <= APP_TEXT_MAX + 1 && ui_text_w(buf, size) <= max_w) {
            break;
        }
    }
    while (len > 0 && (out[len - 1] == ' ' || out[len - 1] == '\t')) {
        len--;
    }
    memcpy(buf, out, len);
    memcpy(buf + len, ELLIPSIS, sizeof(ELLIPSIS));
    if (ui_text_w(buf, size) > max_w) {
        out[0] = '\0';
        return 0;
    }
    memcpy(out, buf, len + sizeof(ELLIPSIS)); /* len + 3 bytes and the NUL: at most APP_TEXT_MAX + 1 */
    return ui_text_w(out, size);
}

/* Records in l one of a card's lines, w dots wide, that the layout cut to room dots, for the UI to log (ADR 0020: the
 * host measures a card's lines by their width, so a cut one is worth knowing about). A line or a body row with no room
 * at all, below the strip's top, is recorded with room 0: the whole of it runs over. */
static void add_cut(ui_layout_t *l, int w, int room)
{
    if (l->n_cuts < UI_CUTS_MAX) {
        l->cuts[l->n_cuts].over = (int16_t)(w - room);
        l->cuts[l->n_cuts].room = (int16_t)room;
        l->n_cuts++;
    }
}

/* fit, for one of a card's lines: a cut is recorded in l (add_cut). */
static int fit_line(ui_layout_t *l, const char *text, ui_size_t size, int max_w, char out[APP_TEXT_MAX + 1])
{
    int w = ui_text_w(text, size);
    if (w > max_w) {
        add_cut(l, w, max_w);
    }
    return fit(text, size, max_w, out);
}

/* ---- boxes and targets ---- */

static ui_ink_t ink_role(ui_ink_role_t role)
{
    return (ui_ink_t){.role = (uint8_t)role};
}

/* ink_of turns a cell's tone into an ink role by value: the tones fg to bad are the first inks, in the same order. */
_Static_assert(APP_CELL_TONE_FG == (int)UI_INK_FG && APP_CELL_TONE_DIM == (int)UI_INK_DIM &&
                   APP_CELL_TONE_HI == (int)UI_INK_HI && APP_CELL_TONE_ACCENT == (int)UI_INK_ACCENT &&
                   APP_CELL_TONE_WARN == (int)UI_INK_WARN && APP_CELL_TONE_LIVE == (int)UI_INK_LIVE &&
                   APP_CELL_TONE_BAD == (int)UI_INK_BAD,
               "app_cell_tone_t's fg to bad and ui_ink_role_t's must match");

/* A cell's or a segment's ink: its colour, else its tone, else dflt. */
static ui_ink_t ink_of(uint8_t tone, const app_color_t *color, ui_ink_role_t dflt)
{
    if (color != NULL && color->on) {
        return (ui_ink_t){.role = UI_INK_RGB, .rgb = color->rgb};
    }
    return ink_role(tone != APP_CELL_TONE_NONE && tone <= APP_CELL_TONE_BAD ? (ui_ink_role_t)tone : dflt);
}

static ui_box_t *add(ui_layout_t *l, ui_box_kind_t kind, int x, int y, int w, int h, ui_ink_t ink)
{
    if (l->n_boxes == UI_BOXES_MAX) {
        return NULL;
    }
    ui_box_t *b = &l->boxes[l->n_boxes++];
    memset(b, 0, sizeof(*b));
    b->kind = (uint8_t)kind;
    b->x = (int16_t)x;
    b->y = (int16_t)y;
    b->w = (int16_t)w;
    b->h = (int16_t)h;
    b->ink = ink;
    return b;
}

/* A text box for text already fitted; nothing for "". */
static void add_text(ui_layout_t *l, int x, int y, const char *text, ui_size_t size, ui_ink_t ink)
{
    if (text[0] == '\0') {
        return;
    }
    int cap = size == UI_SIZE_SMALL ? dotfont_small.cap : dotfont_big.cap * (size == UI_SIZE_HUGE ? 2 : 1);
    ui_box_t *b = add(l, UI_BOX_TEXT, x, y, ui_text_w(text, size), cap, ink);
    if (b != NULL) {
        b->size = (uint8_t)size;
        snprintf(b->text, sizeof(b->text), "%s", text);
    }
}

static void add_target(ui_layout_t *l, ui_target_kind_t kind, int index, int x, int y, int w, int h)
{
    if (l->n_targets == UI_TARGETS_MAX) {
        return;
    }
    l->targets[l->n_targets++] = (ui_target_t){
        .kind = (uint8_t)kind, .index = (uint8_t)index, .x = (int16_t)x, .y = (int16_t)y, .w = (int16_t)w, .h = (int16_t)h};
}

const ui_target_t *ui_target_at(const ui_layout_t *l, int x, int y)
{
    for (int i = l->n_targets - 1; i >= 0; i--) { /* the last laid out is on top */
        const ui_target_t *t = &l->targets[i];
        if (x >= t->x && x < t->x + t->w && y >= t->y && y < t->y + t->h) {
            return t;
        }
    }
    return NULL;
}

/* ---- cells ---- */

static ui_size_t size_of(const app_cell_t *c, ui_size_t dflt)
{
    switch (c->size) {
    case APP_SIZE_SMALL:
        return UI_SIZE_SMALL;
    case APP_SIZE_BIG:
        return UI_SIZE_BIG;
    case APP_SIZE_HUGE:
        return UI_SIZE_HUGE;
    default:
        return dflt;
    }
}

/* The text a clock cell shows: the host's local time now, its Unix time plus its offset from UTC, as HH:MM; "" while
 * it's unknown. */
static void clock_text(const ui_now_t *now, char out[8])
{
    out[0] = '\0';
    if (now != NULL && now->clock_known) {
        int64_t local = now->unix_s + s_utc_offset_s;
        int64_t mins = ((local / 60) % 1440 + 1440) % 1440;
        snprintf(out, 8, "%02d:%02d", (int)(mins / 60), (int)(mins % 60));
    }
}

/* What a text-like cell reads: its text, or a clock's time. */
static const char *cell_text(const app_cell_t *c, const ui_now_t *now, char clock[8])
{
    if (c->style == APP_STYLE_CLOCK) {
        clock_text(now, clock);
        return clock;
    }
    return c->text;
}

static ui_ink_role_t default_ink(const app_cell_t *c)
{
    return c->style == APP_STYLE_TIME ? UI_INK_TIME : UI_INK_FG;
}

/* A text-like cell's ink: its tone, else dflt; none while it blinks unlit, so it's measured but not drawn. */
static ui_ink_t cell_ink(const app_cell_t *c, ui_ink_role_t dflt)
{
    return c->blink && s_blink_off ? ink_role(UI_INK_NONE) : ink_of(c->tone, NULL, dflt);
}

/* The top of icon name, beside text whose cap's top is y: y; in a list screen's small rows, the icon's foot on the
 * small dots' foot, so one taller than their caps stays in its row (s_small_rows). */
static int icon_y(const char *name, int y)
{
    return s_small_rows ? y + dotfont_small.cap - dotfont_icon(name)->h : y;
}

static bool is_right(const app_cell_t *c)
{
    return c->style == APP_STYLE_TIME || c->style == APP_STYLE_CLOCK || c->style == APP_STYLE_ICON;
}

/* Lays out a right-hand cell ending before dot x1, its cap's top at y. Returns its first dot. */
static int lay_right(ui_layout_t *l, const app_cell_t *c, int x1, int y, ui_size_t dflt, const ui_now_t *now)
{
    char clock[8], text[APP_TEXT_MAX + 1];
    ui_size_t size = size_of(c, dflt);
    ui_ink_t ink = cell_ink(c, default_ink(c));
    snprintf(text, sizeof(text), "%s", cell_text(c, now, clock));
    int x = x1 - ui_text_w(text, size);
    add_text(l, x, y, text, size, ink);
    if (c->style == APP_STYLE_ICON) {
        int iw = ui_icon_w(c->icon);
        if (iw > 0) {
            x -= iw + (text[0] != '\0' ? GAP_ICON : 0);
            ui_box_t *b = add(l, UI_BOX_ICON, x, icon_y(c->icon, y), iw, dotfont_icon(c->icon)->h, ink);
            if (b != NULL) {
                snprintf(b->text, sizeof(b->text), "%s", c->icon);
            }
        }
    }
    return x;
}

static void lay_track(ui_layout_t *l, const app_track_t *t, int x1, int x2, int y);

/* Lays out a left-hand cell at dot x, with room up to (not including) dot limit; track is its row's. Returns its
 * width. */
static int lay_left(ui_layout_t *l, const app_cell_t *c, const app_track_t *track, int x, int limit, int y,
                    ui_size_t dflt, const ui_now_t *now)
{
    char clock[8], text[APP_TEXT_MAX + 1];
    ui_size_t size = size_of(c, dflt);
    switch (c->style) {
    case APP_STYLE_BADGE: {
        ui_box_t *b = add(l, UI_BOX_BADGE, x, y - 1, BADGE_W, BADGE_H, ink_of(c->tone, &c->color, UI_INK_BADGE));
        if (b != NULL) {
            b->size = UI_SIZE_BIG;
            fit(c->text, UI_SIZE_BIG, BADGE_W - 2, b->text);
        }
        return BADGE_W;
    }
    case APP_STYLE_CHIP: {
        ui_box_t *b = add(l, UI_BOX_CHIP, x, y - 1, CHIP_W, CHIP_H, ink_of(c->tone, &c->color, UI_INK_FG));
        if (b != NULL) {
            b->dash = c->dash;
        }
        return CHIP_W;
    }
    case APP_STYLE_ICON: {
        int iw = ui_icon_w(c->icon), w = 0;
        ui_ink_t ink = cell_ink(c, UI_INK_FG);
        if (iw > 0) {
            ui_box_t *b = add(l, UI_BOX_ICON, x, icon_y(c->icon, y), iw, dotfont_icon(c->icon)->h, ink);
            if (b != NULL) {
                snprintf(b->text, sizeof(b->text), "%s", c->icon);
            }
            w = iw + (c->text[0] != '\0' ? GAP_ICON : 0);
        }
        int tw = fit(c->text, size, limit - x - w, text);
        add_text(l, x + w, y, text, size, ink);
        return w + tw;
    }
    case APP_STYLE_TRACK: /* among other cells: a short line, its line INLINE_TRACK_LINE under the cap's top */
        if (x + INLINE_TRACK_W > limit) {
            return 0;
        }
        lay_track(l, track, x, x + INLINE_TRACK_W - 1, y + INLINE_TRACK_LINE);
        return INLINE_TRACK_W;
    default: { /* text, time, clock */
        if (s_small_lines && c->style == APP_STYLE_TEXT && size == UI_SIZE_BIG) { /* a line, in the small dots */
            int w = fit_line(l, c->text, UI_SIZE_SMALL, limit - x, text);
            add_text(l, x, y + s_small_drop, text, UI_SIZE_SMALL, cell_ink(c, default_ink(c)));
            return w;
        }
        int w = fit(cell_text(c, now, clock), size, limit - x, text);
        add_text(l, x, y, text, size, cell_ink(c, default_ink(c)));
        return w;
    }
    }
}

/* Lays out a row of cells between dots x0 and x1 (not including x1), their caps' tops at y. */
static void lay_cells(ui_layout_t *l, const app_card_row_t *row, int x0, int x1, int y, ui_size_t dflt,
                      const ui_now_t *now)
{
    int n = row->n_cells, first_right = n;
    while (first_right > 0 && is_right(&row->cells[first_right - 1])) {
        first_right--;
    }
    int limit = x1;
    for (int i = n - 1; i >= first_right; i--) {
        limit = lay_right(l, &row->cells[i], i == n - 1 ? x1 : limit - GAP_RIGHT, y, dflt, now);
    }
    if (first_right < n) {
        limit -= GAP;
    }
    int x = x0;
    for (int i = 0; i < first_right; i++) {
        const app_cell_t *c = &row->cells[i];
        if (i > 0) {
            x += c->style == APP_STYLE_CHIP ? GAP_CHIP : row->cells[i - 1].style == APP_STYLE_CHIP ? GAP_AFTER_CHIP : GAP;
        }
        if (x >= limit) {
            break;
        }
        x += lay_left(l, c, &row->track, x, limit, y, dflt, now);
    }
}

/* A track row's track: a row that's a track alone, which takes the room's width (and, in a body, two rows'
 * room); NULL for any other row. A track among other cells is short (lay_left). */
static const app_track_t *track_of(const app_card_row_t *row)
{
    return row->n_cells == 1 && row->cells[0].style == APP_STYLE_TRACK ? &row->track : NULL;
}

/* ---- tracks ---- */

/* The dot at fraction f of the track from x1 to x2. A fraction is taken to 4 places first, so a float
 * from the codec lands where the decimal the host sent does. */
static int track_x(int x1, int x2, float f)
{
    double d = floor((double)f * 10000 + 0.5) / 10000;
    return (int)floor(x1 + (x2 - x1) * d + 0.5);
}

/* The ink of the segment at fraction f: the first that reaches it. */
static ui_ink_t ink_at(const app_track_t *t, float f)
{
    for (int i = 0; i < t->n_segs; i++) {
        if (t->segs[i].to >= f || i == t->n_segs - 1) {
            return ink_of(t->segs[i].tone, &t->segs[i].color, UI_INK_FG);
        }
    }
    return ink_role(UI_INK_FG);
}

typedef struct {
    int n;
    struct {
        int x0, y0, x1, y1;
    } r[APP_SEGS_MAX + APP_MARKS_MAX];
} labels_t;

/* A small label centred on dot cx, its cap's top at y, unless it would share a dot with one drawn. Near the screen's
 * edge it's moved in, so it's whole in a row's room, dots ROW_X0 to ROW_X1 - 1 (F2 and F4, the owner's checkpoint: a
 * follow card's "following" on a short segment, and "your stop" on the ring at the track's end). */
static void add_label(ui_layout_t *l, labels_t *drawn, const char *label, int cx, int y)
{
    if (label[0] == '\0') {
        return;
    }
    int w = ui_text_w(label, UI_SIZE_SMALL), x = cx - w / 2;
    if (x + w > ROW_X1) {
        x = ROW_X1 - w;
    }
    if (x < ROW_X0) {
        x = ROW_X0;
    }
    for (int i = 0; i < drawn->n; i++) {
        if (x <= drawn->r[i].x1 && x + w - 1 >= drawn->r[i].x0 && y <= drawn->r[i].y1 &&
            y + dotfont_small.cap - 1 >= drawn->r[i].y0) {
            return;
        }
    }
    drawn->r[drawn->n].x0 = x;
    drawn->r[drawn->n].y0 = y;
    drawn->r[drawn->n].x1 = x + w - 1;
    drawn->r[drawn->n].y1 = y + dotfont_small.cap - 1;
    drawn->n++;
    char text[APP_TEXT_MAX + 1];
    snprintf(text, sizeof(text), "%s", label);
    add_text(l, x, y, text, UI_SIZE_SMALL, ink_role(UI_INK_DIM));
}

/* Lays out a track from dot x1 to dot x2, its line's top row at y: segments, then ticks, ends and icons,
 * then rings, then labels (a segment's under its middle, a mark's over it). */
static void lay_track(ui_layout_t *l, const app_track_t *t, int x1, int x2, int y)
{
    float from = 0;
    for (int i = 0; i < t->n_segs; i++) {
        const app_seg_t *s = &t->segs[i];
        int xa = track_x(x1, x2, from), xb = track_x(x1, x2, s->to);
        from = s->to;
        if (xb < xa) {
            continue;
        }
        ui_box_t *b = add(l, UI_BOX_LINE, xa, y, xb - xa + 1, s->w != 0 ? s->w : SEG_W, ink_of(s->tone, &s->color, UI_INK_FG));
        if (b != NULL) {
            b->seg = s->kind;
        }
    }
    for (int pass = 0; pass < 2; pass++) { /* rings last: they're dark in the middle */
        for (int i = 0; i < t->n_marks; i++) {
            const app_mark_t *m = &t->marks[i];
            int x = track_x(x1, x2, m->at);
            if ((m->kind == APP_MARK_RING) != (pass == 1)) {
                continue;
            }
            switch (m->kind) {
            case APP_MARK_TICK:
                add(l, UI_BOX_FILL, x, y - 2, 1, 2, ink_at(t, m->at));
                break;
            case APP_MARK_END:
                add(l, UI_BOX_FILL, x, y - 2, 1, 6, ink_at(t, m->at));
                break;
            case APP_MARK_RING:
                add(l, UI_BOX_RING, x, y, 5, 5, ink_role(UI_INK_NOW));
                break;
            case APP_MARK_ICON: { /* at an end, beside the line (the mockup's walk and bus); else over it */
                int iw = ui_icon_w(m->icon);
                if (iw > 0) {
                    int ih = dotfont_icon(m->icon)->h;
                    int ix = m->at <= 0 ? x1 - TRACK_END_GAP - iw : m->at >= 1 ? x2 + TRACK_END_GAP : x - iw / 2;
                    int iy = m->at <= 0 || m->at >= 1 ? y - 3 : y - 2 - ih;
                    ui_box_t *b = add(l, UI_BOX_ICON, ix, iy, iw, ih, ink_at(t, m->at));
                    if (b != NULL) {
                        snprintf(b->text, sizeof(b->text), "%s", m->icon);
                    }
                }
                break;
            }
            }
        }
    }
    labels_t drawn = {0};
    from = 0;
    for (int i = 0; i < t->n_segs; i++) {
        int xa = track_x(x1, x2, from), xb = track_x(x1, x2, t->segs[i].to);
        from = t->segs[i].to;
        add_label(l, &drawn, t->segs[i].label, (xa + xb) / 2, y + 4);
    }
    for (int i = 0; i < t->n_marks; i++) {
        add_label(l, &drawn, t->marks[i].label, track_x(x1, x2, t->marks[i].at), y - 7);
    }
}

/* Lays out a track in the room from dot x0 to dot x1 (not including x1), its line's top row at y: its ends
 * TRACK_INSET in, or, with an icon at an end, that icon's width and TRACK_END_GAP in, so the icon is beside the
 * line. */
static void lay_track_in(ui_layout_t *l, const app_track_t *t, int x0, int x1, int y)
{
    int lw = 0, rw = 0;
    for (int i = 0; i < t->n_marks; i++) {
        const app_mark_t *m = &t->marks[i];
        int iw = m->kind == APP_MARK_ICON ? ui_icon_w(m->icon) : 0;
        if (m->at <= 0 && iw > lw) {
            lw = iw;
        } else if (m->at >= 1 && iw > rw) {
            rw = iw;
        }
    }
    lay_track(l, t, x0 + (lw > 0 ? lw + TRACK_END_GAP : TRACK_INSET), x1 - 1 - (rw > 0 ? rw + TRACK_END_GAP : TRACK_INSET), y);
}

/* ---- the strip and the action bar ---- */

/* Lays out the render model's buttons on the strip, left to right from dot x, each w[i] wide and 14 tall,
 * gap apart, its label in size; the first is primary when primary is. A button's target's index is its
 * index in the render model's strip (app_strip_t), which the core's touch event names (app_hit_t). */
static void lay_buttons(ui_layout_t *l, const app_strip_t *s, const int *w, int x, int gap, ui_size_t size, bool primary)
{
    for (int i = 0; i < s->n_buttons; i++) {
        ui_box_t *b = add(l, UI_BOX_BUTTON, x, STRIP_Y, w[i], STRIP_H, ink_role(UI_INK_BTN));
        if (b != NULL) {
            b->size = (uint8_t)size;
            b->primary = primary && i == 0 && !s->buttons[i].close;
            fit(s->buttons[i].label, size, w[i] - 2, b->text);
        }
        add_target(l, UI_TARGET_ACTION, i, x, STRIP_Y, w[i], STRIP_H);
        x += w[i] + gap;
    }
}

/* The session strip's buttons, right-aligned: each at least 22 dots wide, small type, a dot apart. */
static void lay_strip_buttons(ui_layout_t *l, const app_strip_t *s)
{
    int w[APP_BUTTONS_MAX], n = s->n_buttons, total = 0;
    for (int i = 0; i < n; i++) {
        w[i] = ui_text_w(s->buttons[i].label, UI_SIZE_SMALL) + 5;
        if (w[i] < STRIP_BTN_W) {
            w[i] = STRIP_BTN_W;
        }
        total += w[i] + (i > 0 ? STRIP_BTN_GAP : 0);
    }
    if (total > UI_GW - STRIP_BTN_X0) { /* too many to fit: share the room */
        for (int i = 0; i < n; i++) {
            w[i] = (UI_GW - STRIP_BTN_X0 - (n - 1) * STRIP_BTN_GAP) / n;
        }
        total = n * w[0] + (n - 1) * STRIP_BTN_GAP;
    }
    lay_buttons(l, s, w, UI_GW - total, STRIP_BTN_GAP, UI_SIZE_SMALL, false);
}

/* The action bar (the mockup's actionBar): the buttons right-aligned, 2 dots apart, the first primary. In
 * the big font, each is its label and 10 dots, at least 30, and × is 18; if they don't fit in 158 dots,
 * the small font, each its label and 8, at least 22. The card's note is on the left, small and dim, in
 * the room the buttons leave. */
static void lay_action_bar(ui_layout_t *l, const app_strip_t *s)
{
    int w[APP_BUTTONS_MAX], n = s->n_buttons, total = 0;
    ui_size_t size = UI_SIZE_BIG;
    for (int pass = 0; pass < 2; pass++) {
        total = 0;
        for (int i = 0; i < n; i++) {
            int min = size == UI_SIZE_BIG ? ACTION_BTN_W : STRIP_BTN_W;
            w[i] = ui_text_w(s->buttons[i].label, size) + (size == UI_SIZE_BIG ? 10 : 8);
            w[i] = size == UI_SIZE_BIG && s->buttons[i].close ? CLOSE_BTN_W : w[i] < min ? min : w[i];
            total += w[i] + (i > 0 ? ACTION_BTN_GAP : 0);
        }
        if (total <= UI_GW - 2) {
            break;
        }
        size = UI_SIZE_SMALL;
    }
    if (total > UI_GW - 2 && n > 0) { /* still too many: share the 158 dots, as the session strip's buttons do (B3) */
        for (int i = 0; i < n; i++) {
            w[i] = (UI_GW - 2 - (n - 1) * ACTION_BTN_GAP) / n;
        }
        total = n * w[0] + (n - 1) * ACTION_BTN_GAP;
    }
    int x = UI_GW - total;
    if (s->of != NULL && s->of->note[0] != '\0') {
        char text[APP_TEXT_MAX + 1];
        fit(s->of->note, UI_SIZE_SMALL, x - 5, text);
        add_text(l, ROW_X0, NOTE_Y, text, UI_SIZE_SMALL, ink_role(UI_INK_DIM));
    }
    lay_buttons(l, s, w, x, ACTION_BTN_GAP, size, true);
}

/* The strip slot's card on the strip: its first row in small type, its track, and the render model's
 * buttons, which are its labelled actions. */
static void lay_strip(ui_layout_t *l, const app_card_t *c, const app_strip_t *s, const ui_now_t *now)
{
    bool text_done = false, track_done = false;
    for (int i = 0; i < c->n_rows; i++) {
        const app_track_t *t = track_of(&c->rows[i]);
        if (t != NULL && !track_done) {
            lay_track(l, t, STRIP_TRACK_X1, STRIP_TRACK_X2, STRIP_Y + 10);
            track_done = true;
        } else if (t == NULL && !text_done) {
            s_row = c->rows[i]; /* in small type, whatever its cells say */
            for (int j = 0; j < s_row.n_cells; j++) {
                s_row.cells[j].size = APP_SIZE_SMALL;
            }
            lay_cells(l, &s_row, ROW_X0, STRIP_X1, STRIP_Y + 1, UI_SIZE_SMALL, now);
            text_done = true;
        }
    }
    lay_strip_buttons(l, s);
}

/* The board's strip (R7.2, R7.3): the strip slot's card, with its buttons; else, as a tapped row's actions
 * with × are, or another card's, an action bar. */
static void lay_board_strip(ui_layout_t *l, const app_strip_t *s, const ui_now_t *now)
{
    if (s->of != NULL && s->of->strip && !s->row) {
        lay_strip(l, s->of, s, now);
    } else if (s->n_buttons > 0) {
        lay_action_bar(l, s);
    }
}

/* ---- the board ---- */

/* The board rows' room a row wants: three for a card whose second row is a track row (the row, and the track
 * in two rows' room: the follow card), else one. It gets the extra two only when they're free (lay_board_rows). */
static int board_slots(const app_row_t *row)
{
    const app_card_t *c = row->card;
    return c != NULL && c->n_rows >= 2 && track_of(&c->rows[1]) != NULL ? 3 : 1;
}

/* The tag phase 1 put on an offline or a stale row (its R9.6, R2.6), or NULL. */
static const char *row_tag(const app_row_t *row)
{
    return row->offline ? "offline" : row->stale ? "stale" : NULL;
}

/* An offline row's line and its time, as one text into out, in the big font in max_w dots: the line, then the time two
 * spaces on, as phase 1's row read ("453 Marylebone  due 8"). The time is a cell of its own (ADR 0021's decision 19):
 * when the two don't fit, the line is cut, and the time stays whole. False when even the time doesn't fit. */
static bool fit_with_time(ui_layout_t *l, const char *line, const char *time, int max_w, char out[APP_TEXT_MAX + 1])
{
    char tail[APP_OFFLINE_TIME_MAX + 3], text[APP_TEXT_MAX + 1];
    snprintf(tail, sizeof(tail), "  %s", time);
    int tw = ui_text_w(tail, UI_SIZE_BIG);
    if (tw > max_w) {
        return false;
    }
    /* Side by side, the two are as wide as each, and the font's gap between them. */
    fit_line(l, line, UI_SIZE_BIG, max_w - tw - dotfont_big.gap, text);
    /* Joined into out: the line, at most the bytes the longest time leaves, cut at a whole character; then the time. A
     * line fitted to the room the time leaves (at most 158 dots, 2 a byte at the narrowest) never has that many, but
     * the board's compiler can't see it, and an snprintf of the two warns that it may cut the time (-Werror). */
    enum { LINE_BYTES = APP_TEXT_MAX - (APP_OFFLINE_TIME_MAX + 2) };
    size_t n = strlen(text), t = strlen(tail);
    if (n > LINE_BYTES) {
        n = LINE_BYTES;
        while (n > 0 && ((unsigned char)text[n] & 0xc0) == 0x80) {
            n--;
        }
    }
    memcpy(out, text, n);
    memcpy(out + n, tail, t + 1);
    return true;
}

/* One board row, its cap's top at y, in its slots: a card's first row of cells, and, given three slots, its track
 * row in the next two rows' room; or its first line for a card without cells, or an offline row. A stale or offline
 * row is tagged at the right, small and dim, and a stale card's text is dim. In a list screen's small rows
 * (s_small_rows), all of it is in the small dots, as the strip's row is. */
static void lay_board_row(ui_layout_t *l, const app_row_t *row, int y, int slots, const ui_now_t *now)
{
    const app_card_t *c = row->card;
    const char *tag = row_tag(row);
    ui_size_t size = s_small_rows ? UI_SIZE_SMALL : UI_SIZE_BIG;
    int x1 = ROW_X1;
    if (tag != NULL) {
        int tw = ui_text_w(tag, UI_SIZE_SMALL);
        add_text(l, ROW_X1 - tw, s_small_rows ? y : y + 1, tag, UI_SIZE_SMALL, ink_role(UI_INK_DIM));
        x1 = ROW_X1 - tw - GAP_RIGHT;
    }
    if (c != NULL && c->n_rows > 0) {
        s_row = c->rows[0];
        for (int i = 0; i < s_row.n_cells; i++) {
            if (row->stale && s_row.cells[i].style != APP_STYLE_BADGE && s_row.cells[i].style != APP_STYLE_CHIP) {
                s_row.cells[i].tone = APP_CELL_TONE_DIM;
            }
            if (s_small_rows) {
                s_row.cells[i].size = APP_SIZE_SMALL;
            }
        }
        lay_cells(l, &s_row, ROW_X0, x1, y, size, now);
        if (slots == 3) {
            lay_track_in(l, track_of(&c->rows[1]), ROW_X0, ROW_X1, y + ROW_PITCH + TRACK_LINE);
        }
        return;
    }
    char text[APP_TEXT_MAX + 1];
    const char *line = row->n_lines > 0 ? row->lines[0] : "";
    if (row->time[0] == '\0' || !fit_with_time(l, line, row->time, x1 - ROW_X0, text)) {
        fit_line(l, line, size, x1 - ROW_X0, text);
    }
    add_text(l, ROW_X0, y, text, size, ink_role(row->stale ? UI_INK_DIM : UI_INK_FG));
}

/* The board's rows, from the cap top y0 and the room's first slot, in slots_max slots, each with its target (a browse
 * target, R7.5); the tapped row is marked by a bar at its left while its actions are in the strip (the mockup's sel).
 * No row is dropped for another's room (ADR 0021's decision 5): each of the first slots_max rows gets a slot, and a
 * card with a track takes its two extra slots, in row order, only from those no row needs; else it draws its first
 * row of cells in its one slot. So a card has its track only when it's the one row in three slots. Slots are pitch
 * apart: ROW_PITCH, or SMALL_LINE_PITCH for a list screen's small rows. */
static void lay_board_rows(ui_layout_t *l, const app_render_t *r, int y0, int slots_max, int pitch, const ui_now_t *now)
{
    int shown = r->n_rows < slots_max ? r->n_rows : slots_max;
    int free = slots_max - shown, slot = 0;
    for (int i = 0; i < shown; i++) {
        int extra = board_slots(&r->rows[i]) - 1;
        if (extra > free) {
            extra = 0;
        }
        free -= extra;
        int slots = 1 + extra, y = y0 + slot * pitch;
        if (r->strip.row && r->selected == i) {
            add(l, UI_BOX_FILL, 0, y - 1, 1, BADGE_H, ink_role(UI_INK_SEL));
        }
        lay_board_row(l, &r->rows[i], y, slots, now);
        add_target(l, UI_TARGET_ROW, i, 0, y - 1, UI_GW, slots * pitch); /* the last ends at dot 29, as the mockup's */
        slot += slots;
    }
}

static void lay_title_in(ui_layout_t *l, const char *title, const char *icon, ui_ink_role_t ink, const ui_now_t *now);

/* Whether the board shows rows the device fetched itself, the link to the host being down (R9.6). */
static bool has_offline_rows(const app_render_t *r)
{
    for (int i = 0; i < r->n_rows; i++) {
        if (r->rows[i].offline) {
            return true;
        }
    }
    return false;
}

/* The board: its rows (the strip slot's card is no row: the core leaves it out, D35), then the strip. While the
 * link is down and the board shows fetched rows, it says so in a title row, as the mockup's offline screen does,
 * and its rows start under it; with no strip, the mockup's two notes take the strip's place. */
static void lay_board(ui_layout_t *l, const app_render_t *r, const ui_now_t *now)
{
    if (has_offline_rows(r)) {
        lay_title_in(l, "no link to the mac", "warn", UI_INK_WARN, now);
        lay_board_rows(l, r, BODY_Y, 2, ROW_PITCH, now);
        if (r->strip.n_buttons == 0) {
            add_text(l, ROW_X0, NOTE_Y - 1, "times direct from tfl, every 60 s", UI_SIZE_SMALL, ink_role(UI_INK_DIM));
            add_text(l, ROW_X0, NOTE_Y + 5, "leave-by waits for the mac", UI_SIZE_SMALL, ink_role(UI_INK_DIM));
            return;
        }
    } else {
        lay_board_rows(l, r, ROW_Y0, ROWS_MAX, ROW_PITCH, now);
    }
    lay_board_strip(l, &r->strip, now);
}

/* ---- a card's screen: another screen's, or an interrupt's (R7.4, R7.9) ---- */

/* The title row: text, small, on the left, cut to the room the clock leaves; the clock, small and dim,
 * right-aligned to end at dot 157 (the mockup's header). A browse target: a tap goes to the next screen. */
static void lay_title_in(ui_layout_t *l, const char *title, const char *icon, ui_ink_role_t ink, const ui_now_t *now)
{
    char clock[8], text[APP_TEXT_MAX + 1];
    clock_text(now, clock);
    int cw = ui_text_w(clock, UI_SIZE_SMALL), x = ROW_X0, iw = icon != NULL ? ui_icon_w(icon) : 0;
    add_text(l, UI_GW - 2 - cw, TITLE_Y, clock, UI_SIZE_SMALL, ink_role(UI_INK_DIM));
    if (iw > 0) { /* the mockup's header: the icon at the cap's top, the text 3 dots after it */
        ui_box_t *b = add(l, UI_BOX_ICON, x, 0, iw, dotfont_icon(icon)->h, ink_role(ink));
        if (b != NULL) {
            snprintf(b->text, sizeof(b->text), "%s", icon);
        }
        x += iw + 3;
    }
    fit(title, UI_SIZE_SMALL, UI_GW - 2 - cw - 6 - x, text);
    add_text(l, x, TITLE_Y, text, UI_SIZE_SMALL, ink_role(ink));
    add_target(l, UI_TARGET_TITLE, 0, 0, 0, UI_GW, TITLE_H);
}

static void lay_title(ui_layout_t *l, const char *title, const ui_now_t *now)
{
    lay_title_in(l, title, NULL, UI_INK_FG, now);
}

/* A row's width in dots, its cells side by side as lay_cells puts them, GAP apart, each as wide as it's drawn: a text's
 * in the size it's drawn in (a line's in the small dots, in a notice's, brief's or answer's body), and a track row the
 * room's. For a row the layout has no room for (add_cut). */
static int row_w(const app_card_row_t *row, const ui_now_t *now)
{
    if (track_of(row) != NULL) {
        return ROW_X1 - ROW_X0;
    }
    int w = 0;
    for (int i = 0; i < row->n_cells; i++) {
        const app_cell_t *c = &row->cells[i];
        ui_size_t size = size_of(c, UI_SIZE_BIG);
        char clock[8];
        int cw, iw;
        switch (c->style) {
        case APP_STYLE_BADGE:
            cw = BADGE_W;
            break;
        case APP_STYLE_CHIP:
            cw = CHIP_W;
            break;
        case APP_STYLE_TRACK:
            cw = INLINE_TRACK_W;
            break;
        case APP_STYLE_ICON:
            iw = ui_icon_w(c->icon);
            cw = (iw > 0 ? iw + (c->text[0] != '\0' ? GAP_ICON : 0) : 0) + ui_text_w(c->text, size);
            break;
        default:
            if (s_small_lines && c->style == APP_STYLE_TEXT && size == UI_SIZE_BIG) {
                size = UI_SIZE_SMALL;
            }
            cw = ui_text_w(cell_text(c, now, clock), size);
            break;
        }
        w += (i > 0 ? GAP : 0) + cw;
    }
    return w;
}

/* Whether the row has a cell with a shape of its own, whose size the font doesn't set: a badge, a chip or a track. */
static bool has_shaped_cell(const app_card_row_t *row)
{
    for (int i = 0; i < row->n_cells; i++) {
        app_style_t st = row->cells[i].style;
        if (st == APP_STYLE_BADGE || st == APP_STYLE_CHIP || st == APP_STYLE_TRACK) {
            return true;
        }
    }
    return false;
}

/* The body: a card's rows, their caps' tops from y, pitch apart, in the big font, above the action bar. A huge text or
 * clock cell first in the first row takes the body's rows on the left, and the rest go in the column after it (the
 * mockup's leave: GO, then the badge and the track). A track row takes two rows' room: its marks' labels over the line,
 * its segments' under it. A row that would start too low to end above the strip isn't drawn; it's recorded as a cut,
 * with no room (add_cut), so it isn't dropped silently. */
static void lay_body(ui_layout_t *l, const app_card_t *c, int y, int pitch, const ui_now_t *now)
{
    int x0 = ROW_X0;
    for (int i = 0; i < c->n_rows; i++) {
        if (y + dotfont_small.cap > STRIP_Y) {
            add_cut(l, row_w(&c->rows[i], now), 0);
            continue;
        }
        const app_track_t *t = track_of(&c->rows[i]);
        /* A titled small-dot body's third row (its cap's top at 24) has room for the small dots alone: the big ones
         * would end at 30, in the strip. Every cell on it is then in the small dots, as F10's three tube rows are; a
         * cell with a shape of its own (a badge, a chip, a track) can't shrink, so that row is a cut. */
        bool small_only = y + dotfont_big.cap > STRIP_Y;
        if (small_only && (t != NULL || has_shaped_cell(&c->rows[i]))) {
            add_cut(l, row_w(&c->rows[i], now), 0);
            y += pitch;
            continue;
        }
        if (t != NULL) {
            lay_track_in(l, t, x0, ROW_X1, y + TRACK_LINE);
            y += 2 * ROW_PITCH;
            continue;
        }
        s_row = c->rows[i];
        if (small_only) {
            for (int j = 0; j < s_row.n_cells; j++) {
                s_row.cells[j].size = APP_SIZE_SMALL;
            }
            s_small_rows = true; /* an icon's foot on the small dots' */
            lay_cells(l, &s_row, x0, ROW_X1, y, UI_SIZE_SMALL, now);
            s_small_rows = false;
            y += pitch;
            continue;
        }
        const app_cell_t *first = &s_row.cells[0];
        if (i == 0 && s_row.n_cells > 0 && first->size == APP_SIZE_HUGE &&
            (first->style == APP_STYLE_TEXT || first->style == APP_STYLE_CLOCK)) {
            char clock[8], text[APP_TEXT_MAX + 1];
            int w = fit(cell_text(first, now, clock), UI_SIZE_HUGE, ROW_X1 - x0, text);
            add_text(l, x0, y, text, UI_SIZE_HUGE, cell_ink(first, default_ink(first)));
            x0 += w + HUGE_GAP;
            memmove(&s_row.cells[0], &s_row.cells[1], (size_t)(s_row.n_cells - 1) * sizeof(s_row.cells[0]));
            s_row.n_cells--;
        }
        lay_cells(l, &s_row, x0, ROW_X1, y, UI_SIZE_BIG, now);
        y += pitch;
    }
}

/* A card's lines, for a card without rows of cells (phase 1's), from y, pitch apart: in the big font, or a notice's,
 * brief's or answer's in the small one, each cap s_small_drop under its row's. A line that would end below the strip's
 * top isn't drawn; it's recorded as a cut, with no room (add_cut). */
static void lay_lines(ui_layout_t *l, const app_row_t *row, int y, int pitch)
{
    ui_size_t size = s_small_lines ? UI_SIZE_SMALL : UI_SIZE_BIG;
    int drop = s_small_lines ? s_small_drop : 0, cap = s_small_lines ? dotfont_small.cap : dotfont_big.cap;
    for (int i = 0; i < row->n_lines; i++, y += pitch) {
        if (y + drop + cap > STRIP_Y) {
            add_cut(l, ui_text_w(row->lines[i], size), 0);
            continue;
        }
        char text[APP_TEXT_MAX + 1];
        fit_line(l, row->lines[i], size, ROW_X1 - ROW_X0, text);
        add_text(l, ROW_X0, y + drop, text, size, ink_role(row->stale ? UI_INK_DIM : UI_INK_FG));
    }
}

/* A card's screen: its title row (its title; an interrupt without one has none), its body, and the action bar
 * with its labelled actions and note (the render model's strip). While the backlight is dimmed, the app is off
 * (R5.1) and this is the off card's screen: the off screen (R7.8) is its body alone, with its note at the foot,
 * and no title or buttons, since the first touch only brightens (R2.4); bright, it's the start screen. */
static void lay_card_screen(ui_layout_t *l, const app_render_t *r, const ui_now_t *now)
{
    const app_row_t *row = r->n_rows > 0 ? &r->rows[r->selected < r->n_rows ? r->selected : 0] : NULL;
    const app_card_t *c = row != NULL ? row->card : NULL;
    const char *title = c != NULL && c->title[0] != '\0' ? c->title : r->interrupt ? "" : r->screen_name;
    int y = BODY_Y_BARE;
    bool titled = title[0] != '\0' && !r->dimmed;
    if (titled) {
        lay_title(l, title, now);
        y = BODY_Y;
    }
    /* A notice's, brief's or answer's lines are in the small dots; under a title, SMALL_LINE_PITCH apart, so its three
     * fit above the strip. Every other body's rows are ROW_PITCH apart. */
    s_small_lines = c != NULL && (c->type == APP_SCREEN_NOTICE || c->type == APP_SCREEN_BRIEF || c->type == APP_SCREEN_ANSWER);
    s_small_drop = titled ? 0 : SMALL_LINE_DROP;
    int pitch = s_small_lines && titled ? SMALL_LINE_PITCH : ROW_PITCH;
    if (c != NULL && c->n_rows > 0) {
        lay_body(l, c, y, pitch, now);
    } else if (row != NULL) {
        lay_lines(l, row, y, pitch);
    }
    s_small_lines = false;
    if (r->dimmed) {
        if (c != NULL && c->note[0] != '\0') {
            char text[APP_TEXT_MAX + 1];
            fit(c->note, UI_SIZE_SMALL, ROW_X1 - ROW_X0, text);
            add_text(l, ROW_X0, NOTE_Y, text, UI_SIZE_SMALL, ink_role(UI_INK_DIM));
        }
    } else if (r->strip.of != NULL || r->strip.n_buttons > 0) {
        lay_action_bar(l, &r->strip);
    }
}

/* An app's own screen (D35, such as tube): its cards as rows, as the board's, under a title row (the first card's
 * title, or the screen's name), then the action bar with the selected card's actions (R7.4). Two rows are in the big
 * dots, ROW_PITCH apart, as the mockup's tube screen's; more, such as three tube lines (the owner's P2 choice), are
 * three in the small dots, SMALL_LINE_PITCH apart, their caps' tops at 10, 17 and 24 as a brief's three lines are, so
 * the third ends above the strip (F10, the owner's checkpoint). */
static void lay_list_screen(ui_layout_t *l, const app_render_t *r, const ui_now_t *now)
{
    const app_card_t *c = r->n_rows > 0 ? r->rows[0].card : NULL;
    lay_title(l, c != NULL && c->title[0] != '\0' ? c->title : r->screen_name, now);
    s_small_rows = r->n_rows > 2;
    lay_board_rows(l, r, BODY_Y, s_small_rows ? ROWS_MAX : 2, s_small_rows ? SMALL_LINE_PITCH : ROW_PITCH, now);
    s_small_rows = false;
    if (r->strip.n_buttons > 0) {
        lay_action_bar(l, &r->strip);
    }
}

/* Text centred across the screen, its cap's top at y, cut to fit. */
static void add_centred(ui_layout_t *l, int y, const char *s, ui_size_t size, ui_ink_role_t ink)
{
    char text[APP_TEXT_MAX + 1];
    int w = fit(s, size, UI_GW - 2 * ROW_X0, text);
    add_text(l, (UI_GW - w) / 2, y, text, size, ink_role(ink));
}

/* The credits (phase 1's R9.10, R14.2), as the mockup's: the first in the big font, the rest small, 7 apart. */
static void lay_credits(ui_layout_t *l, const app_render_t *r)
{
    for (int i = 0; i < r->n_credits; i++) {
        char text[APP_TEXT_MAX + 1];
        ui_size_t size = i == 0 ? UI_SIZE_BIG : UI_SIZE_SMALL;
        int y = i == 0 ? 2 : CREDITS_Y + (i - 1) * CREDITS_PITCH;
        if (y + dotfont_small.cap > UI_GH) {
            break;
        }
        fit(r->credits[i], size, ROW_X1 - ROW_X0, text);
        add_text(l, ROW_X0, y, text, size, ink_role(i == r->n_credits - 1 && i > 1 ? UI_INK_DIM : UI_INK_FG));
    }
}

/* Pairing (phase 1's R9.7), centred. Unpaired, it sends a newcomer to the setup page, which pairs it (phase 3's
 * R5.4, 4.4). Confirming a pairing shows the Mac's name and both keys' fingerprints, each cut to the screen's width
 * here; ui.c draws that screen in LVGL labels instead, with both whole (phase 3's D51). Pair again (phase 1's R9.8,
 * ADR 0020's decision 6) asks, in phase 1's words over three lines. */
static void lay_pair(ui_layout_t *l, const app_render_t *r)
{
    if (r->screen == APP_SCREEN_PAIR) {
        add_centred(l, 10, "pair via usb", UI_SIZE_BIG, UI_INK_FG);
        add_centred(l, 22, "run llm-bar setup on the mac", UI_SIZE_SMALL, UI_INK_DIM);
        return;
    }
    if (r->screen == APP_SCREEN_PAIR_AGAIN) {
        add_centred(l, 4, "Pair again?", UI_SIZE_BIG, UI_INK_FG);
        add_centred(l, 17, "hold boot 1 s to forget this mac", UI_SIZE_SMALL, UI_INK_FG);
        add_centred(l, 24, "and pair again", UI_SIZE_SMALL, UI_INK_FG);
        add_centred(l, 33, "a press or pwr keeps the pairing", UI_SIZE_SMALL, UI_INK_DIM);
        return;
    }
    char line[APP_HOST_NAME_MAX + APP_FP_MAX + 16];
    snprintf(line, sizeof(line), "Pair with %s?", r->pair.host_name);
    add_centred(l, 1, line, UI_SIZE_BIG, UI_INK_FG);
    snprintf(line, sizeof(line), "host %s", r->pair.host_fp);
    add_centred(l, 11, line, UI_SIZE_BIG, UI_INK_FG);
    snprintf(line, sizeof(line), "dev %s", r->pair.dev_fp);
    add_centred(l, 21, line, UI_SIZE_BIG, UI_INK_FG);
    add_centred(l, 33, r->pair.confirmed ? "now confirm on the mac; pwr cancels" : "hold boot 1 s to pair; a press cancels",
                UI_SIZE_SMALL, UI_INK_DIM);
}

void ui_layout(const app_render_t *r, const ui_now_t *now, ui_layout_t *l)
{
    l->n_boxes = 0;
    l->n_targets = 0;
    l->n_cuts = 0;
    s_blink_off = r->blink_off;
    s_utc_offset_s = r->utc_offset_s;
    s_small_lines = false;
    s_small_rows = false;
    switch (r->screen) {
    case APP_SCREEN_CREDITS:
        lay_credits(l, r);
        break;
    case APP_SCREEN_PAIR:
    case APP_SCREEN_PAIR_CONFIRM:
    case APP_SCREEN_PAIR_AGAIN:
        lay_pair(l, r);
        break;
    case APP_SCREEN_NAMED:
        lay_list_screen(l, r, now);
        break;
    case APP_SCREEN_BOARD:
        if (!r->interrupt) {
            lay_board(l, r, now);
            break;
        }
        /* fall through: an interrupt of the board's type has the whole screen (R7.9) */
    default:
        lay_card_screen(l, r, now);
        break;
    }
}
