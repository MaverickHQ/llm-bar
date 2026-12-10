// A smoke run of the page's script (TestPageRunsUnderNode, TestPageTubeListStopsAtThree): app.js and painter.js
// under Node, with a stub of the DOM they use, against a running setup server at $LLMBAR_PAGE with the cookie
// $LLMBAR_COOKIE, opened on an address whose fragment holds the page's key, $LLMBAR_KEY (phase 3's D53). It opens
// every section; then, in the tube section, clicks the first four lines in turn. It prints what the page drew as
// JSON. Any uncaught error fails it, and so does an /api/ request without the key.
//
// With $LLMBAR_FLOW=stops it runs the stops flow instead (checkpoint 11.2's F7 and F8): in the stops section, it
// searches for "baker", adds the first stop offered, unticks that stop's routes, ticks its first route again,
// saves, then removes the stop, and prints what the page showed and sent.
//
// With $LLMBAR_FLOW=pairhost (phase 6's D81) it types a network at Wi-Fi, opens Pair on a Mac whose name the bar
// refuses, types hosts into its host field, and prints whether Start pairing was enabled and the address line shown.
//
// With $LLMBAR_FLOW=confirmtwice (phase 6's D82, C37) it starts a pairing at Pair, has another tab's confirm pair the
// bar, then confirms on the page, and prints what the page then showed and whether it started a join watch.
//
// With $LLMBAR_FLOW=startserve (phase 6's D78) it opens Run at login on a Homebrew install, clicks Start serve now,
// and prints what the panel said before and after, and the page's POST /api/login/brew requests.
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import vm from 'node:vm';

const web = join(dirname(fileURLToPath(import.meta.url)), '..', 'web');
const origin = process.env.LLMBAR_PAGE, cookie = process.env.LLMBAR_COOKIE;
const errors = [];
process.on('uncaughtException', (e) => errors.push(String(e && e.stack || e)));
process.on('unhandledRejection', (e) => errors.push(String(e && e.stack || e)));

let painted = 0;
class El {
  constructor(tag) {
    Object.assign(this, { tag, children: [], attrs: {}, dataset: {}, handlers: {}, hidden: false, value: '', className: '', text: '' });
    this.style = { setProperty(k, v) { this[k] = v; } };
    this.classList = { add() {}, remove() {}, toggle() {} };
  }
  get nodeName() { return this.tag.toUpperCase(); }
  get textContent() { return this.text + this.children.map((c) => c.textContent).join(''); }
  set textContent(v) { this.text = String(v); this.children = []; }
  get firstChild() { return this.children[0] || this; }
  get childElementCount() { return this.children.length; }
  append(...kids) { for (const k of kids) this.children.push(typeof k === 'string' ? Object.assign(new El('#text'), { text: k }) : k); }
  replaceChildren(...kids) { this.children = []; this.text = ''; this.append(...kids); }
  setAttribute(k, v) { this.attrs[k] = v; if (k.startsWith('data-')) this.dataset[k.slice(5)] = v; if (k === 'hidden') this.hidden = true; }
  getAttribute(k) { return this.attrs[k]; }
  addEventListener(ev, fn) { (this.handlers[ev] = this.handlers[ev] || []).push(fn); }
  fire(ev) {
    for (const fn of this.handlers[ev] || []) {
      try {
        fn({ target: this });
      } catch (e) {
        errors.push(String(e && e.stack || e));
      }
    }
  }
  focus() {}
  /* R13.6: the page never makes HTML from text, so any use of these is an error the run reports */
  set innerHTML(v) { errors.push('innerHTML was set: ' + String(v).slice(0, 80)); }
  set outerHTML(v) { errors.push('outerHTML was set: ' + String(v).slice(0, 80)); }
  insertAdjacentHTML(where, v) { errors.push('insertAdjacentHTML was called: ' + String(v).slice(0, 80)); }
  getContext() {
    const g = { fillRect() { painted++; }, strokeRect() {}, fillText() {}, beginPath() {}, arc() {}, fill() {}, stroke() {} };
    return g;
  }
  get width() { return 1280; }
  get height() { return 344; }
}

