/* The dot painter (phase 2's D22, D27): a layout's boxes lit as 160 x 43 dots in a dot theme (platform,
 * tracker), then each dot drawn into the canvas's RGB565 pixels. Plain C: no LVGL, so the host tests
 * build it, and print the dots as dot text (design §The dot text).
 */
#pragma once

#include <stdint.h>

#include "layout.h"
#include "theme.h"

#ifdef __cplusplus
extern "C" {
#endif

/** A dot's value when lit: UI_LIT with its colour, 0xRRGGBB, in the low 24 bits. An unlit dot is 0. */
#define UI_LIT 0x01000000u

typedef struct {
    uint32_t dot[UI_GH][UI_GW];
} ui_dots_t;

/** Lights l's boxes in theme t, in their order, into d (cleared first). */
void ui_paint_dots(const ui_layout_t *l, const ui_theme_t *t, ui_dots_t *d);

#ifdef __cplusplus
}
#endif
