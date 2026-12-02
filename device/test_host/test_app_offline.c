/* The app core's offline fetch (S1-9): the 60 s link-down timer, fetch requests, offline rows, and
 * the reconnect. Through app_handle only. */
#include <string.h>

#include "app.h"
#include "test_registry.h"
#include "test_rig.h"
#include "unity.h"

static app_state_t s;
static app_out_t out;

/* A setup with an offline fetch every 45 s, by hand: a local URL, and a period that isn't 60 s. */
static const char SETUP_OFFLINE[] = "{\"t\":\"setup\",\"screens\":[\"board\"],\"buttons\":{},"
                                    "\"offline\":{\"url\":\"http://127.0.0.1:8080/feed\",\"format\":\"lines\","
                                    "\"every_s\":45},\"credits\":[]}";

static void handle(const app_event_t *ev, app_ms_t now)
{
    app_handle(&s, ev, now, &out);
}

static void line(const char *text, app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = text, .len = strlen(text)}};
    handle(&ev, now);
}

/* Feeds testdata/<rel>, one protocol line, at now. */
static void fixture_line(const char *rel, app_ms_t now)
{
    size_t len;
    const char *data = rig_read_fixture(rel, &len);
    app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = data, .len = len}};
    handle(&ev, now);
}

/* Feeds testdata/<rel>, a card of class interrupt, as a row: the same line with class show, at now. An
 * interrupt has the whole screen (phase 2's R7.9, test_app_interrupt.c); this test needs the card as one
 * row among others, as phase 1's core showed every card. */
static void fixture_row(const char *rel, app_ms_t now)
{
    static char buf[RIG_FIXTURE_MAX];
    static const char from[] = "\"class\":\"interrupt\"", to[] = "\"class\":\"show\"";
    size_t len;
    const char *data = rig_read_fixture(rel, &len);
    const char *at = strstr(data, from);
    TEST_ASSERT_NOT_NULL_MESSAGE(at, "the fixture is an interrupt");
    size_t head = (size_t)(at - data), tail = len - head - (sizeof(from) - 1);
    memcpy(buf, data, head);
    memcpy(buf + head, to, sizeof(to) - 1);
    memcpy(buf + head + sizeof(to) - 1, at + sizeof(from) - 1, tail);
    app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = buf, .len = head + sizeof(to) - 1 + tail}};
    handle(&ev, now);
}

static void boot(const char *setup, app_ms_t now)
{
    app_boot_t b = {.setup = setup, .setup_len = setup ? strlen(setup) : 0};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev, now);
}

static void link(app_link_t state, app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_LINK, .link = state};
    handle(&ev, now);
}

static void deadline(app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_DEADLINE};
    handle(&ev, now);
}

/* The fetch out requests, or NULL. */
static const app_action_t *fetch(void)
{
    const app_action_t *f = NULL;
    for (size_t i = 0; i < out.n; i++) {
        if (out.a[i].kind == APP_ACT_FETCH) {
            TEST_ASSERT_NULL_MESSAGE(f, "one fetch");
            f = &out.a[i];
        }
    }
    return f;
}

/* No fetch before at, and the one at it; the core asked for that deadline. */
static void fetches_at(app_ms_t at)
{
    TEST_ASSERT_EQUAL_UINT64(at, out.deadline);
    deadline(at - 1);
    TEST_ASSERT_NULL(fetch());
    deadline(at);
    const app_action_t *f = fetch();
    TEST_ASSERT_NOT_NULL_MESSAGE(f, "a fetch");
    TEST_ASSERT_EQUAL_STRING("http://127.0.0.1:8080/feed", f->text);
    TEST_ASSERT_EQUAL_STRING("lines", f->format);
}

static void test_app_link_down_60s_requests_fetch(void)
{
    app_init(&s);
    boot(NULL, 0);
    link(APP_LINK_CONNECTING, 100);
    link(APP_LINK_CONNECTED, 500);
    line(SETUP_OFFLINE, 1000);
    TEST_ASSERT_EQUAL_UINT64(APP_NEVER, out.deadline); /* the link is up: no fetch */

    /* Down at 10 s: the first fetch 60 s later, then every 45 s. Dialling again isn't up. */
    link(APP_LINK_DOWN, 10000);
    fetches_at(70000);
    link(APP_LINK_CONNECTING, 100000);
    link(APP_LINK_DOWN, 101000);
    fetches_at(115000);
    fetches_at(160000);

    /* Up again before 60 s are out: no fetch. */
    link(APP_LINK_CONNECTED, 170000);
    link(APP_LINK_DOWN, 200000);
    link(APP_LINK_CONNECTED, 259999);
    TEST_ASSERT_EQUAL_UINT64(APP_NEVER, out.deadline);
    deadline(260000);
    TEST_ASSERT_NULL(fetch());

    /* A reboot with the host away: the stored setup's fetch, 60 s after boot. */
    app_init(&s);
    boot(SETUP_OFFLINE, 0);
    fetches_at(60000);

    /* No offline spec, no fetch. */
    app_init(&s);
    boot(NULL, 0);
    link(APP_LINK_CONNECTED, 500);
    fixture_line("protocol/to-device/valid/setup-no-offline.ndjson", 1000);
    link(APP_LINK_DOWN, 10000);
    TEST_ASSERT_EQUAL_UINT64(APP_NEVER, out.deadline);
    deadline(70000);
    TEST_ASSERT_NULL(fetch());
}

