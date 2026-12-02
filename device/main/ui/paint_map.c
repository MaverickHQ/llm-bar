/* The map painter (paint_map.h), after the approved mockup's MapPainter (mockup/assets/bar.js): each box in
 * dots, 4 px to a dot, painted crisply with LVGL's draw layer:
 *   - text: Montserrat 20 for big and huge, 14 for small, which reads in capitals as the small dot font does
 *     (D28: the fonts phase 1 draws with; the mockup's 27 px and 58 px are drawn at 20), centred down its box;
 *   - a badge: a round-cornered block, its text white and centred;
 *   - a chip: a block, broken down its height when dashed;
 *   - a track's line: solid, dashed (12 px on, 8 off) or dotted (a round dot every 8 px), at least 3 px thick;
 *   - a ring: white, with an fg edge;
 *   - a button: a round-cornered outline and its label, or (primary) filled, its label in the paper's colour;
 *   - an icon: its dots, each a 3 px square.
 *
 * The firmware leaves LVGL's complex drawing off (device/sdkconfig.defaults: CONFIG_LV_DRAW_SW_COMPLEX, for
 * the flash N6 keeps free), and without it LVGL draws neither a round corner nor a border. So every shape here
 * is square rectangles: a round corner is a stack of rows, each cut in by the circle's edge, and an outline is
 * the shape in its ink with the shape inside it in the paper's colour, which is all a button lies on.
 */
#include "paint_map.h"

#include <math.h>
#include <stdio.h>
#include <string.h>

#include "dotfont.h"

#define P UI_DOT_PX
#define TEXT_SLACK 16 /* px past a text's box: Montserrat is narrower than the dot font, but never wraps */
#define QUEUED_MAX 32 /* draw tasks queued on the layer before they're drawn: each holds LVGL's heap till then */

/* The canvas being painted, and its layer: LVGL queues each draw on the layer as a task, drawn when the layer is
 * finished, so the painter finishes it every QUEUED_MAX draws and starts another, in order. A screen of round
 * shapes is hundreds of draws, more than LVGL's heap holds at once. */
typedef struct {
    lv_obj_t *canvas;
    lv_layer_t layer;
    int queued;
} painter_t;

/* Counts a draw queued on p's layer, and draws what's queued once there are QUEUED_MAX. */
static void queued(painter_t *p)
{
    if (++p->queued >= QUEUED_MAX) {
        lv_canvas_finish_layer(p->canvas, &p->layer);
        lv_canvas_init_layer(p->canvas, &p->layer);
        p->queued = 0;
    }
}

/* A square block, w x h px at (x, y): what LVGL's simple drawing does. */
static void block(painter_t *p, int x, int y, int w, int h, uint32_t rgb)
{
    if (w <= 0 || h <= 0) {
        return;
    }
    lv_draw_rect_dsc_t d;
    lv_draw_rect_dsc_init(&d);
    d.bg_color = lv_color_hex(rgb);
    d.bg_opa = LV_OPA_COVER;
    d.radius = 0;
    lv_area_t a = {x, y, x + w - 1, y + h - 1};
    lv_draw_rect(&p->layer, &d, &a);
    queued(p);
}

/* How far row j of a shape h px tall, with corners of radius r, is cut in from each side: the circle's edge
 * at the row's middle, rounded to the nearest pixel; 0 between the corners. */
static int corner_cut(int j, int h, int r)
{
    int from_end = j < h - 1 - j ? j : h - 1 - j;
    if (from_end >= r) {
        return 0;
    }
    float dy = (float)r - ((float)from_end + 0.5f);
    return r - (int)lroundf(sqrtf((float)(r * r) - dy * dy));
}

/* A block with round corners of radius r, at most half its width or height, as rows of square blocks: one for
 * each run of rows the corners cut in alike, top and bottom, and one for the rows between, which they don't cut.
 * The cut only shrinks down a corner, so a corner's rows from the first it doesn't cut are the middle block's. */
