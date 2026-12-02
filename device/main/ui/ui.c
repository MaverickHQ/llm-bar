/* The firmware's UI (ui.h), in phase 2's look (D22): one lv_canvas of 640 x 172 RGB565, in PSRAM on the board, whose
 * pixels are also the display's frame, so LVGL's refresh only flushes them (make_screen; task 12.1, N7).
 *
 * ui_render lays the render model out in dots (ui/core/layout.c), then paints it in the theme setup named:
 *   - the dot themes (platform, tracker) light 160 x 43 dots (ui/core/paint_dot.c), and each lit dot is a 4 x 4
 *     sprite with soft corners, blended from its colour; an unlit dot is a dim 2 x 2 (D27);
 *   - map paints the same boxes crisply with LVGL (paint_map.c, D28).
 * The layout's touch targets are the same in every theme (D23), and ui_hit reads them for a touch.
 *
 * Confirming a pairing (phase 1's R9.7) keeps phase 1's screen in LVGL labels: the Mac's name, both keys'
 * fingerprints in full, and how to answer. 50-character fingerprints don't fit across the dot fonts.
 *
 * A line it has to cut is logged at WARN, "ui: line cut, <n> px over <w> px" (ADR 0020): a card's line, as the
 * layout cuts it in the dot fonts (n and w are its dots, 4 px each), and a label of the confirm screen.
 */
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>

#include "esp_log.h"
#include "layout.h"
#include "lcd349.h"
#include "paint_dot.h"
#include "paint_map.h"
#include "theme.h"
#include "ui.h"

#if __has_include("esp_attr.h")
#include "esp_attr.h"
#endif
#ifndef EXT_RAM_BSS_ATTR
#define EXT_RAM_BSS_ATTR /* a build with no PSRAM to place it in */
#endif

#define SCREEN_W 640
#define SCREEN_H 172
#define MARGIN 12      /* the pairing confirm screen's text off the bezel */
#define ROW_PAD 3
#define TEXT_W (SCREEN_W - 2 * MARGIN)

#define FONT_BAND (&lv_font_montserrat_14)
#define FONT_BODY (&lv_font_montserrat_20)

/* The canvas's pixels, the layout, the layout last drawn and the dots: in PSRAM on the board (N4). */
static EXT_RAM_BSS_ATTR uint16_t s_px[SCREEN_W * SCREEN_H] __attribute__((aligned(4)));
static EXT_RAM_BSS_ATTR ui_layout_t s_layout;
static EXT_RAM_BSS_ATTR ui_layout_t s_drawn;
static EXT_RAM_BSS_ATTR ui_dots_t s_dots;
static bool s_has_drawn;     /* s_drawn is on the canvas */
static uint8_t s_drawn_theme;
static uint32_t s_frames;    /* the frames drawn: each logs "ui: frame" */
static const char *TAG = "ui";
static lv_obj_t *s_canvas; /* the screen, every screen but confirming a pairing */
static lv_obj_t *s_pair;   /* confirming a pairing: phase 1's labels */

static const char *const THEME_NAMES[] = {[APP_THEME_PLATFORM] = "platform", [APP_THEME_TRACKER] = "tracker",
                                          [APP_THEME_MAP] = "map"};

/* The theme r names; platform for one out of range. */
static const ui_theme_t *theme_of(const app_render_t *r)
{
    return ui_theme(THEME_NAMES[r->theme < sizeof(THEME_NAMES) / sizeof(THEME_NAMES[0]) ? r->theme : 0]);
}

/* ---- confirming a pairing: phase 1's screen ---- */

/* One line of text, w wide, ending in "..." if it's longer, and then logged at WARN with how far
 * over it runs (ADR 0020): the host measures lines by the advances, so a cut line is a bug. */
static lv_obj_t *text(lv_obj_t *parent, const lv_font_t *font, lv_color_t color, int32_t x, int32_t y, int32_t w,
                      lv_text_align_t align, const char *s)
{
    lv_point_t size;
    lv_text_get_size(&size, s, font, 0, 0, LV_COORD_MAX, LV_TEXT_FLAG_NONE);
    if (size.x > w) {
        ESP_LOGW(TAG, "line cut, %ld px over %ld px", (long)(size.x - w), (long)w);
    }
    lv_obj_t *l = lv_label_create(parent);
    lv_obj_set_style_text_font(l, font, 0);
    lv_obj_set_style_text_color(l, color, 0);
    lv_obj_set_style_text_align(l, align, 0);
    lv_label_set_long_mode(l, LV_LABEL_LONG_MODE_DOTS);
    lv_obj_set_pos(l, x, y);
    lv_obj_set_size(l, w, lv_font_get_line_height(font));
    lv_label_set_text(l, s);
    return l;
}

