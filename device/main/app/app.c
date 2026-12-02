/* The app core (app.h): events in, actions out. */
#include "app.h"

#include <stdio.h>
#include <string.h>

#include "app_internal.h"

#if __has_include("esp_attr.h")
#include "esp_attr.h"
#endif
#ifndef EXT_RAM_BSS_ATTR
#define EXT_RAM_BSS_ATTR /* the host's build: no PSRAM to place it in */
#endif

#define CREDITS_MS 3000 /* the credits show for 3 s after each setup (R9.10) */
#define HOLD_MS 1000    /* a press held this long is a hold (BOOT.hold, PWR.hold) */
#define LINK_DOWN_FETCH_MS 60000 /* the link down this long, the offline fetch starts (R9.6) */
#define STATUS_MS 60000          /* a status line this often while the link is up (design §Protocol) */
#define ROW_ACTIONS_MS 8000      /* a tapped row's actions stay in the strip this long (phase 2's R7.3) */
#define CLOSE_LABEL "\xC3\x97"   /* ×, in UTF-8: the strip's close button */
#define SWIPE_PX 50              /* a swipe moves this far across, in panel pixels: LVGL's gesture limit */
#define DIM_AFTER_MS 60000       /* the app off, with no input this long, the backlight dims (phase 2's R5.1) */
#define BRIGHT_WITHOUT_DISPLAY 80 /* the kit's start level (LCD349_BACKLIGHT_DEFAULT_PCT), for a setup
                                     without display */
#define BLINK_MS 1000            /* a blink turns once a second (phase 2's R7.7) */
#define BLINK_FOR_MS 10000       /* ... for 10 s, then holds steady */

/* A message being read: too big for the stack of the task that calls the core, and, with phase 2's
 * rows of cells and tracks (about 17 KB a card), kept in PSRAM on the board, as the state is. */
static EXT_RAM_BSS_ATTR msg_t s_msg;

app_action_t *app_emit(app_out_t *out, app_action_kind_t kind)
{
    if (out->n == APP_MAX_ACTIONS) {
        return NULL;
    }
    app_action_t *a = &out->a[out->n++];
    memset(a, 0, sizeof(*a));
    a->kind = kind;
    return a;
}

/* Puts str, NUL-terminated, in a's text, and its length in a's len. It fits: callers pass names
 * and URLs the codec has already limited. */
static void put_text(app_action_t *a, const char *str)
{
    a->len = strlen(str);
    memcpy(a->text, str, a->len + 1);
}

/* Takes a setup the codec read, from the line data (from the host, or stored). False if the line
 * is too long to store. */
static bool take_setup(app_state_t *s, const msg_t *m, const char *data, size_t len)
{
    if (len > sizeof(s->setup.line)) {
        return false;
    }
    s->setup.n_screens = m->setup.n_screens;
    memcpy(s->setup.screens, m->setup.screens, sizeof(s->setup.screens));
    memcpy(s->setup.screen_names, m->setup.screen_names, sizeof(s->setup.screen_names));
    s->setup.display = m->setup.display;
    s->light.apply = m->setup.display.on; /* its levels hold from now (R6.6) */
    s->screen = 0;
    memcpy(s->setup.buttons, m->setup.buttons, sizeof(s->setup.buttons));
    s->setup.n_credits = m->setup.n_credits;
    memcpy(s->setup.credits, m->setup.credits, sizeof(s->setup.credits));
    s->setup.offline = m->setup.offline;
    memcpy(s->setup.line, data, len);
    s->setup.line_len = len;
    return true;
}

/* The card that has the whole screen (R7.9): the newest live card of class interrupt, by when it became one
 * (take_card); NULL when none. One in the strip slot is the strip's, never the screen's (D35). Cards go
 * when they're cleared or expire, so the next newest, or the screen under them, is back. */
static const app_card_t *interrupt_card(const app_state_t *s)
{
    const app_card_t *newest = NULL;
    for (uint8_t i = 0; i < s->n_cards; i++) {
        const app_card_t *c = &s->cards[i];
        if (c->interrupt && !c->strip && (newest == NULL || c->since > newest->since)) {
            newest = c;
        }
    }
    return newest;
}

/* The screen of cards shown, under the credits: setup's current one, or the board before any setup. */
static app_screen_t card_screen(const app_state_t *s)
{
    return s->setup.n_screens > 0 ? (app_screen_t)s->setup.screens[s->screen] : APP_SCREEN_BOARD;
}

static bool holds_type(const app_state_t *s, app_screen_t type)
{
    for (uint8_t i = 0; i < s->n_cards; i++) {
        if (s->cards[i].type == type) {
            return true;
        }
    }
    return false;
}

/* An answer shows over the screen of cards. */
static bool answer_shown(const app_state_t *s)
{
    return s->answer_on_top && holds_type(s, APP_SCREEN_ANSWER);
}

/* The type of card shown: the interrupt's that has the screen (R7.9); else the answer's over the screen's. */
static app_screen_t shown_type(const app_state_t *s)
{
    const app_card_t *held = interrupt_card(s);
    if (held != NULL) {
        return (app_screen_t)held->type;
    }
    return answer_shown(s) ? APP_SCREEN_ANSWER : card_screen(s);
}

/* The screen c shows on, as an index into setup's: the one its `screen` names, else its type's (phase 2's
 * D35); -1 when setup lists neither. */
static int screen_of(const app_state_t *s, const app_card_t *c)
{
    for (uint8_t i = 0; c->screen[0] != '\0' && i < s->setup.n_screens; i++) {
        if (strcmp(s->setup.screen_names[i], c->screen) == 0) {
            return i;
        }
    }
    for (uint8_t i = 0; i < s->setup.n_screens; i++) {
        if (s->setup.screens[i] == c->type) { /* an app's own screen is APP_SCREEN_NAMED, no card's type */
            return i;
        }
    }
    return -1;
}

/* Whether c shows on the screen shown: the interrupt that has the screen, alone (R7.9); an answer over the
 * screen; before any setup, the board alone. */
