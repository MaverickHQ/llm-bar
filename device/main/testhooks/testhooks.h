/* Test hooks (lane board, tasks 16.1-16.5 and phase 2's 10.1-10.3, seam S1-11): the app core's
 * timestamped log on the serial console, which the board checks in tools/measure read, and "@T " lines
 * from them.
 *
 * Compiled in only with CONFIG_LLMBAR_TEST_HOOKS (tools/measure's test build). A release build has
 * none of it: the calls below are empty, and the pump passes no "@T " line on.
 *
 * Every log line is "@L <ms> <what>", <ms> on the core's clock (pump_now), so two of them can be
 * subtracted on the device's own clock. None carries a line's text or a stored value. Only these from
 * the host are printed, each only when it's plain: a line's "t" (card, setup, ...), a card's tone name,
 * and a verb's verb and action id (plain words, an action's with ":", "-" and "."); and a touch
 * button's label (printable ASCII). The labels are the app's own, drawn on the screen anyway, so the
 * touch check (phase 2's 10.1) can name each button to the owner.
 *
 * Modelled on herdr-pager's firmware/main/testhooks/ (read, not copied).
 */
#pragma once

#include "app.h"
#include "sdkconfig.h"

#if CONFIG_LLMBAR_TEST_HOOKS

/** Logs ev as the core takes it at now:
 *   "@L <now> boot unpaired|paired"
 *   "@L <t> button BOOT|PWR down|up"      t the edge's own time
 *   "@L <now> link <state>"               down, connecting, connected, auth_refused, host_key_changed
 *   "@L <now> line <t>"                   a line from the host, by its "t" (card, setup, time, ...)
 *   "@L <now> fetch ok|failed <rows>"
 *   "@L <now> prov"                       a "@P " line (never its text: it can carry Wi-Fi passwords)
 *   "@L <now> touch down|up <x> <y> <hit>"  a touch's first sample or its lift (phase 2's R2), in panel
 *                                         px, and what the layout has there: none, title, row <i> or
 *                                         action <i> (the render model's row or strip button)
 */
void testhooks_event(const app_event_t *ev, app_ms_t now);

/** Logs the core's actions for s, as they're about to run at now:
 *   "@L <now> screen <name> rows <n> offline <k>"   a render: pair, pair_confirm, board, brief, ...
 *   "@L <now> send <t>"                             a line to the host, by its "t"
 *   "@L <now> send verb <verb> [<action>]"          a verb: act, ack, next or snooze, and an act's action
 *   "@L <now> fetch"                                an offline fetch asked for
 *   "@L <now> reboot"
 */
void testhooks_actions(const app_state_t *s, const app_out_t *out, app_ms_t now);

/** Logs the touch targets of the frame r was just drawn as (ui_render), when they, the selected row, the
 * strip's kind or the dimming differ from the frame it logged last (phase 2's 10.1):
 *   "@L <now> drawn <screen> selected <i> strip card|row dimmed 0|1 targets <n>"
 * then n lines, in the layout's order, each target's box in panel px:
 *   "@L <now> target row|title <index> <x> <y> <w> <h>"
 *   "@L <now> target action <index> <x> <y> <w> <h> <action> <label>"   "- x" for the strip's close
 * The targets are the layout's (ui/core/layout.h), laid out again from r: the boxes ui_hit tests. */
void testhooks_drawn(const app_render_t *r, app_ms_t now);

/** Starts timing a frame's drawing (phase 2's 10.3, N7): the pump calls it just before ui_render, on the app
 * task. It takes the UI lock, which testhooks_draw_end lets go, so the time is ui_render's alone, with no wait for
 * LVGL's refresh in it. The first call also starts timing LVGL's refreshes, on the kit's display. */
void testhooks_draw_begin(void);