/* A prov_offer to confirm: the Mac's name, both full fingerprints to compare with provision's, and how to answer,
 * centred, in the theme's fg on its background. Confirmed by the hold, the fingerprints stay up while provision
 * asks on the Mac (task 17.0g). */
static void draw_pair_confirm(lv_obj_t *body, const app_render_t *r)
{
    const ui_theme_t *t = theme_of(r);
    lv_color_t fg = lv_color_hex(t->ink[UI_INK_FG]);
    lv_obj_set_style_bg_color(body, lv_color_hex(t->bg), 0);
    lv_obj_set_style_bg_opa(body, LV_OPA_COVER, 0);
    int32_t h1 = lv_font_get_line_height(FONT_BODY), h2 = lv_font_get_line_height(FONT_BAND);
    int32_t y = (SCREEN_H - h1 - 3 * (h2 + ROW_PAD)) / 2;
    char line[APP_HOST_NAME_MAX + APP_FP_MAX + 16];
    snprintf(line, sizeof(line), "PAIR WITH %s?", r->pair.host_name);
    text(body, FONT_BODY, fg, MARGIN, y, TEXT_W, LV_TEXT_ALIGN_CENTER, line);
    y += h1 + ROW_PAD;
    snprintf(line, sizeof(line), "HOST %s", r->pair.host_fp);
    text(body, FONT_BAND, fg, MARGIN, y, TEXT_W, LV_TEXT_ALIGN_CENTER, line);
    y += h2 + ROW_PAD;
    snprintf(line, sizeof(line), "DEV %s", r->pair.dev_fp);
    text(body, FONT_BAND, fg, MARGIN, y, TEXT_W, LV_TEXT_ALIGN_CENTER, line);
    y += h2 + ROW_PAD;
    text(body, FONT_BAND, fg, MARGIN, y, TEXT_W, LV_TEXT_ALIGN_CENTER,
         r->pair.confirmed ? "Now confirm on the Mac; PWR cancels" : "Hold BOOT 1 s to pair; a press cancels");
}

/* ---- the canvas ---- */

static uint16_t rgb565(uint32_t c)
{
    return (uint16_t)(((c >> 8) & 0xf800) | ((c >> 5) & 0x07e0) | ((c >> 3) & 0x001f));
}

/* Halfway from a to b, by channel. */
static uint32_t blend(uint32_t a, uint32_t b)
{
    uint32_t out = 0;
    for (int s = 0; s < 24; s += 8) {
        out |= ((((a >> s) & 0xff) + ((b >> s) & 0xff)) / 2) << s;
    }
    return out;
}

/* Two pixels, a first and b second, as one 32-bit store puts them in the canvas (little-endian). */
typedef uint32_t __attribute__((may_alias)) px2_t;

static uint32_t px2(uint16_t a, uint16_t b)
{
    return (uint32_t)a | (uint32_t)b << 16;
}

_Static_assert(UI_DOT_PX == 4, "a dot is two 32-bit stores wide");

/* The dots, as sprites (D27): a lit dot fills its 4 x 4, its corners halfway to the background; an unlit dot is
 * the theme's unlit colour in the middle 2 x 2. A dot's top and bottom pixel rows are alike (its edge row), and so
 * are the two between (its middle row): so each row of dots is put as its first two pixel rows, two pixels a store,
 * and those are copied to its last two (task 12.1, N7: a quarter of the stores the pixel-at-a-time loop made). */