static bool on_screen(const app_state_t *s, const app_card_t *c)
{
    const app_card_t *held = interrupt_card(s);
    if (held != NULL) {
        return c == held;
    }
    if (answer_shown(s)) {
        return c->type == APP_SCREEN_ANSWER;
    }
    if (s->setup.n_screens == 0) {
        return c->type == APP_SCREEN_BOARD;
    }
    return screen_of(s, c) == s->screen;
}

/* Whether c is one of the rows shown: it's on the screen shown, and not in the strip slot, which is
 * the strip (phase 2's D35). */
static bool is_row(const app_state_t *s, const app_card_t *c)
{
    return on_screen(s, c) && !c->strip;
}

/* The card on row `row` of the cards shown, or NULL. */
static const app_card_t *shown_card(const app_state_t *s, int row)
{
    for (uint8_t i = 0; i < s->n_cards; i++) {
        if (is_row(s, &s->cards[i]) && row-- == 0) {
            return &s->cards[i];
        }
    }
    return NULL;
}

/* The selected card's row: the card touch selected, if it's shown, else the first. */
static uint8_t selected_row(const app_state_t *s)
{
    const app_card_t *c;
    for (int row = 0; (c = shown_card(s, row)) != NULL; row++) {
        if (strcmp(c->id, s->selected) == 0) {
            return (uint8_t)row;
        }
    }
    return 0;
}

/* The selected card, or NULL when none is shown. */
static const app_card_t *selected_card(const app_state_t *s)
{
    return shown_card(s, selected_row(s));
}

static bool send_card_verb(const app_binding_t *b, const char *card, app_out_t *out);
static uint8_t card_index(const app_state_t *s, const char *id);
static void next_screen(app_state_t *s);
static bool brighten(app_state_t *s, app_out_t *out);

/* The button under hit, in the strip the finger saw; NULL when it's on none. */
static const app_button_t *hit_button(const app_state_t *s, app_hit_t hit)
{
    const app_strip_t *strip = &s->render.strip;
    return hit.kind == APP_HIT_ACTION && hit.index < strip->n_buttons ? &strip->buttons[hit.index] : NULL;
}

/* The row under hit, in the rows the finger saw; NULL when it's on none, or on an offline row, which is
 * no card's. (Its id is a copy: a card may have moved in the state since, as one expired.) */
static const app_row_t *hit_row(const app_state_t *s, app_hit_t hit)
{
    const app_render_t *r = &s->render;
    return hit.kind == APP_HIT_ROW && hit.index < r->n_rows && !r->rows[hit.index].offline ? &r->rows[hit.index] : NULL;
}

/* The board's strip shows the strip card's actions again (R7.3). */
static void end_row_actions(app_state_t *s)
{
    if (s->row_until != 0) {
        s->row_until = 0;
        s->dirty = true;
    }
}

/* Whether a touch from (x0, y0) to (x, y) is a swipe: SWIPE_PX or more across, and more across than
 * down, either way. */
static bool is_swipe(int16_t x0, int16_t y0, int16_t x, int16_t y)
{
    int dx = x > x0 ? x - x0 : x0 - x;
    int dy = y > y0 ? y - y0 : y0 - y;
    return dx >= SWIPE_PX && dx > dy;
}

/* Whether btn, under the lift, is the button the touch began on: the same card's same action, in the
 * strip the finger saw. × never is: it sends nothing. */
static bool lifted_on_its_button(const app_state_t *s, const app_button_t *btn)
{
    return s->touch.began == APP_HIT_ACTION && btn != NULL && !btn->close && !s->touch.button.close &&
           strcmp(s->render.strip.card, s->touch.card) == 0 && strcmp(btn->action, s->touch.button.action) == 0;
}

/* A touch sample (phase 2's R2). What it does, it does on the lift:
 *   - a swipe goes to the next screen, and does nothing else (R2.3);
 *   - otherwise only if it lifts on what it began on: a button sends its verb (D16), or × puts the
 *     strip card back; a row is selected, and its actions take the strip for 8 s (R7.3); the title
 *     goes to the next screen.
 * Any tap but a row's puts the strip card back. */
static void on_touch(app_state_t *s, bool pressed, int16_t x, int16_t y, app_hit_t hit, app_ms_t now, app_out_t *out)
{
    const app_button_t *btn = hit_button(s, hit);
    const app_row_t *row = hit_row(s, hit);
    if (now > s->light.idle_since) {
        s->light.idle_since = now; /* input: the 60 s to dimming start again */
    }
    if (pressed) {
        if (s->touch.down) {
            return; /* the touch goes on */
        }
        s->touch.down = true; /* it begins */
        s->touch.woke = brighten(s, out);
        s->touch.x = x;
        s->touch.y = y;
        s->touch.began = btn != NULL                 ? APP_HIT_ACTION
                         : row != NULL               ? APP_HIT_ROW
                         : hit.kind == APP_HIT_TITLE ? APP_HIT_TITLE
                                                     : APP_HIT_NONE;
        if (btn != NULL) {
            memcpy(s->touch.card, s->render.strip.card, sizeof(s->touch.card));
            s->touch.button = *btn;
        } else if (row != NULL) {
            memcpy(s->touch.card, row->id, sizeof(s->touch.card));
        }
        return;
    }
    if (!s->touch.down) {
        return; /* "released" again: the touch has already lifted, so it sends no second verb */
    }
    s->touch.down = false;
    if (s->touch.woke) {
        return; /* it brightened the screen: nothing else (R2.4) */
    }
    if (is_swipe(s->touch.x, s->touch.y, x, y)) {
        next_screen(s); /* a browse: no verb, wherever it began (R7.5) */
        end_row_actions(s);
        return;
    }
    if (s->touch.began == APP_HIT_ROW && row != NULL && strcmp(row->id, s->touch.card) == 0) {
        memcpy(s->selected, row->id, sizeof(s->selected));
        if (interrupt_card(s) == NULL) { /* an interrupt's actions are its screen's already (R7.9) */
            memcpy(s->row_actions, row->id, sizeof(s->row_actions));
            s->row_until = now + ROW_ACTIONS_MS;
        }
        s->dirty = true;
        return;
    }
    if (lifted_on_its_button(s, btn)) {
        app_binding_t b = {.verb = btn->verb};
        memcpy(b.action, btn->action, sizeof(b.action));
        send_card_verb(&b, s->touch.card, out);
    } else if (s->touch.began == APP_HIT_TITLE && hit.kind == APP_HIT_TITLE) {
        next_screen(s); /* a browse: no verb (R7.5) */
    }
    end_row_actions(s);
}

