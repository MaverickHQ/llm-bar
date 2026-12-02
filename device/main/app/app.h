/* The app core's interface (design D7, seam S1-9):
 *
 *     app_handle(&state, &event, now, &out);
 *
 * Pure C: no kit, no LVGL, no FreeRTOS and no clock of its own. Time is the `now` argument, so
 * the host tests (device/test_host, Unity) drive it on a fake clock.
 *   - Events in (app_event_t): boot, the host's lines (the codec is inside), the link's state,
 *     button edges, touch, the deadline the core asked for, and fetch results.
 *   - Actions out (app_out_t), which the platform runs in order: render (app_render), send a line,
 *     an NVS write, a tone, a fetch, the RTC; and the next deadline.
 * Nothing in the core knows an app: everything app-specific arrives in `setup` (R9.3).
 *
 * The device skeleton (task 1.8) seeded this header with what the copied link (net/, prov/)
 * needs from it: the link's states, the clock's type, the line limit and the NVS names. Their
 * names and values follow herdr-pager's app.h at 988a8e9 (device/main/ORIGIN.md), except the
 * line limit (llm-bar's protocol, 4,096 bytes) and the NVS namespace (llmbar, R9.9).
 */
#pragma once

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

#include "sdkconfig.h"

#ifdef __cplusplus
extern "C" {
#endif

/** The longest line from the host, not counting its \n (design §Protocol, R9.1). */
#define APP_LINE_MAX 4096
/** The longest host name or address the device dials. */
#define APP_HOST_NAME_MAX 64
/** The longest public key, "ssh-ed25519 <base64>" (80 bytes). */
#define APP_KEY_MAX 95

/** Milliseconds on the device's monotonic clock; the core gets it as `now`. */
typedef uint64_t app_ms_t;

/** out.deadline when the core needs no call before the next event. */
#define APP_NEVER UINT64_MAX

/** Where the firmware keeps its settings and keys: "llmbar", never herdr-pager's "pager" (R9.9). */
#define APP_NVS_NS CONFIG_LLMBAR_NVS_NS
/* The pairing's keys in it, which the link reads (provisioning writes them). */
#define APP_KEY_HOST "host"
#define APP_KEY_PORT "port"
#define APP_KEY_HOST_KEY "host_key"

/** The link's states, as net/ssh_link reports them. */
typedef enum {
    APP_LINK_DOWN = 0,
    APP_LINK_CONNECTING,
    APP_LINK_CONNECTED,
    APP_LINK_AUTH_REFUSED,     /**< the host refused the device's key: NOT AUTHORISED */
    APP_LINK_HOST_KEY_CHANGED, /**< the host's key isn't the pinned one: terminal */
} app_link_t;

/* ---- Cards (design §Protocol) ---- */

#define APP_ID_MAX 64          /**< a card's id */
#define APP_CARD_LINES 3       /**< a card's lines, at most */
#define APP_CARD_LINE_MAX 128  /**< a card line's bytes */
/**
 * The cards the device holds: travel-bar's worst case, so none it can hold at once is evicted (task 9f.3, the owner's
 * choice for the pre-board review's P2, 2026-11-16). When the store is full, the card that came first makes room.
 * Counted from travel-bar's packs, by the cards each can give the bar at once (test_app_board.c's
 * test_app_holds_the_worst_case holds them, each with the id its pack gives it):
 *   - the board's rows of departures: at most three (phase 2's R10.3): 3. A followed vehicle's card and a leave now
 *     take their row's id, so they add none;
 *   - the board's row of line statuses: 1. With it, the other rows are two, but the third is cleared only at the next
 *     poll's end, so it's counted;
 *   - the line cards on the app's own screen, one for each of the profile's tube_lines: at most three (core/config's
 *     MaxTubeLines; O-7): 3;
 *   - the session's cards: its strip, off card, warning and End question: 4. The strip and the off card aren't held
 *     together, so this is one over;
 *   - a brief, keyed by its first try: one a day in travel-bar's profile (llm.brief_at): 1;
 *   - an answer, keyed "ask", so each replaces the last: 1;
 *   - notices:
 *       - the disruptions, each keyed by its text, one for each the source lists on the profile's lines. The packs
 *         don't bound them; this counts one on each line the bar shows, its three routes on the board and its three
 *         tube lines (the recorded feed of every disruption in London names a route in one disruption at a time): 6;
 *       - the agents' digests, one for each 2-minute window, each live until policy.expire's 15 minutes after its last
 *         signal, so at most 17 minutes from its start: 9.
 * 3 + 1 + 3 + 4 + 1 + 1 + 6 + 9 = 28. The store is 28 x sizeof(app_card_t), 28 x 17,632 = 493,696 bytes (it was
 * 16 x 17,632 = 282,112), in PSRAM on the board with the rest of app_state_t (platform/pump.c), which is 520,296
 * bytes (it was 302,952). Lane board's heap checks measure it.
 */
#define APP_CARDS_MAX 28
#define APP_TONE_MAX 16        /**< a tone pattern's name */
#define APP_OFFLINE_MAX 8      /**< the rows an offline fetch shows, at most */
#define APP_OFFLINE_TIME_MAX 16 /**< an offline row's time, bytes: "due now", "due 8" */
#define APP_FW_MAX 32          /**< the firmware's version, in hello */
#define APP_CARD_ACTIONS_MAX 4 /**< a card's actions, at most */
#define APP_LABEL_MAX 12       /**< an action's label, in characters (code points), not bytes */
#define APP_ACTION_MAX 32      /**< an action's id: "going" in act:going */

/* ---- Phase 2's look: cells and tracks (phase 2's design §Cells and tracks, R8) ---- */

#define APP_ROWS_MAX 3                          /**< a card's rows */
#define APP_CELLS_MAX 6                         /**< a row's cells */
#define APP_TEXT_CHARS 40                       /**< a cell's text, a label, a title or a note, in characters */
#define APP_TEXT_MAX (APP_TEXT_CHARS * 4)       /**< ... in bytes: UTF-8 takes up to 4 a character */
#define APP_LABEL_BYTES (APP_LABEL_MAX * 4)     /**< an action's label, in bytes */
#define APP_NAME_MAX 12                         /**< an icon's, a screen's or a theme's name: 1-12 of a-z */
#define APP_SEGS_MAX 12                         /**< a track's segments */
#define APP_MARKS_MAX 12                        /**< a track's marks */

/** A cell's style. */
typedef enum {
    APP_STYLE_TEXT,
    APP_STYLE_BADGE,
    APP_STYLE_ICON,
    APP_STYLE_TIME,
    APP_STYLE_CHIP,
    APP_STYLE_TRACK,
    APP_STYLE_CLOCK,
} app_style_t;

/** A cell's or a segment's tone: a colour of the theme's palette. NONE when it has none. */
typedef enum {
    APP_CELL_TONE_NONE,
    APP_CELL_TONE_FG,
    APP_CELL_TONE_DIM,
    APP_CELL_TONE_HI,
    APP_CELL_TONE_ACCENT,
    APP_CELL_TONE_WARN,
    APP_CELL_TONE_LIVE,
    APP_CELL_TONE_BAD,
} app_cell_tone_t;

/** A cell's size. NONE when it has none: the layout's own for where it is. */
typedef enum {
    APP_SIZE_NONE,
    APP_SIZE_SMALL,
    APP_SIZE_BIG,
    APP_SIZE_HUGE,
} app_size_t;

/** A segment's kind; SOLID when it says none. */
typedef enum {
    APP_SEG_SOLID,
    APP_SEG_DASH,
    APP_SEG_DOTS,
} app_seg_kind_t;

/** A mark's kind. */
typedef enum {
    APP_MARK_TICK,
    APP_MARK_END,
    APP_MARK_RING,
    APP_MARK_ICON,
} app_mark_kind_t;

/** A #rrggbb colour, as the host sent it (the dot themes lift a dark one: design D29). */
typedef struct {
    bool on;      /**< the cell or segment has one */
    uint32_t rgb; /**< 0xRRGGBB */
} app_color_t;

/** A track's segment: from the previous one's to (or 0) to its own. */
typedef struct {
    float to;           /**< 0-1 of the track's width */
    uint8_t kind;       /**< app_seg_kind_t */
    uint8_t w;          /**< dots, 1-3; 0 when it says none: the default, 2 */
    uint8_t tone;       /**< app_cell_tone_t */
    app_color_t color;
    char label[APP_TEXT_MAX + 1]; /**< drawn under its middle; "" for none */
} app_seg_t;

/** A point on a track. */
typedef struct {
    float at;                     /**< 0-1 of the track's width */
    uint8_t kind;                 /**< app_mark_kind_t */
    char icon[APP_NAME_MAX + 1];  /**< "" for none; a name the firmware doesn't know draws nothing */
    char label[APP_TEXT_MAX + 1]; /**< drawn over it; "" for none */
} app_mark_t;

typedef struct {
    uint8_t n_segs;
    app_seg_t segs[APP_SEGS_MAX];
    uint8_t n_marks;
    app_mark_t marks[APP_MARKS_MAX];
} app_track_t;

typedef struct {
    uint8_t style;               /**< app_style_t */
    uint8_t tone;                /**< app_cell_tone_t */
    uint8_t size;                /**< app_size_t */
    bool dash;
    bool blink;
    bool has_track;              /**< its row's track is this cell's */
    app_color_t color;
    char icon[APP_NAME_MAX + 1]; /**< "" for none */
    char text[APP_TEXT_MAX + 1]; /**< "" for none */
} app_cell_t;

/** One of a card's rows: its cells, left to right, and the track of the one cell that has it. */
typedef struct {
    uint8_t n_cells;
    app_cell_t cells[APP_CELLS_MAX];
    app_track_t track;
} app_card_row_t;

/** One of a card's actions: drawn as a touch button when it has a label (phase 2's R2.1). */
typedef struct {
    char id[APP_ACTION_MAX + 1];
    uint8_t verb;                     /**< app_verb_t: APP_VERB_ACT or APP_VERB_ACK */
    char label[APP_LABEL_BYTES + 1]; /**< "" for none: then only the button map reaches it */
} app_card_action_t;

/** The themes built into the firmware (phase 2's R6.1, D30), as hello's caps.themes names them. */
typedef enum {
    APP_THEME_PLATFORM = 0, /**< the default, and what a name the firmware doesn't know draws as (R6.4) */
    APP_THEME_TRACKER,
    APP_THEME_MAP,
} app_theme_t;

/** Setup's display (phase 2's R6): the theme by name, and the backlight's percent. */
typedef struct {
    bool on;                      /**< setup has one */
    char theme[APP_NAME_MAX + 1]; /**< as setup named it; the firmware draws one it doesn't know as platform */
    uint8_t bright;               /**< 0-100, while on */
    uint8_t dim;                  /**< 0-100, while dimmed */
} app_display_t;

/* ---- Events ---- */

typedef enum {
    APP_BTN_BOOT = 0,
    APP_BTN_PWR = 1,
} app_btn_t;

/** hello's advances: one for each printable ASCII character, 0x20 to 0x7E. */
#define APP_N_ADVANCES 95

/** What a touch is on, as the UI's layout hit-tests the render model it drew (phase 2's design §The
 * core's touch event). */
typedef enum {
    APP_HIT_NONE = 0,
    APP_HIT_ROW,    /**< .index: one of the render model's rows */
    APP_HIT_ACTION, /**< .index: one of the render model's strip buttons */
    APP_HIT_TITLE,  /**< the screen's title */
} app_hit_kind_t;

typedef struct {
    uint8_t kind;  /**< app_hit_kind_t */
    uint8_t index; /**< the row's or the button's, for APP_HIT_ROW and APP_HIT_ACTION */
} app_hit_t;

/**
 * hello's caps (R9.1, ADR 0020's decision 1), as the UI's own fonts measure them (lane ui's,
 * device/main/ui): the lines a card shows; the characters each holds by the widest glyph; and each
 * line's width in pixels with the body font's whole-pixel advance of each of 0x20 to 0x7E, without
 * kerning, so the host can measure a line by its real width. A width_px[0] of 0 sends neither.
 */
typedef struct {
    uint8_t lines;
    uint8_t chars[APP_CARD_LINES];
    uint16_t width_px[APP_CARD_LINES];
    uint8_t advances[APP_N_ADVANCES];
} app_caps_t;

/** Measures hello's caps into caps, which the core zeroes first. The core calls it for each hello. */
typedef void (*app_measure_fn)(app_caps_t *caps);

/**
 * The device's own state, for the status line every 60 s while the link is up (design §Protocol,
 * N4): the free heap in bytes, the Wi-Fi RSSI (-127 to 0 dBm), and whether it's offline. The
 * platform measures them; the core decides when to ask.
 */
typedef void (*app_status_fn)(uint32_t *heap, int8_t *rssi, bool *offline);

/** What the device has stored, and what it is, given once at boot. */
typedef struct {
    const char *setup; /**< the stored setup line (APP_KEY_SETUP), or NULL */
    size_t setup_len;
    const char *fw;          /**< the firmware's version, hello's fw (1-32 bytes) */
    app_measure_fn measure;  /**< hello's caps; NULL sends no hello */
    int64_t rtc_s;           /**< the RTC at boot, Unix seconds; 0 when unknown */
    bool unpaired;           /**< no host is stored (APP_KEY_HOST, APP_KEY_HOST_KEY): the core starts in
                                  pairing mode, shows the pairing screen and says no hello (R9.7) */
    const char *pubkey;      /**< the device's public key, "ssh-ed25519 <base64>" (prov_identity), which
                                  pairing's prov_hello carries; never the private key */
    app_status_fn status;    /**< the status line's numbers; NULL sends no status */
} app_boot_t;

typedef enum {
    APP_EV_BOOT,   /**< .boot: once, first */
    APP_EV_LINE,   /**< .line: a line from the host */
    APP_EV_BUTTON, /**< .button: a raw, debounced edge */
    APP_EV_LINK,   /**< .link: the link's new state */
    APP_EV_TOUCH,  /**< .touch: a sample; a tap on a labelled action sends its verb (phase 2's R2) */
    APP_EV_DEADLINE, /**< the deadline the core asked for has come */
    APP_EV_FETCH,    /**< .fetch: an APP_ACT_FETCH's result */
    APP_EV_PROV_LINE, /**< .line: a line from the USB serial console that starts "@P ", prefix and all:
                           pairing's, from `llm-bar provision` (ignored outside pairing mode) */
} app_event_kind_t;

typedef struct {
    app_event_kind_t kind;
    union {
        const app_boot_t *boot;
        struct {
            const char *data; /**< not NUL-terminated, and may hold NUL bytes */
            size_t len;       /**< without the \n. A longer line than APP_LINE_MAX arrives cut to
                                   APP_LINE_MAX + 1 bytes (net/ssh_link_lines.h). */
        } line;
        app_link_t link;
        struct {
            app_btn_t btn;
            bool down;
            bool wake;  /**< on a down edge: this press woke the screen, so it does nothing else
                             (R9.4). The platform sleeps and wakes the display, and tells the core
                             which press woke it (the kit's lcd349_sleep_until_button woke_by). */
            app_ms_t t; /**< when the edge happened, on the same clock as now */
        } button;
        struct {
            bool pressed;  /**< false: the finger lifted (where it last was) */
            int16_t x, y;  /**< where, in panel pixels: 0-639 across, 0-171 down */
            app_hit_t hit; /**< what the UI's layout has there, in the render model shown */
        } touch;
        struct {
            bool ok;     /**< fetched and parsed; false: failed, and n is 0 */
            uint8_t n;
            const char *rows[APP_OFFLINE_MAX]; /**< one line each, as the format's parser wrote them
                                                    (device/main/fetch); valid during the call */
            const char *times[APP_OFFLINE_MAX]; /**< each row's time, a cell of its own, which the board
                                                     keeps whole ("due now"; ADR 0021's decision 19); NULL
                                                     for a row whose line says it all */
        } fetch;
    };
} app_event_t;

/* ---- Actions ---- */

typedef enum {
    APP_ACT_RENDER, /**< draw app_render(state) */
    APP_ACT_SEND,   /**< send .text (one line, no \n) to the host */
    APP_ACT_STORE,  /**< write .len bytes at .data to NVS, under .key */
    APP_ACT_TONE,   /**< start the tone pattern named .text: a card's tone, which the host chose, or
                         APP_TONE_CLICK, a BOOT press's own */
    APP_ACT_FETCH,  /**< fetch the URL .text and parse it as .format (device/main/fetch); the rows
                         come back as APP_EV_FETCH */
    APP_ACT_RTC,    /**< set the RTC to .unix_s, the host's time, so that it survives a reboot (R9.2) */
    APP_ACT_UNPAIR, /**< forget the pairing (R9.8, ADR 0020's decision 6): in APP_NVS_NS, the host's key,
                         its address and port, the Wi-Fi networks and the device's own key. A restart
                         (APP_ACT_REBOOT) follows, unpaired */
    APP_ACT_SERIAL, /**< write .text (one line, no \n) on the USB serial console: pairing's @P lines to
                         `llm-bar provision` (internal/link/testdata/provisioning/README.md) */
    APP_ACT_REBOOT, /**< restart the device, once the actions before it are done: paired, after pairing */
    APP_ACT_BACKLIGHT, /**< set the backlight to .level percent: dimmed while off, bright on the next touch
                            or press (phase 2's R5, R6.6) */
} app_action_kind_t;

/** The tone a BOOT press that sends act or ack plays (R9.4, ADR 0020's decision 5): the owner's
 * press, not a card's, so the host's router neither sets nor caps it. */
#define APP_TONE_CLICK "click"

/** The most one call emits. Pairing's accept is the longest batch (pairing.c's _Static_assert): 12
 * stores, 3 oks, the restart and a render. The platform keeps app_out_t in PSRAM on the board (N4). */
#define APP_MAX_ACTIONS 20
/** The longest line the device sends, not counting its \n: a verb on a 64-byte id, every byte escaped. */
#define APP_SEND_MAX 640
/** The longest NVS key (NVS's own limit). */
#define APP_STORE_KEY_MAX 15
/** Where the setup is stored: the line as it came. */
#define APP_KEY_SETUP "setup"
/** Setup's offline fetch: the URL and the format's name, at most (design §Protocol). */
#define APP_URL_MAX 512
#define APP_FORMAT_MAX 32
#define APP_UTC_OFFSET_MAX (14 * 3600) /**< a time line's utc_offset_s at most, either way (the code review's C2) */

typedef struct {
    app_action_kind_t kind;
    char ns[APP_STORE_KEY_MAX + 1];  /**< STORE: the NVS namespace */
    char key[APP_STORE_KEY_MAX + 1]; /**< STORE: the key */
    const char *data;                /**< STORE: the value, in the state: valid until the next app_handle */
    size_t len;                      /**< of .text (SEND) or .data (STORE) */
    char text[APP_SEND_MAX + 1];     /**< SEND: the line, NUL-terminated as well. TONE: the pattern's
                                          name. FETCH: the URL */
    char format[APP_FORMAT_MAX + 1]; /**< FETCH: the offline parser's name, from setup */
    int64_t unix_s;                  /**< RTC: Unix seconds */
    uint8_t level;                   /**< BACKLIGHT: 1-100 percent */
} app_action_t;

typedef struct {
    size_t n;
    app_action_t a[APP_MAX_ACTIONS];
    app_ms_t deadline; /**< the core's next deadline, replacing any earlier one: call app_handle
                            with APP_EV_DEADLINE at this time unless another event comes first.
                            APP_NEVER for none. */
} app_out_t;

/* ---- The render model: what the screen shows (lane ui draws it, device/main/ui) ---- */

#define APP_SCREENS_MAX 4     /**< setup's screens, at most: board, brief, notice and answer */
#define APP_CREDITS_MAX 8     /**< setup's credits, at most */
#define APP_CREDIT_LEN_MAX 64 /**< a credit's bytes */

/** The screens. The first four are also the card types: a card shows on the screen of its type. */
typedef enum {
    APP_SCREEN_BOARD,
    APP_SCREEN_BRIEF,
    APP_SCREEN_NOTICE,
    APP_SCREEN_ANSWER,
    APP_SCREEN_CREDITS, /**< setup's credits, for 3 s after each setup (R9.10) */
    APP_SCREEN_PAIR,    /**< pairing mode: PAIR VIA USB, while no host is stored (R9.7); it has no rows */
    APP_SCREEN_PAIR_CONFIRM, /**< pairing mode, a prov_offer shown: .pair, for a BOOT hold to confirm */
    APP_SCREEN_PAIR_AGAIN,   /**< paired, the host asked pair_again: PAIR AGAIN?, for a BOOT hold (R9.8) */
    APP_SCREEN_NAMED, /**< a screen setup names that isn't a card type, an app's own: it shows the cards
                           whose screen names it (phase 2's D35; lane fwcore routes them) */
} app_screen_t;

/** A key's fingerprint as OpenSSH prints it: "SHA256:" and 43 characters of base64. */
#define APP_FP_MAX 50

struct app_card;

/** One card on the screen. */
typedef struct {
    char id[APP_ID_MAX + 1];
    uint8_t n_lines;
    char lines[APP_CARD_LINES][APP_CARD_LINE_MAX + 1];
    bool stale; /**< its source is failing: drawn in the stale style (R2.6) */
    bool offline; /**< not a card: a row the device fetched itself while the link was down, marked
                       "offline" (R9.6); its id is "" */
    char time[APP_OFFLINE_TIME_MAX + 1]; /**< an offline row's time, drawn two spaces after lines[0] and
                                              never cut: the line gives way (ADR 0021's decision 19); "" for
                                              none, and for a card, whose cells say */
    const struct app_card *card; /**< the card held, with phase 2's look: its title, note, screen,
                                      slot, rows of cells and tracks, and actions. NULL for an offline
                                      row. It points into the core's state, so it's good until the
                                      next app_handle */
} app_row_t;

/** A touch button: one of a card's labelled actions (phase 2's R2.1, D17), or the strip's ×. */
typedef struct {
    char label[APP_LABEL_BYTES + 1]; /**< as the card gave it; "×" for close */
    bool close;                      /**< ×: it puts the strip card back, and sends nothing (R7.3) */
    uint8_t verb;                    /**< app_verb_t: APP_VERB_ACT or APP_VERB_ACK; none for close */
    char action[APP_ACTION_MAX + 1]; /**< the action's id; "" for close */
} app_button_t;

#define APP_BUTTONS_MAX (APP_CARD_ACTIONS_MAX + 1) /**< the strip's buttons: a card's actions, and × */

/** The buttons the screen draws, left to right: the board's strip, or another screen's action bar. A
 * tap on one sends its verb for the card (phase 2's R2.2).
 *   - On the board: a tapped row's card's labelled actions and × last, for 8 s (R7.3); else the
 *     `strip` slot's card's (R7.2); else the selected card's.
 *   - On any other screen: the selected card's (R7.4). */
typedef struct {
    char card[APP_ID_MAX + 1]; /**< the card they act on; "" when there are none */
    const struct app_card *of; /**< that card, for the layout (its rows, or its note beside a row's
                                    actions); NULL when there's none. Good until the next app_handle */
    bool row;                  /**< a tapped row's actions, with × last */
    uint8_t n_buttons;
    app_button_t buttons[APP_BUTTONS_MAX];
} app_strip_t;

typedef struct {
    app_screen_t screen;
    char screen_name[APP_NAME_MAX + 1]; /**< setup's current screen, by its name (such as "board"),
                                             under an answer or the credits when they show; "" before
                                             any setup */
    app_display_t display;              /**< setup's display (phase 2's R6) */
    uint8_t theme;                      /**< app_theme_t: display's theme; platform for none, or for a
                                             name the firmware doesn't know (R6.4) */
    bool blink_off;                     /**< blinking cells are unlit now: every other second of their first
                                             10 s, from when their card came or changed (R7.7). Lit after */
    int32_t utc_offset_s;               /**< the host's offset from UTC, from its latest time line: a clock cell
                                             reads the host's Unix time plus this (the code review's C2) */
    bool dimmed;                       /**< the backlight is dimmed: the app is off, with no input for
                                             60 s (R5.1); the off screen, not the start screen (R7.8) */
    bool marker; /**< the template marker, on the board: a card held was made by a template in place
                      of an op (R8.6) */
    bool interrupt; /**< the newest live card of class interrupt has the whole screen (phase 2's R7.9): screen
                         is its type, rows[0] is it, alone, and strip holds its labelled actions. screen_name
                         stays the screen the owner was on, which is back once it's cleared or expired */
    uint8_t n_rows;
    app_row_t rows[APP_CARDS_MAX + APP_OFFLINE_MAX]; /**< the screen's cards; then, on the board, offline rows */
    uint8_t selected;              /**< the row BOOT acts on, while the screen has cards; 0 when it has
                                        none. Offline rows are never selected, and BOOT doesn't act on them */
    app_strip_t strip;             /**< the touch buttons (phase 2's R2.1) */
    uint8_t n_credits;
    char credits[APP_CREDITS_MAX][APP_CREDIT_LEN_MAX + 1]; /**< the credits screen's lines */
    struct {
        char host_name[APP_HOST_NAME_MAX + 1]; /**< the Mac's name, printable ASCII only */
        char host_fp[APP_FP_MAX + 1];          /**< the host key's fingerprint, in full */
        char dev_fp[APP_FP_MAX + 1];           /**< the device key's */
        bool confirmed; /**< the 1 s BOOT hold confirmed the offer: now the Mac asks, and PWR cancels */
    } pair; /**< APP_SCREEN_PAIR_CONFIRM's: what the owner compares with provision's output */
} app_render_t;

/* ---- The core ---- */

/** A card from the host, as the codec read it. */
typedef struct app_card {
    char id[APP_ID_MAX + 1];
    uint8_t type; /**< its type, as the screen it shows on: APP_SCREEN_BOARD ... APP_SCREEN_ANSWER */
    uint8_t n_lines;
    char lines[APP_CARD_LINES][APP_CARD_LINE_MAX + 1];
    char tone[APP_TONE_MAX + 1]; /**< the tone to start as it comes, or "": only the host's router sets it */
    bool stale;                  /**< its source is failing */
    bool is_template;            /**< made by a template in place of an op (the protocol's `template`) */
    int64_t expires;             /**< host time, Unix seconds */
    uint8_t n_actions;
    app_card_action_t actions[APP_CARD_ACTIONS_MAX];
    /* Phase 2's look (its R8.3), each "" or empty when the card has none. */
    char title[APP_TEXT_MAX + 1];
    char note[APP_TEXT_MAX + 1];   /**< who wrote it, such as "triaged by minimax m3" */
    char screen[APP_NAME_MAX + 1]; /**< the screen it shows on, by name; "" for its type's */
    bool strip;                    /**< slot: strip, the session strip (phase 2's D35) */
    bool interrupt;                /**< class interrupt, not show: it takes the whole screen (phase 2's R7.9) */
    uint32_t since;                /**< the core's, not the codec's: while an interrupt, when it became one, by
                                        app_state_t.interrupts; the newest has the screen */
    uint8_t order;                 /**< 1-99: its place among the board's rows (ADR 0021's decision 3); 0
                                        when it has none, and then it goes after those with one */
    uint32_t arrived;              /**< the core's, not the codec's: when it first came, by app_state_t.arrivals,
                                        so ties keep arrival order and the first to come makes room */
    uint8_t n_rows;
    app_card_row_t rows[APP_ROWS_MAX];
} app_card_t;

/** The verbs a button can send (design §Protocol). */
typedef enum {
    APP_VERB_NONE = 0, /**< the button isn't mapped */
    APP_VERB_NEXT,
    APP_VERB_ACK,
    APP_VERB_ACT,
    APP_VERB_SNOOZE,
} app_verb_t;

/** What one button press does, from setup's button map ("act:going", "snooze:30"). */
typedef struct {
    uint8_t verb;                    /**< app_verb_t */
    char action[APP_ACTION_MAX + 1]; /**< act's action */
    uint16_t mins;                   /**< snooze's minutes */
} app_binding_t;

/** Setup's offline fetch: what to fetch while the link is down. */
typedef struct {
    bool on;                         /**< setup has one */
    char url[APP_URL_MAX + 1];
    char format[APP_FORMAT_MAX + 1];
    uint32_t every_s;
} app_offline_t;

#define APP_NETS_MAX 4  /**< a prov_set's Wi-Fi networks, at most */
#define APP_SSID_MAX 32 /**< an SSID's bytes (802.11's limit) */
#define APP_PASS_MAX 64 /**< a network's password: a passphrase of 8-63, or 64 hex digits */
/* Pairing's other keys in APP_NVS_NS: how many networks, then each one's SSID and password, in
 * priority order: "wifi0_ssid", "wifi0_pass", "wifi1_ssid" and so on. */
#define APP_KEY_WIFI_N "wifi_n"

/** A prov_offer from `llm-bar provision`, as the codec read it: everything about the pairing that
 * isn't secret (pairing mode, R9.7; task 17.0g). Its values are text, as they're stored, but an offer
 * is never stored: only a confirmed offer's prov_set is. */
typedef struct {
    char host[APP_HOST_NAME_MAX + 1];      /**< the address the device dials */
    char port[6];                          /**< 1-65535, in decimal */
    char host_key[APP_KEY_MAX + 1];        /**< the host's key, "ssh-ed25519 <base64>", to pin */
    char host_name[APP_HOST_NAME_MAX + 1]; /**< the Mac's name, for the confirm screen */
} app_prov_offer_t;

/** A prov_set from `llm-bar provision`, as the codec read it: the confirmed offer's host key and the
 * networks, sent only once both fingerprints are confirmed (task 17.0g). Its values are text, as
 * they're stored. */
typedef struct {
    char host_key[APP_KEY_MAX + 1]; /**< must be the confirmed offer's exactly */
    uint8_t n_nets;
    char n_nets_text[2]; /**< n_nets, in decimal */
    struct {
        char ssid[APP_SSID_MAX + 1];
        char pass[APP_PASS_MAX + 1];
    } nets[APP_NETS_MAX]; /**< highest priority first */
} app_prov_set_t;

/** Pairing mode's states (internal/link/testdata/provisioning/README.md §The device's states). */
typedef enum {
    APP_PAIR_WAITING,    /**< for a prov_offer */
    APP_PAIR_CONFIRMING, /**< an offer is shown: a 1 s BOOT hold confirms it, a press or PWR cancels */
    APP_PAIR_CONFIRMED,  /**< the hold confirmed it: waiting 30 s for its prov_set */
} app_pair_state_t;

/** The core's own state. Callers allocate it (statically) and read only app_render(). */
typedef struct {
    app_render_t render;

    /* The cards held, by their order (app_card_t.order: those without one after those with one), and
     * ties in the order they first came (ADR 0021's decision 3). */
    app_card_t cards[APP_CARDS_MAX];
    uint8_t n_cards;
    uint32_t interrupts; /**< the cards that have become interrupts so far: app_card_t.since's clock (R7.9) */
    uint32_t arrivals;   /**< the cards that have come so far: app_card_t.arrived's clock */

    /* The cards a fresh setup dropped, by id, with the `since` and `arrived` they had, until the next fresh
     * setup: the host sends its cards again in its own order, and each keeps its place (12.1's RV1). */
    struct {
        char id[APP_ID_MAX + 1];
        uint32_t since;
        uint32_t arrived;
    } dropped[APP_CARDS_MAX];
    uint8_t n_dropped;

    /* The latest setup, and its line as it came (what's stored). */
    struct {
        uint8_t n_screens;                   /**< 0 before any setup: the board alone */
        uint8_t screens[APP_SCREENS_MAX];    /**< app_screen_t, in setup's order */
        char screen_names[APP_SCREENS_MAX][APP_NAME_MAX + 1]; /**< the same, by setup's names */
        app_display_t display;
        app_binding_t buttons[2][2]; /**< [app_btn_t][0 short, 1 held] */
        uint8_t n_credits;
        char credits[APP_CREDITS_MAX][APP_CREDIT_LEN_MAX + 1];
        app_offline_t offline;
        char line[APP_LINE_MAX];
        size_t line_len;
    } setup;

    /* What the device is: for hello, and the status line. */
    char fw[APP_FW_MAX + 1];
    app_measure_fn measure;
    app_status_fn status;
    app_ms_t status_at; /**< the next status line, while the link is up; 0 for none */

    /* The link, and the offline fetch while it's down (R9.6). */
    struct {
        app_link_t state;
        bool fresh;        /**< the link came up and no setup has come since: the next setup, the host's answer
                                to hello, comes before the host's current cards, so it drops the cards held */
        app_ms_t fetch_at; /**< the next fetch; 0 for none */
        uint8_t n_rows;    /**< the latest fetch's rows, shown on the board while the link is down */
        char rows[APP_OFFLINE_MAX][APP_CARD_LINE_MAX + 1];
        char times[APP_OFFLINE_MAX][APP_OFFLINE_TIME_MAX + 1]; /**< each row's time; "" for none */
        app_ms_t rows_until; /**< when the rows go with no good fetch since: 2 × every_s (F24) */
        bool offline_since;  /**< offline rows shown since the last status line (F29) */
    } link;
    uint8_t screen;         /**< the screen shown, as an index into setup.screens */
    bool answer_on_top;     /**< an answer came: it shows over the screen, until next or until it goes */
    char selected[APP_ID_MAX + 1]; /**< the card touch selected; when it isn't shown, the first row is */
    app_ms_t credits_until; /**< the credits show until then; 0 when they don't */

    /* The host's clock, from its latest time line: Unix time unix_s at the core's time at_ms.
     * Cards expire by it (their expires is host time). utc_offset_s is the line's offset from UTC, whole minutes, so
     * the clocks read unix_s + utc_offset_s (the code review's C2); 0 until a time line says otherwise, after a boot
     * too. */
    struct {
        bool known;
        int64_t unix_s;
        app_ms_t at_ms;
        int32_t utc_offset_s;
    } clock;

    bool dirty; /**< the render model is out of date */
    app_ms_t tick_at; /**< the next minute's boundary on the host's clock, when the screen's clocks are redrawn,
                           while a clock is shown and the time is known (ADR 0021's decision 12); 0 for none */

    /* Pairing mode (R9.7): the device booted with no host stored (app/pairing.c). */
    struct {
        bool active;
        char pubkey[APP_KEY_MAX + 1]; /**< the device's public key, for prov_hello */
        app_ms_t hello_at;            /**< the next prov_hello */
        uint8_t state;                /**< app_pair_state_t */
        bool accepted;                /**< the confirmed offer's prov_set was taken: stored, restarting */
        app_ms_t confirm_at;          /**< when the offer was shown: a press from before doesn't answer it */
        app_ms_t until;               /**< confirming: the hold or PWR by then; confirmed: the prov_set */
        app_prov_offer_t offer;       /**< the offer shown, in memory only */
        app_prov_set_t set;           /**< the confirmed offer's prov_set, between reading and storing */
        struct {
            bool down;
            app_ms_t t_down;
        } press[2]; /**< each button's press in progress, in pairing mode */
    } pair;

    /* Pair again (R9.8, ADR 0020's decision 6): a paired device asked by the host, over USB. */
    struct {
        bool asking;      /**< PAIR AGAIN? is shown, for a 1 s BOOT hold */
        bool forgetting;  /**< the hold came: the pairing is being forgotten, and the device restarts */
        app_ms_t asked_at; /**< when the request came: a press from before doesn't answer it */
        app_ms_t until;    /**< with no hold by then, back to the screens, nothing forgotten */
        struct {
            bool down;
            app_ms_t t_down;
        } press[2];
    } again;

    /* Each button's press in progress. */
    struct {
        bool down;
        bool consumed; /**< the rest of this press does nothing: it woke the screen */
        app_ms_t t_down;
    } press[2];

    /* The backlight (phase 2's R5): dimmed while the app is off, after 60 s without input. The app is
     * off while no card in the strip slot is held: the session strip is held while, and only while, a
     * session runs (R3.2, R8.3, R1.4). */
    struct {
        bool off;            /**< no strip card held, as of the last look */
        bool dimmed;
        bool apply;          /**< a setup brought levels: set the backlight to the one for now */
        app_ms_t idle_since; /**< the last touch or press, or when the app went off, whichever is later */
    } light;

    /* Blinking (phase 2's R7.7): from when the latest card with a blinking cell came or changed, for
     * 10 s, unlit every other second. */
    struct {
        bool on;       /**< blinking now */
        bool off;      /**< in an unlit second */
        app_ms_t from; /**< when it began */
        app_ms_t next; /**< the next turn */
    } blink;

    /* A tapped row's actions in the board's strip (phase 2's R7.3): its card's id, until row_until;
     * row_until is 0 when they aren't shown. */
    char row_actions[APP_ID_MAX + 1];
    app_ms_t row_until;

    /* The touch in progress (phase 2's R2.2): what it began on. */
    struct {
        bool down;
        uint8_t began;             /**< app_hit_kind_t: what it began on */
        int16_t x, y;              /**< where it began */
        bool woke;                 /**< it brightened the dimmed screen, so it does nothing else (R2.4) */
        char card[APP_ID_MAX + 1]; /**< a button's card, or a row's */
        app_button_t button;       /**< the button */
    } touch;
} app_state_t;

/** Puts s in its power-on state. */
void app_init(app_state_t *s);

/** Handles one event at time now: fills out with the actions to run, in order. */
void app_handle(app_state_t *s, const app_event_t *ev, app_ms_t now, app_out_t *out);

/** What the screen shows now. */
const app_render_t *app_render(const app_state_t *s);

#ifdef __cplusplus
}
#endif
