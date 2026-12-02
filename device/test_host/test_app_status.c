/* The app core's status line (S1-9, design §Protocol, N4): while the link is up, a `status` line
 * every 60 s, with the heap, the RSSI and whether it's offline as the platform reports them. The
 * core decides when; the platform supplies the numbers. Through app_handle only. */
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

/* The status line out sends, or NULL; fails if there's more than one. */
static const char *status_sent(void)
{
    const char *line = NULL;
    for (size_t i = 0; i < out.n; i++) {
        if (out.a[i].kind == APP_ACT_SEND && strstr(out.a[i].text, "\"t\":\"status\"") != NULL) {
            TEST_ASSERT_NULL_MESSAGE(line, "one status line");
            line = out.a[i].text;
        }
    }
    return line;
}

/* The platform's numbers, as the design's example has them, counting the calls. */
static int s_asked;

static void status_example(uint32_t *heap, int8_t *rssi, bool *offline)
{
    s_asked++;
    *heap = 41234;
    *rssi = -61;
    *offline = false;
}

static void status_other(uint32_t *heap, int8_t *rssi, bool *offline)
{
    s_asked++;
    *heap = 0;
    *rssi = -127;
    *offline = true;
}

static void measure_38(app_caps_t *caps)
{
    caps->lines = 3;
    caps->chars[0] = caps->chars[1] = caps->chars[2] = 38;
}

static void boot(app_status_fn status)
{
    app_boot_t b = {.fw = "0.1.0", .measure = measure_38, .status = status};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    app_init(&s);
    handle(&ev, 0);
}

static void test_app_status_every_60s(void)
{
    size_t len;
    char want[128];
    const char *fixture = rig_read_fixture("protocol/to-host/valid/status.ndjson", &len);
    TEST_ASSERT_TRUE(len < sizeof(want));
    memcpy(want, fixture, len + 1);

    /* Link down: no status, and no deadline for one. */
    boot(status_example);
    s_asked = 0;
    TEST_ASSERT_EQUAL_UINT64(APP_NEVER, out.deadline);

    /* Up at 1 s: the first status 60 s on, the design's example, then every 60 s. */
    link(APP_LINK_CONNECTED, 1000);
    TEST_ASSERT_NULL(status_sent());
    TEST_ASSERT_EQUAL_UINT64(61000, out.deadline);
    deadline(60999);
    TEST_ASSERT_NULL(status_sent());
    deadline(61000);
    TEST_ASSERT_EQUAL_STRING(want, status_sent());
    TEST_ASSERT_EQUAL(1, s_asked);
    TEST_ASSERT_EQUAL_UINT64(121000, out.deadline);
    deadline(121000);
    TEST_ASSERT_EQUAL_STRING(want, status_sent());

    /* Down: none while it's down, however long. */
    link(APP_LINK_DOWN, 150000);
    TEST_ASSERT_EQUAL_UINT64(APP_NEVER, out.deadline);
    deadline(181000);
    TEST_ASSERT_NULL(status_sent());

    /* Up again: 60 s from then. */
    link(APP_LINK_CONNECTED, 200000);
    deadline(259999);
    TEST_ASSERT_NULL(status_sent());
    deadline(260000);
    TEST_ASSERT_EQUAL_STRING(want, status_sent());

    /* The numbers are the platform's, at the edges of their ranges (the protocol's README). */
    boot(status_other);
    link(APP_LINK_CONNECTED, 0);
    deadline(60000);
    TEST_ASSERT_EQUAL_STRING("{\"t\":\"status\",\"heap\":0,\"rssi\":-127,\"offline\":true}", status_sent());

    /* With no function to ask, the core sends none. */
    boot(NULL);
    link(APP_LINK_CONNECTED, 0);
    deadline(60000);
    TEST_ASSERT_NULL(status_sent());
}

TEST_AREA(app_status)
{
    RUN_TEST(test_app_status_every_60s);
}