const all = (el, out = []) => {
  out.push(el);
  for (const c of el.children) all(c, out);
  return out;
};
const byId = {};
const ids = ['panel', 'toast', 'pv', 'pv-tabs', 'pv-note', 'pv-theme', 'pv-cap', 'sess-state', 'sess-sub', 'sess-acts', 'save-cnt', 'save-path',
  'save-note', 'problems', 'save', 'diff-btn', 'toml', 'save-box', 'serve-chip', 'serve-dot', 'bar-chip', 'theme-chip', 'fw-chip',
  'metro', 'rail-name', 'rail-count', 'legend', 'left', 'no-serial', 'stopped',
  /* the live output (phase 3's D49) */
  'dock', 'dock-last', 'livep', 't-follow', 't-copy', 't-min', 'term', 'tt-steps', 'tt-serve', 'tt-bar', 'tt-steps-n', 'tt-serve-n', 'tt-bar-n'];
for (const id of ids) byId[id] = new El('div');
/* the view's tabs (phase 3's D38) */
for (const view of ['setup', 'manage']) byId['tab-' + view] = Object.assign(new El('button'), { dataset: { view } });
/* ESP Web Tools' dialog (phase 4's code review, C24): the page watches document.body for it, and the flashing flow
 * adds one, then takes it away, as ESP Web Tools does */
const observers = [];
globalThis.MutationObserver = class {
  constructor(fn) { this.fn = fn; observers.push(this); }
  observe() {}
};
globalThis.document = {
  activeElement: null,
  body: new El('body'),
  /* the page's own elements, then those the panel drew, such as the search's box and results */
  getElementById: (id) => byId[id] || all(byId.panel).find((e) => e.attrs.id === id) || null,
  createElement: (tag) => new El(tag),
  createTextNode: (s) => Object.assign(new El('#text'), { text: s }),
};
/* The rail's buttons: the Setup line's stations, or Manage's sections, as the page last drew them */
const railButton = (attr, id) => all(byId.metro).find((e) => e.tag === 'button' && e.attrs[attr] === id);
globalThis.window = globalThis;
globalThis.Node = El;
/* The page's second secret (phase 3's D53): the address the page opens on carries $LLMBAR_KEY in its fragment. The
 * page must keep it in sessionStorage, take it off the address, and send it on every /api/ request; anything else is
 * one of the run's errors. There's no EventSource here: the page streams /api/events with fetch, as it must to send
 * the key, so any use of EventSource throws. */
const key = process.env.LLMBAR_KEY || '';
const store = new Map();
globalThis.sessionStorage = { getItem: (k) => (store.has(k) ? store.get(k) : null), setItem: (k, v) => store.set(k, String(v)) };
globalThis.location = { pathname: '/', search: '', hash: key ? '#k=' + key : '' };
globalThis.history = { replaceState(state, title, url) { location.hash = ''; location.replaced = String(url); } };
const realFetch = globalThis.fetch;
const sent = []; /* each request the page made, once answered: its path, body and status */
const asked = []; /* each request's path, as the page made it, answered or not */
/* The live output's stream (C23): how many times it was opened; and, in the reconnect flow, breakStreams ends the
 * first, as a dropped connection would, so the page opens it again */
