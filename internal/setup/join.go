package setup

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/link/provision"
)

// The join watch (R5.3): lane pair's (phase 3, design §Lanes; task 4.7).
// After pairing, the bar restarts and joins its Wi-Fi; POST /api/pair/join
// reads its USB log until it says how that went, and answers in the page's
// words. It reads only the kit's Wi-Fi lines (internal/link/testdata/join/
// README.md): every other line, the Wi-Fi driver's own among them, some of
// which name the network, it passes over.

// joinAfter is the join watch's clock, for its waits. Tests fake it.
var joinAfter = time.After

// The watch's waits and its count (R5.3, N4).
const (
	// joinTryWithin is how long the watch waits, from its start, for the bar
	// to try one of its networks (the kit's "connecting to saved network").
	// The kit scans as soon as the bar's Wi-Fi starts, about 3 s after its
	// restart, and logs nothing at INFO when no saved network is in view.
	joinTryWithin = 30 * time.Second
	// joinWithin bounds the whole watch: two refusals take the kit's 60 s
	// between scans, and more.
	joinWithin = 3 * time.Minute
	// joinRefusals is how often the network must refuse the password before
	// the watch says so: the bar's first try, and the kit's retry at its next
	// scan, a minute later. The kit's reason 1 covers a handshake that timed
	// out too, which a weak signal can cause once.
	joinRefusals = 2
)

// joinTag finds the kit's Wi-Fi lines (lcd349-kit v0.2.2,
// components/lcd349/src/hw/wifi.c), as ESP-IDF logs them: a level, the
// time in ms, the tag, then the message. It's anchored, so a line of the
// driver's that names a network like one of these isn't taken for it.
var joinTag = regexp.MustCompile(`^[IWE] \([0-9]+\) lcd349_wifi: (.*)$`)

// The kit's Wi-Fi messages the watch reads.
const (
	joinTrying   = "connecting to saved network "
	joinJoined   = "connected, "
	joinRefused  = "not connected (reason 1)" // LCD349_WIFI_REASON_AUTH
	joinNotFound = "not connected (reason 2)" // LCD349_WIFI_REASON_NOT_FOUND
)

// The watch's answers.
var (
	joinedAnswer = JoinAnswer{Result: "joined",
		Detail: "The bar joined its Wi-Fi network, and is dialling this Mac."}
	refusedAnswer = JoinAnswer{Result: "refused", ChangeWifi: true,
		Detail: "The bar found its network, but the password was refused, twice, a minute apart. Check the password, letter for letter, then change the Wi-Fi networks."}
	notSeenAnswer = JoinAnswer{Result: "not_seen", ChangeWifi: true,
		Detail: "The bar didn't see any of its networks. It joins 2.4 GHz networks only, so a network that's 5 GHz only doesn't show; it may be out of range; or the name it was given differs from the network's, letter for letter. Check all three, then change the Wi-Fi networks."}
	// triedAnswer is for a bar that tried a network but neither joined it
	// nor had its password refused before the watch's end: a signal too weak
	// to finish joining, most likely.
	triedAnswer = JoinAnswer{Result: "not_seen", ChangeWifi: true,
		Detail: "The bar found its network but couldn't join it in 3 minutes: it may be at the edge of range. Move it nearer the router, or change the Wi-Fi networks."}
)

// pairJoin answers POST /api/pair/join, which takes no body: it reads the
// USB log of the bar this page paired last, until it says how its join went,
// as a JoinAnswer. It holds the page's one pairing while it reads, so a
// cancel or the page's stop ends it, and closes the port.
func (s *Server) pairJoin(w http.ResponseWriter, r *http.Request) {
	slot := s.pairSlot()
	port := slot.pairedPort()
	if port == "" {
		writeError(w, http.StatusConflict, errors.New("no bar was paired on this page: the join watch reads a bar's USB log after pairing"))
		return
	}
	run, ctx, err := slot.begin(r.Context(), port, true)
	if err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	s.say(chanSteps, "Reading the bar's USB log while it restarts and joins its Wi-Fi.")
	answer, err := watchJoin(ctx, port, func(line string) { s.say(chanBar, line) })
	if err == nil {
		slot.joined(answer)
		s.say(chanSteps, "The join watch: "+answer.Detail)
	}
	if slot.finish(run) && err != nil {
		writeError(w, http.StatusConflict, errors.New("the join watch was ended on this Mac"))
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, fmt.Errorf("reading the bar's USB log: %w", err))
		return
	}
	writeJSON(w, http.StatusOK, answer)
}

