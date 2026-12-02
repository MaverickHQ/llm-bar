/* The layout (phase 2's D23, design §The layout, in dots): the render model in, a list of boxes in dots
 * and the touch targets out. Every theme paints the same boxes (the dot painter, paint_dot.h; the map
 * painter, ui/paint_map.c), so a screen's boxes and touch targets are the same in each.
 *
 * The screen is 160 x 43 dots, 4 px apart (the panel's 640 x 172). Text is measured, and cut with an
 * ellipsis, in the dot fonts (dotfont.h) whatever the theme: Montserrat, the map's, is narrower.
 * Plain C: no LVGL, so the host tests build it (seam S2-1). No test reads the boxes: tests go in at a
 * scene and come out as dots and touch targets.
 */
#pragma once

#include <stdbool.h>
#include <stdint.h>

#include "app.h"
#include "theme.h"

#ifdef __cplusplus
extern "C" {
#endif

#define UI_GW 160 /**< the screen's dots across */
#define UI_GH 43  /**< ... and down */
#define UI_DOT_PX 4

#define UI_BOXES_MAX 160
#define UI_TARGETS_MAX 12

/** A text's size: the small font, the big one, or the big one doubled (huge). */
typedef enum {
    UI_SIZE_SMALL,
    UI_SIZE_BIG,
    UI_SIZE_HUGE,
} ui_size_t;

typedef enum {
    UI_BOX_TEXT,   /**< .text, its cap's top-left at x, y; w is its width */
    UI_BOX_FILL,   /**< a w x h block; .round leaves its corners out */
    UI_BOX_BADGE,  /**< a w x h badge reading .text (a dot theme cuts it out of a lit block) */
    UI_BOX_CHIP,   /**< a w x h block of a line's colour; .dash breaks it */
    UI_BOX_ICON,   /**< the icon named .text, its top-left at x, y */
    UI_BOX_LINE,   /**< a w x h run of a track: .seg is solid, dashed or dotted along it */
    UI_BOX_RING,   /**< a ring centred on x, y, its middle dark */
    UI_BOX_BUTTON, /**< a w x h button labelled .text in .size; .primary fills it */
} ui_box_kind_t;

typedef struct {
    uint8_t kind;    /**< ui_box_kind_t */
    uint8_t size;    /**< ui_size_t: a text's, a badge's or a button's label */
    uint8_t seg;     /**< app_seg_kind_t, for a line */
    bool round;      /**< a fill's corners left out */
    bool dash;       /**< a chip, broken */
    bool primary;    /**< a button, filled */
    int16_t x, y, w, h;
    ui_ink_t ink;
    char text[APP_TEXT_MAX + 1];
} ui_box_t;

/** What a touch target is, for the core's touch event (design §The core's touch event). */
typedef enum {
    UI_TARGET_ROW,    /**< a row of the render model: .index; a browse target */
    UI_TARGET_ACTION, /**< a button: .index of the render model's strip buttons (app_strip_t), × included */
    UI_TARGET_TITLE,  /**< the title row: next screen; a browse target */
} ui_target_kind_t;

typedef struct {
    uint8_t kind;  /**< ui_target_kind_t */
    uint8_t index;
    int16_t x, y, w, h; /**< in dots */
} ui_target_t;

#define UI_CUTS_MAX 8

/** A card's line the layout had to cut (ADR 0020: the UI logs it), in dots; or a line or a body row it had no room for
 * at all, below the strip's top (task 9f.1), with room 0, so it isn't dropped silently. */
typedef struct {
    int16_t over; /**< how far the whole line runs over its room */
    int16_t room; /**< its room's width: 0 for a line or row not drawn */
} ui_cut_t;

typedef struct {
    uint16_t n_boxes;
    ui_box_t boxes[UI_BOXES_MAX];
    uint8_t n_targets;
    ui_target_t targets[UI_TARGETS_MAX];
    uint8_t n_cuts; /**< a card's lines (not its cells, which are cut by design: R7.6) cut to fit, and its lines and
                         body rows with no room, the first UI_CUTS_MAX */
    ui_cut_t cuts[UI_CUTS_MAX];
} ui_layout_t;

/** What the render model doesn't hold: the time of day, for a clock cell. */
typedef struct {
    bool clock_known;
    int64_t unix_s; /**< the host's time now, Unix seconds (UTC): a clock cell adds the render model's utc_offset_s */
} ui_now_t;

/** Lays r out into l, painted in the order of l's boxes. */
void ui_layout(const app_render_t *r, const ui_now_t *now, ui_layout_t *l);

/** The touch target at dot (x, y), or NULL. */
const ui_target_t *ui_target_at(const ui_layout_t *l, int x, int y);

/** The width in dots of text in size (no gap after its last glyph). */
int ui_text_w(const char *text, ui_size_t size);

/** An icon's width in dots, or 0 for a name with no icon. */
int ui_icon_w(const char *name);

/**
 * hello's caps (R9.1, ADR 0021's decision 2), the app core's measure (app_measure_fn): the font a notice's, brief's
 * and answer's lines are drawn in, the small dots. Three lines of a card row's room in px; each of 0x20 to 0x7E's
 * advance, its glyph's dots and the font's gap times UI_DOT_PX (a-z take A-Z's, as the font draws them); and the
 * characters a line holds by the widest glyph's advance.
 */
void ui_measure_dots(app_caps_t *caps);

#ifdef __cplusplus
}
#endif