let streamsOpened = 0, breakStreams = null;
const breakable = (resp) => {
  const reader = resp.body.getReader();
  let ended = false;
  const body = new ReadableStream({
    start(c) {
      breakStreams = () => {
        ended = true;
        reader.cancel().catch(() => {});
        try { c.close(); } catch (e) { /* closed already */ }
      };
    },
    async pull(c) {
      const { value, done } = await reader.read().catch(() => ({ done: true }));
      if (ended) return;
      if (done) {
        ended = true;
        c.close();
      } else {
        c.enqueue(value);
      }
    },
  });
  return new Response(body, { status: resp.status, headers: resp.headers });
};
globalThis.fetch = async (path, opts = {}) => {
  const headers = opts.headers || {};
  if (path.startsWith('/api/') && headers['X-LLMBar-Key'] !== key) errors.push('an /api/ request went without the page\'s key: ' + path);
  asked.push(path);
  const resp = await realFetch(origin + path, {
    ...opts, headers: { ...headers, Cookie: cookie, ...(opts.method && opts.method !== 'GET' ? { Origin: origin } : {}) },
  });
  sent.push({ path, body: opts.body, status: resp.status });
  if (path === '/api/streams' && ++streamsOpened === 1 && process.env.LLMBAR_FLOW === 'reconnect') return breakable(resp);
  if (path === '/api/events') {
    /* serve's status is no part of these runs: the stream was accepted, and gives the page nothing, as before */
    await resp.body.cancel();
    return new Response(new ReadableStream({ start() {} }), { status: resp.status, headers: resp.headers });
  }
  return resp;
};

/* in the page's order: painter.js, then steps.mjs (a module: it sets globalThis.LLMBarSteps), then app.js */
vm.runInThisContext(readFileSync(join(web, 'painter.js'), 'utf8'), { filename: 'painter.js' });
await import(pathToFileURL(join(web, 'steps.mjs')).href);
vm.runInThisContext(readFileSync(join(web, 'app.js'), 'utf8'), { filename: 'app.js' });

const wait = (ms) => new Promise((r) => setTimeout(r, ms));
await wait(1500);

/* Opens station id on the Setup line, as a click on the Setup tab and then its station would */
const openStation = async (id) => {
  byId['tab-setup'].fire('click');
  await wait(50);
  const b = railButton('data-station', id);
  if (!b) {
    errors.push('the Setup line has no station ' + id);
    return;
  }
  b.fire('click');
  await wait(100);
};
if (process.env.LLMBAR_FLOW && process.env.LLMBAR_FLOW !== 'nokey') await openStation('stops');
if (process.env.LLMBAR_FLOW === 'nokey') {
  /* A tab with the cookie and no key (a bookmark, a copied address): what the page says, whether it drew a field to
   * type into, and how many /api/ calls it made (each is also one of the run's errors) */
  const text = byId.panel.textContent, inputs = all(byId.panel).filter((e) => e.tag === 'input' || e.tag === 'textarea').length;
  process.stdout.write(JSON.stringify({ errors, nokey: { text, inputs, api: sent.filter((r) => r.path.startsWith('/api/')).length } }) + '\n');
  process.exit(0);
}
if (sessionStorage.getItem('llmbar-key') !== key) errors.push('the page didn\'t keep its key in sessionStorage');
if (location.hash !== '' || location.replaced !== '/') errors.push('the page didn\'t take its key off the address: ' + location.hash);
if (!sent.some((r) => r.path === '/api/events' && r.status === 200)) errors.push('the page streamed no /api/events');

const until = async (fn) => {
  for (let t = 0; t < 3000 && !fn(); t += 25) await wait(25);
  return fn();
};
const card = (i) => all(byId.panel).filter((e) => e.className === 'stopcard')[i];
const routeButton = (i, pressed) => all(card(i)).find((e) => e.className === 'rt' && (pressed === undefined || e.attrs['aria-pressed'] === String(pressed)));
/* the last draft the page sent to check */
const lastDraft = () => {
  const c = sent.filter((r) => r.path === '/api/check').pop();
  return c ? JSON.parse(c.body).draft : { places: [] };
};
/* the places' names in the last draft the page sent to check */
const names = () => lastDraft().places.map((p) => p.name);
const saveBox = () => ({ problems: byId.problems.textContent, saveDisabled: !!byId.save.disabled });
/* the stops section's search box: typed into, then the results awaited */
const searchFor = async (text, until_) => {
  const q = all(byId.panel).find((e) => e.attrs.id === 'q');
  q.value = text;
  q.fire('input');
  await until(until_);
};
const addButton = () => all(byId.panel).find((e) => e.tag === 'button' && e.textContent === 'Add');

