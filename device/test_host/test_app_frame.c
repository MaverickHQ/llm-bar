/* A touch and the frame it's hit-tested in (S1-9 with the platform's batch, ADR 0021's decision 14, C13): the pump
 * hands the core a batch of events in evq_batch's order (device/main/platform/evq.h), and draws once a batch. A touch
 * is hit-tested against the screen drawn, and the core reads its hit against its render model, so the two must be
 * the same frame. The UI stands faked at its boundary, the draw and the hit test: the screen drawn is the render
 * model's strip as of the last draw, its buttons side by side across the panel's 640 px. */
#include <stdio.h>
#include <string.h>

#include "app.h"
#include "evq.h"
#include "test_registry.h"
#include "test_rig.h"
#include "unity.h"

static app_state_t s;
static app_out_t out;

/* The fake screen: the strip's buttons as last drawn, and whether the core has asked for a draw since. */
static struct {
    uint8_t n_buttons;
    bool render;
} s_ui;

/* The batch, and the core's time. */
static app_event_t s_events[8];
static app_ms_t s_now;
static char s_sent[APP_SEND_MAX + 1];

static void run(const app_event_t *ev)
{
    app_handle(&s, ev, s_now, &out);
    for (size_t i = 0; i < out.n; i++) {
        if (out.a[i].kind == APP_ACT_RENDER) {
            s_ui.render = true;
        } else if (out.a[i].kind == APP_ACT_SEND) {
            memcpy(s_sent, out.a[i].text, sizeof(s_sent));
        }
    }
}

static void fake_draw(void *ctx)
{
    if (s_ui.render) {
        s_ui.render = false;
        s_ui.n_buttons = app_render(&s)->strip.n_buttons;
    }
}

static void fake_hit(void *ctx, size_t i)
{
    app_event_t *ev = &s_events[i];
    if (s_ui.n_buttons > 0) {
        ev->touch.hit.kind = APP_HIT_ACTION;
        ev->touch.hit.index = (uint8_t)(ev->touch.x * s_ui.n_buttons / 640);
    }
}

static void fake_handle(void *ctx, size_t i)
{
    run(&s_events[i]);
}

static const evq_ops_t s_ops = {.hit = fake_hit, .handle = fake_handle, .draw = fake_draw};

/* Runs the batch of n events in s_events at now, as the pump does: evq_batch, then the draw. */
static void batch(size_t n, app_ms_t now)
{
    evq_kind_t kinds[8];
    for (size_t i = 0; i < n; i++) {
        kinds[i] = s_events[i].kind == APP_EV_BUTTON  ? EVQ_BUTTON
                   : s_events[i].kind == APP_EV_TOUCH ? EVQ_TOUCH
                                                      : EVQ_OTHER;
    }
    s_now = now;
    evq_batch(kinds, n, &s_ops);
    fake_draw(NULL);
}

static app_event_t line_event(const char *data, size_t len)
{
    return (app_event_t){.kind = APP_EV_LINE, .line = {.data = data, .len = len}};
}

static app_event_t touch_event(bool pressed, int16_t x)
{
    return (app_event_t){.kind = APP_EV_TOUCH, .touch = {.pressed = pressed, .x = x, .y = 160}};
}

/* The session ends while the owner taps where the strip's End was: the strip card's clear and the off card come
 * in one batch with the tap. Drawn before it, the strip had +15, Mute and End (x 427-639 was End); the off card
 * has 30 min, 1 h, 90 min and 2 h (x 480-639 is 2 h). The core reads the hit against the off card's buttons, so
 * the hit must be in that frame: the tap at x 500 is on 2 h, and sends start:2h. Hit-tested in the frame before,
 * it would be End's index, 2, which is 90 min in the core's model. */
