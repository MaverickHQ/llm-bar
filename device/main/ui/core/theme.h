/* The themes (phase 2's R6, D29, D30): a palette and a way of painting, nothing else, so every theme
 * draws the same layout (D23). The palettes are the approved mockup's (mockup/assets/bar.js, THEMES):
 *   - platform, the default: amber dots, like the countdown signs at stops;
 *   - tracker: full-colour dots;
 *   - map: crisp and light, painted by the map painter (ui/paint_map.c) with LVGL.
 * Plain C: no LVGL.
 */
#pragma once

#include <stdbool.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

/** A box's colour, by role. The first eight follow the cells' tones (app.h's app_cell_tone_t). */
typedef enum {
    UI_INK_NONE,   /**< unlit: a dot theme's dot is left dark, even over what's under it */
    UI_INK_FG,     /**< the tones: fg, dim, hi, accent, warn, live, bad */
    UI_INK_DIM,
    UI_INK_HI,
    UI_INK_ACCENT,
    UI_INK_WARN,
    UI_INK_LIVE,
    UI_INK_BAD,
    UI_INK_TIME,    /**< a time cell with no tone of its own */
    UI_INK_NOW,     /**< a track's ring */
    UI_INK_SEL,     /**< the selected row's bar */
    UI_INK_BADGE,   /**< a badge with no colour of its own */
    UI_INK_BTN,     /**< a button's outline */
    UI_INK_BTN_INK, /**< a button's label */
    UI_INK_PRIMARY, /**< a primary button's fill */
    UI_INK_RGB,     /**< the box's own colour, from the host (#rrggbb): lifted on the dot themes */
    UI_INK_ROLES
} ui_ink_role_t;

typedef struct {
    uint8_t role; /**< ui_ink_role_t */
    uint32_t rgb; /**< 0xRRGGBB, for UI_INK_RGB */
} ui_ink_t;

typedef struct {
    const char *name;
    bool dots;         /**< painted as 160 x 43 dots (platform, tracker); else crisply (map) */
    bool badge_block;  /**< a badge is a lit block with its text cut out (or, crisp, in white); else its
                            text alone, lit in the badge's colour (tracker) */
    uint32_t bg;       /**< the panel between dots, or the map's paper */
    uint32_t unlit;    /**< an unlit dot */
    uint32_t ink[UI_INK_RGB]; /**< 0xRRGGBB by role; UI_INK_NONE's is unused */
} ui_theme_t;

/** The theme called name; platform for NULL, "" or a name it doesn't know (R6.4). */
const ui_theme_t *ui_theme(const char *name);

/**
 * D29's rule for a host's colour on the dot themes: in HSL, a lightness under 0.55 is raised to 0.55,
 * keeping hue and saturation; a near-grey (saturation under 0.1) with lightness under 0.2 becomes #e6e6e6.
 */
uint32_t ui_lift(uint32_t rgb);

/** The 0xRRGGBB ink paints in theme t: its role's colour, or its own, lifted on a dot theme. */
uint32_t ui_ink_rgb(const ui_theme_t *t, ui_ink_t ink);

#ifdef __cplusplus
}
#endif