if (process.env.LLMBAR_FLOW === 'tflfail') {
  /* TfL fails the stop search's details (11.2's F7, not fixed there): what the page says in the results */
  await searchFor('baker', () => byId.panel && all(byId.panel).find((e) => e.attrs.id === 'results' && e.textContent !== ''));
  const results = all(byId.panel).find((e) => e.attrs.id === 'results');
  process.stdout.write(JSON.stringify({ errors, search: { results: results.textContent, adds: addButton() ? 1 : 0 } }) + '\n');
  process.exit(0);
}

if (process.env.LLMBAR_FLOW === 'markup') {
  /* TfL's text holds markup (R13.6): the page shows it as text, builds no element from it, and sets no HTML */
  await searchFor('markup', addButton);
  const results = all(byId.panel).find((e) => e.attrs.id === 'results');
  const tags = [...new Set(all(results).map((e) => e.tag))];
  process.stdout.write(JSON.stringify({ errors, markup: { text: results.textContent, tags } }) + '\n');
  process.exit(0);
}

if (process.env.LLMBAR_FLOW === 'home') {
  /* W3: the weather's place, home's lat and lon, goes with whichever place becomes home */
  const homeOf = () => {
    const [h] = lastDraft().places;
    return h ? { name: h.name, stop: h.tfl_stop, lat: h.lat, lon: h.lon } : null;
  };
  const remove = async () => {
    all(card(0)).find((e) => e.className === 'x').fire('click');
    await wait(700);
  };
  await searchFor('baker', addButton);
  addButton().fire('click');
  await wait(700);
  const before = homeOf();
  await remove(); /* the example stop goes; Baker Street's B is home */
  const second = homeOf();
  await remove(); /* no place at all */
  const empty = { places: lastDraft().places.length, ...saveBox() };
  addButton().fire('click'); /* a place again: home */
  await wait(700);
  process.stdout.write(JSON.stringify({ errors, home: { before, second, empty, again: homeOf() } }) + '\n');
  process.exit(0);
}

if (process.env.LLMBAR_FLOW === 'flashing') {
  /* C24: Flash's panel while ESP Web Tools' dialog is open, then once it's closed */
  await openStation('flash');
  await wait(400);
  const dialog = new El('ewt-install-dialog');
  for (const o of observers) o.fn([{ addedNodes: [dialog], removedNodes: [] }]);
  await wait(50);
  const during = byId.panel.textContent;
  for (const o of observers) o.fn([{ addedNodes: [], removedNodes: [dialog] }]);
  await wait(700);
  process.stdout.write(JSON.stringify({ errors, flashing: { during, after: byId.panel.textContent } }) + '\n');
  process.exit(0);
}

if (process.env.LLMBAR_FLOW === 'reconnect') {
  /* C23: the live output's lines (This Mac's doctor's steps), before its stream broke and once it's open again, 3 s
   * later */
  await openStation('mac');
  await until(() => byId['dock-last'].textContent !== '');
  await wait(500);
  const before = byId.term.children.length;
  breakStreams();
  await wait(4500);
  process.stdout.write(JSON.stringify({ errors, reconnect: { before, after: byId.term.children.length, opened: streamsOpened } }) + '\n');
  process.exit(0);
}