static void blit_dots(const ui_theme_t *t)
{
    uint16_t bg = rgb565(t->bg), unlit = rgb565(t->unlit);
    const uint32_t dark_edge = px2(bg, bg), dark_mid0 = px2(bg, unlit), dark_mid1 = px2(unlit, bg);
    for (int y = 0; y < UI_GH; y++) {
        uint16_t *row = &s_px[y * UI_DOT_PX * SCREEN_W];
        px2_t *edge = (px2_t *)row, *mid = (px2_t *)(row + SCREEN_W);
        uint32_t last = 0, lit_edge0 = 0, lit_edge1 = 0, lit_mid = 0; /* the last lit colour's: dots run in colours */
        for (int x = 0; x < UI_GW; x++) {
            uint32_t d = s_dots.dot[y][x];
            if (!(d & UI_LIT)) {
                edge[2 * x] = dark_edge;
                edge[2 * x + 1] = dark_edge;
                mid[2 * x] = dark_mid0;
                mid[2 * x + 1] = dark_mid1;
                continue;
            }
            if (d != last) {
                uint16_t c = rgb565(d & 0xffffffu), corner = rgb565(blend(d & 0xffffffu, t->bg));
                lit_edge0 = px2(corner, c);
                lit_edge1 = px2(c, corner);
                lit_mid = px2(c, c);
                last = d;
            }
            edge[2 * x] = lit_edge0;
            edge[2 * x + 1] = lit_edge1;
            mid[2 * x] = lit_mid;
            mid[2 * x + 1] = lit_mid;
        }
        memcpy(row + 2 * SCREEN_W, row + SCREEN_W, SCREEN_W * sizeof(uint16_t)); /* the middle row again */
        memcpy(row + 3 * SCREEN_W, row, SCREEN_W * sizeof(uint16_t));            /* the edge row again */
    }
}

/* The screen: the canvas, whose pixels are also the display's frame, and the pairing confirm's labels over it.
 *
 * The kit renders whole frames (lv_display_set_buffers' FULL mode) into a frame of its own, then flushes it. With
 * the canvas on the screen, every refresh blended all 220 KB of the canvas into that frame, PSRAM to PSRAM: about
 * 19 ms of N7's 40 (task 10.3). So the canvas's pixels are the display's frame (LVGL's own API on the kit's display,
 * lcd349_display(); the kit's flush takes whatever frame LVGL hands it), and the canvas, the screen and the bottom
 * layer draw nothing over them: the canvas is hidden, the screen and the bottom layer clear. A refresh then only
 * flushes what ui_render painted (task 12.1). The pairing confirm's labels, when shown, have an opaque background
 * and are rendered into the frame as before; the next canvas frame paints every pixel again (s_has_drawn). */
static void make_screen(void)
{
    lv_display_t *disp = lcd349_display();
    lv_display_set_buffers(disp, s_px, NULL, sizeof(s_px), LV_DISPLAY_RENDER_MODE_FULL);
    lv_obj_set_style_bg_opa(lv_display_get_layer_bottom(disp), LV_OPA_TRANSP, 0);
    lv_obj_t *scr = lv_screen_active();
    lv_obj_clean(scr);
    lv_obj_set_scrollable(scr, false);
    lv_obj_set_style_bg_opa(scr, LV_OPA_TRANSP, 0);
    s_canvas = lv_canvas_create(scr);
    lv_canvas_set_buffer(s_canvas, s_px, SCREEN_W, SCREEN_H, LV_COLOR_FORMAT_RGB565);
    lv_obj_set_pos(s_canvas, 0, 0);
    lv_obj_add_flag(s_canvas, LV_OBJ_FLAG_HIDDEN); /* its pixels are the frame: drawn, it would copy them onto themselves */
    s_pair = lv_obj_create(scr);
    lv_obj_remove_style_all(s_pair);
    lv_obj_set_scrollable(s_pair, false);
    lv_obj_set_clickable(s_pair, false);
    lv_obj_set_pos(s_pair, 0, 0);
    lv_obj_set_size(s_pair, SCREEN_W, SCREEN_H);
    lv_obj_add_flag(s_pair, LV_OBJ_FLAG_HIDDEN);
}

/* What the clock cells show: the host's time, as the RTC keeps it: the glue sets it from each time line (R9.2). */
static ui_now_t now(void)
{
    int64_t t = 0;
    ui_now_t n = {.clock_known = lcd349_rtc_get(&t) == LCD349_OK && t > 1600000000, .unix_s = t};
    return n;
}

/* Whether s_layout, in theme, is what's on the canvas: then there's nothing to draw. */
static bool unchanged(uint8_t theme)
{
    const ui_layout_t *a = &s_layout, *b = &s_drawn;
    return s_has_drawn && theme == s_drawn_theme && a->n_boxes == b->n_boxes && a->n_targets == b->n_targets &&
           memcmp(a->boxes, b->boxes, a->n_boxes * sizeof(a->boxes[0])) == 0 &&
           memcmp(a->targets, b->targets, a->n_targets * sizeof(a->targets[0])) == 0;
}

