/* The test rig (test_rig.h). It registers no tests.
 * rig_read_fixture is herdr-pager's (firmware/test_host/test_rig.c at 988a8e9), over testdata/. */
#include "test_rig.h"

#include <stdio.h>

#include "unity.h"

const char *rig_read_fixture(const char *rel, size_t *len)
{
    static char buf[RIG_FIXTURE_MAX + 1];
    char path[512];
    snprintf(path, sizeof(path), "%s/%s", LLMBAR_TESTDATA, rel);
    FILE *f = fopen(path, "rb");
    TEST_ASSERT_NOT_NULL_MESSAGE(f, path);
    size_t n = fread(buf, 1, sizeof(buf) - 1, f);
    TEST_ASSERT_MESSAGE(feof(f), "the fixture is longer than RIG_FIXTURE_MAX");
    fclose(f);
    if (n > 0 && buf[n - 1] == '\n') {
        n--;
    }
    buf[n] = '\0';
    *len = n;
    return buf;
}