if (process.env.LLMBAR_FLOW === 'pairhost') {
  /* Phase 6's R4.1, R4.4, R4.7: a Mac whose name the bar refuses. With a network typed at Wi-Fi, Pair says why, and
   * its host field enables Start pairing as what's typed in it looks allowed, with the line about an address */
  await openStation('wifi');
  const ssid = all(byId.panel).find((e) => e.tag === 'input' && e.attrs['aria-label'] === 'Network name 1');
  ssid.value = 'HomeNet-2G';
  ssid.fire('input');
  await openStation('pair');
  await wait(400);
  const start = () => all(byId.panel).find((e) => e.tag === 'button' && e.textContent === 'Start pairing');
  const off = (b) => (b.disabled !== undefined ? !!b.disabled : Object.prototype.hasOwnProperty.call(b.attrs, 'disabled'));
  const host = all(byId.panel).find((e) => e.tag === 'input' && e.attrs['aria-label'] === 'Or give a host the bar can reach this Mac by');
  const before = start() ? !off(start()) : null, typed = {};
  for (const v of host ? ['192.168.1.20', 'localhost', 'mac-mini.local'] : []) {
    host.value = v;
    host.fire('input');
    const line = all(byId.panel).find((e) => e.tag === 'p' && e.className === 'hint' && e.textContent.includes('address changes'));
    typed[v] = { start: !off(start()), ipLine: !!line && !line.hidden };
  }
  process.stdout.write(JSON.stringify({ errors, pairhost: { text: byId.panel.textContent, field: !!host, before, typed } }) + '\n');
  process.exit(0);
}

if (process.env.LLMBAR_FLOW === 'startserve') {
  /* Phase 6's R2.1, R2.10, D78 (a guard added at the lane's review): Run at login on a Homebrew install says serve
   * isn't running yet, beside brew services start llm-bar and Start serve now; a click posts /api/login/brew, and the
   * panel then says how that went */
  await openStation('login');
  await wait(400);
  const button = () => all(byId.panel).find((e) => e.tag === 'button' && e.textContent === 'Start serve now');
  const before = byId.panel.textContent, drawn = !!button();
  if (drawn) button().fire('click');
  await until(() => sent.some((r) => r.path === '/api/login/brew') && !byId.panel.textContent.includes('Running brew services'));
  await wait(200);
  process.stdout.write(JSON.stringify({
    errors, startserve: { before, drawn, after: byId.panel.textContent, posts: sent.filter((r) => r.path === '/api/login/brew').map((r) => r.status) },
  }) + '\n');
  process.exit(0);
}

if (process.env.LLMBAR_FLOW === 'confirmtwice') {
  /* Phase 6's R5.1, D82 (C37): a pairing confirmed twice. With a network typed at Wi-Fi, the page starts a pairing at
   * Pair. Another tab's confirm, sent here with the page's cookie and key and the bar's fingerprint as the page shows
   * it, pairs the bar; then the page's own confirm gets 409 */
  const pass = 'wifi-PLANTED-13';
  await openStation('wifi');
  const input = (label) => all(byId.panel).find((e) => e.tag === 'input' && e.attrs['aria-label'] === label);
  for (const [label, v] of [['Network name 1', 'HomeNet-2G'], ['Password 1', pass]]) {
    input(label).value = v;
    input(label).fire('input');
  }
  await openStation('pair');
  await wait(400);
  const button = (text) => all(byId.panel).find((e) => e.tag === 'button' && e.textContent.startsWith(text));
  const long = async (fn) => {
    for (let t = 0; t < 15000 && !fn(); t += 50) await wait(50);
    return fn();
  };
  button('Start pairing').fire('click');
  const confirm = await long(() => button('They match'));
  if (!confirm) {
    process.stdout.write(JSON.stringify({ errors: [...errors, 'no offer: ' + byId.panel.textContent] }) + '\n');
    process.exit(0);
  }
  const fp = all(byId.panel).filter((e) => e.className === 'fp').find((e) => e.children[0].textContent.startsWith('The bar'));
  const other = await realFetch(origin + '/api/pair/confirm', {
    method: 'POST',
    headers: { 'X-LLMBar-Key': key, 'Content-Type': 'application/json', Cookie: cookie, Origin: origin },
    body: JSON.stringify({ fingerprint: fp.children[1].textContent, wifi: [{ ssid: 'HomeNet-2G', password: pass }] }),
  });
  const otherResult = (await other.json()).result;
  confirm.fire('click');
  await long(() => sent.some((r) => r.path === '/api/pair/confirm') && !byId.panel.textContent.includes('Waiting for BOOT'));
  await wait(500);
  const mine = sent.find((r) => r.path === '/api/pair/confirm');
  process.stdout.write(JSON.stringify({
    errors, confirmtwice: {
      other: { status: other.status, result: otherResult }, page: mine ? mine.status : 0, text: byId.panel.textContent,
      next: !!button('Next: '), joins: asked.filter((p) => p === '/api/pair/join').length,
    },
  }) + '\n');
  process.exit(0);
}

