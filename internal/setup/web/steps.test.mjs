// The page's steps (seam S3-4): steps.mjs under `node --test`, over
// recorded GET /api/setup answers, testdata/answers/*.json, which the Go
// tests (steps_test.go, S2-2) check the server answers exactly.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import * as steps from './steps.mjs';

// answer is the recorded GET /api/setup answer name.
function answer(name) {
  return JSON.parse(readFileSync(new URL(`../testdata/answers/${name}.json`, import.meta.url), 'utf8'));
}

test('steps: the station logic\'s names are there', () => {
  for (const name of ['view', 'visibleStations', 'nowStation', 'canOpen', 'firstBoardWaitsFor', 'previewScreen']) {
    assert.equal(typeof steps[name], 'function', `steps.mjs exports no function ${name}`);
  }
  assert.deepEqual(steps.STATIONS.map((s) => s.id),
    ['mac', 'tfl', 'ai', 'stops', 'lines', 'look', 'flash', 'wifi', 'pair', 'firewall', 'login', 'board']);
  assert.deepEqual(steps.MANAGE_SECTIONS.map((s) => s.id), ['bar', 'ai', 'travel', 'mac']);
});

// R1.1, D38: a newcomer's first view is the Setup line, at This Mac.
test('steps: first run opens on This Mac', () => {
  const a = answer('first-run');
  assert.equal(steps.view(a), 'setup');
  assert.equal(steps.nowStation(a), 'mac');
});

// R1.4: every station the line shows opens, in any order; First board
// waits for exactly those not done, whatever their place on the line. The
// Firewall station opens only while it's listed (D39).
test('steps: any order, and what First board waits for', () => {
  const waits = {
    'first-run': ['mac', 'tfl', 'ai', 'stops', 'lines', 'look', 'flash', 'wifi', 'pair', 'login'],
    'key-and-stop': ['mac', 'ai', 'lines', 'look', 'flash', 'wifi', 'pair', 'login'],
    firewall: ['tfl', 'ai', 'stops', 'lines', 'look', 'flash', 'wifi', 'pair', 'firewall', 'login'],
  };
  for (const [name, want] of Object.entries(waits)) {
    const a = answer(name);
    for (const st of [...a.stations].reverse()) {
      assert.equal(steps.canOpen(a, st.id), true, `${name}: ${st.id} doesn't open`);
    }
    assert.deepEqual(steps.firstBoardWaitsFor(a), want, name);
  }
  assert.equal(steps.canOpen(answer('first-run'), 'firewall'), false, 'firewall opens while it passes');
  assert.equal(steps.canOpen(answer('first-run'), 'nowhere'), false);
});

// R1.5, 7.3: beside each station, the bar's screen at that point. Before a
// bar, the board drawn from the draft; Flash, before a bar, what it shows
// once flashed (unpaired); Pair, once the offer is out, its confirm screen;
// and once a bar is linked, the live board, whatever the station.
test('steps: the preview\'s screen per station', () => {
  const first = answer('first-run'), offer = answer('usb-offer'), linked = answer('linked');
  assert.equal(steps.previewScreen(first, 'stops'), 'board');
  assert.equal(steps.previewScreen(first, 'flash'), 'unpaired');
  assert.equal(steps.previewScreen(first, 'pair'), 'unpaired');
  assert.equal(steps.previewScreen(offer, 'pair'), 'pair-confirm');
  for (const st of linked.stations) assert.equal(steps.previewScreen(linked, st.id), 'board', st.id);
  // paired and not linked yet: from Flash on, the bar is calling this Mac, not unpaired (7.8's review)
  const paired = answer('paired');
  assert.equal(steps.previewScreen(paired, 'stops'), 'board');
  for (const id of ['flash', 'wifi', 'pair', 'login', 'board']) assert.equal(steps.previewScreen(paired, id), 'linking', id);
});

// R1.1, R10, D38: once set up, `llm-bar setup` opens on Manage; the line, if
// opened, is at First board, waiting for nothing, with the live board beside
// every station.
test('steps: Manage when set up', () => {
  const a = answer('set-up');
  assert.equal(steps.view(a), 'manage');
  assert.equal(steps.nowStation(a), 'board');
  assert.deepEqual(steps.firstBoardWaitsFor(a), []);
  for (const st of a.stations) assert.equal(steps.previewScreen(a, st.id), 'board', st.id);
});