// joinReopen is the wait between tries to open the bar's port while it's
// gone: its USB port goes away while it restarts, and comes back under the
// same name (herdr-pager's reopenWait, on the same board). Opening it also
// resets it, since macOS raises DTR and RTS, and the watch reads that boot.
const joinReopen = 500 * time.Millisecond

// watchJoin opens port, and reads the bar's log until it says how its join
// went, or ctx ends. When the port goes away, or isn't there yet, it opens it
// again every joinReopen, within the watch's waits, which count once from its
// start. log gets each line it reads, for the live output's bar channel.
func watchJoin(ctx context.Context, port string, log func(string)) (JoinAnswer, error) {
	tryBy, overBy := joinAfter(joinTryWithin), joinAfter(joinWithin)
	tried, refusals := false, 0
	// ended is the answer when a wait runs out.
	ended := func() JoinAnswer {
		if tried {
			return triedAnswer
		}
		return notSeenAnswer
	}
	for {
		p, err := provision.OpenPort(port)
		if err != nil {
			select {
			case <-ctx.Done():
				return JoinAnswer{}, ctx.Err()
			case <-tryBy:
				return notSeenAnswer, nil
			case <-overBy:
				return ended(), nil
			case <-time.After(joinReopen):
				continue
			}
		}
		answer, done, err := func() (JoinAnswer, bool, error) {
			defer p.Close()
			lines, failed := joinLines(p, ctx.Done())
			for {
				select {
				case <-ctx.Done():
					return JoinAnswer{}, true, ctx.Err()
				case <-failed:
					return JoinAnswer{}, false, nil // the port went: open it again
				case <-tryBy:
					return notSeenAnswer, true, nil
				case <-overBy:
					return ended(), true, nil
				case l := <-lines:
					log(l)
					m := joinTag.FindStringSubmatch(l)
					if m == nil {
						continue
					}
					switch msg := m[1]; {
					case strings.HasPrefix(msg, joinJoined):
						return joinedAnswer, true, nil
					case strings.HasPrefix(msg, joinRefused):
						if refusals++; refusals >= joinRefusals {
							return refusedAnswer, true, nil
						}
					case strings.HasPrefix(msg, joinNotFound):
						return notSeenAnswer, true, nil
					case strings.HasPrefix(msg, joinTrying):
						tried, tryBy = true, nil // it saw a network: the watch waits for how the try went
					}
				}
			}
		}()
		if done {
			return answer, err
		}
		select {
		case <-ctx.Done():
			return JoinAnswer{}, ctx.Err()
		case <-time.After(joinReopen):
		}
	}
}

// joinMaxLine is the longest log line read whole; a longer one is passed
// over.
const joinMaxLine = 4096

// joinLines reads r's lines, without their \n or \r\n, until it fails or
// done closes; failed gets why it stopped.
func joinLines(r io.Reader, done <-chan struct{}) (lines <-chan string, failed <-chan error) {
	out, fail := make(chan string), make(chan error, 1)
	go func() {
		br := bufio.NewReaderSize(r, joinMaxLine)
		for {
			line, err := br.ReadSlice('\n')
			long := errors.Is(err, bufio.ErrBufferFull)
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = br.ReadSlice('\n')
			}
			if err != nil {
				fail <- err
				return
			}
			if long {
				continue
			}
			select {
			case out <- string(bytes.TrimRight(line, "\r\n")):
			case <-done:
				return
			}
		}
	}()
	return out, fail
}
