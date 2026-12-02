# The firmware's host tests: the app core (device/main/app) and the offline parsers
# (device/main/fetch) under Unity, on ESP-IDF's linux target (design D7). No kit and no LVGL.
# Run them with device/test_host/run.sh.
# (herdr-pager's firmware/test_host/CMakeLists.txt at 988a8e9: device/main/ORIGIN.md.)
cmake_minimum_required(VERSION 3.16)
set(COMPONENTS main)
include($ENV{IDF_PATH}/tools/cmake/project.cmake)
project(llmbar_host_test)

# Apple clang 21 and ESP-IDF's mbedtls: ../cmake/host-clang.cmake.
include(${CMAKE_CURRENT_LIST_DIR}/../cmake/host-clang.cmake)
