/* The app core's robustness (17.0d, S1-9): nesting depth, the offline URL, offline rows that age,
 * and the status line's offline. Through app_handle only. */
#include <stdio.h>
#include <string.h>

#include "app.h"
#include "test_registry.h"
#include "test_rig.h"
#include "unity.h"

static app_state_t s;
static app_out_t out;

static void handle(const app_event_t *ev, app_ms_t now)
{
    app_handle(&s, ev, now, &out);
}

static void line(const char *data, app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = data, .len = strlen(data)}};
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

static void boot(void)
{
    app_init(&s);
    app_boot_t b = {0};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev, 0);
}

/* F23: a line nested deeper than the protocol's deepest is refused before cJSON reads it, whatever else
 * it holds. Phase 1's deepest was 4 (a card's action: root, card, actions, action); phase 2's look makes it 9
 * (a track's segment: root, card, rows, row, cells, cell, track, segs, segment). A time line is taken at
 * depth 9, and refused at 10; so is a 4,000-byte run of brackets. */
static void test_app_refuses_deep_lines(void)
{
    boot();
    line("{\"t\":\"time\",\"unix\":1793470000,\"x\":[{\"y\":[{\"z\":[{\"w\":[{\"v\":1}]}]}]}]}", 100);
    TEST_ASSERT_TRUE_MESSAGE(out_has(APP_ACT_RTC), "depth 9 is the protocol's own");
    line("{\"t\":\"time\",\"unix\":1793470001,\"x\":[{\"y\":[{\"z\":[{\"w\":[{\"v\":[1]}]}]}]}]}", 200);
    TEST_ASSERT_FALSE_MESSAGE(out_has(APP_ACT_RTC), "depth 10 is refused");

    static char deep[4001];
    memset(deep, '[', sizeof(deep) - 1);
    deep[sizeof(deep) - 1] = '\0';
    line(deep, 300);
    TEST_ASSERT_EQUAL_size_t(0, out.n);
}

/* A setup whose offline fetch is url. */
static void setup_with_offline(const char *url, app_ms_t now)
{
    char buf[512];
    snprintf(buf, sizeof(buf),
             "{\"t\":\"setup\",\"screens\":[\"board\"],\"buttons\":{\"PWR.short\":\"next\"},"
             "\"offline\":{\"url\":\"%s\",\"format\":\"tfl-countdown\",\"every_s\":60},\"credits\":[]}",
             url);
    line(buf, now);
}

/* F23: an offline fetch over plain http goes only to the device itself, where a test serves it;
 * anywhere else it's https, so the feed the device parses can't be changed on its way. */
static void test_app_offline_http_only_loopback(void)
{
    const struct {
        const char *url;
        bool taken;
    } cases[] = {
        {"https://countdown.api.tfl.gov.uk/interfaces/ura/instant_V1", true},
        {"http://127.0.0.1:8080/feed", true},
        {"http://localhost:8080/feed", true},
        {"http://countdown.api.tfl.gov.uk/interfaces/ura/instant_V1", false},
        {"http://127.0.0.1.example.com/feed", false},
        {"http://192.168.1.20:8080/feed", false},
    };
    for (size_t i = 0; i < sizeof(cases) / sizeof(cases[0]); i++) {
        boot();
        setup_with_offline(cases[i].url, 100);
        TEST_ASSERT_EQUAL_MESSAGE(cases[i].taken, out_has(APP_ACT_STORE), cases[i].url);
    }
}

static void link_state(app_link_t state, app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_LINK, .link = state};
    handle(&ev, now);
}

static void fetched(bool ok, const char *row, app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_FETCH, .fetch = {.ok = ok, .n = ok ? 1 : 0}};
    ev.fetch.rows[0] = row;
    handle(&ev, now);
}

static void deadline(app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_DEADLINE};
    handle(&ev, now);
}

/* The offline rows the board shows. */
static int offline_rows(void)
{
    const app_render_t *r = app_render(&s);
    int n = 0;
    for (uint8_t i = 0; i < r->n_rows; i++) {
        n += r->rows[i].offline;
    }
    return n;
}