/* A fetch's result at now: ok, with n rows. */
static void fetched(bool ok, uint8_t n, const char *const *rows, app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_FETCH, .fetch = {.ok = ok, .n = n}};
    for (uint8_t i = 0; i < n; i++) {
        ev.fetch.rows[i] = rows[i];
    }
    handle(&ev, now);
}

static bool out_has(app_action_kind_t kind)
{
    for (size_t i = 0; i < out.n; i++) {
        if (out.a[i].kind == kind) {
            return true;
        }
    }
    return false;
}

/* SETUP_OFFLINE with the link up, a board card, then the link down at 10 s and the first fetch at 70 s. */
static void down_and_fetching(void)
{
    app_init(&s);
    boot(NULL, 0);
    link(APP_LINK_CONNECTED, 500);
    line(SETUP_OFFLINE, 1000);
    fixture_row("protocol/to-device/valid/card-board.ndjson", 2000);
    link(APP_LINK_DOWN, 10000);
    fetches_at(70000);
}

static void test_app_fetch_rows_marked_offline(void)
{
    static const char *const two[] = {"row one  3 min", "row two  7 min"};
    static const char *const one[] = {"row three  1 min"};
    const app_render_t *r = app_render(&s);
    down_and_fetching();

    /* The rows show on the board after its cards, marked offline. */
    fetched(true, 2, two, 70500);
    TEST_ASSERT_TRUE(out_has(APP_ACT_RENDER));
    TEST_ASSERT_EQUAL(APP_SCREEN_BOARD, r->screen);
    TEST_ASSERT_EQUAL_UINT8(3, r->n_rows);
    TEST_ASSERT_EQUAL_STRING("arr:LTZ2137", r->rows[0].id);
    TEST_ASSERT_FALSE(r->rows[0].offline);
    TEST_ASSERT_TRUE(r->rows[1].offline);
    TEST_ASSERT_EQUAL_UINT8(1, r->rows[1].n_lines);
    TEST_ASSERT_EQUAL_STRING("row one  3 min", r->rows[1].lines[0]);
    TEST_ASSERT_TRUE(r->rows[2].offline);
    TEST_ASSERT_EQUAL_STRING("row two  7 min", r->rows[2].lines[0]);

    /* The next fetch's rows replace them; a failed one leaves them. */
    fetches_at(115000);
    fetched(true, 1, one, 115500);
    TEST_ASSERT_EQUAL_UINT8(2, r->n_rows);
    TEST_ASSERT_EQUAL_STRING("row three  1 min", r->rows[1].lines[0]);
    fetches_at(160000);
    fetched(false, 0, NULL, 160500);
    TEST_ASSERT_EQUAL_UINT8(2, r->n_rows);
    TEST_ASSERT_TRUE(r->rows[1].offline);
}

static void test_app_reconnect_drops_offline_rows(void)
{
    static const char *const two[] = {"row one  3 min", "row two  7 min"};
    const app_render_t *r = app_render(&s);
    down_and_fetching();
    fetched(true, 2, two, 70500);
    TEST_ASSERT_EQUAL_UINT8(3, r->n_rows);

    /* The link is back: the rows go, and so do the fetches. */
    link(APP_LINK_CONNECTED, 80000);
    TEST_ASSERT_TRUE(out_has(APP_ACT_RENDER));
    TEST_ASSERT_EQUAL_UINT8(1, r->n_rows);
    TEST_ASSERT_FALSE(r->rows[0].offline);
    TEST_ASSERT_EQUAL_UINT64(APP_NEVER, out.deadline);

    /* A fetch that answers after the link is back is too late. */
    fetched(true, 2, two, 81000);
    TEST_ASSERT_EQUAL_UINT8(1, r->n_rows);

    /* Down again: the old rows don't come back; the next fetch's do, 60 s on. */
    link(APP_LINK_DOWN, 90000);
    TEST_ASSERT_EQUAL_UINT8(1, r->n_rows);
    fetches_at(150000);
    fetched(true, 2, two, 150500);
    TEST_ASSERT_EQUAL_UINT8(3, r->n_rows);
}

TEST_AREA(app_offline)
{
    RUN_TEST(test_app_link_down_60s_requests_fetch);
    RUN_TEST(test_app_fetch_rows_marked_offline);
    RUN_TEST(test_app_reconnect_drops_offline_rows);
}
