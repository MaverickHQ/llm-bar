/* The app core's board (S1-9): cards in, the render model's rows out. Through app_handle only. */
#include <stdio.h>
#include <string.h>

#include "app.h"
#include "test_registry.h"
#include "test_rig.h"
#include "unity.h"

static app_state_t s;
static app_out_t out;

/* Feeds testdata/<rel>, one protocol line, at now. */
static void fixture_line(const char *rel, app_ms_t now)
{
    size_t len;
    const char *data = rig_read_fixture(rel, &len);
    app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = data, .len = len}};
    app_handle(&s, &ev, now, &out);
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

static void test_app_card_line_renders_one_row(void)
{
    app_init(&s);
    fixture_line("protocol/to-device/valid/card-board.ndjson", 1000);

    TEST_ASSERT_TRUE_MESSAGE(out_has(APP_ACT_RENDER), "a card asks for a render");
    const app_render_t *r = app_render(&s);
    TEST_ASSERT_EQUAL(APP_SCREEN_BOARD, r->screen);
    TEST_ASSERT_EQUAL_UINT8(1, r->n_rows);
    TEST_ASSERT_EQUAL_STRING("arr:LTZ2137", r->rows[0].id);
    TEST_ASSERT_EQUAL_UINT8(1, r->rows[0].n_lines);
    TEST_ASSERT_EQUAL_STRING("453 Marylebone  leave now  due 5", r->rows[0].lines[0]);
}

static void line(const char *data, app_ms_t now)
{
    app_event_t ev = {.kind = APP_EV_LINE, .line = {.data = data, .len = strlen(data)}};
    app_handle(&s, &ev, now, &out);
}

/* A board card with id and text, and order (0: none), at now. */
static void board_card(const char *id, int order, const char *text, app_ms_t now)
{
    char buf[512];
    char order_field[16] = "";
    if (order != 0) {
        snprintf(order_field, sizeof(order_field), ",\"order\":%d", order);
    }
    snprintf(buf, sizeof(buf),
             "{\"t\":\"card\",\"card\":{\"id\":\"%s\",\"type\":\"board\",\"class\":\"show\",\"lines\":[\"%s\"],"
             "\"tone\":\"\",\"stale\":false,\"template\":false,\"expires\":1793470370,\"actions\":[]%s}}",
             id, text, order_field);
    line(buf, now);
}

static void clear_card(const char *id, app_ms_t now)
{
    char buf[128];
    snprintf(buf, sizeof(buf), "{\"t\":\"clear\",\"id\":\"%s\"}", id);
    line(buf, now);
}

/* The board's rows, as "[0]id [1]id ...", the review's probe's form (C5). */
static const char *rows_shown(void)
{
    static char buf[512];
    const app_render_t *r = app_render(&s);
    size_t n = 0;
    buf[0] = '\0';
    for (uint8_t i = 0; i < r->n_rows; i++) {
        n += (size_t)snprintf(buf + n, sizeof(buf) - n, "%s[%u]%s", i > 0 ? " " : "", i, r->rows[i].id);
    }
    return buf;
}

/* ADR 0021's decision 3 (C5): the board's rows are sorted by their card's order, so a row cleared and sent
 * again comes back in its place, not last. */
static void test_app_rows_keep_their_order(void)
{
    app_init(&s);
    board_card("tfl:row:1", 1, "453 Marylebone  due 2", 1000);
    board_card("tfl:row:2", 2, "88 Camden Town  due 5", 1100);
    board_card("tfl:tube", 9, "Tube: good service", 1200);
    TEST_ASSERT_EQUAL_STRING("[0]tfl:row:1 [1]tfl:row:2 [2]tfl:tube", rows_shown());

    clear_card("tfl:row:1", 2000);
    TEST_ASSERT_EQUAL_STRING("[0]tfl:row:2 [1]tfl:tube", rows_shown());
    board_card("tfl:row:1", 1, "453 Marylebone  due 9", 3000);
    TEST_ASSERT_EQUAL_STRING("[0]tfl:row:1 [1]tfl:row:2 [2]tfl:tube", rows_shown());

    /* Sent again with new text, a card keeps its place. */
    board_card("tfl:row:2", 2, "88 Camden Town  due 4", 3100);
    TEST_ASSERT_EQUAL_STRING("[0]tfl:row:1 [1]tfl:row:2 [2]tfl:tube", rows_shown());
}