if (process.env.LLMBAR_FLOW === 'stops') {
  await searchFor('baker', addButton);
  addButton().fire('click');
  await wait(700); /* check after 250 ms, the preview after 300 */
  const added = names();
  for (let b; (b = routeButton(1, true));) b.fire('click');
  const unticked = saveBox(); /* at once, before check answers */
  await wait(700);
  const checked = saveBox();
  routeButton(1).fire('click');
  await wait(700);
  byId.save.fire('click');
  const save = await until(() => sent.find((r) => r.path === '/api/save'));
  all(card(1)).find((e) => e.className === 'x').fire('click');
  await wait(700);
  process.stdout.write(JSON.stringify({
    errors, stops: { added, unticked, checked, saved: save ? save.status : 0, removed: names() },
  }) + '\n');
  process.exit(0);
}

/* The view it opened on, then each station of the Setup line, then each of Manage's sections (phase 3's 7.3), with
 * how many parts each panel drew once its answers were in */
const opened = { view: byId['tab-manage'].attrs['aria-selected'] === 'true' ? 'manage' : 'setup' };
const drawn = {};
const stations = ['mac', 'tfl', 'ai', 'stops', 'lines', 'look', 'flash', 'wifi', 'pair', 'login', 'board'];
for (const id of stations) {
  await openStation(id);
  await wait(400);
  drawn[id] = byId.panel.children.length;
}
const badge = (all(railButton('data-station', 'stops') || new El('b')).find((e) => (e.className || '').startsWith('badge')) || { textContent: '' }).textContent;
byId['tab-manage'].fire('click');
await wait(50);
for (const id of ['bar', 'ai', 'travel', 'mac']) {
  const b = railButton('data-manage', id);
  if (!b) {
    errors.push('Manage has no section ' + id);
    continue;
  }
  b.fire('click');
  await wait(400);
  drawn['manage:' + id] = byId.panel.children.length;
}

// The tube list (task 9f.3): the first four lines' buttons clicked in turn, each found again in the panel the last
// click redrew. A click is fired whether or not the button is disabled, as the stub doesn't stop it.
const tubeLines = () => all(byId.panel).filter((e) => e.tag === 'button' && e.className === 'tl');
await openStation('lines');
for (let i = 0; i < 4; i++) {
  const b = tubeLines()[i];
  if (b) b.fire('click');
  await wait(20);
}
const after = tubeLines();
const tube = {
  names: after.map((b) => (all(b).find((e) => e.className === 'nm') || { textContent: '' }).textContent),
  pressed: after.map((b) => b.attrs['aria-pressed'] === 'true'),
  disabled: after.map((b) => Object.prototype.hasOwnProperty.call(b.attrs, 'disabled')),
  text: byId.panel.textContent,
};
process.stdout.write(JSON.stringify({
  errors, opened, drawn, painted, note: byId['pv-note'].textContent, tabs: byId['pv-tabs'].children.length,
  save: byId['save-cnt'].textContent, badge, tube, dock: { last: byId['dock-last'].textContent, lines: byId.term.children.length },
}) + '\n');
process.exit(0);