/* The labelled actions of c, as buttons, into strip. */
static void put_buttons(app_strip_t *strip, const app_card_t *c)
{
    memcpy(strip->card, c->id, sizeof(strip->card));
    strip->of = c;
    for (uint8_t i = 0; i < c->n_actions; i++) {
        if (c->actions[i].label[0] == '\0') {
            continue; /* one without a label is the button map's alone (R2.1) */
        }
        app_button_t *btn = &strip->buttons[strip->n_buttons++];
        memcpy(btn->label, c->actions[i].label, sizeof(btn->label));
        btn->verb = c->actions[i].verb;
        memcpy(btn->action, c->actions[i].id, sizeof(btn->action));
    }
}

/* The shown card in the strip slot (phase 2's D35), or NULL. */
static const app_card_t *strip_card(const app_state_t *s)
{
    for (uint8_t i = 0; i < s->n_cards; i++) {
        if (on_screen(s, &s->cards[i]) && s->cards[i].strip) {
            return &s->cards[i];
        }
    }
    return NULL;
}

/* The touch buttons (app_strip_t). */
static void render_strip(const app_state_t *s, app_strip_t *strip)
{
    memset(strip, 0, sizeof(*strip));
    const app_card_t *held = interrupt_card(s);
    if (held != NULL) { /* the interrupt that has the screen: its actions, in its action bar (R7.9) */
        put_buttons(strip, held);
        return;
    }
    bool board = shown_type(s) == APP_SCREEN_BOARD;
    if (board && s->row_until != 0) {
        uint8_t i = card_index(s, s->row_actions);
        if (i < s->n_cards && is_row(s, &s->cards[i])) {
            put_buttons(strip, &s->cards[i]);
            app_button_t *x = &strip->buttons[strip->n_buttons++];
            memcpy(x->label, CLOSE_LABEL, sizeof(CLOSE_LABEL));
            x->close = true;
            strip->row = true;
            return;
        }
    }
    const app_card_t *c = board ? strip_card(s) : NULL;
    if (c == NULL) {
        c = selected_card(s);
    }
    if (c != NULL) {
        put_buttons(strip, c);
    }
}

/* The theme setup's display names; platform for none, or for a name the firmware doesn't know (R6.4). */
static app_theme_t theme(const app_display_t *d)
{
    static const char *const names[] = {[APP_THEME_PLATFORM] = "platform", [APP_THEME_TRACKER] = "tracker",
                                        [APP_THEME_MAP] = "map"};
    for (size_t i = 0; d->on && i < sizeof(names) / sizeof(names[0]); i++) {
        if (strcmp(d->theme, names[i]) == 0) {
            return (app_theme_t)i;
        }
    }
    return APP_THEME_PLATFORM;
}

/* Builds the render model from the state. */
static void render(app_state_t *s)
{
    app_render_t *r = &s->render;
    if (s->pair.active) { /* pairing's screens alone: no cards, no credits; in the stored setup's theme */
        pairing_render(s, r);
        r->display = s->setup.display;
        r->theme = (uint8_t)theme(&s->setup.display);
        return;
    }
    if (s->again.asking) { /* PAIR AGAIN? alone, until the hold, a no, or 60 s (R9.8); in setup's theme */
        memset(r, 0, sizeof(*r));
        r->screen = APP_SCREEN_PAIR_AGAIN;
        r->display = s->setup.display;
        r->theme = (uint8_t)theme(&s->setup.display);
        return;
    }
    app_screen_t type = shown_type(s); /* the cards on the screen, under the credits if they're shown */
    r->screen = s->credits_until != 0 ? APP_SCREEN_CREDITS : type;
    if (s->setup.n_screens > 0) {
        memcpy(r->screen_name, s->setup.screen_names[s->screen], sizeof(r->screen_name));
    } else {
        r->screen_name[0] = '\0';
    }
    r->display = s->setup.display;
    r->theme = (uint8_t)theme(&s->setup.display);
    r->blink_off = s->blink.off;
    r->utc_offset_s = s->clock.utc_offset_s;
    r->dimmed = s->light.dimmed;
    r->interrupt = interrupt_card(s) != NULL;
    r->marker = false;
    for (uint8_t i = 0; i < s->n_cards; i++) {
        r->marker |= s->cards[i].is_template;
    }
    r->n_rows = 0;
    for (uint8_t i = 0; i < s->n_cards; i++) {
        const app_card_t *c = &s->cards[i];
        if (!is_row(s, c)) {
            continue;
        }
        app_row_t *row = &r->rows[r->n_rows++];
        memcpy(row->id, c->id, sizeof(row->id));
        row->n_lines = c->n_lines;
        memcpy(row->lines, c->lines, sizeof(row->lines));
        row->stale = c->stale;
        row->offline = false;
        row->time[0] = '\0';
        row->card = c;
    }
    for (uint8_t i = 0; type == APP_SCREEN_BOARD && !r->interrupt && i < s->link.n_rows; i++) {
        app_row_t *row = &r->rows[r->n_rows++];
        memset(row, 0, sizeof(*row));
        row->n_lines = 1;
        memcpy(row->lines[0], s->link.rows[i], sizeof(row->lines[0]));
        memcpy(row->time, s->link.times[i], sizeof(row->time));
        row->offline = true;
    }
    r->selected = selected_row(s);
    render_strip(s, &r->strip);
    r->n_credits = s->setup.n_credits;
    memcpy(r->credits, s->setup.credits, sizeof(r->credits));
}

/* The index of the card held with id; n_cards when none is. */
static uint8_t card_index(const app_state_t *s, const char *id)
{
    uint8_t i = 0;
    while (i < s->n_cards && strcmp(s->cards[i].id, id) != 0) {
        i++;
    }
    return i;
}

