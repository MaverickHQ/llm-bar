# The demo's sources: its app_main, and the firmware's own UI (device/main/ui, with its plain-C layout and dot
# painter in ui/core), app core (device/main/app) and offline fetcher (device/main/fetch), built here as the
# firmware builds them.
set(fw "${CMAKE_CURRENT_LIST_DIR}/../../main")
set(glob_opts)
if(NOT CMAKE_BUILD_EARLY_EXPANSION)
    set(glob_opts CONFIGURE_DEPENDS)
endif()
file(GLOB fw_srcs ${glob_opts} "${fw}/ui/*.c" "${fw}/ui/core/*.c" "${fw}/app/*.c" "${fw}/fetch/*.c")
list(FILTER fw_srcs EXCLUDE REGEX "_test\\.c$")
# json: the app core's codec. esp_http_client and mbedtls: the fetcher and its certificate bundle.
# esp_event: the default loop esp_http_client posts to.
idf_component_register(SRCS "demo_main.c" ${fw_srcs}
                       INCLUDE_DIRS "${fw}/ui" "${fw}/ui/core" "${fw}/app" "${fw}/fetch"
                       PRIV_REQUIRES json esp_http_client mbedtls esp_event)

if(NOT CMAKE_BUILD_EARLY_EXPANSION AND IDF_TARGET STREQUAL "linux")
    # Phase 2's scenes (testdata/screens), which the demo plays on the emulator (ui_demo.c): read where they are.
    get_filename_component(scenes "${CMAKE_CURRENT_LIST_DIR}/../../../testdata/screens" ABSOLUTE)
    target_compile_definitions(${COMPONENT_LIB} PRIVATE LLMBAR_SCENES_DIR="${scenes}")
endif()
