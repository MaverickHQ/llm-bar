/* The pump's queue policy (F22): button edges have slots of their own, and the link's latest state
 * waits beside a queue that can't take it. Through evq.h only. */
#include "evq.h"
#include "test_registry.h"
#include "unity.h"

/* A queue of 32 (pump.c's QUEUE_LEN): the last 8 slots are a button edge's alone, as herdr-pager's
 * (four presses, made while the app task is stalled). */
static void test_evq_buttons_have_their_own_slots(void)
{
    TEST_ASSERT_TRUE(evq_admit(23, 32, false));
    TEST_ASSERT_FALSE_MESSAGE(evq_admit(24, 32, false), "a line or a link state can't take a button's slot");
    TEST_ASSERT_TRUE(evq_admit(24, 32, true));
    TEST_ASSERT_TRUE(evq_admit(31, 32, true));
    TEST_ASSERT_FALSE_MESSAGE(evq_admit(32, 32, true), "a full queue is full");
}

/* A link state goes into the queue while nothing is latched and the queue admits it. One the queue
 * can't take is latched, and so is every state after it until the core takes the latch: the newest
 * wins, and the core never sees an older state after a newer one. */
static void test_evq_link_state_latched(void)
{
    evq_latch_t l = {0};
    int state = -1;
    TEST_ASSERT_TRUE(evq_link_route(&l, true, 1));
    TEST_ASSERT_FALSE(evq_latch_take(&l, &state));

    TEST_ASSERT_FALSE_MESSAGE(evq_link_route(&l, false, 2), "a full queue: latched");
    TEST_ASSERT_FALSE_MESSAGE(evq_link_route(&l, true, 0), "room again, but one is latched: latched too");
    TEST_ASSERT_TRUE(evq_latch_take(&l, &state));
    TEST_ASSERT_EQUAL_INT_MESSAGE(0, state, "the newest state");
    TEST_ASSERT_FALSE_MESSAGE(evq_latch_take(&l, &state), "taken once");
    TEST_ASSERT_TRUE(evq_link_route(&l, true, 1));
}

TEST_AREA(evq)
{
    RUN_TEST(test_evq_buttons_have_their_own_slots);
    RUN_TEST(test_evq_link_state_latched);
}
