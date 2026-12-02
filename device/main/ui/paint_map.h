/* The map painter (phase 2's D22, D28): the layout's boxes, painted crisply with LVGL on the canvas, for the
 * map theme. The dot themes are paint_dot.h's. The boxes and touch targets are the layout's, the same in every
 * theme (D23). */
#pragma once

#include "layout.h"
#include "lvgl.h"
#include "theme.h"

#ifdef __cplusplus
extern "C" {
#endif

/** Paints l onto canvas (640 x 172 RGB565) in theme t. Call with the UI lock held. */
void ui_paint_map(lv_obj_t *canvas, const ui_layout_t *l, const ui_theme_t *t);

#ifdef __cplusplus
}
#endif