/* A card without an order goes after those with one, wherever it came; ties keep arrival order. */
static void test_app_rows_without_order_go_last(void)
{
    app_init(&s);
    board_card("note:a", 0, "first, no order", 1000);
    board_card("tfl:tube", 9, "Tube: good service", 1100);
    board_card("note:b", 0, "second, no order", 1200);
    board_card("tfl:row:2", 2, "88 Camden Town  due 5", 1300);
    board_card("tfl:row:2b", 2, "a tie with row 2, after it", 1400);
    board_card("tfl:row:1", 1, "453 Marylebone  due 2", 1500);
    TEST_ASSERT_EQUAL_STRING("[0]tfl:row:1 [1]tfl:row:2 [2]tfl:row:2b [3]tfl:tube [4]note:a [5]note:b", rows_shown());
}

/* A card held, sent again with another order, goes to that order's place (decision 3: the rows stay sorted by it),
 * and among a tie it keeps when it first came. (Lane fwfix's review: a coverage test, added after the code.) */
static void test_app_row_moves_with_its_order(void)
{
    app_init(&s);
    board_card("tfl:row:1", 1, "453 Marylebone  due 2", 1000);
    board_card("tfl:row:2", 2, "88 Camden Town  due 5", 1100);
    board_card("tfl:tube", 9, "Tube: good service", 1200);
    board_card("tfl:tube", 1, "Tube: good service", 2000);
    TEST_ASSERT_EQUAL_STRING("[0]tfl:row:1 [1]tfl:tube [2]tfl:row:2", rows_shown());
}

/* When the store is full, the card that came first makes room (phase 1's rule, test_app_store.c), wherever its order
 * has put it: here the first to come has no order, so it's last. (Lane fwfix's review: a coverage test. Task 9f.3 made
 * the store APP_CARDS_MAX, not 16.) */
static void test_app_full_store_drops_the_first_to_come(void)
{
    char id[16];
    const int full = APP_CARDS_MAX;
    app_init(&s);
    board_card("note:first", 0, "first, no order", 1000);
    for (int i = 1; i < full; i++) {
        snprintf(id, sizeof(id), "tfl:row:%d", i);
        board_card(id, i, "a row", 1000 + (app_ms_t)i);
    }
    const app_render_t *r = app_render(&s);
    TEST_ASSERT_EQUAL_UINT8(full, r->n_rows);
    TEST_ASSERT_EQUAL_STRING("note:first", r->rows[full - 1].id);

    snprintf(id, sizeof(id), "tfl:row:%d", full);
    board_card(id, full, "one more than the store holds", 2000);
    TEST_ASSERT_EQUAL_UINT8(full, r->n_rows);
    TEST_ASSERT_EQUAL_STRING("tfl:row:1", r->rows[0].id);
    TEST_ASSERT_EQUAL_STRING(id, r->rows[full - 1].id);
}

static bool shows(const char *id);

/* The pre-board review's A5 (12.1): a full store makes room with the card that came first, but never the session
 * strip, and never an interrupt while another card can go. */
static void test_app_full_store_keeps_the_strip_and_interrupts(void)
{
    char id[16], buf[512];
    const int full = APP_CARDS_MAX;
    app_init(&s);
    snprintf(buf, sizeof(buf),
             "{\"t\":\"card\",\"card\":{\"id\":\"session:strip\",\"type\":\"board\",\"class\":\"show\",\"lines\":[\"on\"],"
             "\"tone\":\"\",\"stale\":false,\"template\":false,\"expires\":1793470370,\"actions\":[],\"slot\":\"strip\"}}");
    line(buf, 1000); /* the first to come */
    for (int i = 1; i < full; i++) {
        snprintf(id, sizeof(id), "tfl:row:%d", i);
        board_card(id, i, "a row", 1000 + (app_ms_t)i);
    }
    board_card("tfl:row:99", 99, "one more than the store holds", 2000);
    const app_render_t *r = app_render(&s);
    TEST_ASSERT_EQUAL_STRING_MESSAGE("session:strip", r->strip.card, "the strip stays, though it came first");
    TEST_ASSERT_FALSE_MESSAGE(shows("tfl:row:1"), "the oldest row made room");
    TEST_ASSERT_TRUE(shows("tfl:row:99"));

    /* An interrupt that came first stays too, and holds the screen. */
    app_init(&s);
    snprintf(buf, sizeof(buf),
             "{\"t\":\"card\",\"card\":{\"id\":\"int\",\"type\":\"notice\",\"class\":\"interrupt\",\"lines\":[\"x\"],"
             "\"tone\":\"\",\"stale\":false,\"template\":false,\"expires\":1793470370,\"actions\":[]}}");
    line(buf, 1000);
    for (int i = 1; i < full; i++) {
        snprintf(id, sizeof(id), "tfl:row:%d", i);
        board_card(id, i, "a row", 1000 + (app_ms_t)i);
    }
    board_card("tfl:row:99", 99, "one more than the store holds", 2000);
    r = app_render(&s);
    TEST_ASSERT_TRUE_MESSAGE(r->interrupt, "the interrupt still holds the screen");
    TEST_ASSERT_EQUAL_STRING("int", r->rows[0].id);
}

