#!/bin/sh
# The firmware's host tests (design D7): builds device/test_host for ESP-IDF's linux target,
# then runs every registered test. Exits non-zero if the build or any test fails; a failed build
# prints its log.
#   device/test_host/run.sh
# (herdr-pager's firmware/test_host/run.sh at 988a8e9: device/main/ORIGIN.md.)
here=$(cd "$(dirname "$0")" && pwd) || exit 1
if ! command -v idf.py >/dev/null 2>&1; then
    # ESP-IDF v5.5.6, the kit v0.2.2's, with its own tools folder where a Mac keeps one beside v5.5.5's.
    if [ -z "${IDF_TOOLS_PATH:-}" ] && [ -d "$HOME/.espressif-v5.5.6" ]; then
        export IDF_TOOLS_PATH="$HOME/.espressif-v5.5.6"
    fi
    # ESP-IDF's export.sh is outside the repository, so shellcheck can't follow it (phase 4's decision 38).
    # shellcheck source=/dev/null
    . "${IDF_PATH:-$HOME/esp/v5.5.6/esp-idf}/export.sh" >/dev/null || exit 1
fi
unset IDF_TARGET # sdkconfig.defaults sets linux
build="$here/build"
mkdir -p "$build" || exit 1
if ! idf.py --preview -C "$here" -B "$build" -D SDKCONFIG="$build/sdkconfig" build >"$build/run-build.log" 2>&1; then
    cat "$build/run-build.log"
    echo "run.sh: the host tests didn't build (log: $build/run-build.log)" >&2
    exit 1
fi
exec "$build/llmbar_host_test.elf"