static void remove_card(app_state_t *s, uint8_t i)
{
    memmove(&s->cards[i], &s->cards[i + 1], (size_t)(s->n_cards - i - 1) * sizeof(s->cards[0]));
    s->n_cards--;
}

/* Whether a card with c's id is held with c's lines and tone: c again, whose tone has sounded. */
static bool held_as(const app_state_t *s, const app_card_t *c)
{
    uint8_t i = card_index(s, c->id);
    if (i == s->n_cards) {
        return false;
    }
    const app_card_t *h = &s->cards[i];
    if (h->n_lines != c->n_lines || strcmp(h->tone, c->tone) != 0) {
        return false;
    }
    for (uint8_t l = 0; l < c->n_lines; l++) {
        if (strcmp(h->lines[l], c->lines[l]) != 0) {
            return false;
        }
    }
    return true;
}

/* Whether c has a blinking cell. */
static bool blinks(const app_card_t *c)
{
    for (uint8_t r = 0; r < c->n_rows; r++) {
        for (uint8_t i = 0; i < c->rows[r].n_cells; i++) {
            if (c->rows[r].cells[i].blink) {
                return true;
            }
        }
    }
    return false;
}

/* The blink's turns (R7.7): unlit every other second, then steady and lit after BLINK_FOR_MS, or as soon
 * as no card held blinks. */
static void blink_timer(app_state_t *s, app_ms_t now)
{
    if (!s->blink.on) {
        return;
    }
    bool held = false;
    for (uint8_t i = 0; i < s->n_cards && !held; i++) {
        held = blinks(&s->cards[i]);
    }
    bool stop = !held || now >= s->blink.from + BLINK_FOR_MS;
    app_ms_t k = (now - s->blink.from) / BLINK_MS; /* the seconds gone */
    bool off = !stop && k % 2 == 1;
    if (off != s->blink.off) {
        s->blink.off = off;
        s->dirty = true;
    }
    s->blink.on = !stop;
    s->blink.next = s->blink.from + (k + 1) * BLINK_MS;
}

/* Whether a card of order and arrived goes before b among the cards held (ADR 0021's decision 3): by
 * order, a card without one after those with one, and ties by when they first came. */
static bool goes_before(uint8_t order, uint32_t arrived, const app_card_t *b)
{
    unsigned ka = order != 0 ? order : UINT8_MAX;
    unsigned kb = b->order != 0 ? b->order : UINT8_MAX;
    return ka != kb ? ka < kb : arrived < b->arrived;
}

/* The index of the card held that goes when the store is full: the one that came first among the rows
 * (neither the session strip nor an interrupt), else the first among the interrupts, else the strip (12.1's A5). */
static uint8_t first_came(const app_state_t *s)
{
    uint8_t first = 0;
    int first_rank = 3;
    for (uint8_t i = 0; i < s->n_cards; i++) {
        const app_card_t *c = &s->cards[i];
        int rank = c->strip ? 2 : c->interrupt ? 1 : 0;
        if (rank < first_rank || (rank == first_rank && c->arrived < s->cards[first].arrived)) {
            first = i;
            first_rank = rank;
        }
    }
    return first;
}

/* Holds c: in the place of the card with its id, or, new or with a new order, in its place by its order.
 * It keeps when it first came, so a card the host sends again keeps its place among ties. When the store
 * is full, the card that came first makes room. An interrupt keeps when it became one: the host sends every
 * card again on each poll, and that doesn't make an older interrupt the newest (R7.9). */
static void take_card(app_state_t *s, const app_card_t *c)
{
    uint8_t i = card_index(s, c->id);
    bool held = i < s->n_cards;
    uint32_t since = held && s->cards[i].interrupt ? s->cards[i].since : 0;
    uint32_t arrived = held ? s->cards[i].arrived : 0;
    for (uint8_t d = 0; !held && d < s->n_dropped; d++) {
        if (strcmp(s->dropped[d].id, c->id) == 0) { /* a card the last reconnect dropped: it keeps its place */
            since = s->dropped[d].since;
            arrived = s->dropped[d].arrived;
            break;
        }
    }
    if (arrived == 0) {
        arrived = ++s->arrivals;
    }
    if (held && s->cards[i].order != c->order) {
        remove_card(s, i); /* it moves to its new order's place */
        held = false;
    } else if (!held && s->n_cards == APP_CARDS_MAX) {
        remove_card(s, first_came(s));
    }
    if (!held) {
        for (i = 0; i < s->n_cards && !goes_before(c->order, arrived, &s->cards[i]); i++) {
        }
        memmove(&s->cards[i + 1], &s->cards[i], (size_t)(s->n_cards - i) * sizeof(s->cards[0]));
        s->n_cards++;
    }
    s->cards[i] = *c;
    s->cards[i].arrived = arrived;
    s->cards[i].since = !c->interrupt ? 0 : since != 0 ? since : ++s->interrupts;
}

/* The strip card held, whichever screen is shown, if it has act b's action; else NULL. */
static const app_card_t *strip_acting(const app_state_t *s, const app_binding_t *b)
{
    for (uint8_t i = 0; i < s->n_cards; i++) {
        const app_card_t *c = &s->cards[i];
        for (uint8_t a = 0; c->strip && a < c->n_actions; a++) {
            if (c->actions[a].verb == APP_VERB_ACT && strcmp(c->actions[a].id, b->action) == 0) {
                return c;
            }
        }
    }
    return NULL;
}

/* Sends b's verb, on the selected card for ack and act. With no row selected, act goes to the strip card,
 * if it has the action, so a PWR hold's End isn't dropped on a screen with no rows (ADR 0021's decision 9,
 * R3.4). True if it sent a line. */
static bool send_verb(app_state_t *s, const app_binding_t *b, app_out_t *out)
{
    const char *card = "";
    if (b->verb == APP_VERB_ACK || b->verb == APP_VERB_ACT) {
        const app_card_t *c = selected_card(s);
        if (c == NULL && b->verb == APP_VERB_ACT) {
            c = strip_acting(s, b);
        }
        if (c == NULL) {
            return false;
        }
        card = c->id;
    }
    return send_card_verb(b, card, out);
}

