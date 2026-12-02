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

// C22: "Use the known name" for a near miss changed nothing when the name was
// typed with a stray space: the check sends names trimmed, and the page
// compared them untrimmed.
test('steps: the known name replaces a near miss typed with spaces', () => {
  const nets = [{ ssid: ' homenet-2g ', password: 'correct-horse-battery', show: false }, { ssid: 'Other', password: '', show: false }];
  assert.equal(steps.useKnownName(nets, { given: 'homenet-2g', known: 'HomeNet-2G' }), 1);
  assert.deepEqual(nets, [{ ssid: 'HomeNet-2G', password: 'correct-horse-battery', show: false }, { ssid: 'Other', password: '', show: false }]);
});
