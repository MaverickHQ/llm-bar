/* The app core's interrupts (S1-9, phase 2's R7.9, ADR 0011): the newest live card of class interrupt takes
 * the whole screen until the host clears it or it expires, and a swipe or a title tap doesn't move off it.
 * Through app_handle only, from the scenes (testdata/screens/README.md) and their lines. */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "app.h"
#include "test_registry.h"
#include "test_rig.h"
#include "unity.h"

static app_state_t s;
static app_out_t out;
static app_ms_t now;
static bool toned; /* a tone action came since the scene began */
static char sent_line[sizeof out.a[0].text]; /* the latest line the core sent the host, whole */

static void handle(const app_event_t *ev)
{
    app_handle(&s, ev, now, &out);
    for (size_t i = 0; i < out.n; i++) {
        toned |= out.a[i].kind == APP_ACT_TONE;
        if (out.a[i].kind == APP_ACT_SEND) {
            snprintf(sent_line, sizeof(sent_line), "%s", out.a[i].text);
        }
    }
}

/* One line from the host, at now. */
static void line(const char *text)
{
    app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = text, .len = strlen(text)}};
    handle(&ev);
}

/* Moves the clock to `to`, running every deadline due on the way, as the platform does. */
static void advance(app_ms_t to)
{
    while (out.deadline != APP_NEVER && out.deadline <= to && out.deadline > now) {
        now = out.deadline;
        app_event_t ev = {.kind = APP_EV_DEADLINE};
        handle(&ev);
    }
    now = to;
    app_event_t ev = {.kind = APP_EV_DEADLINE};
    handle(&ev);
}

/* A scene's lines (testdata/screens/<name>.ndjson), split, in a buffer of its own. */
#define SCENE_LINES 16
static char scene_buf[RIG_FIXTURE_MAX];
static char *scene_line[SCENE_LINES];
static int scene_n;

static void load(const char *name)
{
    char rel[64];
    snprintf(rel, sizeof(rel), "screens/%s.ndjson", name);
    size_t len;
    const char *data = rig_read_fixture(rel, &len);
    TEST_ASSERT_LESS_THAN_size_t(sizeof(scene_buf), len);
    memcpy(scene_buf, data, len);
    scene_buf[len] = '\0';
    scene_n = 0;
    for (char *p = scene_buf; p != NULL && *p != '\0' && scene_n < SCENE_LINES;) {
        scene_line[scene_n++] = p;
        p = strchr(p, '\n');
        if (p != NULL) {
            *p++ = '\0';
        }
    }
}

/* Plays the loaded scene's lines from..to-1: a host line, or a scene event; only `wait` is used here. */
static void play(int from, int to)
{
    for (int i = from; i < to && i < scene_n; i++) {
        const char *l = scene_line[i];
        if (strstr(l, "\"t\":\"scene\"") == NULL) {
            line(l);
            continue;
        }
        const char *ms = strstr(l, "\"ms\":");
        TEST_ASSERT_NOT_NULL_MESSAGE(ms, "a scene's wait, the only event these scenes use");
        advance(now + strtoull(ms + 5, NULL, 10));
    }
}

/* The line of the loaded scene that holds the card id. */
static const char *card_line(const char *id)
{
    char key[96];
    snprintf(key, sizeof(key), "\"id\":\"%s\"", id);
    for (int i = 0; i < scene_n; i++) {
        if (strstr(scene_line[i], "\"t\":\"card\"") != NULL && strstr(scene_line[i], key) != NULL) {
            return scene_line[i];
        }
    }
    TEST_FAIL_MESSAGE("no card with that id in the scene");
    return NULL;
}

/* A fresh boot, as the scenes' harness boots: paired, nothing stored, the link up. */
static void boot(void)
{
    app_init(&s);
    memset(&out, 0, sizeof(out));
    out.deadline = APP_NEVER;
    now = 0;
    toned = false;
    app_boot_t b = {.fw = "0.1.0"};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev);
    app_event_t up = {.kind = APP_EV_LINK, .link = APP_LINK_CONNECTED};
    handle(&up);
}

/* A touch sample at panel pixel (x, y), on what the layout has there. */
static void sample(bool pressed, app_hit_kind_t kind, int16_t x, int16_t y)
{
    app_event_t ev = {.kind = APP_EV_TOUCH, .touch = {.pressed = pressed, .x = x, .y = y, .hit = {.kind = (uint8_t)kind}}};
    handle(&ev);
}

