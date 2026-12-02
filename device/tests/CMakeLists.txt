# The UI demo build (seam S1-14, tasks 9.3-9.5): the firmware's own UI, device/main/ui, with
# CONFIG_LLMBAR_UI_DEMO on, rendering fixture render models instead of running the link. Its
# scenarios and goldens live here, inside the project, as lcd349 scenario requires:
#   lcd349 scenario device/tests/ui.scenario.yaml
# It's a project of its own, so the firmware's build (device/, lane fw's app_main) and its
# build-emu/sdkconfig are never touched by a demo setting.
cmake_minimum_required(VERSION 3.16)
set(COMPONENTS main)
include($ENV{IDF_PATH}/tools/cmake/project.cmake)
idf_build_set_property(DEPENDENCIES_LOCK dependencies.lock.${IDF_TARGET})
project(llm-bar-ui-demo)

# Apple clang 21 and ESP-IDF's mbedtls: ../cmake/host-clang.cmake.
include(${CMAKE_CURRENT_LIST_DIR}/../cmake/host-clang.cmake)
