/* The test rig: what every host test shares, whichever code it tests.
 *
 * herdr-pager's rig (firmware/test_host/test_rig.h at 988a8e9) is two things: a fixture reader,
 * and a fake-clock driver for herdr-pager's own app core. The second can't be copied, because
 * llm-bar's app core (app_handle, design D7) is lane fw's to write test-first. So this rig keeps
 * the fixture reader, now over the whole of testdata/ (the protocol lines for lane fw, the
 * Countdown feed for lane ui), and lane fw drives app_handle from its own test_app_*.c files.
 * device/main/ORIGIN.md records the change.
 */
#pragma once

#include <stddef.h>

/** The longest fixture the rig reads, \n included: a protocol line of 4,097 bytes fits. */
#define RIG_FIXTURE_MAX 8192

/**
 * Reads testdata/<rel> (such as "protocol/to-device/valid/card-board.ndjson") into a static
 * buffer, NUL-terminated, without one trailing \n, and sets *len. The test fails if it can't.
 * The buffer is reused by the next call.
 */
const char *rig_read_fixture(const char *rel, size_t *len);