/* F24: offline rows say "due N" from the fetch that gave them, so they go once 2 × every_s (here
 * 2 × 60 s) has passed with no good fetch: a failed fetch leaves them, but not for ever. Worked by
 * hand: the link drops at 1,000; the fetch at 61,000 gives a row; fetches at 121,000 and 181,000
 * fail; at 181,000, 120 s after the good one, the row goes. */
static void test_app_offline_rows_age(void)
{
    boot();
    setup_with_offline("http://127.0.0.1:8080/feed", 100);
    link_state(APP_LINK_CONNECTED, 200);
    link_state(APP_LINK_DOWN, 1000);
    fetched(true, "453 Marylebone  due 3", 61000);
    TEST_ASSERT_EQUAL_INT(1, offline_rows());
    fetched(false, NULL, 121000);
    TEST_ASSERT_EQUAL_INT_MESSAGE(1, offline_rows(), "one failed fetch leaves the row");
    TEST_ASSERT_TRUE_MESSAGE(out.deadline <= 181000, "the core wakes when the row goes");
    deadline(180999);
    TEST_ASSERT_EQUAL_INT(1, offline_rows());
    deadline(181000);
    TEST_ASSERT_EQUAL_INT_MESSAGE(0, offline_rows(), "120 s after the last good fetch, the row goes");
}

/* F24's rows age by the setup's every_s; with no offline setup (every_s 0, as lane ui's demo feeds
 * a fetch), they don't age at all, rather than at once. */
static void test_app_offline_rows_without_setup_stand(void)
{
    boot();
    fetched(true, "453 Marylebone  due 3", 1000);
    TEST_ASSERT_EQUAL_INT(1, offline_rows());
    deadline(600000);
    TEST_ASSERT_EQUAL_INT(1, offline_rows());
}

/* The platform's numbers: a network, so its own offline is false. */
static void net_up(uint32_t *heap, int8_t *rssi, bool *offline)
{
    *heap = 40000;
    *rssi = -60;
    *offline = false;
}

/* The status line out sends, or NULL. */
static const char *status_sent(void)
{
    for (size_t i = 0; i < out.n; i++) {
        if (out.a[i].kind == APP_ACT_SEND && strstr(out.a[i].text, "\"status\"") != NULL) {
            return out.a[i].text;
        }
    }
    return NULL;
}

/* F29: a status line goes only while the link is up, so its offline, the network's, was always
 * false. It says whether the device fell back to the offline fetch since its last status line:
 * the link drops at 1,000, a fetch at 61,000 gives a row, the link is back at 70,000; the status
 * at 130,000 says offline true, and the one at 190,000 false. */
static void test_app_status_says_offline(void)
{
    app_init(&s);
    app_boot_t b = {.status = net_up};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    handle(&ev, 0);
    setup_with_offline("http://127.0.0.1:8080/feed", 100);
    link_state(APP_LINK_CONNECTED, 200);
    link_state(APP_LINK_DOWN, 1000);
    fetched(true, "453 Marylebone  due 3", 61000);
    link_state(APP_LINK_CONNECTED, 70000);
    deadline(130000);
    TEST_ASSERT_NOT_NULL(status_sent());
    TEST_ASSERT_NOT_NULL_MESSAGE(strstr(status_sent(), "\"offline\":true"), status_sent());
    deadline(190000);
    TEST_ASSERT_NOT_NULL(status_sent());
    TEST_ASSERT_NOT_NULL_MESSAGE(strstr(status_sent(), "\"offline\":false"), status_sent());
}

TEST_AREA(app_limits)
{
    RUN_TEST(test_app_refuses_deep_lines);
    RUN_TEST(test_app_offline_http_only_loopback);
    RUN_TEST(test_app_offline_rows_age);
    RUN_TEST(test_app_offline_rows_without_setup_stand);
    RUN_TEST(test_app_status_says_offline);
}
