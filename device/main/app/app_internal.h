/* The app core's parts (app.h), shared between its files. They aren't seams: tests go through
 * app_handle. */
#pragma once

#include "app.h"

/* ---- codec.c: lines from the host, and lines to it (design §Protocol) ---- */

typedef enum {
    MSG_CARD,  /**< .card */
    MSG_SETUP, /**< .setup */
    MSG_TIME,  /**< .unix_s, .utc_offset_s */
    MSG_CLEAR, /**< .card.id */
} msg_kind_t;

typedef struct {
    msg_kind_t kind;
    int64_t unix_s;
    int32_t utc_offset_s; /**< the host's offset from UTC: a clock reads unix_s + this; 0 when the line has none */
    app_card_t card;
    struct {
        uint8_t n_screens;
        uint8_t screens[APP_SCREENS_MAX];
        char screen_names[APP_SCREENS_MAX][APP_NAME_MAX + 1];
        app_display_t display;
        app_binding_t buttons[2][2]; /**< [app_btn_t][0 short, 1 held] */
        uint8_t n_credits;
        char credits[APP_CREDITS_MAX][APP_CREDIT_LEN_MAX + 1];
        app_offline_t offline;
    } setup;
} msg_t;

/** Reads one line from the host into m. False if it isn't a message the core takes. */
bool codec_read(const char *data, size_t len, msg_t *m);

/** Writes the verb line for b on the card with id card ("" for none) into buf. Returns its length,
 * or 0 if it doesn't fit. */
size_t codec_verb(const app_binding_t *b, const char *card, char *buf, size_t size);

/** Writes hello (design §Protocol) for firmware fw and caps into buf: the lines and their characters,
 * then, when caps->width_px[0] isn't 0, the lines' widths and the 95 advances; the board's two
 * buttons, tones, no microphone; and phase 2's cells, in three themes. Returns its length, or 0 if it
 * doesn't fit. */
size_t codec_hello(const char *fw, const app_caps_t *caps, char *buf, size_t size);

/** Writes the status line (design §Protocol) into buf. Returns its length, or 0 if it doesn't fit. */
size_t codec_status(uint32_t heap, int8_t rssi, bool offline, char *buf, size_t size);

/** Writes pairing's prov_hello line, "@P " and its JSON, for firmware fw, public key pubkey and state
 * ("waiting", "confirming" or "confirmed") into buf. Returns its length, or 0 if it doesn't fit. */
size_t codec_prov_hello(const char *fw, const char *pubkey, const char *state, char *buf, size_t size);

/** Which message a @P line from the tool is, by its t alone (the README's §The device's states). */
typedef enum {
    APP_PROV_OTHER, /**< over 512 bytes, not one JSON object with no key twice, or another t */
    APP_PROV_OFFER, /**< t is prov_offer, valid or not */
    APP_PROV_SET,   /**< t is prov_set, valid or not */
    APP_PROV_PAIR_AGAIN, /**< t is pair_again: the host asks a paired device to pair again (R9.8) */
} app_prov_kind_t;

app_prov_kind_t codec_prov_kind(const char *data, size_t len);

/** Reads a prov_offer line, "@P " and its JSON, into o. False, with o zeroed, if it isn't a valid one. */
bool codec_prov_offer(const char *data, size_t len, app_prov_offer_t *o);

/** Reads a prov_set line, "@P " and its JSON, into p. False, with p zeroed, if it isn't a valid one. */
bool codec_prov_set(const char *data, size_t len, app_prov_set_t *p);

/* ---- pairing.c: pairing mode (R9.7), while no host is stored ---- */

/** Enters pairing mode, at boot: its screen, and prov_hello at once. */
void pairing_enter(app_state_t *s, const app_boot_t *b, app_ms_t now, app_out_t *out);

/** Takes a @P line from the tool. */
void pairing_line(app_state_t *s, const char *data, size_t len, app_ms_t now, app_out_t *out);

/** Takes a button edge at time t, in pairing mode. */
void pairing_button(app_state_t *s, app_btn_t btn, bool down, app_ms_t t, app_out_t *out);

/** Fills the render model with pairing's screens. */
void pairing_render(const app_state_t *s, app_render_t *r);

/** Runs pairing's timers due at now: prov_hello every 2 s, the hold that confirms, the timeouts. */
void pairing_timers(app_state_t *s, app_ms_t now, app_out_t *out);

/** Pairing's next deadline. */
app_ms_t pairing_deadline(const app_state_t *s);

/* ---- pairing.c: pair again (R9.8, ADR 0020's decision 6), on a paired device ---- */

/** Takes a @P line from the tool outside pairing mode: pair_again shows PAIR AGAIN?; any other is
 * ignored, as outside pairing mode every @P line was. */
void again_line(app_state_t *s, const char *data, size_t len, app_ms_t now);

/** Takes a button edge at time t while PAIR AGAIN? is shown: a 1 s BOOT hold forgets the pairing and
 * restarts; a shorter BOOT press, or PWR, goes back to the screens. */
void again_button(app_state_t *s, app_btn_t btn, bool down, app_ms_t t);

/** Runs pair again's timers due at now: the hold, and the 60 s with none. */
void again_timers(app_state_t *s, app_ms_t now, app_out_t *out);

/** Pair again's next deadline. */
app_ms_t again_deadline(const app_state_t *s);

/** Adds an action of kind to out, or returns NULL when out is full (app.c). */
app_action_t *app_emit(app_out_t *out, app_action_kind_t kind);
