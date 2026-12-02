// steps.mjs: the Setup line's own logic (phase 3, seam S3-4; D38, D39,
// D44): which view opens, which station is now, which a newcomer can open,
// what First board waits for, and which of the bar's screens the preview
// shows for a station. It reads GET /api/setup's answer (api.go's
// SetupAnswer) and nothing else: no page, no fetch, so `node --test
// internal/setup/web/steps.test.mjs` runs it over recorded answers.
//
// The page loads it as a module, before its own classic script, app.js,
// which reads it as globalThis.LLMBarSteps, as it reads painter.js's
// LLMBarPainter (both are deferred, so they run in order).

// STATIONS are the Setup line's stations, in its order (D39, the mockup's
// STATIONS). firewall is shown only while doctor's firewall check fails.
export const STATIONS = Object.freeze([
  { id: 'mac', name: 'This Mac' },
  { id: 'tfl', name: 'TfL key' },
  { id: 'ai', name: 'AI' },
  { id: 'stops', name: 'Stops' },
  { id: 'lines', name: 'Tube lines' },
  { id: 'look', name: 'Sessions and look' },
  { id: 'flash', name: 'Flash' },
  { id: 'wifi', name: 'Wi-Fi' },
  { id: 'pair', name: 'Pair' },
  { id: 'firewall', name: 'Firewall' },
  { id: 'login', name: 'Run at login' },
  { id: 'board', name: 'First board' },
]);

// MANAGE_SECTIONS are Manage's four sections (R10.1, the mockup's).
export const MANAGE_SECTIONS = Object.freeze([
  { id: 'bar', name: 'The bar' },
  { id: 'ai', name: 'Keys and AI' },
  { id: 'travel', name: 'Your travel' },
  { id: 'mac', name: 'This Mac' },
]);

// view is the view the page opens on: 'setup' on a first run, else 'manage'
// (R1.1, D38).
export function view(answer) {
  return answer.first_run ? 'setup' : 'manage';
}

// visibleStations are the stations the line shows now, in order, each
// {id, name, state, facts}: those the answer lists, which holds firewall
// only while doctor's firewall check fails.
export function visibleStations(answer) {
  const byId = new Map(answer.stations.map((st) => [st.id, st]));
  return STATIONS.filter((st) => byId.has(st.id))
    .map((st) => ({ ...st, state: byId.get(st.id).state, facts: byId.get(st.id).facts || {} }));
}

// nowStation is the id of the station the line marks now: the first one
// not done, or First board once every one is.
export function nowStation(answer) {
  const next = visibleStations(answer).find((st) => st.state !== 'done');
  return next ? next.id : 'board';
}

// canOpen says whether a newcomer can open station id now: any station the
// line shows, in any order (R1.4).
export function canOpen(answer, id) {
  return visibleStations(answer).some((st) => st.id === id);
}

// firstBoardWaitsFor are the ids of the stations First board waits for:
// every other station the line shows that isn't done, in the line's order
// (R1.4, R9).
export function firstBoardWaitsFor(answer) {
  return visibleStations(answer).filter((st) => st.id !== 'board' && st.state !== 'done').map((st) => st.id);
}

// The stations before the bar, whose preview is the board drawn from the
// draft (R1.5).
const BEFORE_BAR = ['mac', 'tfl', 'ai', 'stops', 'lines', 'look'];

// facts are station id's facts in the answer, {} for none.
function facts(answer, id) {
  const st = answer.stations.find((s) => s.id === id);
  return (st && st.facts) || {};
}

// previewScreen is the bar's screen the preview shows for station id (R1.5):
// 'board' once a bar is linked, the live board, and before the bar, the
// board drawn from the draft; 'pair-confirm' at Pair while the bar has the
// offer; 'linking' once a bar is paired and until it links, the bar calling
// this Mac; else 'unpaired', what a flashed bar shows until it's paired.
export function previewScreen(answer, id) {
  if ((facts(answer, 'board').linked || []).length > 0 || BEFORE_BAR.includes(id)) return 'board';
  if (id === 'pair' && facts(answer, 'pair').offer) return 'pair-confirm';
  const pair = answer.stations.find((st) => st.id === 'pair');
  return pair && pair.state === 'done' ? 'linking' : 'unpaired';
}

// withPage is the answer with what only the page holds laid over it: the
// Wi-Fi networks typed into it for this pairing (D39: "the page holds at
// least one network"), which never reach the server before Pair sends them
// (R4.4). local is {networks}, a count.
export function withPage(answer, local) {
  const nets = (local && local.networks) || 0;
  return {
    ...answer,
    stations: answer.stations.map((st) => (st.id === 'wifi' && nets > 0 && st.state !== 'done' ? { ...st, state: 'done' } : st)),
  };
}