// D39: Wi-Fi is done while the page holds a network for this pairing, which
// only the page knows: the server never sees a password before Pair.
test('steps: the page\'s own networks make Wi-Fi done', () => {
  const a = answer('first-run');
  const state = (ans) => ans.stations.find((s) => s.id === 'wifi').state;
  assert.equal(state(steps.withPage(a, { networks: 0 })), 'to_do');
  assert.equal(state(steps.withPage(a, { networks: 1 })), 'done');
  assert.equal(state(a), 'to_do', 'the answer itself is left as it was');
  assert.deepEqual(steps.firstBoardWaitsFor(steps.withPage(a, { networks: 2 })),
    ['mac', 'tfl', 'ai', 'stops', 'lines', 'look', 'flash', 'pair', 'login']);
  assert.equal(globalThis.LLMBarSteps.previewScreen, steps.previewScreen, 'the page\'s script reads the same functions');
});

// Phase 4's code review, C5: a planned session's days are read as serve reads
// them (core/router's ParseWindow: "Mon-Fri", "Sat,Sun", or "" for every day,
// without regard to case or the spaces around a day), so a hand-written
// "mon-fri" shows its days ticked, and a click doesn't overwrite them.
test('steps: a session\'s days, as serve reads them', () => {
  const week = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri'], all = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'];
  for (const spec of ['Mon-Fri', 'mon-fri', 'Mon - Fri', ' MON-fri ']) assert.deepEqual(steps.daysOf(spec), week, spec);
  assert.deepEqual(steps.daysOf('Sat,Sun'), ['Sat', 'Sun']);
  assert.deepEqual(steps.daysOf(' sat , Sun '), ['Sat', 'Sun']);
  assert.deepEqual(steps.daysOf('Sat-Mon'), ['Mon', 'Sat', 'Sun'], 'a range may run past Sunday');
  assert.deepEqual(steps.daysOf(''), all, '"" is every day');
});

// C5: unticking a planned session's last day saved days = "", which serve
// reads as every day. The page never unticks the last day.
test('steps: a planned session keeps at least one day', () => {
  assert.equal(steps.toggleDay('Mon', 'Mon'), 'Mon', 'the last day was unticked');
  assert.equal(steps.toggleDay('Mon,Tue', 'Mon'), 'Tue');
  assert.equal(steps.toggleDay('mon-fri', 'Sat'), 'Mon,Tue,Wed,Thu,Fri,Sat');
  assert.equal(steps.toggleDay('mon-fri', 'Wed'), 'Mon,Tue,Thu,Fri');
  assert.equal(steps.toggleDay('', 'Mon'), 'Tue,Wed,Thu,Fri,Sat,Sun', 'every day, less Monday');
  assert.equal(globalThis.LLMBarSteps.toggleDay, steps.toggleDay, 'the page\'s script reads the same functions');
});

// C18: once the bar ended a pairing by itself (PWR, its 30 s), the page stayed
// on "They match", and each click got 409. A 409 from the confirm, or the
// offer gone from the line while the page shows it, takes the page back to
// the start, with why. A 400 (a network the bar wouldn't take) sent nothing,
// and the pairing waits, as before.
test('steps: a pairing the bar ended goes back to the start', () => {
  const ended = { error: 'no pairing is waiting for its confirm: Pairing was cancelled on the bar (PWR, or a BOOT press shorter than 1 s). Pair again when you\'re ready.' };
  assert.deepEqual(steps.afterConfirm(409, ended), { state: 'idle', detail: ended.error });
  assert.deepEqual(steps.afterConfirm(400, { error: 'ssid: too long' }), { state: 'offered', detail: 'ssid: too long' });
  assert.equal(steps.afterConfirm(200, { result: 'ok' }).state, 'joining');
  assert.deepEqual(steps.afterConfirm(200, { result: 'no_boot', detail: 'BOOT wasn\'t held' }), { state: 'idle', detail: 'BOOT wasn\'t held' });
  assert.equal(steps.offerEnded(answer('first-run'), 'offered'), true, 'the line has no offer out, and the page still shows it');
  assert.equal(steps.offerEnded(answer('usb-offer'), 'offered'), false);
  assert.equal(steps.offerEnded(answer('first-run'), 'idle'), false);
});