/* Sends b's verb on the card with id card ("" for none). True if it sent a line. */
static bool send_card_verb(const app_binding_t *b, const char *card, app_out_t *out)
{
    app_action_t *a = app_emit(out, APP_ACT_SEND);
    if (a == NULL) {
        return false;
    }
    a->len = codec_verb(b, card, a->text, sizeof(a->text));
    if (a->len == 0) {
        out->n--; /* it doesn't fit: send nothing */
        return false;
    }
    return true;
}

/* The next screen: an answer on top goes, back to the screen under it; else setup's next. Not while an
 * interrupt has the screen: browsing doesn't move off it, or move the screen under it (R7.9). */
static void next_screen(app_state_t *s)
{
    if (interrupt_card(s) != NULL) {
        return;
    }
    if (answer_shown(s)) {
        s->answer_on_top = false;
    } else if (s->setup.n_screens > 0) {
        s->screen = (uint8_t)((s->screen + 1) % s->setup.n_screens);
    }
    s->dirty = true;
}

/* Runs btn's press of binding b: sends its verb, and steps the screens for next. A BOOT press that
 * sends act or ack clicks, so the owner hears it was taken (R9.4, ADR 0020's decision 5): it's the
 * owner's own press, not a card's tone, so the host's router doesn't set it. */
static void press_verb(app_state_t *s, app_btn_t btn, const app_binding_t *b, app_out_t *out)
{
    if (send_verb(s, b, out) && btn == APP_BTN_BOOT && (b->verb == APP_VERB_ACT || b->verb == APP_VERB_ACK)) {
        app_action_t *a = app_emit(out, APP_ACT_TONE);
        if (a != NULL) {
            snprintf(a->text, sizeof(a->text), "%s", APP_TONE_CLICK);
        }
    }
    if (b->verb == APP_VERB_NEXT) {
        next_screen(s);
    }
}

static void on_button(app_state_t *s, app_btn_t btn, bool down, bool wake, app_ms_t t, app_out_t *out)
{
    if (btn != APP_BTN_BOOT && btn != APP_BTN_PWR) {
        return;
    }
    if (t > s->light.idle_since) {
        s->light.idle_since = t; /* input: the 60 s to dimming start again */
    }
    if (down) {
        s->press[btn].down = true;
        /* The press that wakes the screen, or brightens it, does nothing else (R9.4, phase 2's R2.4). */
        s->press[btn].consumed = brighten(s, out) || wake;
        s->press[btn].t_down = t;
        if (s->credits_until != 0) { /* the credits hide the cards: the press only ends them (18.1, D2) */
            s->press[btn].consumed = true;
            s->credits_until = 0;
            s->dirty = true;
        }
        return;
    }
    if (!s->press[btn].down) {
        return;
    }
    s->press[btn].down = false;
    if (s->press[btn].consumed || t - s->press[btn].t_down >= HOLD_MS) {
        return; /* it woke the screen, or it was held: its hold ran when the second was up */
    }
    press_verb(s, btn, &s->setup.buttons[btn][0], out);
}

static app_ms_t expiry_ms(const app_state_t *s, const app_card_t *c);

static void on_line(app_state_t *s, const char *data, size_t len, app_ms_t now, app_out_t *out)
{
    if (!codec_read(data, len, &s_msg)) {
        return;
    }
    switch (s_msg.kind) {
    case MSG_CARD: {
        if (now >= expiry_ms(s, &s_msg.card)) { /* expired as it comes: no tone, and not shown (15.13) */
            uint8_t i = card_index(s, s_msg.card.id);
            if (i < s->n_cards) {
                remove_card(s, i);
                s->dirty = true;
            }
            break;
        }
        /* A tone sounds for a new or changed card only: the host sends a card again on each poll and
         * after each hello, and those mustn't sound (task 15.13). A blink starts the same way. */
        bool changed = !held_as(s, &s_msg.card);
        bool sound = s_msg.card.tone[0] != '\0' && changed;
        if (changed && blinks(&s_msg.card)) {
            s->blink.on = true;
            s->blink.off = false;
            s->blink.from = now;
            s->blink.next = now + BLINK_MS;
        }
        take_card(s, &s_msg.card);
        if (s_msg.card.type == APP_SCREEN_ANSWER) {
            s->answer_on_top = true;
        }
        if (sound) {
            app_action_t *a = app_emit(out, APP_ACT_TONE); /* in this call: R9.5's 500 ms */
            if (a != NULL) {
                put_text(a, s_msg.card.tone);
            }
        }
        s->dirty = true;
        break;
    }
    case MSG_SETUP: {
        if (!take_setup(s, &s_msg, data, len)) {
            break;
        }
        if (s->link.fresh) {
            /* The host's answer to hello: its setup, the time, then every card it holds now. A card it
             * cleared while the link was down (the off card, when a session started meanwhile) would
             * otherwise stay, so the cards held go, and the host's come in their place (lane review's A1). */
            s->link.fresh = false;
            s->n_dropped = 0; /* what the last reconnect kept goes: these are the new ones */
            for (uint8_t i = 0; i < s->n_cards; i++) {
                /* Both are APP_ID_MAX + 1 and NUL-ended; GCC's -Wrestrict refuses snprintf between two
                 * members of *s (the board build), so the whole id is copied. */
                _Static_assert(sizeof(s->dropped[0].id) == sizeof(s->cards[0].id), "same id size");
                memcpy(s->dropped[i].id, s->cards[i].id, sizeof(s->dropped[i].id));
                s->dropped[i].since = s->cards[i].interrupt ? s->cards[i].since : 0;
                s->dropped[i].arrived = s->cards[i].arrived;
                s->n_dropped++;
            }
            s->n_cards = 0;
        }
        app_action_t *a = app_emit(out, APP_ACT_STORE);
        if (a != NULL) {
            snprintf(a->ns, sizeof(a->ns), "%s", APP_NVS_NS);
            memcpy(a->key, APP_KEY_SETUP, sizeof(APP_KEY_SETUP));
            a->data = s->setup.line;
            a->len = s->setup.line_len;
        }
        s->credits_until = s->setup.n_credits > 0 ? now + CREDITS_MS : 0;
        s->dirty = true;
        break;
    }
    case MSG_TIME: {
        s->clock.known = true;
        s->clock.unix_s = s_msg.unix_s;
        s->clock.at_ms = now;
        if (s->clock.utc_offset_s != s_msg.utc_offset_s) { /* the clocks change: a clock shown reads the new time now */
            s->clock.utc_offset_s = s_msg.utc_offset_s;
            s->dirty = true;
        }
        s->tick_at = 0; /* the minutes turn by the new time; the offset is whole minutes, so they turn with UTC's */
        app_action_t *a = app_emit(out, APP_ACT_RTC); /* so the time survives a reboot (R9.2) */
        if (a != NULL) {
            a->unix_s = s_msg.unix_s;
        }
        break;
    }
    case MSG_CLEAR: {
        uint8_t i = card_index(s, s_msg.card.id);
        if (i < s->n_cards) {
            remove_card(s, i);
            s->dirty = true;
        }
        break;
    }
    }
}

