# llm-bar's firmware: one app-agnostic firmware on lcd349-kit v0.2.2 (design D1, D6). The same
# sources build for the board and the emulator:
#   idf.py -C device set-target esp32s3 build flash monitor     (the board; lane board)
#   lcd349 build -C device                                      (the emulator, in build-emu/)
# Host tests for the app core are a separate project: device/test_host/run.sh.
# (Adapted from herdr-pager's firmware/CMakeLists.txt at 988a8e9: device/main/ORIGIN.md.)
cmake_minimum_required(VERSION 3.16)
set(COMPONENTS main)
# The firmware's version, sent in hello (`fw`, design §Protocol). It's llm-bar's too: version.go
# beside this file embeds it, for `llm-bar --version`, the archive and its manifest (phase 3's 1.3,
# R13.4; 0.3.0 from phase 3, ADR 0014's decision 19; 1.0.0 from phase 4, its D72: a release
# candidate's firmware is 1.0.0 too, and only its tag says rc). Keep this line's form: Go reads it.
set(PROJECT_VER "1.0.1")
include($ENV{IDF_PATH}/tools/cmake/project.cmake)
# One component lock file per target, so board and emulator builds don't fight over it. The board's
# is tracked, so a clone builds the same components (phase 4's D59); the emulator's is gitignored.
idf_build_set_property(DEPENDENCIES_LOCK dependencies.lock.${IDF_TARGET})
project(llm-bar)

# Apple clang 21 and ESP-IDF's mbedtls: cmake/host-clang.cmake.
include(${CMAKE_CURRENT_LIST_DIR}/cmake/host-clang.cmake)
