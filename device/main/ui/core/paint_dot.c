/* The dot painter (paint_dot.h), after the approved mockup's DotPainter (mockup/assets/bar.js):
 *   - text: the dot fonts' glyphs, each dot doubled both ways for huge;
 *   - a badge: a lit block, its corners left out and its text cut out of it, the text centred as the
 *     mockup's (x + ceil(w / 2) - floor(text / 2)); a theme without blocks (tracker) lights the text alone,
 *     at the box's left;
 *   - a chip: a block, broken every 5 dots down (3 lit, 2 dark) when dashed;
 *   - a track's line: dashed 3 lit and 2 dark, or dotted every other dot, along it from its start;
 *   - a ring: 5 x 5, dark in the middle and at its corners, over what's under it;
 *   - a button: an outline with its corners left out, or (primary) a block with its corners left out and
 *     its label cut out; the label centred (x + floor(w / 2) - floor(text / 2), y + floor((h - cap) / 2)).
 */
#include "paint_dot.h"

#include <string.h>

#include "dotfont.h"

/* Lights dot (x, y) in v (UI_LIT | rgb), or darkens it for 0; off the screen, nothing. */
static void set(ui_dots_t *d, int x, int y, uint32_t v)
{
    if (x >= 0 && y >= 0 && x < UI_GW && y < UI_GH) {
        d->dot[y][x] = v;
    }
}

static uint32_t value(const ui_theme_t *t, ui_ink_t ink)
{
    return ink.role == UI_INK_NONE ? 0 : UI_LIT | ui_ink_rgb(t, ink);
}

static void fill(ui_dots_t *d, int x, int y, int w, int h, uint32_t v, bool round)
{
    for (int j = 0; j < h; j++) {
        for (int i = 0; i < w; i++) {
            if (round && (i == 0 || i == w - 1) && (j == 0 || j == h - 1)) {
                continue;
            }
            set(d, x + i, y + j, v);
        }
    }
}

static void glyph(ui_dots_t *d, int x, int y, const uint8_t *rows, int w, int h, int k, uint32_t v)
{
    for (int j = 0; j < h; j++) {
        for (int i = 0; i < w; i++) {
            if (dotfont_lit(rows, j, i)) {
                fill(d, x + i * k, y + j * k, k, k, v, false);
            }
        }
    }
}

static void text(ui_dots_t *d, int x, int y, const char *s, ui_size_t size, uint32_t v)
{
    const dotfont_t *f = size == UI_SIZE_SMALL ? &dotfont_small : &dotfont_big;
    int k = size == UI_SIZE_HUGE ? 2 : 1;
    uint32_t cp;
    while ((cp = dotfont_next(&s)) != 0) {
        const dotfont_glyph_t *g = dotfont_glyph(f, cp);
        glyph(d, x, y, f->rows + g->row, g->w, g->h, k, v);
        x += (g->w + f->gap) * k;
    }
}

static int cap_of(ui_size_t size)
{
    return size == UI_SIZE_SMALL ? dotfont_small.cap : dotfont_big.cap;
}

static void paint_box(ui_dots_t *d, const ui_theme_t *t, const ui_box_t *b)
{
    uint32_t v = value(t, b->ink);
    switch (b->kind) {
    case UI_BOX_TEXT:
        text(d, b->x, b->y, b->text, (ui_size_t)b->size, v);
        break;
    case UI_BOX_FILL:
        fill(d, b->x, b->y, b->w, b->h, v, b->round);
        break;
    case UI_BOX_BADGE:
        if (t->badge_block) {
            fill(d, b->x, b->y, b->w, b->h, v, true);
            int tw = ui_text_w(b->text, UI_SIZE_BIG);
            text(d, b->x + (b->w + 1) / 2 - tw / 2, b->y + 1, b->text, UI_SIZE_BIG, 0);
        } else {
            text(d, b->x, b->y + 1, b->text, UI_SIZE_BIG, v);
        }
        break;
    case UI_BOX_CHIP:
        for (int j = 0; j < b->h; j++) {
            if (!b->dash || j % 5 < 3) {
                fill(d, b->x, b->y + j, b->w, 1, v, false);
            }
        }
        break;
    case UI_BOX_ICON: {
        const dotfont_icon_t *ic = dotfont_icon(b->text);
        if (ic != NULL) {
            glyph(d, b->x, b->y, dotfont_icon_rows + ic->row, ic->w, ic->h, 1, v);
        }
        break;
    }
    case UI_BOX_LINE:
        for (int i = 0; i < b->w; i++) {
            if ((b->seg == APP_SEG_DASH && i % 5 >= 3) || (b->seg == APP_SEG_DOTS && i % 2 != 0)) {
                continue;
            }
            fill(d, b->x + i, b->y, 1, b->h, v, false);
        }
        break;
    case UI_BOX_RING: {
        static const char *const ring[5] = {".###.", "#...#", "#...#", "#...#", ".###."};
        for (int j = 0; j < 5; j++) {
            for (int i = 0; i < 5; i++) {
                set(d, b->x - 2 + i, b->y - 2 + j, ring[j][i] == '#' ? v : 0);
            }
        }
        break;
    }
    case UI_BOX_BUTTON: {
        ui_size_t size = (ui_size_t)b->size;
        int tx = b->x + b->w / 2 - ui_text_w(b->text, size) / 2, ty = b->y + (b->h - cap_of(size)) / 2;
        if (b->primary) {
            fill(d, b->x, b->y, b->w, b->h, value(t, (ui_ink_t){.role = UI_INK_PRIMARY}), true);
            text(d, tx, ty, b->text, size, 0);
        } else {
            uint32_t edge = value(t, (ui_ink_t){.role = UI_INK_BTN});
            fill(d, b->x + 1, b->y, b->w - 2, 1, edge, false);
            fill(d, b->x + 1, b->y + b->h - 1, b->w - 2, 1, edge, false);
            fill(d, b->x, b->y + 1, 1, b->h - 2, edge, false);
            fill(d, b->x + b->w - 1, b->y + 1, 1, b->h - 2, edge, false);
            text(d, tx, ty, b->text, size, value(t, (ui_ink_t){.role = UI_INK_BTN_INK}));
        }
        break;
    }
    }
}

void ui_paint_dots(const ui_layout_t *l, const ui_theme_t *t, ui_dots_t *d)
{
    memset(d, 0, sizeof(*d));
    for (int i = 0; i < l->n_boxes; i++) {
        paint_box(d, t, &l->boxes[i]);
    }
}