/* When c expires on the core's clock, by the host's time; APP_NEVER while that's unknown. */
static app_ms_t expiry_ms(const app_state_t *s, const app_card_t *c)
{
    if (!s->clock.known) {
        return APP_NEVER;
    }
    int64_t left_s = c->expires - s->clock.unix_s;
    if (left_s <= 0) {
        uint64_t past = (uint64_t)(-left_s) * 1000;
        return past >= s->clock.at_ms ? 0 : s->clock.at_ms - past;
    }
    return s->clock.at_ms + (uint64_t)left_s * 1000;
}

/* Says hello, with the caps the UI measures (R9.1). */
static void hello(app_state_t *s, app_out_t *out)
{
    app_caps_t caps = {0};
    if (s->measure == NULL) {
        return;
    }
    s->measure(&caps);
    if (caps.lines < 1 || caps.lines > APP_CARD_LINES) {
        return; /* the host would refuse it */
    }
    app_action_t *a = app_emit(out, APP_ACT_SEND);
    if (a == NULL) {
        return;
    }
    a->len = codec_hello(s->fw, &caps, a->text, sizeof(a->text));
    if (a->len == 0) {
        out->n--; /* it doesn't fit: send nothing */
    }
}

/* The link's new state: when it's up, hello, and the offline fetch stops; when it goes down, the
 * fetch starts 60 s later. */
static void on_link(app_state_t *s, app_link_t state, app_ms_t now, app_out_t *out)
{
    bool was_up = s->link.state == APP_LINK_CONNECTED;
    s->link.state = state;
    if (state != APP_LINK_CONNECTED || s->status == NULL) {
        s->status_at = 0; /* no status line while the link is down, or with nothing to ask */
    } else if (!was_up) {
        s->status_at = now + STATUS_MS; /* the first, 60 s after the link comes up */
    }
    if (state == APP_LINK_CONNECTED) {
        if (!was_up) {
            s->link.fresh = true;
            hello(s, out);
        }
        s->link.fetch_at = 0;
        if (s->link.n_rows > 0) {
            s->link.n_rows = 0; /* the host's cards are back: drop the offline rows (R9.6) */
            s->dirty = true;
        }
    } else if (was_up) {
        s->link.fetch_at = now + LINK_DOWN_FETCH_MS;
    }
}

static void fetch_timer(app_state_t *s, app_ms_t now, app_out_t *out)
{
    const app_offline_t *o = &s->setup.offline;
    if (s->link.fetch_at == 0 || now < s->link.fetch_at) {
        return;
    }
    if (!o->on) {
        s->link.fetch_at = 0;
        return;
    }
    app_action_t *a = app_emit(out, APP_ACT_FETCH);
    if (a != NULL) {
        put_text(a, o->url);
        memcpy(a->format, o->format, sizeof(a->format));
    }
    s->link.fetch_at += (app_ms_t)o->every_s * 1000;
    if (s->link.fetch_at <= now) {
        s->link.fetch_at = now + (app_ms_t)o->every_s * 1000; /* called late: from now */
    }
}

/* A fetch's rows, and their times, replace the last fetch's while the link is down. A failed fetch leaves
 * them, until 2 × every_s after the last good one: their "due" counts from it (F24). */
static void on_fetch(app_state_t *s, bool ok, uint8_t n, const char *const *rows, const char *const *times, app_ms_t now)
{
    if (!ok || s->link.state == APP_LINK_CONNECTED) {
        return;
    }
    /* No offline setup (every_s 0, as lane ui's demo feeds a fetch): the rows don't age. */
    s->link.rows_until = s->setup.offline.every_s > 0 ? now + 2 * (app_ms_t)s->setup.offline.every_s * 1000 : APP_NEVER;
    s->link.offline_since = true; /* the next status line says so (F29) */
    s->link.n_rows = 0;
    for (uint8_t i = 0; i < n && i < APP_OFFLINE_MAX; i++) {
        if (rows[i] != NULL) {
            snprintf(s->link.times[s->link.n_rows], sizeof(s->link.times[0]), "%s", times[i] != NULL ? times[i] : "");
            snprintf(s->link.rows[s->link.n_rows++], sizeof(s->link.rows[0]), "%s", rows[i]);
        }
    }
    s->dirty = true;
}

/* The status line, every 60 s while the link is up, with the platform's numbers. */
static void status_timer(app_state_t *s, app_ms_t now, app_out_t *out)
{
    if (s->status_at == 0 || now < s->status_at) {
        return;
    }
    s->status_at += STATUS_MS;
    if (s->status_at <= now) {
        s->status_at = now + STATUS_MS; /* called late: from now */
    }
    uint32_t heap = 0;
    int8_t rssi = 0;
    bool offline = false;
    s->status(&heap, &rssi, &offline);
    /* Offline: no network now (the platform's), or the offline fetch since the last status line,
     * which a line sent only while the link is up can otherwise never say (F29). */
    offline = offline || s->link.offline_since;
    s->link.offline_since = false;
    app_action_t *a = app_emit(out, APP_ACT_SEND);
    if (a != NULL) {
        a->len = codec_status(heap, rssi, offline, a->text, sizeof(a->text));
        if (a->len == 0) {
            out->n--;
        }
    }
}