/* A swipe across the screen, right to left, on nothing. */
static void swipe(void)
{
    sample(true, APP_HIT_NONE, 500, 80);
    advance(now + 100);
    sample(false, APP_HIT_NONE, 200, 80);
}

/* A tap on the title. */
static void title_tap(void)
{
    sample(true, APP_HIT_TITLE, 100, 10);
    advance(now + 100);
    sample(false, APP_HIT_TITLE, 100, 10);
}

/* A short press of btn, 100 ms down. */
static void press(app_btn_t btn)
{
    app_event_t down = {.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = true, .t = now}};
    handle(&down);
    advance(now + 100);
    app_event_t up = {.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = false, .t = now}};
    handle(&up);
}

/* The interrupt id holds the whole screen: the screen of its type, with it as the one row, and its
 * labelled actions as the buttons. */
static void held_by(app_screen_t type, const char *id)
{
    const app_render_t *r = app_render(&s);
    char msg[96];
    snprintf(msg, sizeof(msg), "%s holds the screen", id);
    TEST_ASSERT_TRUE_MESSAGE(r->interrupt, msg);
    TEST_ASSERT_EQUAL_MESSAGE(type, r->screen, msg);
    TEST_ASSERT_EQUAL_UINT8_MESSAGE(1, r->n_rows, msg);
    TEST_ASSERT_EQUAL_STRING_MESSAGE(id, r->rows[0].id, msg);
    TEST_ASSERT_EQUAL_STRING_MESSAGE(id, r->strip.card, msg);
    TEST_ASSERT_FALSE_MESSAGE(r->strip.row, msg);
}

/* No interrupt holds the screen: setup's screen named name shows, of type screen. */
static void on_screen(app_screen_t screen, const char *name)
{
    const app_render_t *r = app_render(&s);
    TEST_ASSERT_FALSE_MESSAGE(r->interrupt, "no interrupt holds the screen");
    TEST_ASSERT_EQUAL(screen, r->screen);
    TEST_ASSERT_EQUAL_STRING(name, r->screen_name);
}

/* Whether the screen has a row for the card id. */
static bool has_row(const char *id)
{
    const app_render_t *r = app_render(&s);
    for (uint8_t i = 0; i < r->n_rows; i++) {
        if (strcmp(r->rows[i].id, id) == 0) {
            return true;
        }
    }
    return false;
}

/* leave.ndjson: the setup, the time (07:42), 3 s, the session strip, the 88's row, then leave now's interrupt
 * for the 453 (line 5). */
#define LEAVE_INTERRUPT 5

static void test_app_interrupt_takes_screen(void)
{
    boot();
    load("leave");
    play(0, LEAVE_INTERRUPT);
    on_screen(APP_SCREEN_BOARD, "board");
    TEST_ASSERT_TRUE(has_row("board:88"));
    TEST_ASSERT_EQUAL_STRING("session:strip", app_render(&s)->strip.card);

    play(LEAVE_INTERRUPT, LEAVE_INTERRUPT + 1);
    held_by(APP_SCREEN_BOARD, "board:453");
    const app_render_t *r = app_render(&s);
    TEST_ASSERT_EQUAL_UINT8(2, r->strip.n_buttons);
    TEST_ASSERT_EQUAL_STRING("I'm going", r->strip.buttons[0].label);
    TEST_ASSERT_EQUAL_STRING("Dismiss", r->strip.buttons[1].label);

    /* A swipe and a title tap leave it there. */
    swipe();
    held_by(APP_SCREEN_BOARD, "board:453");
    title_tap();
    held_by(APP_SCREEN_BOARD, "board:453");

    /* The host clears it: the board is back, with its rows and the strip. */
    line("{\"t\":\"clear\",\"id\":\"board:453\"}");
    on_screen(APP_SCREEN_BOARD, "board");
    TEST_ASSERT_TRUE(has_row("board:88"));
    TEST_ASSERT_FALSE(has_row("board:453"));
    TEST_ASSERT_EQUAL_STRING("session:strip", app_render(&s)->strip.card);
}

