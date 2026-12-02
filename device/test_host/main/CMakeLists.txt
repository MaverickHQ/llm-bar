# The runner, the sources under test, and every test file, taken by directory:
#   device/test_host/test_*.c       one per area: test_app_*.c (lane fw), test_fetch_*.c (lane ui),
#                                   test_ui_*.c (phase 2's lane paint), and the rig, test_rig.c
#   device/main/app/*_test.c        tests kept beside an area's code (built only here)
# Each test file registers itself with TEST_AREA (test_registry.h), so no build list changes.
# A source directory that doesn't exist yet is skipped.
# (Adapted from herdr-pager's firmware/test_host/main/CMakeLists.txt at 988a8e9: device/main/ORIGIN.md.)
set(fw "${CMAKE_CURRENT_LIST_DIR}/../../main")
# CONFIGURE_DEPENDS makes the build notice a new file; it's invalid in ESP-IDF's script-mode pass.
set(glob_opts)
if(NOT CMAKE_BUILD_EARLY_EXPANSION)
    set(glob_opts CONFIGURE_DEPENDS)
endif()
set(dirs "." "..")
set(srcs)
# ui/core is phase 2's plain-C layout and dot painter (lane paint), with no LVGL, so it builds beside the
# app core; like the others, it's skipped until it exists. Each directory is globbed even before it
# exists, so a build notices it when it appears; only its include path waits for it.
foreach(dir app fetch ui/core)
    file(GLOB dir_srcs ${glob_opts} "${fw}/${dir}/*.c")
    if(IS_DIRECTORY "${fw}/${dir}")
        list(APPEND dirs "${fw}/${dir}")
        list(APPEND srcs ${dir_srcs})
    endif()
endforeach()
list(FILTER srcs EXCLUDE REGEX "_test\\.c$")
# The pump's queue policy, pure C beside the platform glue (F22): only it, of platform/.
list(APPEND dirs "${fw}/platform")
list(APPEND srcs "${fw}/platform/evq.c")
file(GLOB test_srcs ${glob_opts} "${CMAKE_CURRENT_LIST_DIR}/../test_*.c" "${fw}/app/*_test.c")

# The app core's requirements, as in device/main: json (the codec) and mbedtls.
idf_component_register(SRCS "test_main.c" ${srcs} ${test_srcs}
                       INCLUDE_DIRS ${dirs}
                       PRIV_REQUIRES unity json mbedtls
                       WHOLE_ARCHIVE)

if(NOT CMAKE_BUILD_EARLY_EXPANSION)
    # The fixtures both sides read: testdata/protocol (task 1.4) and testdata/tfl (task 1.3).
    get_filename_component(testdata "${CMAKE_CURRENT_LIST_DIR}/../../../testdata" ABSOLUTE)
    target_compile_definitions(${COMPONENT_LIB} PRIVATE LLMBAR_TESTDATA="${testdata}")
    # ui/core's theme.c calls fmax, fmin and fmod: in libm on Linux (CI's container, 13.3), in
    # libSystem on macOS.
    target_link_libraries(${COMPONENT_LIB} PUBLIC m)
endif()
