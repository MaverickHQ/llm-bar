/* What goes into the pump's event queue (platform/pump.c), and what waits beside it. The queue is
 * FreeRTOS's; this is its policy, kept free of FreeRTOS and the kit so the host suite builds it
 * (device/test_host/test_evq.c).
 *
 * Adapted from herdr-pager's firmware/main/platform/evq.{c,h} at 988a8e9 (device/main/ORIGIN.md):
 * the button slots are its; the latched link state is llm-bar's (F22). */
#pragma once

#include <stdbool.h>
#include <stddef.h>

/* Whether an event may go into a queue of cap slots, waiting of them in use: the last slots are a
 * button edge's alone, so a queue filled by everything else never drops one (F22). */
bool evq_admit(size_t waiting, size_t cap, bool button);

/* The link's latest state, kept beside the queue when the queue can't take it, so the core never
 * misses the link's last word (F22). */
typedef struct {
    bool pending;
    int state;
} evq_latch_t;

/* Where a link state goes: into the queue (true) when nothing is latched and the queue admits it;
 * otherwise it's latched (false), the newest replacing any before it, so the states the core sees
 * stay in order. */
bool evq_link_route(evq_latch_t *l, bool admitted, int state);

/* Takes the latched state, if there is one, into *state. */
bool evq_latch_take(evq_latch_t *l, int *state);

/* A batch's event, as far as its order needs to know it. */
typedef enum {
    EVQ_OTHER,  /* a line, a link state, a fetch's result, the pump's own Wi-Fi state */
    EVQ_BUTTON, /* a button edge */
    EVQ_TOUCH,  /* a touch sample: hit-tested, against the screen drawn, before the core takes it */
} evq_kind_t;

/* What the pump does with a batch's events (pump.c). */
typedef struct {
    void (*hit)(void *ctx, size_t i);    /* hit-tests touch i against the screen last drawn */
    void (*handle)(void *ctx, size_t i); /* runs event i through the core */
    void (*draw)(void *ctx);             /* draws the screen, if the batch has asked for it so far */
    void *ctx;
} evq_ops_t;

/* Runs a batch of n events, of kinds[i]: every button edge first, in order, then the rest in order, so a
 * press's release is never judged after a hold the queue held up (lane fw's review, item 2). Before a touch is
 * hit-tested, the screen the batch has asked for so far is drawn, so its hit is in the frame of the render model
 * the core reads it against, not the one before (ADR 0021's decision 14, C13). */
void evq_batch(const evq_kind_t *kinds, size_t n, const evq_ops_t *ops);
