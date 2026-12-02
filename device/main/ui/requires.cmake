# ui/core (phase 2's lane paint): the layout, the dot painter, the themes and the dot fonts, plain C with no
# LVGL, so device/test_host builds it beside the app core. device/main/CMakeLists.txt takes only ui/*.c, so
# this file, which it includes for ui/, adds ui/core's sources and include path to the firmware too.
file(GLOB ui_core_srcs ${glob_opts} "${CMAKE_CURRENT_LIST_DIR}/core/*.c")
list(APPEND srcs ${ui_core_srcs})
list(APPEND dirs ui/core)
