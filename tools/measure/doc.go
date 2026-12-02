// Package measure holds lane board's checks on the board (task group 16,
// seam S1-11). They build and flash a test build of the firmware, talk to the
// board over its USB Serial/JTAG port, and read the test hooks' timestamped
// log (device/main/testhooks). They run only with LLMBAR_BOARD=1 and the
// board on USB:
//
//	LLMBAR_BOARD=1 go test -count=1 -timeout 60m ./tools/measure/...
//
// Without LLMBAR_BOARD=1 every check skips, so the package's tests stay
// green in a plain go test.
//
// The touch check, TestBoardTouchAccuracy (phase 2's task 10.1), also needs
// LLMBAR_TOUCH=1, which says the owner is at the bar to tap what its prompts
// ask (touch-prompts.txt in the output directory, watched with `tail -f`). Without it the check skips, so an unattended run, such as the
// phase gate's, doesn't wait 90 s for a tap that never comes and fail:
//
//	LLMBAR_BOARD=1 LLMBAR_TOUCH=1 go test -count=1 -timeout 90m -run TestBoardTouchAccuracy ./tools/measure/
//
// The code is all in _test.go files: these checks
// run programs (idf.py) with arguments of their own making, which N8's rule
// allows only in tests (internal/repocheck).
//
// The checks need two variables, with no defaults (phase 4's D72), and fail
// naming either that isn't set: LLMBAR_SERVE_BIN, the fixed llm-bar binary
// the firewall allows, and LLMBAR_MEASURE_OUT, the output directory, outside
// the repository.
//
// Builds go to an out-of-tree directory under the output directory, so device/build,
// the release image task 16.6 checks, is never touched. Flashing never erases
// the flash (R9.9). The board lock (~/.lcd349-board.lock) is taken as the
// kit's boardtest takes it, unless LCD349_BOARD_LOCK_HELD=1 says the caller
// holds it (the runner does).
package measure