/* Whether the app is off: no card in the strip slot is held (app_state_t.light). */
static bool app_off(const app_state_t *s)
{
    for (uint8_t i = 0; i < s->n_cards; i++) {
        if (s->cards[i].strip) {
            return false;
        }
    }
    return true;
}

/* Whether the backlight may dim: setup gave its levels, it isn't pairing, and PAIR AGAIN? isn't asking (ADR
 * 0021's decision 13). */
static bool can_dim(const app_state_t *s)
{
    return s->setup.display.on && !s->pair.active && !s->again.asking;
}

/* Whether the backlight is waiting to dim: the app is off, it isn't dimmed yet, and it may dim. It
 * dims DIM_AFTER_MS after light.idle_since (light_timer), and the core asks for then (next_deadline). */
static bool waiting_to_dim(const app_state_t *s)
{
    return s->light.off && !s->light.dimmed && can_dim(s);
}

/* Sets the backlight to level. */
static void backlight(app_out_t *out, uint8_t level)
{
    app_action_t *a = app_emit(out, APP_ACT_BACKLIGHT);
    if (a != NULL) {
        a->level = level;
    }
}

/* The levels, from setup's display, but never 0, where the kit reads no touch and a tap couldn't reach
 * the host (R5.2). Without a display, bright is the level the kit starts at, and nothing dims. */
static uint8_t bright_level(const app_state_t *s)
{
    if (!s->setup.display.on) {
        return BRIGHT_WITHOUT_DISPLAY;
    }
    return s->setup.display.bright > 0 ? s->setup.display.bright : 1;
}

static uint8_t dim_level(const app_state_t *s)
{
    return s->setup.display.dim > 0 ? s->setup.display.dim : 1;
}

/* Brightens the backlight if it's dimmed. True if it was. */
static bool brighten(app_state_t *s, app_out_t *out)
{
    if (!s->light.dimmed) {
        return false;
    }
    s->light.dimmed = false;
    backlight(out, bright_level(s));
    s->dirty = true;
    return true;
}

/* The backlight's timer and turns (R5.1): it dims once the app has been off with no input for
 * DIM_AFTER_MS, and brightens when the app comes on, or when PAIR AGAIN? asks, so its hold is a press on a
 * bright screen (R2.4, ADR 0021's decision 13). A new setup's levels apply at once. One backlight action at
 * most. */
static void light_timer(app_state_t *s, app_ms_t now, app_out_t *out)
{
    bool off = app_off(s);
    bool set = false;
    if (off != s->light.off) {
        s->light.off = off;
        if (off && now > s->light.idle_since) {
            s->light.idle_since = now; /* the 60 s start when it goes off */
        }
    }
    if (!off || !s->setup.display.on || s->again.asking) { /* on; no levels to dim with; or PAIR AGAIN? */
        set = brighten(s, out);
    } else if (waiting_to_dim(s) && now >= s->light.idle_since + DIM_AFTER_MS) {
        s->light.dimmed = true;
        backlight(out, dim_level(s));
        s->dirty = true;
        set = true;
    }
    if (s->light.apply && !set) {
        backlight(out, s->light.dimmed ? dim_level(s) : bright_level(s));
    }
    s->light.apply = false;
}

/* Runs the timers that are due at now. */
static void run_timers(app_state_t *s, app_ms_t now, app_out_t *out)
{
    pairing_timers(s, now, out);
    again_timers(s, now, out);
    light_timer(s, now, out);
    blink_timer(s, now);
    fetch_timer(s, now, out);
    status_timer(s, now, out);
    if (s->credits_until != 0 && now >= s->credits_until) {
        s->credits_until = 0;
        s->dirty = true;
    }
    if (s->link.n_rows > 0 && now >= s->link.rows_until) {
        s->link.n_rows = 0; /* no good fetch for 2 × every_s: their "due" is stale (F24) */
        s->dirty = true;
    }
    if (s->row_until != 0 && now >= s->row_until) {
        end_row_actions(s);
    }
    if (s->tick_at != 0 && now >= s->tick_at) {
        s->tick_at = 0; /* the minute turned: the clocks shown are redrawn (ADR 0021's decision 12) */
        s->dirty = true;
    }
    for (int btn = 0; btn < 2; btn++) {
        if (s->press[btn].down && !s->press[btn].consumed && now >= s->press[btn].t_down + HOLD_MS) {
            s->press[btn].consumed = true; /* its release does nothing */
            press_verb(s, (app_btn_t)btn, &s->setup.buttons[btn][1], out);
        }
    }
    for (uint8_t i = s->n_cards; i-- > 0;) {
        if (now >= expiry_ms(s, &s->cards[i])) {
            remove_card(s, i);
            s->dirty = true;
        }
    }
}

/* Whether c has a clock cell. */
static bool has_clock(const app_card_t *c)
{
    for (uint8_t r = 0; r < c->n_rows; r++) {
        for (uint8_t i = 0; i < c->rows[r].n_cells; i++) {
            if (c->rows[r].cells[i].style == APP_STYLE_CLOCK) {
                return true;
            }
        }
    }
    return false;
}

/* Whether the screen r shows a clock, as the layout draws one (device/main/ui/core/layout.c): a card's clock
 * cell, or the title row's clock. An app's own screen always has a title row; another card screen has one
 * while bright, unless it's an interrupt without a title; the board has one while it shows offline rows. The
 * credits and pairing's screens have no clock. */
static bool shows_clock(const app_render_t *r)
{
    switch (r->screen) {
    case APP_SCREEN_CREDITS:
    case APP_SCREEN_PAIR:
    case APP_SCREEN_PAIR_CONFIRM:
    case APP_SCREEN_PAIR_AGAIN:
        return false;
    case APP_SCREEN_NAMED:
        return true;
    default:
        break;
    }
    for (uint8_t i = 0; i < r->n_rows; i++) {
        if (r->rows[i].offline || (r->rows[i].card != NULL && has_clock(r->rows[i].card))) {
            return true;
        }
    }
    if (r->strip.of != NULL && has_clock(r->strip.of)) {
        return true;
    }
    if (r->screen == APP_SCREEN_BOARD && !r->interrupt) {
        return false;
    }
    const app_card_t *c = r->n_rows > 0 ? r->rows[r->selected < r->n_rows ? r->selected : 0].card : NULL;
    bool titled = (c != NULL && c->title[0] != '\0') || (!r->interrupt && r->screen_name[0] != '\0');
    return titled && !r->dimmed;
}

