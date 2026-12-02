/* The firmware's UI (design §Architecture, device/main/ui): LVGL screens drawn from the app core's
 * render model (app.h's app_render_t). Nothing here knows an app: the screens are the protocol's
 * (board, brief, notice, answer, and the credits from setup), and every word on them came from
 * the host, except the screens' titles, the marks below and the pairing screen's (R9.3, R9.7).
 */
#pragma once

#include "app.h"

#ifdef __cplusplus
extern "C" {
#endif

/**
 * Draws r on the active screen, replacing what was there. Takes the UI lock (lcd349_ui_lock), so
 * call it from any task, and from LVGL callbacks too (the lock is recursive).
 */
void ui_render(const app_render_t *r);

/**
 * What the screen ui_render last drew has under panel pixel (x, y): a row, an action or the title, by the
 * layout's touch targets (phase 2's design §The core's touch event), for APP_EV_TOUCH's hit. Takes the UI lock.
 */
app_hit_t ui_hit(int16_t x, int16_t y);

/**
 * The frames ui_render has drawn. It draws one, and logs "ui: frame", only when what it lays out differs from
 * what's on the screen: the render model changed, or a blink turned (phase 2's R7.7, N7). Takes the UI lock.
 */
uint32_t ui_frames(void);

/**
 * A test build's (CONFIG_LLMBAR_TEST_HOOKS; the drawing-time check, task 12.1): the last frame ui_render drew, in µs
 * laying it out, painting it (the dots, or the map painter into the frame) and putting the dots into the frame's
 * pixels (0 for map). Defined only in a test build.
 */
void ui_parts(uint32_t us[3]);

/**
 * hello's caps (an app_measure_fn, R9.1; ADR 0020, and ADR 0021's decision 2): the lines a card shows;
 * the characters each line holds, measured from the font a notice's, brief's and answer's lines are
 * drawn in, the small dots: the line's width divided by the widest printable ASCII glyph's advance, so
 * any text of that many characters fits; and each line's width, a card row's 158 dots in px, with that
 * font's advance of each of 0x20 to 0x7E, so the host can measure a line by its real width. It's the
 * layout's ui_measure_dots. Needs no lock.
 */
void ui_measure(app_caps_t *caps);

/**
 * The demo build (CONFIG_LLMBAR_UI_DEMO, seam S1-14): shows each of the fixture render models in
 * turn, one per BOOT press, logging "ui-demo: showing <name>" when each is drawn. Call after
 * lcd349_init(); it returns once the first is shown. Without CONFIG_LLMBAR_UI_DEMO it isn't built.
 */
void ui_demo_run(void);

#ifdef __cplusplus
}
#endif
