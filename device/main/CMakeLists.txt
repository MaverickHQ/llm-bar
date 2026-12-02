# The firmware takes its sources by directory, so no lane edits a build list (design §Lanes):
#   app/        the app core, pure C, host-tested in device/test_host (design D7; lane fw)
#   platform/   the kit glue: app_main, buttons, tones, NVS, RTC, Wi-Fi (lane fw)
#   ui/         LVGL screens from the render model (lane ui)
#   fetch/      the offline fetcher and its parsers (lane ui, design D6)
#   net/        ssh_link: the only file that includes an SSH library's headers (R1.3; copied)
#   prov/       the device's identity, its key pair (copied)
#   testhooks/  timestamps and @T lines, in test builds only (CONFIG_LLMBAR_TEST_HOOKS; lane board)
# A directory that doesn't exist yet is skipped. One that needs more ESP-IDF components lists them
# in its own requires.cmake: list(APPEND llmbar_requires esp_http_client). Host tests (*_test.c)
# build only in device/test_host.
# (Adapted from herdr-pager's firmware/main/CMakeLists.txt at 988a8e9: device/main/ORIGIN.md.)
set(all_dirs app platform ui fetch net prov testhooks)
# CONFIGURE_DEPENDS makes the build notice a new file; it's invalid in ESP-IDF's script-mode pass.
set(glob_opts)
if(NOT CMAKE_BUILD_EARLY_EXPANSION)
    set(glob_opts CONFIGURE_DEPENDS)
endif()
set(dirs)
set(srcs)
# json: the protocol codec (cJSON). mbedtls: ssh_link's zeroize, the certificate bundle.
set(llmbar_requires json esp_system mbedtls)
foreach(dir ${all_dirs})
    if(IS_DIRECTORY "${CMAKE_CURRENT_LIST_DIR}/${dir}")
        list(APPEND dirs ${dir})
        file(GLOB dir_srcs ${glob_opts} "${CMAKE_CURRENT_LIST_DIR}/${dir}/*.c")
        list(APPEND srcs ${dir_srcs})
        include("${CMAKE_CURRENT_LIST_DIR}/${dir}/requires.cmake" OPTIONAL)
    endif()
endforeach()
list(FILTER srcs EXCLUDE REGEX "_test\\.c$")

# The board's linker fragment puts main's static data in PSRAM (linker.lf, ADR 0016); the emulator
# has no PSRAM. As herdr-pager's firmware/main/CMakeLists.txt.
set(ldfragments)
if(NOT IDF_TARGET STREQUAL "linux")
    set(ldfragments linker.lf)
endif()

idf_component_register(SRCS ${srcs}
                       INCLUDE_DIRS ${dirs}
                       PRIV_REQUIRES ${llmbar_requires}
                       LDFRAGMENTS ${ldfragments})

if(NOT CMAKE_BUILD_EARLY_EXPANSION)
    idf_build_get_property(project_ver PROJECT_VER)
    if(CONFIG_LLMBAR_TEST_HOOKS)
        # A test build says so wherever it reports its version, so a board left with test hooks is plain to see.
        set(project_ver "${project_ver}+test")
    endif()
    target_compile_definitions(${COMPONENT_LIB} PRIVATE LLMBAR_FW_VERSION="${project_ver}")

    idf_build_get_property(target IDF_TARGET)
    if(target STREQUAL "linux")
        # The emulator: net/ssh_link links the Mac's libssh 0.12.2 (Homebrew) through pkg-config
        # (design D4, R1.3). On esp32s3 it's david-cermak/libssh, from idf_component.yml.
        find_package(PkgConfig REQUIRED)
        pkg_check_modules(LIBSSH REQUIRED IMPORTED_TARGET libssh)
        target_link_libraries(${COMPONENT_LIB} PRIVATE PkgConfig::LIBSSH)
    endif()
endif()
