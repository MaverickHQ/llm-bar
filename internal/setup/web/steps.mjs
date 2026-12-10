// steps.mjs: the Setup line's own logic (phase 3, seam S3-4; D38, D39,
// D44): which view opens, which station is now, which a newcomer can open,
// what First board waits for and says, and which of the bar's screens the
// preview shows for a station. It reads GET /api/setup's answer (api.go's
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
// A 409 after the bar paired, though, is a confirm sent twice (a second
// click, or a second tab: phase 6's R5.1, D82, C37), so the page reads the
// line again first, answer: if its Pair station lists the bar the page is
// pairing, pairing ({name, again}), among bars, the pairing carried on, and
// the bar joins ('joining'). For a "Pair it again", the name was among bars
// before, so bars can't show this pairing ended paired: 'idle', with why.
export function afterConfirm(status, data, answer, pairing) {
  if (status === 400) return { state: 'offered', detail: data.error || 'Nothing was sent.' };
  if (status === 409 && answer && pairing && !pairing.again && (facts(answer, 'pair').bars || []).includes(pairing.name)) return { state: 'joining' };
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

// LINE_REREAD_MS is how often, at most, the page reads the line again
// (GET /api/setup) on the event stream's status, which comes about every
// 2 s: so Run at login turns done within 5 s of serve answering (phase 6's
// R2.2, R2.3).
export const LINE_REREAD_MS = 4000;

// loginWait is Run at login's word on serve (phase 6's R2.1, D78): login is
// GET /api/login's answer, and status the event stream's last, or null
// before one. {serving, text}: whether serve answers, and that in words.
export function loginWait(login, status) {
  const serving = !!(status && status.serve);
  if (serving) return { serving, text: 'llm-bar serve is running.' };
  const how = login && login.homebrew ? 'Start serve now runs brew services start llm-bar, or run it in Terminal.' : 'Run the command above in Terminal.';
  return { serving, text: 'llm-bar serve isn’t running yet. ' + how };
}

// brewStartText is what Start serve now says once POST /api/login/brew
// answers {ok, last} (phase 6's R2.10): that Homebrew's service started, and
// the page is checking that serve answers; or that it didn't, with brew's
// last line.
export function brewStartText(answer) {
  if (answer && answer.ok) return 'Homebrew’s service started: the page is checking that serve answers.';
  const last = answer && answer.last ? ': ' + answer.last : '.';
  return 'brew services start llm-bar didn’t start serve' + last + ' Run it in Terminal to see more.';
}

// boardPrompt is First board's word once a bar is linked and no board has
// been sent (phase 6's R3.1, D80): serve sends a board only in a session
// (ADR 0008), so the newcomer taps the bar's screen to start one. '' before a
// bar links, and once the board is sent.
export function boardPrompt(answer) {
  const st = answer.stations.find((s) => s.id === 'board');
  if (!st || st.state === 'done' || ((st.facts || {}).linked || []).length === 0) return '';
  return 'Your bar is linked. Tap its screen to start a session: the first board follows.';
}

// pairHostText is what the Pair station says, before pairing, when the bar
// would refuse the Mac's name (phase 6's R4.1, D81), from the pair facts'
// host_refused, as pair.go's words: a name over 58 bytes, the limit; one not
// in the bar's form, or no local hostname, the form. Both say where to change
// it. '' while the bar takes the name.
export function pairHostText(answer) {
  const refused = facts(answer, 'pair').host_refused;
  if (!refused) return '';
  const where = 'System Settings › General › Sharing › Local hostname';
  if (refused.case === 'length') {
    return 'This Mac’s local hostname is ' + refused.bytes + ' bytes, and the bar takes at most 58: with .local, the host it calls is at most 64. Set a shorter one in ' + where + ', then pair.';
  }
  return 'This Mac has no local hostname the bar takes: one of letters, digits and hyphens, at most 58 bytes. Set one in ' + where + ', then pair.';
}

// HOST_FORM is provision.HostAllowed's form (parse.go's hostRE): a host the
// bar takes.
const HOST_FORM = /^[A-Za-z0-9.:-]{1,64}$/;

// isIPv4 and isIPv6 say whether host is an address, by its shape.
const isIPv4 = (host) => /^\d{1,3}(\.\d{1,3}){3}$/.test(host);
const isIPv6 = (host) => host.includes(':');

// ipv6Groups is host, an IPv6 address, as its eight 16-bit groups, with ::
// filled with zeros and a dotted IPv4 tail as the last two; null if it
// isn't one.
function ipv6Groups(host) {
  let h = host;
  const dotted = /^(.*:)(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(h);
  if (dotted) {
    const b = dotted.slice(2).map(Number);
    if (b.some((x) => x > 255)) return null;
    h = dotted[1] + (b[0] * 256 + b[1]).toString(16) + ':' + (b[2] * 256 + b[3]).toString(16);
  }
  const [head, tail] = h.split('::');
  const a = head ? head.split(':') : [], b = tail ? tail.split(':') : [];
  const groups = h.includes('::') ? [...a, ...Array(Math.max(0, 8 - a.length - b.length)).fill('0'), ...b] : a;
  if (groups.length !== 8 || !groups.every((g) => /^[0-9A-Fa-f]{1,4}$/.test(g))) return null;
  return groups.map((g) => parseInt(g, 16));
}

// ipv6Loopback says whether host, an IPv6 address, is the loopback, however
// it's written, as Go's IsLoopback reads it: ::1, or an IPv4-mapped address
// in 127.0.0.0/8, such as ::ffff:127.0.0.1.
function ipv6Loopback(host) {
  const g = ipv6Groups(host);
  if (!g) return false;
  const zeros = (n) => g.slice(0, n).every((x) => x === 0);
  return (zeros(7) && g[7] === 1) || (zeros(5) && g[5] === 0xffff && g[6] >> 8 === 127);
}

// atonPart is one part of an inet_aton address as lwIP reads it (pair.go's
// atonPart): digits, first; after a leading 0x, hex digits (none is 0);
// after a leading 0, octal; else decimal. null if it isn't one.
function atonPart(p) {
  if (!/^[0-9]/.test(p)) return null;
  let base = 10, digits = p;
  if (/^0[xX]/.test(p)) [base, digits] = [16, p.slice(2)];
  else if (p[0] === '0') [base, digits] = [8, p.slice(1)];
  let v = 0;
  for (const c of digits) {
    const d = parseInt(c, 16);
    if (Number.isNaN(d) || d >= base) return null;
    v = (v * base + d) % 2 ** 32; // 32 bits, overflowing as lwIP's do
  }
  return v;
}

// atonIPv4 is a copy of pair.go's atonIPv4 (phase 6's D89): host read as
// the bar reads it, since lwIP's ipaddr_aton tries it as an address before
// any DNS, in inet_aton's numeric forms. One to four parts split by dots,
// each an atonPart; the last fills the bits the others leave. It gives the
// address as a number, or null for a name, or a number lwIP refuses.
function atonIPv4(host) {
  const parts = host.split('.');
  if (parts.length > 4) return null;
  const vals = parts.map(atonPart);
  if (vals.includes(null)) return null;
  const last = vals[vals.length - 1];
  const bits = 32 - 8 * (vals.length - 1);
  if (bits < 32 && last >= 2 ** bits) return null;
  let addr = last;
  for (let i = 0; i < vals.length - 1; i++) {
    if (vals[i] > 0xff) return null;
    addr += vals[i] * 2 ** (24 - 8 * i);
  }
  return addr;
}

// hostLooksAllowed is a copy of the server's check of a given host (pair.go's
// pairHost; phase 6's R4.5, D81, D89), which enables Pair's start button: in
// the bar's form, and not this Mac's loopback (localhost, a name under
// .localhost, 127.0.0.0/8, read as the bar reads an address, or ::1). The
// server's 400 stays the real check.
export function hostLooksAllowed(host) {
  const h = String(host || '');
  if (!HOST_FORM.test(h)) return false;
  const name = h.toLowerCase().replace(/\.$/, '');
  if (name === 'localhost' || name.endsWith('.localhost')) return false;
  const v4 = atonIPv4(h);
  if (v4 !== null) return Math.floor(v4 / 2 ** 24) !== 127;
  return !(isIPv6(h) && ipv6Loopback(h));
}

// pairHostField is the Pair station's host field, while the bar would refuse
// the Mac's name (phase 6's R4.4, R4.7, D81), for host, what's typed in it:
// {label, ok, ipLine}, ok when the start button is enabled for it, and for an
// IP address, the line that the bar loses this Mac if the address changes.
// null while the bar takes the name: no field.
export function pairHostField(answer, host) {
  if (!facts(answer, 'pair').host_refused) return null;
  const h = String(host || '').trim();
  return {
    label: 'Or give a host the bar can reach this Mac by',
    ok: hostLooksAllowed(h),
    ipLine: isIPv4(h) || isIPv6(h) ? 'The bar loses this Mac if its address changes.' : '',
  };
}

// The page's classic script reads these, as painter.js's LLMBarPainter.
globalThis.LLMBarSteps = Object.freeze({
  STATIONS, MANAGE_SECTIONS, view, visibleStations, nowStation, canOpen, firstBoardWaitsFor, previewScreen, withPage,
  DAYS, daysOf, toggleDay, afterConfirm, offerEnded, stillOpen, afterSave, useKnownName,
  LINE_REREAD_MS, loginWait, brewStartText, boardPrompt, pairHostText, hostLooksAllowed, pairHostField,
});