/* Copies the loaded scene's line for card id into buf. */
static const char *copy_card(const char *id, char *buf, size_t size)
{
    snprintf(buf, size, "%s", card_line(id));
    return buf;
}

static void test_app_newest_interrupt_wins(void)
{
    static char row[RIG_FIXTURE_MAX], warn[RIG_FIXTURE_MAX], go[RIG_FIXTURE_MAX];
    load("board");
    copy_card("board:453", row, sizeof(row)); /* the 453's board row: class show */
    load("warn");
    copy_card("session:warn", warn, sizeof(warn)); /* the session's warning: a notice, class interrupt */
    load("leave");
    copy_card("board:453", go, sizeof(go)); /* leave now: the same card, now class interrupt */

    /* The board, with the 453's row. */
    boot();
    play(0, LEAVE_INTERRUPT);
    line(row);
    on_screen(APP_SCREEN_BOARD, "board");
    TEST_ASSERT_TRUE(has_row("board:453"));

    /* The warning: the one live interrupt. */
    advance(now + 1000);
    line(warn);
    held_by(APP_SCREEN_NOTICE, "session:warn");

    /* Leave now: the 453's row becomes an interrupt after the warning came, so it's the newer. */
    advance(now + 1000);
    line(go);
    held_by(APP_SCREEN_BOARD, "board:453");

    /* The host sends every card again on each poll: the warning, again as it was, is still the older. */
    advance(now + 1000);
    line(warn);
    held_by(APP_SCREEN_BOARD, "board:453");

    /* Clearing the newer shows the older; clearing that, the board. */
    line("{\"t\":\"clear\",\"id\":\"board:453\"}");
    held_by(APP_SCREEN_NOTICE, "session:warn");
    line("{\"t\":\"clear\",\"id\":\"session:warn\"}");
    on_screen(APP_SCREEN_BOARD, "board");
    TEST_ASSERT_TRUE(has_row("board:88"));
}

static void test_app_interrupt_ends_at_expiry(void)
{
    boot();
    load("leave");
    play(0, LEAVE_INTERRUPT);

    /* The owner moves on to the tube screen (PWR short is next). */
    press(APP_BTN_PWR);
    on_screen(APP_SCREEN_NAMED, "tube");

    /* Leave now comes at 07:42 + 3.1 s, and expires at 08:45 (1793609100): 3,780 s after the time line. On
     * the way, its GO blinks for 10 s, and the core asks for each turn. */
    play(LEAVE_INTERRUPT, LEAVE_INTERRUPT + 1);
    held_by(APP_SCREEN_BOARD, "board:453");
    app_ms_t time_line = 0; /* the time line came at boot's 0 */
    app_ms_t expires = time_line + (1793609100ULL - 1793605320ULL) * 1000;
    advance(expires - 1);
    held_by(APP_SCREEN_BOARD, "board:453");

    /* At its expires, on the core's clock: the tube screen, where the owner was. */
    advance(expires);
    on_screen(APP_SCREEN_NAMED, "tube");
}

static void test_app_off_card_holds_screen(void)
{
    boot();
    load("off");
    play(0, scene_n);

    /* The off card, a notice, holds the screen though the owner is on the board; it sounds no tone. */
    held_by(APP_SCREEN_NOTICE, "session:off");
    TEST_ASSERT_EQUAL_STRING("board", app_render(&s)->screen_name);
    TEST_ASSERT_EQUAL_UINT8(4, app_render(&s)->strip.n_buttons);
    TEST_ASSERT_EQUAL_STRING("1 h", app_render(&s)->strip.buttons[1].label);
    TEST_ASSERT_TRUE_MESSAGE(app_render(&s)->dimmed, "the scene's 60 s with no input dim it: the off screen");
    TEST_ASSERT_FALSE_MESSAGE(toned, "no tone");
}

/* Added by lane review (9e.2, finding A1; phase 2's R1.1, R7.9): the off card holds the screen, the link
 * drops, and a session starts on the Mac meanwhile, so the off card's clear reaches no bar. When the link is
 * back, the host answers the hello with its setup, the time and its current cards (the board scene's): the
 * bar then holds those, so the off card no longer holds the screen, and the board shows its rows. */