/* travel-bar's setup, as the scenes have it (testdata/screens/README.md): four screens, board, tube, brief and
 * notice, and PWR's short press for next. */
#define TRAVEL_BAR_SETUP                                                                                               \
    "{\"t\":\"setup\",\"screens\":[\"board\",\"tube\",\"brief\",\"notice\"],\"buttons\":{\"BOOT.hold\":\"ack\","        \
    "\"BOOT.short\":\"act:going\",\"PWR.hold\":\"act:end\",\"PWR.short\":\"next\"},\"offline\":{\"url\":"              \
    "\"https://countdown.api.tfl.gov.uk/interfaces/ura/instant_V1?StopCode2=490000173RC&ReturnList=LineName,"          \
    "DestinationName,EstimatedTime\",\"format\":\"tfl-countdown\",\"every_s\":60},\"credits\":[\"travel-bar, an "      \
    "llm-bar app\",\"Powered by TfL Open Data\"],\"display\":{\"theme\":\"platform\",\"bright\":80,\"dim\":8}}"

/* A card of type with id, its id its one line, class show, with the fields in extra (each after a comma), at now. */
static void typed_card(const char *id, const char *type, const char *extra, app_ms_t now)
{
    char buf[512];
    snprintf(buf, sizeof(buf),
             "{\"t\":\"card\",\"card\":{\"id\":\"%s\",\"type\":\"%s\",\"class\":\"show\",\"lines\":[\"%s\"],"
             "\"tone\":\"\",\"stale\":false,\"template\":false,\"expires\":1793470370,\"actions\":[]%s}}",
             id, type, id, extra);
    line(buf, now);
}

/* A short press of PWR at t: next. */
static void press_pwr(app_ms_t t)
{
    app_event_t down = {.kind = APP_EV_BUTTON, .button = {.btn = APP_BTN_PWR, .down = true, .t = t}};
    app_handle(&s, &down, t, &out);
    app_event_t up = {.kind = APP_EV_BUTTON, .button = {.btn = APP_BTN_PWR, .down = false, .t = t + 100}};
    app_handle(&s, &up, t + 100, &out);
}

/* Whether the screen shown has the card id among its rows. */
static bool shows(const char *id)
{
    const app_render_t *r = app_render(&s);
    for (uint8_t i = 0; i < r->n_rows; i++) {
        if (strcmp(r->rows[i].id, id) == 0) {
            return true;
        }
    }
    return false;
}

/* The app's worst case (task 9f.3, the pre-board review's P2; app.h's APP_CARDS_MAX says how it's counted): the most
 * cards travel-bar's packs give the bar at once, each with its id as its pack makes it. */
static const struct {
    const char *id, *type, *extra;
} WORST[] = {
    /* The board: the session's strip (packs/session), the three bus rows (tfl.leave_by's tfl:row:<n>, R10.3) and the
     * tube row (tfl.tube's tfl:tube), sent first, so they'd be the first to make room. */
    {"session:strip", "board", ",\"slot\":\"strip\""},
    {"tfl:row:1", "board", ",\"order\":1"},
    {"tfl:row:2", "board", ",\"order\":2"},
    {"tfl:row:3", "board", ",\"order\":3"},
    {"tfl:tube", "board", ",\"order\":9"},
    /* Three tube lines on the tube screen (tfl.tube's, keyed as tfl.status's signals): the cap, MaxTubeLines. */
    {"tfl:status:victoria", "board", ",\"screen\":\"tube\""},
    {"tfl:status:central", "board", ",\"screen\":\"tube\""},
    {"tfl:status:bakerloo", "board", ",\"screen\":\"tube\""},
    /* The session's other cards (packs/session, core/session). */
    {"session:off", "notice", ""},
    {"session:warn", "notice", ""},
    {"session:confirm", "notice", ""},
    /* A brief (ops.brief, keyed by its first try) and an answer (ops.ask's, one key). */
    {"ops.brief:2026-11-02T07:15", "brief", ""},
    {"ask", "answer", ""},
    /* Notices: a disruption on each line the bar shows (tfl.affects' tfl:dis:<content key>), three bus routes and three
     * tube lines; and the agents' digests (digest's <source>:digest:<window start>), one for each 2-minute window
     * whose card is still live, at most nine in 17 minutes. */
    {"tfl:dis:0a1b2c3d4e5f6071", "notice", ""},
    {"tfl:dis:1a1b2c3d4e5f6071", "notice", ""},
    {"tfl:dis:2a1b2c3d4e5f6071", "notice", ""},
    {"tfl:dis:3a1b2c3d4e5f6071", "notice", ""},
    {"tfl:dis:4a1b2c3d4e5f6071", "notice", ""},
    {"tfl:dis:5a1b2c3d4e5f6071", "notice", ""},
    {"agents:digest:1793604300", "notice", ""},
    {"agents:digest:1793604420", "notice", ""},
    {"agents:digest:1793604540", "notice", ""},
    {"agents:digest:1793604660", "notice", ""},
    {"agents:digest:1793604780", "notice", ""},
    {"agents:digest:1793604900", "notice", ""},
    {"agents:digest:1793605020", "notice", ""},
    {"agents:digest:1793605140", "notice", ""},
    {"agents:digest:1793605260", "notice", ""},
};
#define N_WORST (sizeof(WORST) / sizeof(WORST[0]))