static void rect(painter_t *p, int x, int y, int w, int h, uint32_t rgb, int radius)
{
    int r = radius;
    r = r > w / 2 ? w / 2 : r;
    r = r > h / 2 ? h / 2 : r;
    int j = 0;
    while (j < r) {
        int cut = corner_cut(j, h, r), n = 1;
        if (cut == 0) {
            break;
        }
        while (j + n < r && corner_cut(j + n, h, r) == cut) {
            n++;
        }
        block(p, x + cut, y + j, w - 2 * cut, n, rgb);
        block(p, x + cut, y + h - j - n, w - 2 * cut, n, rgb);
        j += n;
    }
    block(p, x, y + j, w, h - 2 * j, rgb);
}

/* An outline width px wide in rgb, round-cornered: the shape in rgb, then the shape inside it in the paper. */
static void edge(painter_t *p, int x, int y, int w, int h, uint32_t rgb, uint32_t paper, int radius, int width)
{
    rect(p, x, y, w, h, rgb, radius);
    rect(p, x + width, y + width, w - 2 * width, h - 2 * width, paper, radius > width ? radius - width : 0);
}

static const lv_font_t *font_of(ui_size_t size)
{
    return size == UI_SIZE_SMALL ? &lv_font_montserrat_14 : &lv_font_montserrat_20;
}

/* Montserrat, as LVGL builds it in, has printable ASCII alone: the dot fonts' other characters, in ASCII. */
static const struct {
    const char *utf8, *ascii;
} ASCII[] = {{"\xe2\x80\xa6", "..."}, {"\xc2\xb7", "-"}, {"\xc3\x97", "x"}, {"\xe2\x80\x99", "'"},
             {"\xe2\x80\x93", "-"}, {"\xc2\xa3", "GBP"}};

/* s, with ASCII[]'s stand-ins, in capitals for small. */
static void montserrat_text(const char *s, ui_size_t size, char out[APP_TEXT_MAX + 1])
{
    size_t n = 0;
    while (*s != '\0' && n < APP_TEXT_MAX) {
        size_t k = 0;
        while (k < sizeof(ASCII) / sizeof(ASCII[0]) && strncmp(s, ASCII[k].utf8, strlen(ASCII[k].utf8)) != 0) {
            k++;
        }
        if (k < sizeof(ASCII) / sizeof(ASCII[0])) {
            for (const char *a = ASCII[k].ascii; *a != '\0' && n < APP_TEXT_MAX; a++) {
                out[n++] = *a;
            }
            s += strlen(ASCII[k].utf8);
            continue;
        }
        char c = *s++;
        out[n++] = size == UI_SIZE_SMALL && c >= 'a' && c <= 'z' ? (char)(c - 'a' + 'A') : c;
    }
    out[n] = '\0';
}

/* s in size, in the box at (x, y), w x h px, centred down it and aligned across it. */
static void text(painter_t *p, int x, int y, int w, int h, const char *s, ui_size_t size, uint32_t rgb,
                 lv_text_align_t align)
{
    char buf[APP_TEXT_MAX + 1];
    montserrat_text(s, size, buf);
    lv_draw_label_dsc_t d;
    lv_draw_label_dsc_init(&d);
    d.color = lv_color_hex(rgb);
    d.font = font_of(size);
    d.text = buf;
    d.text_local = 1; /* LVGL copies it: buf is gone before the layer is drawn */
    d.align = align;
    int lh = lv_font_get_line_height(d.font), top = y + (h - lh) / 2;
    lv_area_t a = {x, top, x + w - 1, top + lh - 1};
    lv_draw_label(&p->layer, &d, &a);
    queued(p);
}

static void icon(painter_t *p, const ui_box_t *b, uint32_t rgb)
{
    const dotfont_icon_t *ic = dotfont_icon(b->text);
    for (int j = 0; ic != NULL && j < ic->h; j++) {
        for (int i = 0; i < ic->w; i++) {
            if (dotfont_lit(dotfont_icon_rows + ic->row, j, i)) {
                rect(p, (b->x + i) * P, (b->y + j) * P, 3, 3, rgb, 1);
            }
        }
    }
}