static void test_app_reconnect_takes_the_hosts_cards(void)
{
    boot();
    load("off");
    play(0, scene_n);
    held_by(APP_SCREEN_NOTICE, "session:off");

    app_event_t down = {.kind = APP_EV_LINK, .link = APP_LINK_DOWN};
    handle(&down);
    advance(now + 30000);
    app_event_t up = {.kind = APP_EV_LINK, .link = APP_LINK_CONNECTED};
    handle(&up);
    load("board");
    play(0, scene_n);

    on_screen(APP_SCREEN_BOARD, "board");
    TEST_ASSERT_FALSE_MESSAGE(has_row("session:off"), "the off card the host no longer sends is gone");
    TEST_ASSERT_GREATER_THAN_UINT8(1, app_render(&s)->n_rows);
}

/* Added by lane review's review (12.1, finding RV1; R7.9): the warning came first, then the 453's row became
 * leave now, so the 453 is the newest interrupt. The link drops and comes back, and the host answers with its
 * cards in its own order, the 453 before the warning: the 453 is still the newest, whatever the order sent. */
static void test_app_reconnect_keeps_the_newest_interrupt(void)
{
    static char row[RIG_FIXTURE_MAX], warn[RIG_FIXTURE_MAX], go[RIG_FIXTURE_MAX];
    load("board");
    copy_card("board:453", row, sizeof(row));
    load("warn");
    copy_card("session:warn", warn, sizeof(warn));
    load("leave");
    copy_card("board:453", go, sizeof(go));

    boot();
    play(0, LEAVE_INTERRUPT);
    line(row);
    advance(now + 1000);
    line(warn);
    advance(now + 1000);
    line(go);
    held_by(APP_SCREEN_BOARD, "board:453");

    app_event_t down = {.kind = APP_EV_LINK, .link = APP_LINK_DOWN};
    handle(&down);
    advance(now + 30000);
    app_event_t up = {.kind = APP_EV_LINK, .link = APP_LINK_CONNECTED};
    handle(&up);
    play(0, 2); /* the host's answer: its setup, then the time */
    line(go);
    line(warn);
    advance(now + 3500); /* the credits' 3 s */
    held_by(APP_SCREEN_BOARD, "board:453");

    /* Another reconnect, and the 453 is a plain row now: the warning is the one interrupt. */
    handle(&down);
    handle(&up);
    play(0, 2);
    line(row);
    line(warn);
    advance(now + 3500);
    held_by(APP_SCREEN_NOTICE, "session:warn");
}

/* A hold of btn, 1.1 s: its verb goes when the second is up (HOLD_MS). */
static void hold(app_btn_t btn)
{
    app_event_t down = {.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = true, .t = now}};
    handle(&down);
    advance(now + 1100);
    app_event_t up = {.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = false, .t = now}};
    handle(&up);
}

/* Added by lane review's merge review (9e.2's A2, from the bar's side; phase 2's R2.5, R3.4): with the
 * buttons alone, the End question, which holds the screen, gets the holds' verbs. With the confirm scene's
 * map, travel-bar's, a BOOT hold sends ack on session:confirm, which the host takes as No, and a PWR hold
 * act end on it, which the host takes as Yes (packs/session's TestEndQuestionAnsweredWithButtons). */
static void test_app_holds_answer_the_end_question(void)
{
    boot();
    load("confirm");
    play(0, scene_n);
    held_by(APP_SCREEN_NOTICE, "session:confirm");

    sent_line[0] = '\0';
    hold(APP_BTN_BOOT);
    TEST_ASSERT_EQUAL_STRING("{\"t\":\"verb\",\"verb\":\"ack\",\"card\":\"session:confirm\"}", sent_line);
    sent_line[0] = '\0';
    hold(APP_BTN_PWR);
    TEST_ASSERT_EQUAL_STRING("{\"t\":\"verb\",\"verb\":\"act\",\"card\":\"session:confirm\",\"action\":\"end\"}", sent_line);
}

TEST_AREA(app_interrupt)
{
    RUN_TEST(test_app_interrupt_takes_screen);
    RUN_TEST(test_app_newest_interrupt_wins);
    RUN_TEST(test_app_interrupt_ends_at_expiry);
    RUN_TEST(test_app_off_card_holds_screen);
    RUN_TEST(test_app_reconnect_takes_the_hosts_cards);
    RUN_TEST(test_app_reconnect_keeps_the_newest_interrupt);
    RUN_TEST(test_app_holds_answer_the_end_question);
}