// C19: Firewall leaves the line once its check passes, and the page stayed on
// it: "station 0 of N", and Next went back to This Mac. A station that leaves
// the line gives way to the one after it on the line.
test('steps: a station that leaves the line gives way to the next', () => {
  assert.equal(steps.stillOpen(answer('firewall'), 'firewall'), 'firewall');
  assert.equal(steps.stillOpen(answer('first-run'), 'firewall'), 'login', 'Firewall passed: Run at login, the station after it');
  assert.equal(steps.stillOpen(answer('first-run'), 'stops'), 'stops');
});

// C21: accepting a provider's terms in Manage → Keys and AI, then saving,
// left Test access disabled until the section was opened again: the models,
// which carry the saved terms, were loaded again only in the Setup view.
test('steps: a save of the AI part loads the models again, in either view', () => {
  for (const view of ['setup', 'manage']) assert.deepEqual(steps.afterSave(view, 'ai'), ['models'], view);
  assert.deepEqual(steps.afterSave('manage', 'stops'), []);
  assert.deepEqual(steps.afterSave('setup', ''), []);
});

// Phase 6's R2.1, R2.2, D78: on a Homebrew install, Run at login says whether
// serve answers, from the event stream's status, beside Start serve now.
test('loginWait: Homebrew, serve not answering', () => {
  const got = steps.loginWait({ homebrew: true, agent: '~/Library/LaunchAgents/dev.llm-bar.serve.plist', on: false }, { serve: false });
  assert.equal(got.serving, false);
  assert.match(got.text, /serve isn’t running yet/);
  assert.equal(steps.loginWait({ homebrew: true }, null).serving, false, 'no status yet is serve not answering');
  assert.equal(globalThis.LLMBarSteps.loginWait, steps.loginWait, 'the page\'s script reads the same functions');
});

test('loginWait: Homebrew, serve answering', () => {
  const got = steps.loginWait({ homebrew: true, on: false }, { serve: true, status: { devices: [] } });
  assert.equal(got.serving, true);
  assert.match(got.text, /serve is running/);
});

// R2.10: once brew services start llm-bar ends, the page says whether it
// started serve, with brew's last line when it didn't.
test('brewStartText', () => {
  const last = 'Error: Failure while executing; `/bin/launchctl bootstrap gui/501` exited with 5.';
  const failed = steps.brewStartText({ ok: false, last });
  assert.ok(failed.includes(last), failed);
  assert.match(failed, /didn’t start/);
  assert.match(steps.brewStartText({ ok: true }), /started.*checking/);
  assert.equal(globalThis.LLMBarSteps.brewStartText, steps.brewStartText, 'the page\'s script reads the same functions');
});

// R2.2, R2.3: the page reads the line again at most every LINE_REREAD_MS, on
// the event stream's status (about every 2 s), so Run at login turns done
// within 5 s of serve answering.
test('steps: the line is read again within 5 s', () => {
  assert.equal(typeof steps.LINE_REREAD_MS, 'number');
  assert.ok(steps.LINE_REREAD_MS > 0 && steps.LINE_REREAD_MS <= 5000, `LINE_REREAD_MS is ${steps.LINE_REREAD_MS}; want at most 5000`);
  assert.equal(globalThis.LLMBarSteps.LINE_REREAD_MS, steps.LINE_REREAD_MS);
});

// Phase 6's R2.4, a guard (it holds already): First board lists Run at login
// among what it waits for while its station isn't done, so a newcomer who
// moved on with serve down is sent back to it.
test('firstBoardWaitsFor: login not done', () => {
  const a = answer('first-run');
  assert.notEqual(a.stations.find((s) => s.id === 'login').state, 'done');
  assert.ok(steps.firstBoardWaitsFor(a).includes('login'));
  const rest = { ...a, stations: a.stations.map((s) => (s.id === 'login' || s.id === 'board' ? s : { ...s, state: 'done' })) };
  assert.deepEqual(steps.firstBoardWaitsFor(rest), ['login']);
});

// Phase 6's R3.1, D80: serve sends a board only in a session (ADR 0008), so
// once the bar links, First board says to tap its screen. The answer is
// linked.json's before the board was sent, as boardFacts gives it: progress
// linked, the bar listed, and the station not done.
function linkedNothingSent() {
  const a = answer('linked');
  return {
    ...a,
    stations: a.stations.map((s) => (s.id === 'board' ? { id: 'board', state: 'to_do', facts: { progress: 'linked', linked: ['bar-01'] } } : s)),
  };
}