// DAYS are the week's days as the page writes a planned session's, Monday
// first.
export const DAYS = Object.freeze(['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun']);

// daysOf are the days a planned session's days opens on, in DAYS' order, read
// as serve reads them (core/router's ParseWindow; phase 4's code review, C5):
// "" is every day; each comma's part is a day or a range such as Mon-Fri,
// which may run past Sunday, without regard to case or the spaces around a
// day. A part that isn't one, which check refuses, is left out.
export function daysOf(spec) {
  const s = String(spec || '');
  if (s.trim() === '') return [...DAYS];
  const index = (name) => DAYS.findIndex((d) => d.toLowerCase() === name.trim().toLowerCase());
  const out = new Set();
  for (const part of s.split(',')) {
    if (part.trim() === '') continue;
    const dash = part.indexOf('-');
    const i = index(dash < 0 ? part : part.slice(0, dash)), j = dash < 0 ? i : index(part.slice(dash + 1));
    if (i < 0 || j < 0) continue;
    for (let k = i; ; k = (k + 1) % 7) {
      out.add(DAYS[k]);
      if (k === j) break;
    }
  }
  return DAYS.filter((d) => out.has(d));
}

// toggleDay is a planned session's days with day ticked, or unticked, as the
// page writes them (Mon,Tue,…). It never unticks the last day: that would
// save days = "", which serve reads as every day (C5).
export function toggleDay(spec, day) {
  const has = daysOf(spec);
  const next = has.includes(day) ? has.filter((x) => x !== day) : DAYS.filter((x) => has.includes(x) || x === day);
  return next.length ? next.join(',') : spec;
}

// afterConfirm is Pair's next state, {state, detail}, from POST
// /api/pair/confirm's status and answer (phase 4's code review, C18): a 400
// sent nothing, and the pairing waits for networks the bar would take
// ('offered'); a 409 means no pairing waits for this confirm (the bar ended
// it), so the page goes back to the start ('idle'), with why; an answer
// other than ok ended the pairing ('idle'); ok, the bar joins ('joining').
export function afterConfirm(status, data) {
  if (status === 400) return { state: 'offered', detail: data.error || 'Nothing was sent.' };
  if (status === 409) return { state: 'idle', detail: data.error || 'The pairing has ended. Nothing secret was sent: start pairing again.' };
  if (status !== 200 || data.result !== 'ok') return { state: 'idle', detail: data.detail || data.error || data.result || 'The bar didn’t take the networks.' };
  return { state: 'joining' };
}

// offerEnded says whether the pairing the page shows as offered has ended:
// the line's Pair station has no offer out (the bar ended it, by PWR or its
// 30 s) while the page is on "They match" (C18).
export function offerEnded(answer, pageState) {
  return pageState === 'offered' && !facts(answer, 'pair').offer;
}

// stillOpen is the station to show, with id open, once the line is answer:
// id while the line shows it; else the first station after it, in the line's
// order, that the line shows (C19: Firewall leaves the line once its check
// passes); else First board.
export function stillOpen(answer, id) {
  if (canOpen(answer, id)) return id;
  const at = STATIONS.findIndex((st) => st.id === id);
  const next = STATIONS.slice(at + 1).find((st) => canOpen(answer, st.id));
  return next ? next.id : 'board';
}

// afterSave are what the page loads again after a save of the profile's part
// (the save box's station, or Manage's part), whatever the view: the models,
// which carry the saved terms that Test access needs, after the AI part's
// (C21).
export function afterSave(view, part) {
  return part === 'ai' ? ['models'] : [];
}

// useKnownName gives each of the page's networks named as the near miss's
// given name, as the check sent it (trimmed), the known name instead, and
// says how many it changed (C22). A network keeps its password.
export function useKnownName(nets, miss) {
  let n = 0;
  for (const net of nets) {
    if (net.ssid.trim() === miss.given) {
      net.ssid = miss.known;
      n++;
    }
  }
  return n;
}

// The page's classic script reads these, as painter.js's LLMBarPainter.
globalThis.LLMBarSteps = Object.freeze({
  STATIONS, MANAGE_SECTIONS, view, visibleStations, nowStation, canOpen, firstBoardWaitsFor, previewScreen, withPage,
  DAYS, daysOf, toggleDay, afterConfirm, offerEnded, stillOpen, afterSave, useKnownName,
});