/* Task 9f.3 (the owner's choice for the pre-board review's P2, 2026-11-16; R4.1, R9.2): the app's worst case is held
 * whole. Its 28 cards, each with its own id, come in the order above, each as class show (an interrupt would hold the
 * screen, R7.9; the store holds a card whatever its class), and none is evicted: the answer shows over the screen;
 * then PWR's next shows the board, with its three bus rows and its tube row, under the session's strip; the tube
 * screen, with three lines; the brief; and the notices, the session's three and the fifteen others. */
static void test_app_holds_the_worst_case(void)
{
    TEST_ASSERT_EQUAL_INT_MESSAGE(28, (int)N_WORST, "the worst case, counted from the packs");
    app_init(&s);
    app_boot_t b = {0};
    app_event_t ev = {.kind = APP_EV_BOOT, .boot = &b};
    app_handle(&s, &ev, 0, &out);
    line(TRAVEL_BAR_SETUP, 1000);
    app_event_t dl = {.kind = APP_EV_DEADLINE};
    app_handle(&s, &dl, 4000, &out); /* the credits' 3 s are over */
    for (size_t i = 0; i < N_WORST; i++) {
        typed_card(WORST[i].id, WORST[i].type, WORST[i].extra, 5000 + (app_ms_t)i);
    }

    /* Each screen in turn, its rows counted, and each of WORST's cards marked where it shows. */
    static const struct {
        app_screen_t screen;
        int rows;
    } want[] = {{APP_SCREEN_ANSWER, 1}, {APP_SCREEN_BOARD, 4}, {APP_SCREEN_NAMED, 3}, {APP_SCREEN_BRIEF, 1},
                {APP_SCREEN_NOTICE, 18}};
    bool seen[N_WORST] = {false};
    char msg[96];
    for (size_t k = 0; k < sizeof(want) / sizeof(want[0]); k++) {
        if (k > 0) {
            press_pwr(6000 + (app_ms_t)k * 1000);
        }
        const app_render_t *r = app_render(&s);
        snprintf(msg, sizeof(msg), "screen %d of 5 is the one it should be", (int)k + 1);
        TEST_ASSERT_EQUAL_MESSAGE(want[k].screen, r->screen, msg);
        snprintf(msg, sizeof(msg), "screen %d of 5: its rows", (int)k + 1);
        TEST_ASSERT_EQUAL_INT_MESSAGE(want[k].rows, r->n_rows, msg);
        for (size_t i = 0; i < N_WORST; i++) {
            seen[i] = seen[i] || shows(WORST[i].id);
        }
        if (want[k].screen == APP_SCREEN_BOARD) {
            TEST_ASSERT_EQUAL_STRING_MESSAGE("session:strip", r->strip.card, "the session's strip, under the board");
            seen[0] = true;
        }
    }
    for (size_t i = 0; i < N_WORST; i++) {
        snprintf(msg, sizeof(msg), "%s is held", WORST[i].id);
        TEST_ASSERT_TRUE_MESSAGE(seen[i], msg);
    }
}

TEST_AREA(app_board)
{
    RUN_TEST(test_app_holds_the_worst_case);
    RUN_TEST(test_app_card_line_renders_one_row);
    RUN_TEST(test_app_rows_keep_their_order);
    RUN_TEST(test_app_rows_without_order_go_last);
    RUN_TEST(test_app_row_moves_with_its_order);
    RUN_TEST(test_app_full_store_drops_the_first_to_come);
    RUN_TEST(test_app_full_store_keeps_the_strip_and_interrupts);
}