test('boardPrompt: linked, nothing sent', () => {
  assert.equal(steps.boardPrompt(linkedNothingSent()), 'Your bar is linked. Tap its screen to start a session: the first board follows.');
  assert.equal(globalThis.LLMBarSteps.boardPrompt, steps.boardPrompt, 'the page\'s script reads the same functions');
});

// R3.1: the prompt is for a linked bar only: before one links (paired,
// waiting; or no bar yet) there's nothing to tap.
test('boardPrompt: sent', () => {
  assert.equal(answer('linked').stations.find((s) => s.id === 'board').state, 'done');
  assert.equal(steps.boardPrompt(answer('linked')), '');
  assert.equal(steps.boardPrompt(answer('set-up')), '');
  assert.equal(steps.boardPrompt(answer('paired')), '', 'paired, nothing linked');
  assert.equal(steps.boardPrompt(answer('first-run')), '', 'no bar');
});

// Phase 6's R4.1, D81: the Pair station says why the bar would refuse the
// Mac's name, before pairing: over 58 bytes, the limit; not in the bar's
// form, or no local hostname, the form. Both say where to change it.
function withHostRefused(refused) {
  const a = answer('first-run');
  return { ...a, stations: a.stations.map((s) => (s.id === 'pair' ? { ...s, facts: { host_refused: refused } } : s)) };
}

test('pairHostText', () => {
  const where = 'System Settings › General › Sharing › Local hostname';
  const length = steps.pairHostText(withHostRefused({ case: 'length', bytes: 59 }));
  assert.ok(length.includes('59') && length.includes('58') && length.includes(where), length);
  const form = steps.pairHostText(withHostRefused({ case: 'form' }));
  assert.ok(form.includes('letters, digits and hyphens') && form.includes(where), form);
  assert.notEqual(form, length, 'the two cases have their own words');
  assert.equal(steps.pairHostText(answer('first-run')), '', 'no host_refused');
  assert.equal(steps.pairHostText(answer('usb-offer')), '', 'an offer out, and no host_refused');
  assert.equal(globalThis.LLMBarSteps.pairHostText, steps.pairHostText, 'the page\'s script reads the same functions');
});

// Phase 6's R4.4, R4.7, D81: while the Mac's name is refused, the Pair
// station offers a field for a host the bar can reach this Mac by; for an IP
// address, it says the bar loses this Mac if the address changes.
test('pairHostField', () => {
  const refused = withHostRefused({ case: 'length', bytes: 59 });
  const named = steps.pairHostField(refused, 'mac-mini.local');
  assert.ok(named, 'with host_refused, the panel has the field');
  assert.equal(named.label, 'Or give a host the bar can reach this Mac by');
  assert.equal(named.ok, true);
  assert.equal(named.ipLine, '', 'a .local name: no line about the address');
  const ip = steps.pairHostField(refused, '192.168.1.20');
  assert.equal(ip.ok, true);
  assert.equal(ip.ipLine, 'The bar loses this Mac if its address changes.');
  assert.equal(steps.pairHostField(withHostRefused({ case: 'form' }), 'fe80::1').ipLine, 'The bar loses this Mac if its address changes.', 'an IPv6 address');
  assert.equal(steps.pairHostField(refused, '').ok, false, 'an empty field starts nothing');
  assert.equal(steps.pairHostField(refused, 'localhost').ok, false);
  assert.equal(steps.pairHostField(answer('first-run'), 'mac-mini.local'), null, 'without host_refused, no field');
  assert.equal(globalThis.LLMBarSteps.pairHostField, steps.pairHostField, 'the page\'s script reads the same functions');
});

// D81: a JavaScript copy of provision.HostAllowed, and the loopback check,
// enables the start button; the server's 400 stays the real check.
test('hostLooksAllowed', () => {
  for (const host of ['mac-mini.local', '192.168.1.20', 'fe80::1']) assert.equal(steps.hostLooksAllowed(host), true, host);
  for (const host of ['bad host!', 'a'.repeat(65), '', 'localhost', 'LocalHost', 'bar.localhost', '127.0.0.1', '127.8.8.8', '::1', '0:0:0:0:0:0:0:1']) {
    assert.equal(steps.hostLooksAllowed(host), false, host);
  }
  assert.equal(steps.hostLooksAllowed('a'.repeat(64)), true, '64 characters is the most');
  assert.equal(globalThis.LLMBarSteps.hostLooksAllowed, steps.hostLooksAllowed, 'the page\'s script reads the same functions');
});