#if CONFIG_LLMBAR_TEST_HOOKS
static uint32_t s_parts[3]; /* the last frame's: laying out, painting, putting the dots (ui_parts) */
static uint64_t s_part_t;
#define PART_START() (s_part_t = lcd349_time_us())
#define PART(i)                                                                                                        \
    do {                                                                                                               \
        uint64_t t_ = lcd349_time_us();                                                                                \
        s_parts[i] = (uint32_t)(t_ - s_part_t);                                                                        \
        s_part_t = t_;                                                                                                 \
    } while (0)

void ui_parts(uint32_t us[3])
{
    lcd349_ui_lock();
    memcpy(us, s_parts, sizeof(s_parts));
    lcd349_ui_unlock();
}
#else
#define PART_START() ((void)0)
#define PART(i) ((void)0)
#endif

void ui_render(const app_render_t *r)
{
    lcd349_ui_lock();
    if (s_canvas == NULL) {
        make_screen();
    }
    PART_START();
    ui_now_t n = now();
    ui_layout(r, &n, &s_layout);
    PART(0);
    if (r->screen == APP_SCREEN_PAIR_CONFIRM) {
        lv_obj_clean(s_pair);
        draw_pair_confirm(s_pair, r);
        lv_obj_remove_flag(s_pair, LV_OBJ_FLAG_HIDDEN);
        s_has_drawn = false; /* the labels are rendered over the canvas's pixels */
        s_frames++;
        ESP_LOGI(TAG, "frame");
        lcd349_ui_unlock();
        return;
    }
    if (unchanged(r->theme)) { /* the same screen: no frame (N7); a blink's turn or a change is a new one */
        lcd349_ui_unlock();
        return;
    }
    lv_obj_add_flag(s_pair, LV_OBJ_FLAG_HIDDEN);
    for (int i = 0; i < s_layout.n_cuts; i++) { /* the lines the layout cut, once a frame (ADR 0020) */
        ESP_LOGW(TAG, "line cut, %d px over %d px", s_layout.cuts[i].over * UI_DOT_PX, s_layout.cuts[i].room * UI_DOT_PX);
    }
    const ui_theme_t *t = theme_of(r);
    if (t->dots) {
        ui_paint_dots(&s_layout, t, &s_dots);
        PART(1);
        blit_dots(t);
        PART(2);
    } else {
        ui_paint_map(s_canvas, &s_layout, t);
        PART(1);
        PART(2);
    }
    lv_obj_invalidate(lv_screen_active()); /* the canvas is hidden (make_screen): the screen asks for the refresh */
    memcpy(&s_drawn, &s_layout, sizeof(s_drawn));
    s_drawn_theme = r->theme;
    s_has_drawn = true;
    s_frames++;
    ESP_LOGI(TAG, "frame");
    lcd349_ui_unlock();
}

uint32_t ui_frames(void)
{
    lcd349_ui_lock();
    uint32_t n = s_frames;
    lcd349_ui_unlock();
    return n;
}

app_hit_t ui_hit(int16_t x, int16_t y)
{
    static const uint8_t KINDS[] = {[UI_TARGET_ROW] = APP_HIT_ROW, [UI_TARGET_ACTION] = APP_HIT_ACTION,
                                    [UI_TARGET_TITLE] = APP_HIT_TITLE};
    app_hit_t hit = {.kind = APP_HIT_NONE};
    lcd349_ui_lock();
    const ui_target_t *t = ui_target_at(&s_layout, x / UI_DOT_PX, y / UI_DOT_PX);
    if (t != NULL) {
        hit.kind = KINDS[t->kind];
        hit.index = t->index;
    }
    lcd349_ui_unlock();
    return hit;
}

/* hello's caps (R9.1, ADR 0021's decision 2): the font a notice's, brief's and answer's lines are drawn in, the small
 * dots, measured by the layout (ui_measure_dots), so the host measures a line by what the bar draws. Until then
 * (ADR 0020) they were Montserrat 20's, phase 1's card font. */
void ui_measure(app_caps_t *caps)
{
    ui_measure_dots(caps);
}