/* The next minute's boundary after now on the host's clock, as the core's time. The time is known. */
static app_ms_t next_minute(const app_state_t *s, app_ms_t now)
{
    app_ms_t into = (app_ms_t)(((s->clock.unix_s % 60) + 60) % 60) * 1000; /* the minute's ms gone at at_ms */
    app_ms_t gone = (now > s->clock.at_ms ? now - s->clock.at_ms : 0) + into;
    return s->clock.at_ms + (gone / 60000 + 1) * 60000 - into;
}

/* The clock's tick (ADR 0021's decision 12, C6): while a clock is shown and the time is known, at the next
 * minute's boundary; one that's due, as when an event was handled late, stays, so the deadline is now. */
static void clock_tick(app_state_t *s, app_ms_t now)
{
    if (!s->clock.known || !shows_clock(&s->render)) {
        s->tick_at = 0;
    } else if (s->tick_at == 0) {
        s->tick_at = next_minute(s, now);
    }
}

static app_ms_t next_deadline(const app_state_t *s)
{
    app_ms_t d = s->credits_until != 0 ? s->credits_until : APP_NEVER;
    if (pairing_deadline(s) < d) {
        d = pairing_deadline(s);
    }
    if (again_deadline(s) < d) {
        d = again_deadline(s);
    }
    if (s->status_at != 0 && s->status_at < d) {
        d = s->status_at;
    }
    if (s->row_until != 0 && s->row_until < d) {
        d = s->row_until;
    }
    if (s->tick_at != 0 && s->tick_at < d) {
        d = s->tick_at;
    }
    if (s->blink.on && s->blink.next < d) {
        d = s->blink.next;
    }
    if (waiting_to_dim(s) && s->light.idle_since + DIM_AFTER_MS < d) {
        d = s->light.idle_since + DIM_AFTER_MS;
    }
    if (s->link.fetch_at != 0 && s->setup.offline.on && s->link.fetch_at < d) {
        d = s->link.fetch_at;
    }
    if (s->link.n_rows > 0 && s->link.rows_until < d) {
        d = s->link.rows_until;
    }
    for (int btn = 0; btn < 2; btn++) {
        if (s->press[btn].down && !s->press[btn].consumed && s->press[btn].t_down + HOLD_MS < d) {
            d = s->press[btn].t_down + HOLD_MS;
        }
    }
    for (uint8_t i = 0; i < s->n_cards; i++) {
        app_ms_t e = expiry_ms(s, &s->cards[i]);
        if (e < d) {
            d = e;
        }
    }
    return d;
}

void app_init(app_state_t *s)
{
    memset(s, 0, sizeof(*s));
}

void app_handle(app_state_t *s, const app_event_t *ev, app_ms_t now, app_out_t *out)
{
    out->n = 0;
    /* What came due before the event. A button edge may be handled late: what came due after its
     * edge, such as a hold, waits until after it, and after it too, so a release queued behind a
     * late down edge is seen before the hold is judged (lane fw's review, item 2). The deadline
     * then says the hold is due, and the platform hands over every queued edge first. */
    app_ms_t upto = ev->kind == APP_EV_BUTTON && ev->button.t < now ? ev->button.t : now;
    run_timers(s, upto, out);
    switch (ev->kind) {
    case APP_EV_BOOT: {
        const app_boot_t *b = ev->boot;
        if (b->setup != NULL && codec_read(b->setup, b->setup_len, &s_msg) && s_msg.kind == MSG_SETUP) {
            take_setup(s, &s_msg, b->setup, b->setup_len);
        }
        if (s->setup.offline.on) {
            s->link.fetch_at = now + LINK_DOWN_FETCH_MS; /* the link starts down */
        }
        snprintf(s->fw, sizeof(s->fw), "%s", b->fw != NULL ? b->fw : "");
        s->measure = b->measure;
        s->status = b->status;
        if (b->rtc_s > 0) { /* the host's time, as the RTC kept it, until a time line comes */
            s->clock.known = true;
            s->clock.unix_s = b->rtc_s;
            s->clock.at_ms = now;
        }
        if (b->unpaired) {
            pairing_enter(s, b, now, out);
        }
        break;
    }
    case APP_EV_LINE:
        on_line(s, ev->line.data, ev->line.len, now, out);
        break;
    case APP_EV_BUTTON:
        if (s->pair.active) {
            pairing_button(s, ev->button.btn, ev->button.down, ev->button.t, out);
        } else if (s->again.asking) {
            again_button(s, ev->button.btn, ev->button.down, ev->button.t);
        } else {
            on_button(s, ev->button.btn, ev->button.down, ev->button.wake, ev->button.t, out);
        }
        break;
    case APP_EV_LINK:
        on_link(s, ev->link, now, out);
        break;
    case APP_EV_TOUCH:
        on_touch(s, ev->touch.pressed, ev->touch.x, ev->touch.y, ev->touch.hit, now, out);
        break;
    case APP_EV_DEADLINE:
        break; /* the timers ran */
    case APP_EV_FETCH:
        on_fetch(s, ev->fetch.ok, ev->fetch.n, ev->fetch.rows, ev->fetch.times, now);
        break;
    case APP_EV_PROV_LINE:
        if (s->pair.active) {
            pairing_line(s, ev->line.data, ev->line.len, now, out);
        } else {
            again_line(s, ev->line.data, ev->line.len, now);
        }
        break;
    }
    run_timers(s, upto, out); /* what the event made due: a card that came already expired */
    if (s->dirty) {
        s->dirty = false;
        render(s);
        app_emit(out, APP_ACT_RENDER);
    }
    clock_tick(s, now);
    out->deadline = next_deadline(s);
}

const app_render_t *app_render(const app_state_t *s)
{
    return &s->render;
}
