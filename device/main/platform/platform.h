/* The platform glue's parts (device/main/platform, design D7, ADR 0004), shared between its files.
 *
 *   main.c      app_main: the kit, the default event loop, then the pump
 *   pump.c      events in: buttons, the link, Wi-Fi, the console's @P lines and fetch results, into
 *               the app core on one task, with its deadline; and when to dial the link
 *   exec.c      the core's actions out: render, send, store, tone, fetch, RTC, serial, restart
 *   settings.c  what the device has stored, read at boot, and its Wi-Fi networks
 *
 * The contract it keeps is lane fw's (runlog/fw.md, the notes at the end of group 2, and its review's
 * items 2, 12, 13 and 16): one task calls app_handle; every queued button edge is handed over before
 * a deadline or any other event; fetches run on their own task; the core's state and app_out_t are
 * static, in PSRAM on the board.
 *
 * Adapted from herdr-pager's firmware/main/platform/ at 988a8e9 (device/main/ORIGIN.md).
 */
#pragma once

#include "app.h"

/* ---- pump.c ---- */

/** Starts the pump: subscribes to the kit and the link, then the app, console and fetch tasks. */
void pump_start(void);

/** The core's clock: milliseconds since start. */
app_ms_t pump_now(void);

/** Posts a button edge to the core, at t on its clock: the kit's buttons, and a test build's "@T press". */
void pump_button(app_btn_t btn, bool down, app_ms_t t);

/** Hands a fetch to the fetch task; its result comes back to the core as APP_EV_FETCH. */
void pump_fetch(const char *url, const char *format);

/* ---- exec.c ---- */

/** Carries out out's actions, in order, for the core's state s, but for a render, which it says out
 * asked for: the pump renders once a batch (F22). Never logs a line's text or a stored value. */
bool exec_run(const app_state_t *s, const app_out_t *out);

/* ---- settings.c ---- */

/** Fills b from storage (the setup, whether a host is stored), the device's identity (prov/), the
 * RTC, the version and the UI's measure. Its strings stay valid until the next call. */
void settings_load_boot(app_boot_t *b);

/** Gives the kit the stored Wi-Fi networks, in priority order, and starts Wi-Fi. */
void settings_start_wifi(void);