static void line(painter_t *p, const ui_box_t *b, uint32_t rgb)
{
    int th = b->h * 3 > 3 ? b->h * 3 : 3, y = b->y * P + (b->h * P - th) / 2, x0 = b->x * P, x1 = (b->x + b->w) * P;
    if (b->seg == APP_SEG_DASH) {
        for (int x = x0; x < x1; x += 20) {
            rect(p, x, y, x + 12 < x1 ? 12 : x1 - x, th, rgb, 0);
        }
    } else if (b->seg == APP_SEG_DOTS) {
        for (int x = x0; x + 4 <= x1; x += 8) {
            rect(p, x, y + th / 2 - 2, 4, 4, rgb, 2);
        }
    } else {
        rect(p, x0, y, x1 - x0, th, rgb, 0);
    }
}

static void paint_box(painter_t *p, const ui_box_t *b, const ui_theme_t *t)
{
    if (b->ink.role == UI_INK_NONE) {
        return; /* unlit: a blinking cell in its unlit second */
    }
    uint32_t rgb = ui_ink_rgb(t, b->ink);
    int x = b->x * P, y = b->y * P, w = b->w * P, h = b->h * P;
    switch (b->kind) {
    case UI_BOX_TEXT:
        text(p, x, y, w + TEXT_SLACK, h, b->text, (ui_size_t)b->size, rgb, LV_TEXT_ALIGN_LEFT);
        break;
    case UI_BOX_FILL:
        rect(p, x, y, w, h, rgb, b->round ? 6 : 0);
        break;
    case UI_BOX_BADGE:
        rect(p, x, y + 3, w, h - 6, rgb, 7);
        text(p, x, y, w, h, b->text, UI_SIZE_BIG, 0xffffff, LV_TEXT_ALIGN_CENTER);
        break;
    case UI_BOX_CHIP:
        if (!b->dash) {
            rect(p, x, y + 2, w, h - 4, rgb, 0);
        }
        for (int j = 0; b->dash && j < h; j += 20) {
            rect(p, x, y + j, w, j + 12 < h ? 12 : h - j, rgb, 0);
        }
        break;
    case UI_BOX_ICON:
        icon(p, b, rgb);
        break;
    case UI_BOX_LINE:
        line(p, b, rgb);
        break;
    case UI_BOX_RING: {
        int cx = x + P / 2, cy = y + P / 2; /* a circle 17 px across, its edge 3 px of fg, white inside */
        edge(p, cx - 8, cy - 8, 17, 17, t->ink[UI_INK_FG], 0xffffff, 8, 3);
        break;
    }
    case UI_BOX_BUTTON: {
        int bx = x + 2, by = y + 2, bw = w - 4, bh = h - 4;
        if (b->primary) {
            rect(p, bx, by, bw, bh, t->ink[UI_INK_PRIMARY], 12);
            text(p, bx, by, bw, bh, b->text, (ui_size_t)b->size, t->bg, LV_TEXT_ALIGN_CENTER);
        } else {
            edge(p, bx, by, bw, bh, t->ink[UI_INK_BTN], t->bg, 12, 2);
            text(p, bx, by, bw, bh, b->text, (ui_size_t)b->size, t->ink[UI_INK_BTN_INK], LV_TEXT_ALIGN_CENTER);
        }
        break;
    }
    }
}

void ui_paint_map(lv_obj_t *canvas, const ui_layout_t *l, const ui_theme_t *t)
{
    lv_canvas_fill_bg(canvas, lv_color_hex(t->bg), LV_OPA_COVER);
    painter_t p = {.canvas = canvas};
    lv_canvas_init_layer(canvas, &p.layer);
    for (int i = 0; i < l->n_boxes; i++) {
        paint_box(&p, &l->boxes[i], t);
    }
    lv_canvas_finish_layer(canvas, &p.layer);
}
