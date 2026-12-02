#include "evq.h"

/* Slots only a button edge may take, so a queue filled by everything else never drops one (F22; as
 * herdr-pager's open-items O-06): a lost release would let the hold's deadline send a hold's verb.
 * Eight is four presses, made while the app task is stalled. */
#define BUTTON_SLOTS 8

bool evq_admit(size_t waiting, size_t cap, bool button)
{
    size_t room = button || cap <= BUTTON_SLOTS ? cap : cap - BUTTON_SLOTS;
    return waiting < room;
}

bool evq_link_route(evq_latch_t *l, bool admitted, int state)
{
    if (!l->pending && admitted) {
        return true;
    }
    l->pending = true;
    l->state = state;
    return false;
}

bool evq_latch_take(evq_latch_t *l, int *state)
{
    if (!l->pending) {
        return false;
    }
    l->pending = false;
    *state = l->state;
    return true;
}

void evq_batch(const evq_kind_t *kinds, size_t n, const evq_ops_t *ops)
{
    for (size_t i = 0; i < n; i++) {
        if (kinds[i] == EVQ_BUTTON) {
            ops->handle(ops->ctx, i);
        }
    }
    for (size_t i = 0; i < n; i++) {
        if (kinds[i] == EVQ_TOUCH) {
            ops->draw(ops->ctx); /* the frame the core reads the hit against (C13) */
            ops->hit(ops->ctx, i);
        }
        if (kinds[i] != EVQ_BUTTON) {
            ops->handle(ops->ctx, i);
        }
    }
}