// D89 (lane page's review, finding 3): the bar reads inet_aton's numeric
// forms as an address before any DNS, so each of these is 127.0.0.1, the bar
// itself, as pairHost reads them. ::ffff:127.0.0.1, which the server already
// refuses, is the loopback too. Other addresses still pass.
test('hostLooksAllowed: short loopback forms', () => {
  for (const host of ['127.1', '127.0.1', '0x7f.1', '0177.0.0.1', '2130706433', '::ffff:127.0.0.1']) {
    assert.equal(steps.hostLooksAllowed(host), false, host);
  }
  for (const host of ['10.1.2.3', '192.168.1.20']) assert.equal(steps.hostLooksAllowed(host), true, host);
});

// Phase 6's R5.1, D82 (C37): a second click, or a second tab, sends the
// confirm again once the first has paired the bar, and gets 409, since no
// pairing waits for it. The page reads the line again first: if the Pair
// station lists the bar it's pairing among bars, the pairing carried on, and
// the bar joins. The bar being paired is the page's, {name, again}.
function withBars(bars) {
  const a = answer('first-run');
  return { ...a, stations: a.stations.map((s) => (s.id === 'pair' ? { id: 'pair', state: 'done', facts: { bars } } : s)) };
}
const noPairing = { error: 'no pairing is waiting for its confirm: start one with Pair' };

test('afterConfirm: 409, the bar paired', () => {
  const bar01 = { name: 'bar-01', again: false };
  assert.deepEqual(steps.afterConfirm(409, noPairing, withBars(['bar-01']), bar01), { state: 'joining' });
  assert.deepEqual(steps.afterConfirm(409, noPairing, withBars(['kitchen', 'bar-01']), bar01), { state: 'joining' }, 'among other bars');
  assert.deepEqual(steps.afterConfirm(409, noPairing, answer('paired'), bar01), { state: 'joining' }, 'paired.json, as the server answers it');
  assert.deepEqual(steps.afterConfirm(409, noPairing, withBars(['kitchen']), bar01), { state: 'idle', detail: noPairing.error }, 'another bar alone');
  assert.equal(globalThis.LLMBarSteps.afterConfirm, steps.afterConfirm, 'the page\'s script reads the same functions');
});

// R5.2: a 409 with no such bar on the line goes back to the start, with why,
// as before. A "Pair it again" had its name among bars before this pairing,
// so bars can't show this one ended paired: back to the start too.
test('afterConfirm: 409, nothing paired', () => {
  const bar01 = { name: 'bar-01', again: false };
  assert.deepEqual(steps.afterConfirm(409, noPairing, answer('first-run'), bar01), { state: 'idle', detail: noPairing.error });
  assert.deepEqual(steps.afterConfirm(409, noPairing, withBars([]), bar01), { state: 'idle', detail: noPairing.error }, 'no bars');
  assert.deepEqual(steps.afterConfirm(409, noPairing, withBars(['bar-01']), { name: 'bar-01', again: true }), { state: 'idle', detail: noPairing.error }, 'pair it again');
  assert.deepEqual(steps.afterConfirm(409, noPairing), { state: 'idle', detail: noPairing.error }, 'no line read');
  assert.equal(steps.afterConfirm(409, {}, answer('first-run'), bar01).state, 'idle');
});

// C22: "Use the known name" for a near miss changed nothing when the name was
// typed with a stray space: the check sends names trimmed, and the page
// compared them untrimmed.
test('steps: the known name replaces a near miss typed with spaces', () => {
  const nets = [{ ssid: ' homenet-2g ', password: 'correct-horse-battery', show: false }, { ssid: 'Other', password: '', show: false }];
  assert.equal(steps.useKnownName(nets, { given: 'homenet-2g', known: 'HomeNet-2G' }), 1);
  assert.deepEqual(nets, [{ ssid: 'HomeNet-2G', password: 'correct-horse-battery', show: false }, { ssid: 'Other', password: '', show: false }]);
});