/** Ends it, once ui_render has returned. If ui_render drew a frame (ui_frames moved), it logs
 *   "@L <ms> draw <us> <screen> <theme>"    ui_render's time: laying out and painting the canvas; ms as it
 *                                          ended, before LVGL's refresh of it can start
 * and, on the kit's UI task, each LVGL refresh that rendered:
 *   "@L <ms> refresh <us> <flush us>"      LV_EVENT_REFR_START to REFR_READY: the canvas rendered into the
 *                                          kit's frame and flushed to the panel (the kit renders whole
 *                                          frames and flushes synchronously), and the flushing alone,
 *                                          FLUSH_START to FLUSH_FINISH
 *   "@L <ms> parts <layout us> <paint us> <put us>"   after each draw line: ui_render's laying out, painting
 *                                          and putting the dots into the frame's pixels (ui_parts, task 12.1)
 * A frame's time is its drawing and the refresh after it. */
void testhooks_draw_end(const app_render_t *r);

/** Logs a line from the host as the link hands it over, on the link's task, before it's queued for the
 * core: "@L <now> recv <t>", and for a card that asks for a tone "@L <now> recv card <tone>", its tone's
 * name when it's a plain word. R9.5's 500 ms start from here. */
void testhooks_recv(const char *data, size_t len, app_ms_t now);

/** Logs a tone once the kit has taken it (lcd349_tone_seq returned): "@L <now> tone <name>", the name
 * only when it's a plain word, else "?". On the board the kit's audio task then opens the codec and
 * switches the amplifier on before the first sample is heard (lcd349-kit's hw/audio.c), so this is
 * where the device hands the tone over, not where the speaker starts. */
void testhooks_tone(const char *name, app_ms_t now);

/** Logs Wi-Fi joining or leaving a network: "@L <now> wifi up|down". */
void testhooks_wifi(bool up, app_ms_t now);

/** Logs a backlight level the core set (APP_ACT_BACKLIGHT), once the kit has taken it (phase 2's 10.2):
 * "@L <now> backlight <asked> <level>", level the kit's own reading back (lcd349_backlight_get). */
void testhooks_backlight(uint8_t asked, app_ms_t now);

/** Handles one console line that starts "@T ":
 *   "@T unpair"           forgets the pinned host key in namespace llmbar only, then restarts
 *   "@T press BOOT|PWR <ms>"  holds the button for ms (1-10000), as raw edges through the pump
 *   "@T heap"             "@L <ms> heap <internal free> <largest block> <lowest since reset> <PSRAM free>"
 *   "@T board"            "@L <ms> board status <hex> touch on|off": the kit's failed subsystems
 *                         (lcd349_board_status), and whether touch is up, so not among them (phase 2's 10.2)
 * and, with CONFIG_HEAP_USE_HOOKS (tools/measure/sdkconfig.test), the internal RAM each task holds (task 12.1):
 *   "@T heapreset"        "@L <ms> heapreset <bytes>": the highest total held so far is now's
 *   "@T heaptasks"        "@L <ms> heappeak <bytes> at <ms> now <bytes> blocks <n> full <n>": the most the tasks held
 *                         at once since the reset, and when; then "@L <ms> heaptask <name> <bytes now> <at the most>"
 *                         for each task that has allocated internal RAM
 */
void testhooks_line(const char *line);

#else

static inline void testhooks_event(const app_event_t *ev, app_ms_t now) {}
static inline void testhooks_actions(const app_state_t *s, const app_out_t *out, app_ms_t now) {}
static inline void testhooks_drawn(const app_render_t *r, app_ms_t now) {}
static inline void testhooks_draw_begin(void) {}
static inline void testhooks_draw_end(const app_render_t *r) {}
static inline void testhooks_recv(const char *data, size_t len, app_ms_t now) {}
static inline void testhooks_tone(const char *name, app_ms_t now) {}
static inline void testhooks_wifi(bool up, app_ms_t now) {}
static inline void testhooks_backlight(uint8_t asked, app_ms_t now) {}
static inline void testhooks_line(const char *line) {}

#endif