static void test_app_touch_meets_its_frame(void)
{
    static char setup[1024], strip[2048];
    static const char clear[] = "{\"t\":\"clear\",\"id\":\"session:strip\"}";
    /* card-off-labelled.ndjson as packs/session sends it: an interrupt, so it has the screen (R7.9). */
    static const char off[] =
        "{\"t\":\"card\",\"card\":{\"id\":\"session:off\",\"type\":\"notice\",\"class\":\"interrupt\","
        "\"lines\":[\"travel-bar is off\"],\"tone\":\"\",\"stale\":false,\"template\":false,\"expires\":1793473910,"
        "\"actions\":[{\"id\":\"start:30m\",\"verb\":\"act\",\"label\":\"30 min\"},{\"id\":\"start:1h\",\"verb\":\"act\","
        "\"label\":\"1 h\"},{\"id\":\"start:90m\",\"verb\":\"act\",\"label\":\"90 min\"},{\"id\":\"start:2h\",\"verb\":"
        "\"act\",\"label\":\"2 h\"}]}}";
    size_t setup_len, strip_len, off_len = strlen(off);
    const char *data = rig_read_fixture("protocol/to-device/valid/setup-display.ndjson", &setup_len);
    memcpy(setup, data, setup_len + 1);
    data = rig_read_fixture("protocol/to-device/valid/card-strip-cells.ndjson", &strip_len);
    memcpy(strip, data, strip_len + 1);

    app_init(&s);
    memset(&s_ui, 0, sizeof(s_ui));
    s_sent[0] = '\0';
    app_boot_t b = {0};
    s_events[0] = (app_event_t){.kind = APP_EV_BOOT, .boot = &b};
    batch(1, 0);
    s_events[0] = line_event(setup, setup_len);
    batch(1, 1000);
    s_events[0] = (app_event_t){.kind = APP_EV_DEADLINE};
    batch(1, 4000);
    s_events[0] = line_event(strip, strip_len);
    batch(1, 4100);
    TEST_ASSERT_EQUAL_UINT8_MESSAGE(3, s_ui.n_buttons, "the strip drawn: +15, Mute and End");

    s_events[0] = line_event(clear, strlen(clear));
    s_events[1] = line_event(off, off_len);
    s_events[2] = touch_event(true, 500);
    s_events[3] = touch_event(false, 500);
    batch(4, 5000);
    TEST_ASSERT_EQUAL_UINT8(4, s_ui.n_buttons);
    TEST_ASSERT_EQUAL_STRING("{\"t\":\"verb\",\"verb\":\"act\",\"card\":\"session:off\",\"action\":\"start:2h\"}", s_sent);
}

/* The calls evq_batch makes, in order: "h<i>" a handle, "x<i>" a hit test, "d" a draw. */
static char s_calls[128];

static void log_call(const char *what)
{
    size_t n = strlen(s_calls);
    snprintf(s_calls + n, sizeof(s_calls) - n, "%s%s", n > 0 ? " " : "", what);
}

static void log_hit(void *ctx, size_t i)
{
    char what[8];
    snprintf(what, sizeof(what), "x%zu", i);
    log_call(what);
}

static void log_handle(void *ctx, size_t i)
{
    char what[8];
    snprintf(what, sizeof(what), "h%zu", i);
    log_call(what);
}

static void log_draw(void *ctx)
{
    log_call("d");
}

/* evq_batch's order (evq.h): every button edge first, in order, then the rest in order (lane fw's review, item 2), and
 * a draw before each touch's hit test, the hit test before the touch is handled (decision 14). (Lane fwfix's review: a
 * coverage test for the order the pump's loop had before it moved into evq.c.) */
static void test_app_batch_order(void)
{
    static const evq_kind_t kinds[] = {EVQ_OTHER, EVQ_BUTTON, EVQ_TOUCH, EVQ_BUTTON, EVQ_OTHER, EVQ_TOUCH};
    static const evq_ops_t ops = {.hit = log_hit, .handle = log_handle, .draw = log_draw};
    s_calls[0] = '\0';
    evq_batch(kinds, sizeof(kinds) / sizeof(kinds[0]), &ops);
    TEST_ASSERT_EQUAL_STRING("h1 h3 h0 d x2 h2 h4 d x5 h5", s_calls);
}

TEST_AREA(app_frame)
{
    RUN_TEST(test_app_touch_meets_its_frame);
    RUN_TEST(test_app_batch_order);
}
