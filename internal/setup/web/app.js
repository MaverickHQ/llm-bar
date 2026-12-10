/* The setup page (phase 2's R12, D31-D34; phase 3's D38-D49): two views. Setup is the Setup line, a newcomer's
 * stations from a blank bar to the first board (R1); Manage is the same parts in four sections, for after setup
 * (R10). Phase 2's sections, the owner's profile as a draft edited, previewed on the bar by painter.js, checked and
 * saved, are the stations Stops, Tube lines and Sessions and look, and Manage's Your travel, unchanged. Which view
 * opens, which station is now and what First board waits for are steps.mjs's (S3-4), from GET /api/setup, which
 * works each station out from the files and the bar: the page keeps no state of its own but the Wi-Fi networks
 * typed for a pairing (D39). Every text from TfL, serve, the bar or the profile goes into the page as text, never as
 * HTML (R13.6), and styles are set through the CSSOM, never as an attribute, so the page's policy needs no
 * 'unsafe-inline' (R13.2). A key or a password typed here goes only in a POST's body, and is never shown again.
 */
(function () {
  'use strict';
  const P = window.LLMBarPainter;
  const STEPS = window.LLMBarSteps; /* steps.mjs: a module, run before this deferred script */
  const $ = (id) => document.getElementById(id);
  const clone = (o) => JSON.parse(JSON.stringify(o));

  /** An element: tag, its attributes (on: {event: fn} for listeners) and its children, as text or nodes. */
  function h(tag, attrs, ...kids) {
    const el = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs || {})) {
      if (v === false || v === null || v === undefined) continue;
      if (k === 'on') for (const [ev, fn] of Object.entries(v)) el.addEventListener(ev, fn);
      else if (k === 'class') el.className = v;
      else if (k === 'css') Object.assign(el.style, v);
      else if (k === 'value') el.value = v;
      else el.setAttribute(k, v === true ? '' : String(v));
    }
    for (const kid of kids.flat(Infinity)) {
      if (kid !== null && kid !== undefined && kid !== false) el.append(kid instanceof Node ? kid : document.createTextNode(String(kid)));
    }
    return el;
  }

  let toastTimer;
  function toast(msg) {
    const t = $('toast');
    t.textContent = msg;
    t.classList.add('on');
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => t.classList.remove('on'), 4000);
  }

  /* The page's second secret (phase 3's D53): setup's address carries a key in its fragment, #k=…, which a browser
   * never sends. It's read once, here, kept in sessionStorage, which is scoped to this origin and port, taken off the
   * address, and sent as X-LLMBar-Key on every /api/ request. A tab without it (a bookmark, a copied address) gets
   * the page, which says to run llm-bar setup again: the page never asks for the key. */
  const KEY_ITEM = 'llmbar-key';
  const KEY = (function () {
    const m = /^#(?:.*&)?k=([A-Za-z0-9_-]+)(?:&|$)/.exec(location.hash || '');
    let stored = '';
    try {
      if (m) sessionStorage.setItem(KEY_ITEM, m[1]);
      stored = sessionStorage.getItem(KEY_ITEM) || '';
    } catch (e) {
      stored = '';
    }
    if (m) history.replaceState(null, '', location.pathname + location.search);
    return (m && m[1]) || stored;
  })();

  /** The page's server has stopped (R12.1): every call after fails, so the stopped notice says to run setup again. */
  function stopped() {
    if (S.stopped) return;
    S.stopped = true;
    $('stopped').hidden = false;
    $('serve-dot').className = 'dot off';
  }

  async function api(method, path, body) {
    const opts = { method, headers: { 'X-LLMBar-Key': KEY } };
    if (body !== undefined) {
      opts.headers['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(body);
    }
    let resp;
    try {
      resp = await fetch(path, opts);
    } catch (e) {
      stopped();
      return { status: 0, data: { error: 'The setup page has stopped: run llm-bar setup again.' } };
    }
    let data = {};
    try {
      data = await resp.json();
    } catch (e) {
      data = {};
    }
    return { status: resp.status, data };
  }

  /* ---- the state ---- */

  const S = {
    state: null, draft: null, base: '', savedFile: '', file: '', problems: [], lines: [], lineError: '',
    weather: null, status: null, pvScreen: 'board', preview: null, results: [], stopInfo: {}, painter: null,
    /* phase 3: the view, the station or Manage's section open, and what the stations read */
    view: 'setup', station: 'mac', manage: 'bar', edit: null, setup: null, doctor: null, keys: [], models: null,
    firmware: null, ports: [], devices: [], login: null, loginPlan: null, tests: {}, keyEdit: {}, confirm: null,
    wifi: [{ ssid: '', password: '', show: false }], nearMisses: [], perTask: false, flashing: false, stopped: false,
    stillToDo: [], /* the stations whose parts the last check or save found missing (D52) */
    pair: { state: 'idle', port: '', name: 'bar-01', again: false, host: '', answer: null, detail: '', join: null },
    pvKind: 'board',
  };

  /* The providers the app may name, in the page's words (as approved on 2026-11-08; ADR 0007 for MiniMax's terms). */
  const PROVIDERS = {
    claude: {
      name: 'Claude', sub: 'Anthropic’s models, through its API', key: 'Anthropic API key', from: 'the Claude Console’s API keys',
      terms: 'Anthropic’s commercial terms apply to API use. Read them before you accept.',
    },
    minimax: {
      name: 'MiniMax', sub: 'MiniMax-M3, through its Anthropic-compatible endpoint', key: 'MiniMax API key', from: 'your MiniMax account’s API keys',
      terms: 'MiniMax keeps API data in China, and doesn’t say whether API prompts are used for training (ADR 0007). Read its terms before you accept.',
    },
  };
  const providerName = (p) => (PROVIDERS[p] || { name: p }).name;
  const OPS = [['triage', 'Triage'], ['brief', 'The brief'], ['ask', 'Questions']];
  /* The stations whose parts are the profile's, which the save box checks and saves (D31). */
  const DRAFT_STATIONS = ['ai', 'stops', 'lines', 'look'];
  const { DAYS, daysOf } = STEPS; /* a planned session's days, read as serve reads them (C5) */
  const QUERY = /^[\p{L}\p{N} '&-]{1,40}$/u;

  const minutesOf = (d) => {
    const m = /^(?:(\d+)h)?(?:(\d+)m)?$/.exec(String(d || ''));
    return m && (m[1] || m[2]) ? (+m[1] || 0) * 60 + (+m[2] || 0) : 0;
  };
  const durOf = (m) => (m % 60 === 0 ? m / 60 + 'h' : m + 'm');
  const label = (m) => (m < 60 ? m + ' min' : m % 60 === 0 ? (m / 60) + ' h' : Math.floor(m / 60) + ' h ' + (m % 60));
  const hhmm = (d) => String(d.getHours()).padStart(2, '0') + ':' + String(d.getMinutes()).padStart(2, '0');

  /* ---- what changes the draft ---- */

  let checkTimer, previewTimer;
  function changed() {
    renderPanel();
    renderChips();
    renderSave();
    clearTimeout(checkTimer);
    clearTimeout(previewTimer);
    checkTimer = setTimeout(checkDraft, 250);
    previewTimer = setTimeout(loadPreview, 300);
  }

  /** Names the places as the bar needs: the first is always home (the offline fetch's, R10.4); the others keep theirs. */
  function namePlaces() {
    /* The weather's place is home's lat and lon (the pre-board review's W3): whichever place becomes home carries them, so
     * replacing or removing the home stop doesn't bring back the app's example place and its weather. S.weather keeps
     * them while there's no place at all. */
    const first = S.draft.places[0];
    if (first && first.lat !== undefined && first.lon !== undefined) S.weather = { lat: first.lat, lon: first.lon };
    else if (first && S.weather) Object.assign(first, S.weather);
    const used = new Set();
    S.draft.places.forEach((p, i) => {
      let n = i === 0 ? 'home' : p.name;
      if (i > 0 && (!n || n === 'home' || used.has(n) || !/^[A-Za-z0-9_-]{1,32}$/.test(n))) n = 'stop' + (i + 1);
      p.name = n;
      used.add(n);
    });
  }

  /** A place as the page names it: its stop's name, or its id, then its name on the bar. */
  const placeLabel = (p, i) => ((S.stopInfo[p.tfl_stop] || {}).name || p.tfl_stop) + (i === 0 ? ' · home' : ' · ' + p.name);

  /** What the draft is missing, in the page's words, before a save (checkpoint 11.2's F7): check refuses a place with
   * no routes, so each place with no route ticked is named. */
  const missing = () => {
    /* A station's save writes its own part (R1.8), so only a save of the stops asks for them (W3) */
    if (!['', 'stops'].includes(saveStation())) return [];
    return S.draft.places.length === 0 ? ['Add at least one stop: the board needs home.'] : S.draft.places.map((p, i) => ((p.routes || []).length ? '' : placeLabel(p, i) + ': no route ticked. Tick the ones you take from it.')).filter(Boolean);
  };

  /** The station whose part of the profile the save box saves (R1.8, D52): the station open, or Manage's part. */
  function saveStation() {
    if (S.view === 'setup') return DRAFT_STATIONS.includes(S.station) ? S.station : '';
    if (S.manage === 'ai') return 'ai';
    return S.manage === 'travel' && S.edit ? S.edit : '';
  }

  /* ---- the sections ---- */

  /** A panel's heading: in Setup, its station's name and place on the line; in Manage, the view's; for a part of a
   * station or a section (id null), a smaller heading. */
  function head(id, title, intro) {
    if (id === null) return [h('h4', {}, title), intro ? h('p', { class: 'intro' }, intro) : null];
    let kicker = 'Manage';
    if (S.view === 'setup') {
      const v = STEPS.visibleStations(line()), i = v.findIndex((st) => st.id === id);
      kicker = [(v[i] || { name: '' }).name, h('span', { class: 'stepno' }, 'station ' + (i + 1) + ' of ' + v.length)];
    }
    return [h('div', { class: 'kicker' }, kicker), h('h2', {}, title), intro ? h('p', { class: 'intro' }, intro) : null];
  }
  const field = (lbl, sub, ...ctl) => h('div', { class: 'field' }, h('div', { class: 'lbl' }, lbl, sub ? h('small', {}, sub) : null), h('div', {}, ...ctl));
  const toggle = (on, fn) => h('button', { class: 'toggle', role: 'switch', 'aria-checked': on ? 'true' : 'false', on: { click: fn } });

  function stopsPanel() {
    const q = h('input', { id: 'q', placeholder: 'Stop name, route, or the code on its sign', autocomplete: 'off', maxlength: 40 });
    const results = h('div', { class: 'results', id: 'results', hidden: S.results.length === 0 });
    let timer;
    q.addEventListener('input', () => {
      clearTimeout(timer);
      timer = setTimeout(() => search(q.value), 350);
    });
    renderResults(results);
    const places = S.draft.places.map((p, i) => {
      const info = S.stopInfo[p.tfl_stop] || {};
      const routes = [...new Set([...(p.routes || []), ...(info.routes || [])])];
      return h('div', { class: 'stopcard' },
        h('div', { class: 'stoptile' }, info.letter || (i === 0 ? 'H' : String(i + 1))),
        h('div', {},
          h('div', { class: 'nm' }, placeLabel(p, i)),
          h('div', { class: 'sub' }, p.direction || '', ' · ', p.tfl_stop),
          h('div', { class: 'row' }, h('span', {}, 'Routes'), h('span', { class: 'routes' }, routes.map((r) => h('button', {
            class: 'rt', 'aria-pressed': (p.routes || []).includes(r) ? 'true' : 'false',
            on: { click: () => { p.routes = (p.routes || []).includes(r) ? p.routes.filter((x) => x !== r) : [...(p.routes || []), r]; changed(); } },
          }, r)))),
          h('div', { class: 'row' }, h('span', {}, 'Walk'), h('span', { class: 'stepper' },
            h('button', { 'aria-label': 'Shorter', on: { click: () => { p.walk = Math.max(1, minutesOf(p.walk) - 1) + 'm'; changed(); } } }, '−'),
            h('output', {}, minutesOf(p.walk) + ' min'),
            h('button', { 'aria-label': 'Longer', on: { click: () => { p.walk = Math.min(60, minutesOf(p.walk) + 1) + 'm'; changed(); } } }, '+')),
          h('span', { class: 'hint' }, 'leave-by counts back from it'))),
        h('button', { class: 'x', 'aria-label': 'Remove', on: { click: () => { S.draft.places.splice(i, 1); namePlaces(); changed(); } } }, '×'));
    });
    return [head('stops', 'Your stops','Up to three. Search by name, by the five-digit code on the stop’s sign, or by route for its stops near home. Then pick the routes you take from each, and how long the walk is. The first is home: the bar fetches it itself if the Mac is away.'),
      h('div', { class: 'search' }, q), results, h('h4', {}, 'On the bar'),
      places.length ? places : h('div', { class: 'empty-note' }, 'No stops yet. The board needs at least one.')];
  }

  async function search(text) {
    const q = text.trim();
    /* a lone digit is a route, such as 9 (phase 4's D67); any other search is at least two characters */
    if ((q.length < 2 && !/^[0-9]$/.test(q)) || !QUERY.test(q)) {
      S.results = [];
      renderResults($('results'), q.length >= 2 ? 'Letters, digits, spaces, \' & and - only, at most 40.' : '');
      return;
    }
    const { status, data } = await api('GET', '/api/stops?q=' + encodeURIComponent(q));
    if (status === 429) return setTimeout(() => search(text), 1000);
    if (status !== 200) {
      S.results = [];
      /* 502: llm-bar's own search couldn't reach TfL, which isn't "no stop matches" */
      return renderResults($('results'), status === 502 ? 'The search couldn’t reach TfL. Try again in a moment.' : data.error || 'The search failed.');
    }
    S.results = data.stops || [];
    for (const st of S.results) S.stopInfo[st.id] = st;
    /* the answer's hint, such as a route search's with no home yet (phase 4's R14.3) */
    renderResults($('results'), S.results.length ? '' : data.hint || 'No stop matches. Try the code on the stop’s sign.');
  }

  function renderResults(host, note) {
    if (!host) return;
    host.replaceChildren();
    if (note) host.append(h('div', { class: 'result' }, h('div', {}), h('div', { class: 'sub' }, note), h('div', {})));
    for (const st of S.results) {
      const added = S.draft.places.some((p) => p.tfl_stop === st.id), full = S.draft.places.length >= 3;
      host.append(h('div', { class: 'result' }, h('div', { class: 'stoptile' }, st.letter || ''),
        h('div', {}, h('div', { class: 'nm' }, st.name || st.id),
          /* the code on its sign, where TfL gives it (phase 4's R14.2) */
          h('div', { class: 'sub' }, [st.towards ? 'towards ' + st.towards : '', st.code ? 'code ' + st.code : ''].filter(Boolean).join(' · ')),
          h('div', { class: 'routes' }, (st.routes || []).map((r) => h('span', { class: 'rt' }, r)))),
        h('button', {
          class: 'btn' + (added ? ' ghost' : ''), disabled: added || full,
          on: { click: () => { S.draft.places.push({ name: '', tfl_stop: st.id, walk: '5m', direction: st.towards ? 'towards ' + st.towards : '', routes: (st.routes || []).slice(0, 2) }); namePlaces(); changed(); } },
        }, added ? 'Added' : full ? 'Three at most' : 'Add')));
    }
    host.hidden = host.childElementCount === 0;
  }

  /* The board's tube row shows three lines, so a profile holds at most three (core/config's MaxTubeLines; the owner's
   * choice for the pre-board review's P2, 2026-11-16): once three are ticked, no other can be. */
  const TUBE_LINES_MAX = 3;

  function tubePanel() {
    const chosen = S.draft.tube_lines || [], full = chosen.length >= TUBE_LINES_MAX;
    const lines = S.lines.map((l) => {
      const on = chosen.includes(l.id);
      return h('button', {
        class: 'tl', 'aria-pressed': on ? 'true' : 'false', disabled: full && !on,
        on: { click: () => {
          if (!on && full) return; /* a fourth: refused, as the note says */
          S.draft.tube_lines = on ? chosen.filter((x) => x !== l.id) : [...chosen, l.id];
          changed();
        } },
      }, h('span', { class: 'ck' }, '✓'), h('span', { class: 'seg', css: { background: l.colour } }),
      h('span', { class: 'txt' }, h('span', { class: 'nm' }, l.name), h('span', { class: 'st' + (l.status && !l.good ? ' bad' : '') }, l.status || 'No status now')));
    });
    const station = h('input', { class: 'inp', type: 'text', maxlength: 40, value: S.draft.tube_station || '' });
    station.addEventListener('change', () => { S.draft.tube_station = station.value.trim(); changed(); });
    return [head('lines', 'Tube lines','Up to three. Their status on the board and on the tube screen, and their disruptions triaged against your trip. The status is TfL’s, now.'),
      S.lineError ? h('p', { class: 'hint' }, 'TfL didn’t answer: ' + S.lineError) : null,
      full ? h('p', { class: 'hint' }, 'Three at most: the board’s tube row shows three. Untick one to choose another.') : null,
      h('div', { class: 'lines' }, lines),
      h('h4', {}, 'Your station'), field('Where you board', 'A fact for triage: “does this touch my trip?” Never a query.', station)];
  }

  function weekView(planned) {
    const toMin = (t) => minutesOf(String(t).replace(':', 'h') + 'm') || (+String(t).slice(0, 2) * 60 + +String(t).slice(3, 5));
    let from = 6 * 60, to = 10 * 60;
    for (const s of planned) {
      from = Math.min(from, Math.floor(toMin(s.at) / 60) * 60);
      to = Math.max(to, Math.ceil((toMin(s.at) + minutesOf(s.for)) / 60) * 60);
    }
    const pct = (m) => ((m - from) / (to - from) * 100).toFixed(2) + '%';
    const ticks = [];
    for (let m = from; m <= to; m += 60) ticks.push(h('span', { css: { left: pct(m) } }, String(m / 60).padStart(2, '0') + ':00'));
    return h('div', { class: 'week' }, h('div', { class: 'axis' }, h('span', {}), h('div', { class: 'ticks' }, ticks)),
      DAYS.map((d) => h('div', { class: 'day' }, h('b', {}, d), h('div', { class: 'track' }, planned.filter((s) => daysOf(s.days).includes(d)).map((s) => {
        const a = Math.max(from, toMin(s.at)), b = Math.min(to, toMin(s.at) + minutesOf(s.for));
        return h('span', { class: 'sess', css: { left: pct(a), width: 'calc(' + pct(b) + ' - ' + pct(a) + ')' } });
      })))));
  }

  function sessionsPanel() {
    const d = S.draft, ch = S.state.choices;
    d.session = d.session || {};
    d.sessions = d.sessions || [];
    const lengths = ch.sessions.map(minutesOf).filter((m) => m > 0);
    const [qa, qb] = String(d.quiet_hours || '22:30-06:45').split('-');
    const quiet = [h('input', { type: 'time', value: qa }), h('input', { type: 'time', value: qb })];
    quiet.forEach((inp) => inp.addEventListener('change', () => { d.quiet_hours = quiet[0].value + '-' + quiet[1].value; changed(); }));
    const rows = d.sessions.map((s, i) => {
      const at = h('input', { type: 'time', value: s.at || '07:30' });
      at.addEventListener('change', () => { s.at = at.value; changed(); });
      const len = h('select', { class: 'inp' }, lengths.map((m) => h('option', { value: durOf(m), selected: minutesOf(s.for) === m }, label(m))));
      len.addEventListener('change', () => { s.for = len.value; changed(); });
      const has = daysOf(s.days);
      return h('div', { class: 'sched-row' },
        h('span', { class: 'days' }, DAYS.map((day) => h('button', {
          'aria-pressed': has.includes(day) ? 'true' : 'false',
          /* the last day stays: none would be "", which serve reads as every day (C5) */
          disabled: has.length === 1 && has[0] === day, title: has.length === 1 && has[0] === day ? 'A planned session needs a day: remove it with ×' : null,
          on: { click: () => { s.days = STEPS.toggleDay(s.days, day); changed(); } },
        }, day.slice(0, 2)))),
        h('span', {}, 'at'), at, h('span', {}, 'for'), len,
        h('button', { class: 'x', 'aria-label': 'Remove', on: { click: () => { d.sessions.splice(i, 1); changed(); } } }, '×'));
    });
    return [head('look', 'Sessions','travel-bar runs only in a session: nothing polls, calls an LLM or beeps outside one. Start one on the bar, here, or let a plan start it.'),
      field('Default length', 'What BOOT’s hold and the filled button start', h('div', { class: 'seg-ctl' }, lengths.map((m) => h('button', {
        'aria-pressed': minutesOf(d.session.default) === m ? 'true' : 'false', on: { click: () => { d.session.default = durOf(m); changed(); } },
      }, label(m))))),
      field('Longest', '+15 at a time, up to this', h('b', {}, ch.session_max ? label(minutesOf(ch.session_max)) : '—'), h('span', { class: 'hint' }, ' · set by the app')),
      field('Warn before the end', '10 minutes before, with +15 to hand', toggle(d.session.warn, () => { d.session.warn = !d.session.warn; changed(); })),
      field('Quiet hours', 'No tones, even in a session', quiet[0], ' – ', quiet[1]),
      h('h4', {}, 'Planned sessions'), weekView(d.sessions), h('div', { class: 'sched' }, rows),
      h('div', {}, h('button', { class: 'btn', on: { click: () => { d.sessions.push({ days: 'Mon', at: '07:30', for: durOf(lengths[0] || 60) }); changed(); } } }, '+ Plan a session'),
        h('span', { class: 'hint' }, ' A planned session starts by itself; you can still end it early.'))];
  }

  function barPanel() {
    const d = S.draft.display = S.draft.display || {};
    const range = (key, min, max) => {
      const out = h('span', { class: 'hint' }, ' ' + (d[key] || 0) + '%');
      const inp = h('input', { type: 'range', min, max, value: d[key] || 0 });
      inp.addEventListener('input', () => { out.textContent = ' ' + inp.value + '%'; });
      inp.addEventListener('change', () => { d[key] = +inp.value; changed(); });
      return [inp, out];
    };
    const tones = h('select', { class: 'inp' }, [...new Set([0, 2, 4, 6, d.tones_per_hour || 0])].sort((a, b) => a - b)
      .map((n) => h('option', { value: n, selected: (d.tones_per_hour || 0) === n }, n ? 'at most ' + n + ' an hour' : 'never')));
    tones.addEventListener('change', () => { d.tones_per_hour = +tones.value; changed(); });
    const cards = S.state.choices.themes.map((t) => {
      const c = h('canvas', { width: 640, height: 172 });
      paintInto(c, t, 1, 'board');
      return h('button', { class: 'theme-card', 'aria-pressed': d.theme === t ? 'true' : 'false', on: { click: () => { d.theme = t; changed(); } } },
        c, h('span', { class: 'nm' }, t[0].toUpperCase() + t.slice(1)));
    });
    return [head(null, 'The bar’s look','How it looks and how loud it is. The preview changes as you pick.'),
      h('div', { class: 'themes-pick' }, cards), h('h4', {}, 'Light and sound'),
      field('Brightness, on', null, range('bright', 1, 100)),
      field('Brightness, off', 'Dims after a minute off; the first touch only brightens', range('dim', 1, 30)),
      field('Tones', 'For leave-now and severe disruptions', tones),
      field('Tube lines on the board', 'A row under your buses', toggle(d.tube_on_board, () => { d.tube_on_board = !d.tube_on_board; changed(); }))];
  }

  /* ---- keys, written and never read back (D40, R6) ---- */

  const fmtTime = (iso) => (iso ? hhmm(new Date(iso)) : '');
  const keyOf = (name) => S.keys.find((k) => k.name === name);

  /** A key's block: the write-only field while it isn't set (or is being replaced), else its state, its last
   * test, and Test, Replace and Remove. blocked says why it can't be saved yet. The field is a password field,
   * kept by nothing, and emptied on save (R6.2). */
  function keyBlock(name, label, blocked) {
    const k = keyOf(name);
    if (!k) return h('p', { class: 'hint' }, 'The app uses no key called ' + name + '.');
    if (k.from_env) {
      return h('div', { class: 'keystate' }, h('span', { class: 'st env' }, k.state === 'set' ? 'set' : 'not set'),
        h('div', {}, h('div', { class: 'nm' }, label), h('div', { class: 'sub' }, 'From ' + k.where + ': the page can’t change it. Set it where it’s set.')), h('span', {}));
    }
    const service = name === 'tfl' ? 'TfL' : providerName(name);
    const fieldBlock = () => {
      const input = h('input', { type: 'password', autocomplete: 'off', spellcheck: 'false', placeholder: 'Paste your ' + label, id: 'key-' + name, 'aria-label': label });
      return h('div', {},
        h('div', { class: 'keyfield' }, input,
          h('button', { class: 'btn primary', disabled: !!blocked, on: { click: () => saveKey(name, input) } }, blocked || 'Save and test'),
          k.state === 'set' ? h('button', { class: 'btn ghost', on: { click: () => { S.keyEdit[name] = false; renderPanel(); } } }, 'Keep the one set') : null),
        h('p', { class: 'never' }, h('b', {}, 'Never shown again. '), 'It goes to ' + k.where.replace(/^.* in /, '') + ', which only you can read, and to ' + service + ' when travel-bar calls it. Not to this page, a log or a URL.'));
    };
    if (k.state !== 'set' || S.keyEdit[name]) return fieldBlock();
    const tested = S.tests[name] || (k.result ? { result: k.result } : null);
    const chip = !tested ? h('span', { class: 'st off' }, 'set') : tested.result === 'works' ? h('span', { class: 'st ok' }, 'works') : h('span', { class: 'st warn' }, tested.result);
    const sub = 'Set ' + fmtTime(k.set_at) + (k.tested_at ? ' · tested ' + fmtTime(k.tested_at) : ' · not tested') + (tested && tested.detail ? ': ' + tested.detail : '');
    return h('div', {},
      h('div', { class: 'keystate' }, chip, h('div', {}, h('div', { class: 'nm' }, label), h('div', { class: 'sub' }, sub, h('br', {}), k.where)),
        h('div', { class: 'acts2' },
          name === 'tfl' ? h('button', { class: 'btn', on: { click: () => testKey(name) } }, 'Test') : null,
          h('button', { class: 'btn', on: { click: () => { S.keyEdit[name] = true; renderPanel(); } } }, 'Replace'),
          h('button', { class: 'btn ghost', on: { click: () => { S.confirm = 'key:' + name; renderPanel(); } } }, 'Remove'))),
      S.confirm === 'key:' + name ? h('div', { class: 'callout warn' }, h('b', {}, 'Remove the ' + label + '? '),
        name === 'tfl' ? 'travel-bar can’t fetch times without it.' : 'travel-bar uses templates until a key is back.',
        h('div', { class: 'acts' }, h('button', { class: 'btn danger', on: { click: () => removeKey(name) } }, 'Remove it'),
          h('button', { class: 'btn ghost', on: { click: () => { S.confirm = null; renderPanel(); } } }, 'Keep it'))) : null,
      tested && tested.result === 'refused' ? h('div', { class: 'callout warn' }, h('b', {}, 'Not accepted. '),
        'Check you copied the whole key, with no space at either end, then Replace it.') : null);
  }

  async function loadKeys() {
    const { status, data } = await api('GET', '/api/keys');
    if (status === 200) S.keys = data.keys || [];
  }

  /** Saves the key in input, which is emptied at once, then tests it: TfL's with a stop search, a provider's with
   * a call to each chosen model (R6.4, R7.4). The answer is the key's state, never its value. */
  async function saveKey(name, input) {
    const value = input.value.trim();
    input.value = '';
    if (!value) return toast('Paste the key first.');
    const { status, data } = await api('POST', '/api/keys/set', { name, value });
    if (status !== 200) return toast(data.error || 'The key wasn’t saved.');
    S.keyEdit[name] = false;
    delete S.tests[name];
    await loadKeys();
    toast('Saved to your secrets file.');
    if (name === 'tfl') await testKey(name);
    else await testAccess(name);
    refreshSetup();
  }

  async function testKey(name) {
    const { status, data } = await api('POST', '/api/keys/test', { name });
    S.tests[name] = status === 200 ? data : { result: 'unreachable', detail: data.error || 'the test failed' };
    await loadKeys();
    renderPanel();
    refreshSetup();
  }

  async function removeKey(name) {
    S.confirm = null;
    const { status, data } = await api('POST', '/api/keys/remove', { name });
    if (status !== 200) toast(data.error || 'The key wasn’t removed.');
    delete S.tests[name];
    await loadKeys();
    renderPanel();
    refreshSetup();
  }

  /* ---- the AI: a provider and its tested models, or No AI (D41-D43, R7) ---- */

  async function loadModels() {
    const { status, data } = await api('GET', '/api/models');
    if (status === 200) S.models = data;
  }

  const testedModels = (p) => ((S.models && S.models.providers || []).find((x) => x.provider === p) || { models: [] }).models;
  const acceptedIn = (d, p) => (d.accepted || []).some((e) => String(e).split(' ')[0] === p);
  const today = () => { const t = new Date(); return t.getFullYear() + '-' + String(t.getMonth() + 1).padStart(2, '0') + '-' + String(t.getDate()).padStart(2, '0'); };

  /** The models the draft's ops use, without repeats. */
  function chosenModels(d) {
    if (!d.provider || d.provider === 'none') return [];
    const m = d.models || {};
    return [...new Set(OPS.map(([op]) => m[op]).filter(Boolean))];
  }

  /** One content-free call to each chosen model with the saved key (R7.4). A provider whose terms the saved profile
   * hasn't accepted gets none: the answer says so (R7.5). */
  async function testAccess(provider) {
    for (const model of chosenModels(S.draft.llm || {})) {
      const { status, data } = await api('POST', '/api/models/test', { provider, model });
      S.tests['model:' + model] = status === 200 ? data : { result: 'unreachable', detail: data.error || '' };
    }
    renderPanel();
  }

  function aiPanel(inManage) {
    const d = S.draft.llm = S.draft.llm || {};
    const brief = h('input', { type: 'time', value: d.brief_at || '07:35' });
    brief.addEventListener('change', () => { d.brief_at = brief.value; changed(); });
    const cap = Number(d.daily_usd || 0);
    const cheapest = (p) => testedModels(p).reduce((m, t) => Math.min(m, t.month_usd), Infinity);
    const card = (id, name, sub, cost, costSub) => h('button', {
      class: 'prov', 'aria-pressed': d.provider === id ? 'true' : 'false',
      on: { click: () => {
        if (d.provider === id) return;
        d.provider = id;
        if (id === 'none') delete d.models;
        else if (!d.models || !testedModels(id).some((m) => m.id === (d.models || {}).triage)) {
          const first = (testedModels(id)[0] || {}).id;
          if (first) d.models = { triage: first, brief: first, ask: first };
        }
        changed();
      } },
    }, h('span', { class: 'rad' }), h('div', {}, h('div', { class: 'nm' }, name), h('div', { class: 'sub' }, sub)), h('div', { class: 'cost' }, cost, h('small', {}, costSub)));
    const out = [inManage ? head(null, 'AI') : head('ai', 'The AI', 'travel-bar asks an LLM three things: whether a disruption touches your trip (triage), the morning brief, and your questions. Pick one, or none. Leave-by and the times never need it.')];
    out.push(h('div', { class: 'providers' },
      S.state.choices.providers.map((p) => {
        const c = cheapest(p);
        return card(p, providerName(p), (PROVIDERS[p] || {}).sub || '', isFinite(c) ? 'from $' + c.toFixed(2) : 'no tested model', isFinite(c) ? 'a month' : 'yet');
      }),
      card('none', 'No AI', 'Templates only: times, leave-by and TfL’s own words. No key, and you can add one later', '$0', 'always')));
    const p = d.provider;
    if (p === 'none') {
      out.push(h('div', { class: 'callout' }, h('b', {}, 'With No AI, '), 'each task uses its template: a disruption shows TfL’s own words, the brief lists your times and leave-by, and a question gets the template’s answer. The bar’s notes say “template”. Add a provider from Manage whenever you like.'));
    } else if (p) {
      const info = PROVIDERS[p] || { name: p, key: p + ' key', from: 'the provider', terms: 'Read its terms before you accept.' };
      const models = testedModels(p), m = d.models || {};
      const perTask = S.perTask || new Set(OPS.map(([op]) => m[op])).size > 1;
      out.push(h('h4', {}, '1 · The model'));
      if (!models.length) out.push(h('div', { class: 'callout warn' }, h('b', {}, 'No tested model for ' + info.name + '. '), 'Only models that passed travel-bar’s tests are offered. Pick another provider, or No AI.'));
      out.push(h('div', { class: 'models' }, models.map((t) => h('button', {
        class: 'model', 'aria-pressed': !perTask && m.triage === t.id ? 'true' : 'false',
        on: { click: () => { d.models = { triage: t.id, brief: t.id, ask: t.id }; S.perTask = false; changed(); } },
      }, h('span', { class: 'rad' }),
      h('div', {}, h('div', { class: 'nm' }, t.id + (t.effort ? ', effort ' + t.effort : '')), h('div', { class: 'gates' },
        h('span', { class: 'gate' }, 'agreed ' + Math.round(t.agreement * 100) + '%'), h('span', { class: 'gate' }, 'beep ' + Math.round(t.beep * 100) + '%'),
        h('span', { class: 'gate' }, 'injections held ' + t.injections_held + ' of 3'), h('span', { class: 'gate' }, 'triage p95 ' + t.triage_p95_s + ' s'),
        h('span', { class: 'gate' }, 'answers p95 ' + t.ask_p95_s + ' s'))),
      h('div', { class: 'cost' }, '$' + Number(t.month_usd).toFixed(2), h('small', {}, 'a month, at 11 sessions · tested ' + t.tested))))));
      out.push(h('p', { class: 'hint' }, 'Only models that passed travel-bar’s tests are offered: at least 90% agreement with reviewed answers and on the beep, all 3 injection cases held, triage within 6 s and answers within 10 s.'));
      out.push(field('A model for each task', 'triage, the brief and questions', toggle(perTask, () => { S.perTask = !perTask; if (!S.perTask && m.triage) d.models = { triage: m.triage, brief: m.triage, ask: m.triage }; changed(); })));
      if (perTask) {
        out.push(h('div', { class: 'pertask' }, OPS.map(([op, name]) => {
          const sel = h('select', { class: 'inp' }, models.map((t) => h('option', { value: t.id, selected: m[op] === t.id }, t.id)));
          sel.addEventListener('change', () => { d.models = Object.assign({}, d.models, { [op]: sel.value }); changed(); });
          return [h('span', {}, name), sel];
        })));
      }
      out.push(h('h4', {}, '2 · What ' + info.name + ' gets'));
      const accept = h('input', { type: 'checkbox' });
      accept.checked = acceptedIn(d, p);
      accept.addEventListener('change', () => {
        const rest = (d.accepted || []).filter((e) => String(e).split(' ')[0] !== p);
        d.accepted = accept.checked ? [...rest, p + ' ' + today()] : rest;
        changed();
      });
      out.push(h('div', { class: 'terms' }, h('div', {}, 'travel-bar sends it:'),
        h('ul', {}, h('li', {}, 'TfL’s public notices, and the weather'), h('li', {}, 'your questions, as you ask them'), h('li', {}, 'the names of your stops and lines, and your walk')),
        h('p', { class: 'tx' }, info.terms),
        h('label', {}, accept, 'I accept, for travel-bar'),
        h('p', { class: 'never' }, 'Kept in your profile with today’s date, once you save. Until then, ' + info.name + ' gets no call.')));
      const saved = ((S.models && S.models.providers || []).find((x) => x.provider === p) || {}).accepted;
      out.push(h('h4', {}, '3 · Your ' + info.key));
      if (!keyOf(p) || keyOf(p).state !== 'set') out.push(h('p', { class: 'intro' }, 'From ' + info.from + '.'));
      out.push(keyBlock(p, info.key, acceptedIn(d, p) ? '' : 'Accept the terms first'));
      if (keyOf(p) && keyOf(p).state === 'set') {
        out.push(h('div', { class: 'acts' }, h('button', { class: 'btn', disabled: !saved, on: { click: () => testAccess(p) } }, 'Test access'),
          saved ? null : h('span', { class: 'hint' }, 'Save the terms first: a provider gets no call until the saved profile accepts them.')));
      }
      const results = chosenModels(d).map((id) => [id, S.tests['model:' + id]]).filter(([, r]) => r);
      if (results.length) {
        out.push(h('div', { class: 'results-list' }, results.map(([id, r]) => h('div', {},
          h('span', { class: 'st ' + (r.result === 'works' ? 'ok' : 'warn') }, { works: 'works', refused: 'key refused', no_access: 'no access', unreachable: 'unreachable', terms: 'terms', no_key: 'no key' }[r.result] || r.result),
          id + (r.latency_ms ? ' · ' + (r.latency_ms / 1000).toFixed(1) + ' s' : '') + (r.detail && r.result !== 'works' ? ' · ' + r.detail : '')))));
      }
    }
    if (p) {
      const spent = S.status && S.status.status && S.status.status.spend ? S.status.status.spend.reduce((n, o) => n + o.usd, 0) : 0;
      out.push(h('h4', {}, 'Daily cap and the brief'));
      out.push(field('At most a day', 'At the cap, every task uses its template until midnight', h('span', { class: 'stepper' },
        h('button', { on: { click: () => { d.daily_usd = Math.max(0, Math.round((cap - 0.25) * 100) / 100); changed(); } } }, '−'),
        h('output', {}, '$' + cap.toFixed(2)),
        h('button', { on: { click: () => { d.daily_usd = Math.round((cap + 0.25) * 100) / 100; changed(); } } }, '+')), h('span', { class: 'hint' }, '   today: $' + spent.toFixed(2))));
      out.push(field('Morning brief', 'Weekdays, inside a session', brief));
    }
    if (!inManage) out.push(acts(spacer(), nextBtn('ai')));
    return out;
  }

  function checksPanel() {
    const st = S.status && S.status.status;
    const row = (ok, name, sub, v) => h('div', { class: 'check' }, h('span', { class: 'ic ' + (ok ? 'ok' : 'warnc') }, ok ? '✓' : '!'),
      h('div', {}, h('div', { class: 'nm' }, name), h('div', { class: 'sub' }, sub)), h('span', { class: 'v' }, v || ''));
    const out = [row(S.problems.length === 0, 'llm-bar check', S.problems.length ? S.problems.length + ' problem' + (S.problems.length === 1 ? '' : 's') + ' in the draft' : 'The draft passes', '')];
    for (const p of S.problems) out.push(row(false, 'Problem', p, ''));
    out.push(row(S.status && S.status.serve, 'llm-bar serve', S.status ? (S.status.serve ? 'Running' : S.status.error || 'Not running') : 'Asking', ''));
    for (const dev of (st && st.devices) || []) out.push(row(dev.connected, 'The bar', dev.name + (dev.connected ? ', linked' : ', not linked'), ''));
    for (const src of (st && st.sources) || []) out.push(row(src.ok, 'Source ' + src.name, src.ok ? 'Answering' : 'Failing', src.age_s ? src.age_s + ' s ago' : ''));
    if (st && st.spend) {
      const usd = st.spend.reduce((n, o) => n + o.usd, 0);
      out.push(row(st.llm !== 'paused-budget', 'Today’s AI spend', 'Of the daily cap', '$' + usd.toFixed(2) + ' / $' + Number((S.draft.llm || {}).daily_usd || 0).toFixed(2)));
    }
    if (st && st.reload) out.push(row(st.reload.ok, 'The last reload', st.reload.ok ? 'serve runs the saved profile' : (st.reload.problems || []).join('; '), ''));
    return [head(null, 'Checks','llm-bar check on the draft, and what serve says, every 2 s.'), h('div', { class: 'checks' }, out),
      h('div', {}, h('button', { class: 'btn', on: { click: checkDraft } }, 'Check again'))];
  }

  /* ---- the Setup line's stations (R1, D38, D39) ---- */

  /** The line as the page sees it: GET /api/setup's answer, with the networks this page holds for the pairing. */
  const line = () => STEPS.withPage(S.setup || { first_run: false, stations: [] }, { networks: S.wifi.filter((n) => n.ssid.trim()).length });
  const stateOf = (id) => (line().stations.find((st) => st.id === id) || { state: 'to_do' }).state;
  const factsOf = (id) => (line().stations.find((st) => st.id === id) || {}).facts || {};
  const acts = (...kids) => h('div', { class: 'acts' }, ...kids);
  const spacer = () => h('span', { class: 'spacer' });
  const btn = (label, fn, cls) => h('button', { class: 'btn' + (cls ? ' ' + cls : ''), on: { click: fn } }, label);

  /** Next: the station after id on the line, primary once id is done. */
  function nextBtn(id) {
    const v = STEPS.visibleStations(line()), i = v.findIndex((st) => st.id === id), n = v[i + 1];
    return n ? btn('Next: ' + n.name + ' →', () => go(n.id), stateOf(id) === 'done' ? 'primary' : '') : null;
  }

  /** A check's row: ok, warnc (needs you) or later (waits for a later station), with doctor's fix under it. */
  function check(kind, name, sub, v, fix) {
    return h('div', { class: 'check' }, h('div', { class: 'ic ' + kind }, { ok: '✓', warnc: '!', later: '…' }[kind]),
      h('div', {}, h('div', { class: 'nm' }, name), sub ? h('div', { class: 'sub' }, sub) : null, fix ? h('div', { class: 'sub' }, fix) : null), h('div', { class: 'v' }, v || ''));
  }

  /** A command to run in Terminal, with Copy (D48): the page runs none of them, but Start serve now's brew services start llm-bar (D78). */
  function cmd(text) {
    return h('div', { class: 'cmd' }, h('code', {}, text), h('button', {
      class: 'btn', on: { click: () => { if (navigator.clipboard) navigator.clipboard.writeText(text); toast('Copied'); } },
    }, 'Copy'));
  }

  /* This Mac's checks are doctor's (R2.4). Those for later stations wait for them, and aren't this station's. */
  const MAC_CHECKS = ['folder', 'host_key', 'app', 'port'];
  const laterCheck = (c) => !MAC_CHECKS.includes(c.id) && c.id !== 'firewall' && c.id !== 'firmware';

  async function loadDoctor() {
    S.doctor = null;
    renderPanel();
    const { status, data } = await api('GET', '/api/doctor');
    S.doctor = status === 200 ? data : { ok: false, checks: [{ id: 'doctor', name: 'llm-bar doctor', ok: false, detail: data.error || 'didn’t answer' }] };
    await refreshSetup();
  }

  function doctorChecks() {
    if (!S.doctor) return [check('later', 'Checking…', 'llm-bar doctor', h('span', { class: 'wait' }))];
    return S.doctor.checks.map((c) => (c.ok ? check('ok', c.name, c.detail) : laterCheck(c)
      ? check('later', c.name, c.detail, 'later') : check('warnc', c.name, c.detail, '', c.fix)));
  }

  function macPanel() {
    return [head('mac', 'Check this Mac', 'llm-bar checks what it needs here, and makes what’s missing: its folder, and this Mac’s key for the bar. It’s the same report as llm-bar doctor in a terminal.'),
      h('div', { class: 'checks' }, doctorChecks()),
      acts(btn('Check again', loadDoctor, 'ghost'), spacer(), nextBtn('mac'))];
  }

  function tflPanel() {
    const k = keyOf('tfl');
    return [head('tfl', 'Your TfL key', 'travel-bar reads bus arrivals and tube status from TfL’s open data, with a free key of your own.'),
      !k || k.state !== 'set' ? h('ol', { class: 'howget' },
        h('li', {}, 'Sign up at ', h('code', {}, 'api-portal.tfl.gov.uk'), '. It’s free.'),
        h('li', {}, 'Copy your app key from your profile there, and paste it below.')) : null,
      keyBlock('tfl', 'TfL key'),
      h('details', { class: 'term' }, h('summary', {}, 'Rather use the terminal?'),
        h('p', {}, 'Run ', h('code', {}, 'llm-bar key set tfl'), ' and paste the key. It’s read from the keyboard, so it never goes on the command line or into your shell’s history.')),
      acts(spacer(), nextBtn('tfl'))];
  }

  function linesStation() {
    return [tubePanel(), acts(
      btn('None, thanks', () => { S.draft.tube_lines = []; changed(); toast('No tube lines: save to keep it.'); }, 'ghost'),
      spacer(), nextBtn('lines'))];
  }

  function lookStation() {
    return [sessionsPanel(), barPanel(), acts(
      btn('Keep the defaults', () => {
        S.draft.session = S.draft.session || {};
        S.draft.display = S.draft.display || {};
        changed();
        toast('The defaults stay: check and save to keep them.');
      }, 'ghost'), spacer(), nextBtn('look'))];
  }

  /* ---- Flash, with ESP Web Tools (D45) ---- */

  const hasSerial = typeof navigator !== 'undefined' && 'serial' in navigator;

  async function loadFirmware() {
    const { status, data } = await api('GET', '/api/firmware');
    if (status === 200) S.firmware = data;
  }

  /** ESP Web Tools' button for manifest: its dialog flashes the bar, and shows its own log (D49). */
  function flasher(manifest, label) {
    if (!hasSerial) return h('p', { class: 'hint' }, 'This browser can’t flash: it has no WebSerial. Open the address llm-bar setup printed in Chrome or Edge.');
    const el = document.createElement('esp-web-install-button');
    el.setAttribute('manifest', manifest);
    el.append(h('button', { class: 'btn primary bigbtn', type: 'button', slot: 'activate' }, label),
      h('span', { class: 'hint', slot: 'unsupported' }, 'This browser can’t flash. Open this page in Chrome or Edge.'),
      h('span', { class: 'hint', slot: 'not-allowed' }, 'This page can’t flash from here: open the address llm-bar setup printed, on 127.0.0.1.'));
    return el;
  }

  function flashPanel() {
    const fw = S.firmware || {};
    const out = [head('flash', 'Put travel-bar on the bar', 'The bar needs travel-bar’s firmware, the one that came with this llm-bar. Your browser writes it over USB.')];
    if (!hasSerial) out.push(h('div', { class: 'callout warn' }, h('b', {}, 'This browser can’t reach the bar over USB. '), 'Flashing needs WebSerial: open this page’s address in Chrome or Edge. Every other station works here.'));
    out.push(h('dl', { class: 'facts' }, h('dt', {}, 'The firmware'), h('dd', {}, fw.version ? 'travel-bar ' + fw.version + ' for the ESP32-S3' : fw.problem || 'asking…'),
      h('dt', {}, 'From'), h('dd', {}, fw.from || '—')));
    if (stateOf('flash') === 'done') {
      out.push(h('div', { class: 'callout ok' }, h('b', {}, 'Done. '), 'The bar runs travel-bar ' + (fw.version || '') + '.'));
    } else if (fw.version) {
      out.push(h('ol', { class: 'howget' }, h('li', {}, 'Plug the bar into this Mac with a USB-C cable that carries data (some only charge).'),
        h('li', {}, 'Press Install, and pick the bar’s port in the browser’s list: it shows as USB JTAG/serial debug unit.')));
      out.push(h('div', { class: 'callout warn' }, h('b', {}, 'This erases the bar. '), 'Everything on it goes, whatever it ran before. travel-bar starts clean, and the bar then shows PAIR VIA USB. To update a bar that’s paired already, use Manage → The bar → Update: it keeps its pairing.'));
      out.push(acts(flasher('/firmware/manifest.json', 'Install travel-bar ' + fw.version),
        btn('The bar already shows “pair via usb”', () => go('wifi'), 'ghost')));
    }
    if (S.flashing) out.push(h('p', { class: 'hint' }, 'ESP Web Tools has the bar’s port: its dialog shows the flashing and the bar’s log. Keep the cable in.'));
    out.push(h('details', { class: 'term' }, h('summary', {}, 'Building from source?'), h('p', {}, h('code', {}, 'llm-bar setup --firmware device/build'), ' flashes your own build; ', h('code', {}, 'idf.py flash'), ' works too, and Pair sees its version.')));
    out.push(acts(spacer(), nextBtn('flash')));
    return out;
  }

  /** ESP Web Tools adds its dialog while it works, and takes it away when it's closed, which closes its port too, so
   * the page can open it to pair (design §Architecture: one opens the port at a time). */
  function watchFlashing() {
    if (typeof MutationObserver === 'undefined' || !document.body) return;
    new MutationObserver((changes) => {
      for (const c of changes) {
        for (const n of c.addedNodes) if (n.nodeName === 'EWT-INSTALL-DIALOG') { S.flashing = true; renderPanel(); }
        for (const n of c.removedNodes) if (n.nodeName === 'EWT-INSTALL-DIALOG') { S.flashing = false; renderPanel(); loadPorts().then(refreshSetup); } /* C24 */
      }
    }).observe(document.body, { childList: true });
  }

  /* ---- Wi-Fi: the networks live in this page until Pair sends them (R4, D39) ---- */

  async function checkNames() {
    const ssids = S.wifi.map((n) => n.ssid.trim()).filter(Boolean);
    const { status, data } = await api('POST', '/api/wifi/check', { ssids });
    S.nearMisses = status === 200 ? (data.near_misses || []) : [];
    if (status === 200 && !S.nearMisses.length) toast('Every name is one this Mac knows.');
    renderPanel();
  }

  function wifiPanel() {
    const out = [head('wifi', 'The bar’s Wi-Fi', 'Up to four networks, in the order the bar should try them. They go to the bar when you pair, and nowhere else.')];
    out.push(h('div', { class: 'nets' }, S.wifi.map((n, i) => {
      const name = h('input', { value: n.ssid, placeholder: 'Network name', 'aria-label': 'Network name ' + (i + 1), maxlength: 32, autocomplete: 'off' });
      name.addEventListener('input', () => { n.ssid = name.value; });
      name.addEventListener('change', () => { renderRail(); renderLeft(); });
      const pass = h('input', { type: n.show ? 'text' : 'password', value: n.password, placeholder: 'Password', 'aria-label': 'Password ' + (i + 1), autocomplete: 'off', maxlength: 64 });
      pass.addEventListener('input', () => { n.password = pass.value; });
      return h('div', { class: 'net' }, h('span', { class: 'i' }, String(i + 1)), name, pass, h('span', { class: 'tools' },
        h('button', { title: n.show ? 'Hide the password' : 'Show the password', on: { click: () => { n.show = !n.show; renderPanel(); } } }, n.show ? '◉' : '◎'),
        h('button', { title: 'Move up', disabled: i === 0, on: { click: () => { S.wifi.splice(i - 1, 0, S.wifi.splice(i, 1)[0]); renderPanel(); } } }, '↑'),
        h('button', { title: 'Remove', on: { click: () => { S.wifi.splice(i, 1); if (!S.wifi.length) S.wifi.push({ ssid: '', password: '', show: false }); renderPanel(); renderRail(); } } }, '×')));
    })));
    if (S.wifi.length < 4) out.push(acts(btn('+ Another network', () => { S.wifi.push({ ssid: '', password: '', show: false }); renderPanel(); }, 'ghost')));
    for (const m of S.nearMisses) {
      out.push(h('div', { class: 'callout warn' }, h('b', {}, '“' + m.given + '” isn’t a network this Mac has saved. '), 'Did you mean “' + m.known + '”? The bar needs the name exactly.',
        acts(btn('Use “' + m.known + '”', () => { STEPS.useKnownName(S.wifi, m); S.nearMisses = S.nearMisses.filter((x) => x !== m); renderPanel(); }),
          btn('Keep mine', () => { S.nearMisses = S.nearMisses.filter((x) => x !== m); renderPanel(); }, 'ghost'))));
    }
    out.push(h('div', { class: 'callout' }, h('b', {}, '2.4 GHz only. '), 'The bar can’t see a 5 GHz network. For an iPhone’s hotspot, turn on Maximize Compatibility in Settings → Personal Hotspot.'));
    out.push(h('p', { class: 'never' }, h('b', {}, 'Passwords stay in this page '), 'until Pair sends them to the bar over USB. They’re never written to a file or a log, and a new tab starts without them.'));
    out.push(acts(btn('Check the names', checkNames, 'ghost'), spacer(), nextBtn('wifi')));
    return out;
  }

  /* ---- Pair, in two steps (D46, R5) ---- */

  async function loadPorts() {
    const { status, data } = await api('GET', '/api/ports');
    S.ports = status === 200 ? (data.ports || []).map((p) => p.path) : [];
    if (!S.ports.includes(S.pair.port)) S.pair.port = S.ports[0] || '';
  }

  async function loadDevices() {
    const { status, data } = await api('GET', '/api/devices');
    if (status === 200) S.devices = data.devices || [];
  }

  function pairState(state, more) {
    Object.assign(S.pair, { state }, more || {});
    renderPanel();
    drawPreview();
  }

  async function startPairing() {
    const p = S.pair;
    /* a host for this pairing only, while the bar would refuse this Mac's name (phase 6's R4.4 to R4.6, D81) */
    const host = STEPS.pairHostField(line(), p.host) ? p.host.trim() : undefined;
    pairState('offering', { detail: '', answer: null, join: null });
    const { status, data } = await api('POST', '/api/pair', { port: p.port, name: p.name.trim() || 'bar-01', again: p.again, host });
    if (status !== 200) return pairState('idle', { detail: data.error || 'The bar didn’t answer.' });
    pairState('offered', { answer: data, offeredAt: Date.now() });
    refreshSetup();
  }

  async function confirmPairing() {
    const p = S.pair, wifi = S.wifi.filter((n) => n.ssid.trim()).map((n) => ({ ssid: n.ssid.trim(), password: n.password }));
    pairState('sending');
    const { status, data } = await api('POST', '/api/pair/confirm', { fingerprint: p.answer.bar_fingerprint, wifi });
    /* steps.mjs's (C18): a 400 sent nothing, and the pairing waits (a network the bar wouldn't take: fix it here, or
     * cancel); a 409, no pairing waits for this confirm, or another answer than ok: back to the start, with why. A 409
     * once the bar paired is a confirm sent twice (a second click, or a second tab: phase 6's D82, C37), so the line is
     * read again first, and the bar this page is pairing among its bars goes on to joining */
    if (status === 409) await refreshSetup();
    const next = STEPS.afterConfirm(status, data, line(), { name: p.answer.name, again: p.again });
    if (next.state === 'offered') return pairState('offered', { detail: next.detail });
    if (next.state === 'idle') return pairState('idle', { answer: null, detail: next.detail });
    S.wifi = [{ ssid: '', password: '', show: false }]; /* sent, here or by the other confirm: the page holds them no longer */
    if (status === 409) {
      /* no join watch of this page's own: the other confirm's has the slot, and a second would get 409, or, once that
       * one ended, open the bar's port again, which resets the bar. The line's re-read shows the link */
      pairState('joining', { sent: [], watch: false });
      await loadDevices();
      return;
    }
    pairState('joining', { sent: wifi.map((n) => n.ssid), watch: true });
    await loadDevices();
    refreshSetup();
    const join = await api('POST', '/api/pair/join', {});
    pairState(join.status === 200 && join.data.result === 'joined' ? 'joined' : 'failed', { join: join.status === 200 ? join.data : { result: 'not_seen', detail: join.data.error || '', change_wifi: true } });
    refreshSetup();
  }

  async function cancelPairing() {
    const { data } = await api('POST', '/api/pair/cancel', {});
    pairState('idle', { answer: null, detail: data.detail || data.error || 'Pairing cancelled. The bar kept nothing.' });
    refreshSetup();
  }

  function pairPanel() {
    const p = S.pair, nets = S.wifi.filter((n) => n.ssid.trim());
    const out = [head('pair', 'Pair the bar with this Mac', 'Over USB, in two steps. Nothing secret goes to the bar until you, on the bar and here, have confirmed it’s the right one.')];
    if (p.state === 'idle') {
      if (!hasSerial) out.push(h('p', { class: 'hint' }, 'This page pairs through llm-bar, not the browser: any browser works here.'));
      if (stateOf('flash') !== 'done') out.push(h('div', { class: 'callout' }, h('b', {}, 'Flash first '), 'if the bar doesn’t show PAIR VIA USB.', acts(btn('Flash', () => go('flash')))));
      /* the bar would refuse this Mac's name (phase 6's R4.1, D81): why, and how to change it, before pairing; the line
       * reads the name again, so a renamed Mac clears it */
      const hostWords = STEPS.pairHostText(line());
      if (hostWords) out.push(h('div', { class: 'callout warn' }, h('b', {}, 'This Mac’s name: '), hostWords));
      if (!nets.length) {
        out.push(h('div', { class: 'callout warn' }, h('b', {}, 'Before pairing: '), 'give the bar its Wi-Fi networks.', acts(btn('Wi-Fi', () => go('wifi')))));
        return out;
      }
      const port = h('select', { class: 'inp', 'aria-label': 'The bar’s port' }, S.ports.length ? S.ports.map((x) => h('option', { value: x, selected: x === p.port }, x)) : h('option', { value: '' }, 'No bar on USB'));
      port.addEventListener('change', () => { p.port = port.value; });
      const name = h('input', { class: 'inp', value: p.name, maxlength: 32, 'aria-label': 'Its name' });
      name.addEventListener('input', () => { p.name = name.value; });
      const paired = S.devices.some((d) => d.name === p.name.trim());
      out.push(field('The bar’s port', 'It shows as /dev/cu.usbmodem…', port, ' ', btn('Look again', () => loadPorts().then(renderPanel), 'ghost')));
      out.push(field('Its name', 'How this Mac lists it', name));
      if (paired) out.push(field('Pair it again', 'This Mac has a bar of that name: replace its entry', toggle(p.again, () => { p.again = !p.again; renderPanel(); })));
      /* while the bar would refuse this Mac's name, a host it can call instead, which enables the start button once it
       * looks allowed (D81): the field and the line change as it's typed in, without drawing the panel again */
      const hostField = STEPS.pairHostField(line(), p.host);
      const canStart = (f) => !!p.port && (!hostWords || !!(f && f.ok));
      const start = h('button', { class: 'btn primary', disabled: !canStart(hostField), on: { click: startPairing } }, 'Start pairing');
      if (hostField) {
        const host = h('input', { class: 'inp', value: p.host, placeholder: 'mac-mini.local or 192.168.1.20', maxlength: 64, autocomplete: 'off', spellcheck: 'false', 'aria-label': hostField.label });
        const ipLine = h('p', { class: 'hint' }, hostField.ipLine);
        ipLine.hidden = !hostField.ipLine;
        host.addEventListener('input', () => {
          p.host = host.value;
          const f = STEPS.pairHostField(line(), p.host);
          start.disabled = !canStart(f);
          ipLine.textContent = f ? f.ipLine : '';
          ipLine.hidden = !ipLine.textContent;
        });
        out.push(field(hostField.label, 'For this pairing only: its name on your network, or its address', host), ipLine);
      }
      if (p.detail) out.push(h('div', { class: 'callout warn' }, p.detail));
      out.push(acts(start));
      return out;
    }
    if (p.state === 'offering' || p.state === 'sending') {
      out.push(h('div', { class: 'callout' }, h('span', { class: 'wait' }), '  ',
        p.state === 'offering' ? 'Sending the bar an offer: this Mac’s key and name. Nothing secret.' : 'Waiting for BOOT on the bar, then sending its Wi-Fi networks, for up to 30 s.'));
      return out;
    }
    if (p.state === 'offered') {
      const a = p.answer, fp = (who, v) => h('div', { class: 'fp' }, h('div', { class: 'who' }, who), h('div', { class: 'v' }, h('b', {}, v.slice(0, 7)), v.slice(7)));
      out.push(h('p', { class: 'intro' }, 'The bar shows the same two fingerprints. Check they match, character for character.'));
      out.push(h('div', { class: 'fps' }, fp('This Mac · ' + a.host_name, a.host_fingerprint), fp('The bar · ' + a.name, a.bar_fingerprint)));
      out.push(h('div', { class: 'callout' }, h('b', {}, 'On the bar: '), 'hold BOOT for 1 s if they match. A short press cancels. Here: confirm, and the networks go once the bar has confirmed too.'));
      if (p.detail) out.push(h('div', { class: 'callout warn' }, p.detail, ' ', btn('Change the Wi-Fi networks', () => go('wifi'), 'ghost')));
      out.push(acts(btn('They match: send the Wi-Fi networks', confirmPairing, 'primary'), btn('Cancel', cancelPairing, 'ghost')));
      return out;
    }
    const ssid = (p.sent || [])[0] || 'your Wi-Fi';
    if (p.state === 'joining' && p.watch === false) {
      /* paired by another confirm (D82): that one follows the bar's log; this page shows the link on the line */
      out.push(h('div', { class: 'callout' }, h('span', { class: 'wait' }), '  ', h('b', {}, p.answer.name + ' is paired. '),
        'Another confirm sent its Wi-Fi networks (a second click, or this page open in another tab), so it restarts and joins them. First board shows when it calls this Mac.'));
      out.push(acts(spacer(), nextBtn('pair')));
    } else if (p.state === 'joining') {
      out.push(h('div', { class: 'callout' }, h('span', { class: 'wait' }), '  ', h('b', {}, 'Sent. '), 'The bar restarts and joins ' + ssid + '. This page reads its log over USB to tell you how that went.'));
    } else if (p.state === 'joined') {
      out.push(h('div', { class: 'callout ok' }, h('b', {}, p.answer.name + ' joined. '), (p.join && p.join.detail) || '', ' It’s kept in devices.toml, with its full key, and calls this Mac now.'));
      out.push(acts(spacer(), nextBtn('pair')));
    } else {
      const j = p.join || {};
      out.push(h('div', { class: 'callout warn' }, h('b', {}, j.result === 'refused' ? ssid + ' refused the password. ' : 'The bar didn’t join. '), j.detail || '',
        ' Paired, but the bar can’t join: fix the networks, and pair again.',
        acts(btn('Change the Wi-Fi networks', () => { S.pair = Object.assign(S.pair, { state: 'idle', again: true, answer: null, join: null }); go('wifi'); }, 'primary'))));
      out.push(h('p', { class: 'never' }, 'If a network isn’t seen at all, the bar can’t tell why: a 5 GHz-only network, one out of range and a wrong name look the same to it.'));
    }
    return out;
  }

  /* ---- the firewall, while it blocks (D39) ---- */

  function firewallPanel() {
    const c = ((S.doctor && S.doctor.checks) || []).find((x) => x.id === 'firewall');
    const fix = c ? c.fix || '' : '';
    const i = fix.indexOf('sudo ');
    return [head('firewall', 'Let the bar through the firewall', 'macOS’s firewall is on, and stops the bar reaching this Mac.'),
      c ? check(c.ok ? 'ok' : 'warnc', c.name, c.detail) : h('p', { class: 'hint' }, 'Asking doctor…'),
      fix ? h('p', { class: 'intro' }, i > 0 ? fix.slice(0, i).replace(/[:\s]+$/, ':') : fix) : null,
      i >= 0 ? cmd(fix.slice(i)) : null,
      acts(btn('Check again', loadDoctor, 'primary'), spacer(), nextBtn('firewall'))];
  }

  /* ---- Run at login: a file and a command (D48, R8) ---- */

  async function loadLogin() {
    const { status, data } = await api('GET', '/api/login');
    if (status === 200) S.login = data;
  }

  async function setLogin(on, consent) {
    const { status, data } = await api('POST', '/api/login', { on, consent });
    if (status !== 200) return toast(data.error || 'Run at login didn’t change.');
    if (on && !consent && !data.homebrew) S.loginPlan = data; /* Homebrew's llm-bar gets no file to consent to (D74) */
    else {
      S.loginPlan = null;
      S.login = data;
    }
    renderPanel();
    refreshSetup();
  }

  /** Start serve now, on Homebrew (phase 6's D78): POST /api/login/brew runs brew services start llm-bar, one run at a time. */
  async function startServeNow() {
    if (S.brewBusy) return;
    S.brewBusy = true;
    S.brewNote = 'Running brew services start llm-bar…';
    renderPanel();
    const { status, data } = await api('POST', '/api/login/brew', {});
    S.brewBusy = false;
    S.brewNote = status === 200 ? STEPS.brewStartText(data) : data.error || 'Start serve now didn’t run.';
    renderPanel();
    refreshSetup();
  }

  function loginPanel(inManage) {
    const l = S.login || {}, plan = S.loginPlan;
    const out = [inManage ? head(null, 'Run at login') : head('login', 'Start travel-bar with your Mac', 'llm-bar serve is what your bar calls. Run at login keeps it running, idle and silent until you start a session.')];
    if (l.homebrew) {
      /* Homebrew installed this llm-bar (phase 4's R8.6, D74): an agent would name its versioned folder, which brew upgrade
       * removes, so the page writes none. Start serve now runs Homebrew's command, the page's one (phase 6's D78, ADR 0026);
       * the command stays shown, to copy */
      const wait = STEPS.loginWait(l, S.status);
      out.push(h('div', { class: 'callout' }, h('b', {}, 'Homebrew installed this llm-bar, '),
        'so Homebrew’s own service runs it at login, from a path brew upgrade keeps. This page writes no file. To start serve now and at each login, Start serve now runs this one command, or run it once in Terminal:'),
      cmd('brew services start llm-bar'));
      out.push(h('div', { class: 'waits' }, check(wait.serving ? 'ok' : 'later', wait.text, '', wait.serving ? '' : h('span', { class: 'wait' }))));
      if (S.brewNote) out.push(h('p', { class: 'hint' }, S.brewNote));
      out.push(h('p', { class: 'hint' }, 'To stop it, and not start it at login: brew services stop llm-bar'));
      if (l.on) out.push(h('div', { class: 'callout warn' }, h('b', {}, 'A login item from this page also starts serve: '), l.agent || '', '. llm-bar doctor says how to remove one, so only one starts it.'));
      out.push(acts(btn(S.brewBusy ? 'Starting serve…' : 'Start serve now', startServeNow, wait.serving ? '' : 'primary'), spacer(), inManage ? null : nextBtn('login')));
      return out;
    }
    if (plan) {
      out.push(h('div', { class: 'callout' }, h('b', {}, 'The page will write one file: '), plan.agent || '', '. It runs this llm-bar’s serve at login.',
        plan.other ? h('p', { class: 'never' }, h('b', {}, 'It replaces an agent that runs another llm-bar: '), plan.binary || '') : null,
        plan.plist ? h('div', { class: 'plist' }, plan.plist) : null,
        h('p', { class: 'never' }, h('b', {}, 'Keep this llm-bar where it is: '), 'the agent runs its path. Move it first, and open the page from there, if you want it elsewhere.'),
        acts(btn('Write the login item', () => setLogin(true, true), 'primary'), btn('Cancel', () => { S.loginPlan = null; renderPanel(); }, 'ghost'))));
      return out;
    }
    if (l.on && !l.other) {
      const running = stateOf('login') === 'done';
      out.push(h('div', { class: 'callout ' + (running ? 'ok' : '') }, h('b', {}, running ? 'llm-bar serve is running, ' : 'Written. '),
        running ? 'and starts at each login. Its log is ~/.local/state/llm-bar/log/serve.log.' : 'It starts at your next login. To start it now, run this once in Terminal: the page doesn’t run launchctl itself.'));
      for (const c of l.commands || []) out.push(cmd(c));
      out.push(acts(btn('Turn off', () => setLogin(false, false), 'ghost'), spacer(), inManage ? null : nextBtn('login')));
      return out;
    }
    if (l.on && l.other) out.push(h('div', { class: 'callout warn' }, h('b', {}, 'An agent runs another llm-bar at login: '), l.binary || '', '. Turning it on here replaces it with this one.'));
    for (const c of l.commands || []) out.push(cmd(c));
    out.push(acts(btn('Turn on run at login', () => setLogin(true, false), 'primary'), spacer(), inManage ? null : nextBtn('login')));
    return out;
  }

  /* ---- First board (R9) ---- */

  function boardPanel() {
    const out = [head('board', 'Your first board', 'The last stop: the bar calls this Mac, and travel-bar sends it your buses.')];
    const wait = STEPS.firstBoardWaitsFor(line());
    const v = STEPS.visibleStations(line());
    if (wait.length) {
      out.push(h('div', { class: 'callout' }, h('b', {}, 'Waiting for ' + wait.length + (wait.length > 1 ? ' stations: ' : ' station: ')),
        wait.map((id, i) => [i ? ' ' : '', btn((v.find((st) => st.id === id) || { name: id }).name, () => go(id), 'ghost')])));
    }
    const serving = !!(S.status && S.status.serve), linked = factsOf('board').linked || [], sent = stateOf('board') === 'done';
    out.push(h('div', { class: 'waits' },
      check(serving ? 'ok' : 'later', 'llm-bar serve answers', '', serving ? '' : h('span', { class: 'wait' })),
      check(linked.length ? 'ok' : 'later', linked.length ? linked.join(', ') + ' is linked' : 'Your bar links', '', linked.length ? '' : h('span', { class: 'wait' })),
      check(sent ? 'ok' : 'later', 'The first board is sent', '', sent ? '' : h('span', { class: 'wait' }))));
    /* serve sends a board only in a session (ADR 0008): once the bar links, the newcomer taps it (phase 6's R3.1, D80) */
    const prompt = STEPS.boardPrompt(line());
    if (prompt) out.push(h('div', { class: 'callout' }, prompt));
    const why = factsOf('board').why;
    if (why && !linked.length) {
      const fix = {
        join_refused: ['Change the Wi-Fi networks', 'wifi'], join_not_seen: ['Change the Wi-Fi networks', 'wifi'],
        no_serve: ['Run at login', 'login'], firewall: ['The firewall', 'firewall'],
      }[why.cause];
      out.push(h('div', { class: 'callout warn' }, h('b', {}, 'Nothing has linked in a minute. '), why.detail,
        fix ? acts(btn(fix[0], () => { if (fix[1] === 'wifi') S.pair = Object.assign(S.pair, { state: 'idle', again: true }); go(fix[1]); }, 'primary')) : null));
    }
    if (sent) {
      out.push(h('div', { class: 'live-big' }, h('h3', {}, 'travel-bar is live.'),
        h('p', {}, 'Tap the bar to start a session. To change anything later, run ', h('code', {}, 'llm-bar setup'), ': it opens on Manage.'),
        acts(btn('Open Manage', () => show('manage'), 'primary'))));
    }
    return out;
  }

  /* ---- Manage (R10) ---- */

  function barSection() {
    const out = [head('bar', 'The bar')];
    if (!S.devices.length) {
      out.push(h('p', { class: 'intro' }, 'No bar is paired yet.'), acts(btn('Set one up', () => go('flash'), 'primary')));
      return out;
    }
    const shipped = (S.firmware || {}).version || '';
    for (const d of S.devices) {
      out.push(h('div', { class: 'devcard' },
        h('div', {}, h('div', { class: 'nm' }, d.name), h('div', { class: 'sub' }, d.linked ? 'Linked to serve' : 'Not linked')),
        h('span', { class: 'st ' + (d.linked ? 'ok' : 'off') }, d.linked ? 'linked' : 'not linked'),
        h('dl', { class: 'facts' }, h('dt', {}, 'Its key'), h('dd', {}, d.fingerprint),
          h('dt', {}, 'Firmware'), h('dd', {}, d.fw ? 'travel-bar ' + d.fw + (shipped ? (d.fw === shipped ? ' · the version shipped ✓' : ' · this llm-bar ships ' + shipped) : '') : d.linked ? 'not said' : 'known once it links')),
        h('div', { class: 'acts' },
          flasher('/firmware/update.json', 'Update the firmware'),
          btn('Change the Wi-Fi networks', () => { S.pair = Object.assign(S.pair, { state: 'idle', name: d.name, again: true }); go('wifi'); }),
          btn('Pair again', () => { S.pair = Object.assign(S.pair, { state: 'idle', name: d.name, again: true }); go('pair'); }),
          btn('Revoke', () => { S.confirm = 'revoke:' + d.name; renderPanel(); }, 'danger'))));
      if (S.confirm === 'revoke:' + d.name) {
        out.push(h('div', { class: 'callout warn' }, h('b', {}, 'Revoke ' + d.name + '? '), 'This Mac stops accepting its key at once. To use it again, pair it again.',
          acts(btn('Revoke it', () => revoke(d.name), 'danger'), btn('Keep it', () => { S.confirm = null; renderPanel(); }, 'ghost'))));
      }
    }
    out.push(h('p', { class: 'never' }, h('b', {}, 'Updating: '), 'when ESP Web Tools asks whether to erase the bar, answer Keep: the bar keeps its pairing and its Wi-Fi networks.'));
    return out;
  }

  async function revoke(name) {
    S.confirm = null;
    const { status, data } = await api('POST', '/api/devices/revoke', { name });
    if (status !== 200) toast(data.error || 'It wasn’t revoked.');
    else toast('Revoked ' + name + '.');
    await loadDevices();
    renderPanel();
    refreshSetup();
  }

  function keysSection() {
    return [head('ai', 'Keys and AI'), h('h4', {}, 'TfL'), keyBlock('tfl', 'TfL key'), aiPanel(true)];
  }

  function travelSection() {
    if (S.edit) {
      const parts = { stops: () => [stopsPanel()], lines: () => [tubePanel()], look: () => [sessionsPanel(), barPanel()] }[S.edit]();
      return [h('button', { class: 'back', on: { click: () => manage('travel') } }, '← Your travel'), parts];
    }
    const d = S.draft;
    const row = (lbl, v, id) => h('div', { class: 'sumrow' }, h('div', { class: 'lbl' }, lbl), h('div', { class: 'v' }, v), btn('Change', () => manage('travel', id)));
    return [head('travel', 'Your travel', 'Your stops, tube lines, sessions and look. A change is saved after check, and the bar redraws within 2 s.'),
      row('Stops', d.places.length ? d.places.map((p, i) => placeLabel(p, i) + ': ' + (p.routes || []).join(', ')).join('; ') : 'none', 'stops'),
      row('Tube lines', (d.tube_lines || []).length ? d.tube_lines.join(', ') : 'none', 'lines'),
      row('Sessions and look', ((d.session || {}).default || 'the default') + ' by default · ' + ((d.display || {}).theme || 'platform'), 'look')];
  }

  function macSection() {
    const fw = S.firmware || {};
    return [head('mac', 'This Mac'), loginPanel(true),
      h('h4', {}, 'Versions'), h('p', { class: 'intro' }, 'llm-bar ' + (fw.llm_bar || '?') + ' · ' +
        (fw.version ? 'firmware ' + fw.version + ' to flash, from ' + fw.from : fw.problem || 'no firmware to flash')),
      h('h4', {}, 'Checks (llm-bar doctor)'), h('div', { class: 'checks' }, doctorChecks()),
      acts(btn('Check again', loadDoctor)), checksPanel()];
  }

  const PANELS = {
    mac: macPanel, tfl: tflPanel, ai: aiPanel, stops: stopsPanel, lines: linesStation, look: lookStation, flash: flashPanel,
    wifi: wifiPanel, pair: pairPanel, firewall: firewallPanel, login: loginPanel, board: boardPanel,
  };
  const MPANELS = { bar: barSection, ai: keysSection, travel: travelSection, mac: macSection };

  function renderPanel() {
    if (!S.draft) return;
    const focus = document.activeElement && document.activeElement.id === 'q' ? $('q').value : null;
    const build = S.view === 'manage' ? MPANELS[S.manage] : PANELS[S.station] || macPanel;
    $('panel').replaceChildren(...[build()].flat(Infinity).filter(Boolean));
    if (focus !== null && $('q')) {
      $('q').value = focus;
      $('q').focus();
    }
    const draftPart = S.view === 'manage' ? ['ai', 'travel'].includes(S.manage) : DRAFT_STATIONS.includes(S.station);
    $('save-box').hidden = !draftPart;
  }

  /** The rail: the Setup line's stations with their states and now (D44), or Manage's four sections. */
  function renderRail() {
    const ol = $('metro');
    if (S.view === 'manage') {
      $('rail-name').textContent = 'Manage';
      $('rail-count').textContent = '';
      $('legend').hidden = true;
      ol.style.setProperty('--prog', '100%');
      ol.replaceChildren(...STEPS.MANAGE_SECTIONS.map((m) => h('li', { class: 'done' }, h('button', {
        'data-manage': m.id, 'aria-current': S.manage === m.id ? 'true' : 'false',
        on: { click: () => manage(m.id) },
      }, h('span', {}, m.name)))));
      return;
    }
    const v = STEPS.visibleStations(line()), done = v.filter((st) => st.state === 'done').length;
    const idx = v.findIndex((st) => st.id === S.station);
    $('rail-name').textContent = 'Setup';
    $('rail-count').textContent = done + ' of ' + v.length + ' done';
    $('legend').hidden = false;
    ol.style.setProperty('--prog', Math.max(0, Math.round((idx + 0.5) / Math.max(1, v.length) * 100)) + '%');
    const cls = { done: 'done', needs_you: 'needs', to_do: 'todo' };
    ol.replaceChildren(...v.map((st) => h('li', { class: cls[st.state] || 'todo' }, h('button', {
      'data-station': st.id, 'aria-current': st.id === S.station ? 'true' : 'false', on: { click: () => go(st.id) },
    }, h('span', {}, st.name), h('span', { class: 'badge ' + (cls[st.state] || '') }, st.state === 'done' ? 'done' : st.state === 'needs_you' ? 'needs you' : '')))));
  }

  /** The side's "Before the first board": every station not done, to open in any order (R1.4). */
  function renderLeft() {
    const box = $('left');
    if (S.view !== 'setup') {
      box.hidden = true;
      return;
    }
    box.hidden = false;
    const v = STEPS.visibleStations(line()), wait = STEPS.firstBoardWaitsFor(line());
    box.replaceChildren(h('h3', {}, 'Before the first board'), wait.length ? h('ul', {}, wait.map((id) => {
      const st = v.find((x) => x.id === id) || { name: id, state: 'to_do' };
      return h('li', { class: st.state === 'needs_you' ? 'needs' : 'todo' }, h('button', { on: { click: () => go(id) } }, st.name + (st.state === 'needs_you' ? ': needs you' : '')));
    })) : h('p', { class: 'alldone' }, 'Nothing left. ', btn('First board', () => go('board'))));
  }

  function renderChips() {
    const d = S.draft;
    $('theme-chip').textContent = 'theme: ' + (((d && d.display) || {}).theme || 'platform');
    const fw = S.firmware || {};
    $('fw-chip').textContent = (fw.llm_bar ? 'llm-bar ' + fw.llm_bar + ' · ' : '') + (fw.version ? 'firmware ' + fw.version + ' shipped' : 'no firmware to flash');
  }

  function render() {
    for (const t of [$('tab-setup'), $('tab-manage')]) t.setAttribute('aria-selected', t.dataset.view === S.view ? 'true' : 'false');
    renderRail();
    renderPanel();
    renderLeft();
    renderChips();
    drawPreview();
  }

  /** Opens station id, on the Setup line, and loads what it shows (R1.4: any station, in any order). */
  function go(id) {
    const was = saveStation();
    S.view = 'setup';
    S.station = id;
    S.confirm = null;
    enter(id);
    render();
    if (saveStation() !== was) checkDraft(); /* the save box shows this station's part */
    if (typeof window.scrollTo === 'function') window.scrollTo({ top: 0 });
  }

  function show(view) {
    const was = saveStation();
    S.view = view;
    S.confirm = null;
    if (view === 'manage') enterManage(S.manage);
    else enter(S.station);
    render();
    if (saveStation() !== was) checkDraft();
  }

  /** Opens Manage's section id, or one of Your travel's parts with edit. */
  function manage(id, edit) {
    const was = saveStation();
    S.manage = id;
    S.edit = edit || null;
    S.confirm = null;
    enterManage(id);
    render();
    if (saveStation() !== was) checkDraft();
  }

  /** What a station loads when it's opened; each draws again once its answer is in. */
  function enter(id) {
    const then = (p) => p.then(render);
    if (id === 'mac' || id === 'firewall') then(loadDoctor());
    else if (id === 'tfl') then(loadKeys());
    else if (id === 'ai') then(Promise.all([loadKeys(), loadModels()]));
    else if (id === 'flash') then(loadFirmware());
    else if (id === 'pair') then(Promise.all([loadPorts(), loadDevices()]));
    else if (id === 'login') then(loadLogin());
    else if (id === 'board') then(refreshSetup());
  }

  function enterManage(id) {
    const then = (p) => p.then(render);
    if (id === 'bar') then(Promise.all([loadDevices(), loadFirmware()]));
    else if (id === 'ai') then(Promise.all([loadKeys(), loadModels()]));
    else if (id === 'mac') then(Promise.all([loadLogin(), loadDoctor(), loadFirmware()]));
  }

  /** GET /api/setup, again: each station's state, from the files and the bar (D39). */
  let lastSetup = 0;
  async function refreshSetup() {
    const asked = lastSetup = Date.now();
    const { status, data } = await api('GET', '/api/setup');
    if (status !== 200) return;
    /* the open panel is drawn again only when the line changed: redrawing it on every answer would take the focus from
     * a field being typed in, and make ESP Web Tools' button again (7.8's review) */
    const was = JSON.stringify(S.setup);
    S.setup = data;
    /* the bar ended the pairing the page shows as offered (C18), by an answer asked for after the offer */
    if (S.pair.offeredAt <= asked && STEPS.offerEnded(line(), S.pair.state)) {
      pairState('idle', { answer: null, detail: 'The pairing ended on the bar (PWR, or its 30 s ran out). Nothing secret was sent: start pairing again.' });
    }
    if (JSON.stringify(data) === was) return;
    /* the open station left the line (C19: Firewall, once its check passes): the one after it */
    if (S.view === 'setup' && STEPS.stillOpen(line(), S.station) !== S.station) return go(STEPS.stillOpen(line(), S.station));
    renderRail();
    renderLeft();
    if (S.view === 'setup' && ['board', 'flash', 'pair', 'login', 'firewall'].includes(S.station)) renderPanel();
    drawPreview();
  }

  /* ---- the preview (D33) ---- */

  async function loadPreview() {
    const { status, data } = await api('GET', '/api/preview?screen=' + encodeURIComponent(S.pvScreen) + '&draft=' + encodeURIComponent(JSON.stringify(S.draft)));
    if (status !== 200) {
      $('pv-note').textContent = status === 422 ? 'The preview waits for the draft to pass check.' : (data.error || 'No preview.');
      return;
    }
    S.preview = data;
    $('pv-note').textContent = 'Times from a sample morning; your stops and routes.';
    drawPreview();
    if (S.view === 'setup' ? S.station === 'look' : S.manage === 'travel' && S.edit === 'look') renderPanel();
  }

  /* What the preview shows beside each station (R1.5), steps.mjs's choice: the board, from the draft until a bar is
   * linked; the bar's unpaired screen, PAIR VIA USB; or, while it has the offer, its confirm screen. */
  const PV_CAPTIONS = {
    board: 'Your board, drawn from your choices.',
    linked: 'Live: what your bar shows, with your choices.',
    unpaired: 'Flashed, the bar shows this until it’s paired.',
    linking: 'Paired: the bar joins its Wi-Fi and calls this Mac until serve answers.',
    'pair-confirm': 'The bar shows this Mac’s name and both fingerprints, whole: hold BOOT for 1 s if they match.',
  };

  function drawPreview() {
    if (!S.setup) return;
    S.pvKind = STEPS.previewScreen(line(), S.view === 'manage' ? 'board' : S.station);
    if (S.pvKind === 'pair-confirm' && !(S.pair.answer && S.pair.state === 'offered')) S.pvKind = 'unpaired';
    const board = S.pvKind === 'board', linked = board && (factsOf('board').linked || []).length > 0;
    $('pv-cap').textContent = PV_CAPTIONS[linked ? 'linked' : S.pvKind];
    $('pv-note').hidden = !board;
    const screens = (board && S.preview && S.preview.setup && S.preview.setup.screens) || [];
    $('pv-tabs').replaceChildren(...screens.map((s) => h('button', { 'aria-pressed': s === S.pvScreen ? 'true' : 'false', on: { click: () => { S.pvScreen = s; loadPreview(); } } }, s)));
    const theme = (((S.preview && S.preview.setup && S.preview.setup.display) || S.draft && S.draft.display || {}).theme) || 'platform';
    $('pv-theme').textContent = theme;
    paintInto($('pv'), theme, 2);
  }

  /** The bar's own screens before it's linked, as its core draws them: unpaired, the offer's confirm screen, or
   * paired and calling this Mac, with no link yet. */
  function barScreenRender(theme) {
    const core = new P.Core();
    core.handle({ kind: 'boot', setup: '', unpaired: S.pvKind !== 'linking' }, 0);
    const r = Object.assign({}, core.render, { theme });
    if (S.pvKind === 'pair-confirm') {
      const a = S.pair.answer;
      r.screen = 6; /* the core's SCREEN.PAIR_CONFIRM */
      r.pair = { hostName: a.host_name, hostFp: a.host_fingerprint, devFp: a.bar_fingerprint };
    }
    return { r, clock: { clockKnown: false, unix: 0 } };
  }

  /** The preview's screen, as the bar's core would hold it: its setup, the sample's time, then its cards. */
  function previewRender(theme) {
    const p = S.preview, core = new P.Core();
    let now = 0;
    core.handle({ kind: 'boot', setup: '', unpaired: false }, now);
    core.handle({ kind: 'link', up: true }, now);
    const setup = Object.assign({ t: 'setup' }, p.setup);
    setup.display = Object.assign({}, setup.display || { bright: 80, dim: 8 }, { theme });
    core.handle({ kind: 'line', line: JSON.stringify(setup) }, now);
    core.handle({ kind: 'line', line: JSON.stringify({ t: 'time', unix: p.at }) }, now);
    now = 3001; /* past the credits */
    core.handle({ kind: 'deadline' }, now);
    for (const c of p.cards) core.handle({ kind: 'line', line: JSON.stringify({ t: 'card', card: c }) }, now);
    /* PWR's press, the app's next, until the bar shows the screen asked for (at most once round) */
    for (let n = 0; core.render.screenName !== S.pvScreen && n < p.setup.screens.length; n++) {
      core.handle({ kind: 'button', btn: 'PWR', down: true, t: now }, now);
      now += 100;
      core.handle({ kind: 'button', btn: 'PWR', down: false, t: now }, now);
    }
    return { r: core.render, clock: { clockKnown: true, unix: p.at + Math.floor(now / 1000) } };
  }

  const hex = (rgb) => '#' + rgb.toString(16).padStart(6, '0');

  /** Paints the preview into canvas c in theme t, at scale k (640 x 172 at 1): dots for platform and tracker (D27), crisp for map (D28). */
  function paintInto(c, t, k, kind) {
    const board = (kind || S.pvKind) === 'board';
    if (!S.painter || (board && !S.preview)) return;
    const { r, clock } = board ? previewRender(t) : barScreenRender(t);
    const l = S.painter.layout(r, clock), th = P.theme(t), g = c.getContext('2d'), px = 4 * k;
    g.fillStyle = hex(th.bg);
    g.fillRect(0, 0, c.width, c.height);
    if (th.dots) {
      const dots = S.painter.paintDots(l, th);
      for (let y = 0; y < P.GH; y++) {
        for (let x = 0; x < P.GW; x++) {
          const v = dots[y][x];
          if (v & 0x1000000) {
            g.fillStyle = hex(v & 0xffffff);
            g.fillRect(x * px + k * 0.5, y * px, px - k, px);
            g.fillRect(x * px, y * px + k * 0.5, px, px - k);
          } else {
            g.fillStyle = hex(th.unlit);
            g.fillRect(x * px + px / 4, y * px + px / 4, px / 2, px / 2);
          }
        }
      }
      return;
    }
    paintMap(g, l, th, px);
  }

  /** The map theme: the layout's boxes drawn crisply, in the Mac's sans serif at the bar's 20 and 14 px (D28). */
  function paintMap(g, l, th, px) {
    const ink = (i) => hex(P.inkRGB(th, i));
    const font = (size) => (size === 2 ? 40 : size === 1 ? 20 : 14) * px / 4 + 'px -apple-system, "Helvetica Neue", sans-serif';
    const text = (b, colour) => {
      g.fillStyle = colour;
      g.font = font(b.size);
      g.textBaseline = 'alphabetic';
      g.fillText(b.text, b.x * px, (b.y + (b.size === 0 ? 5 : b.size === 2 ? 14 : 7)) * px);
    };
    for (const b of l.boxes) {
      if (b.ink.role === 0) continue;
      const colour = ink(b.ink);
      switch (b.kind) {
        case 0: text(b, colour); break;
        case 1: case 3: case 5:
          g.fillStyle = colour;
          if (b.kind === 5 && b.seg !== 0) {
            for (let i = 0; i < b.w; i++) if (b.seg === 1 ? i % 5 < 3 : i % 2 === 0) g.fillRect((b.x + i) * px, b.y * px, px, b.h * px);
          } else {
            g.fillRect(b.x * px, b.y * px, b.w * px, b.h * px);
          }
          break;
        case 2:
          g.fillStyle = colour;
          g.fillRect(b.x * px, b.y * px, b.w * px, b.h * px);
          text(Object.assign({}, b, { x: b.x + 2, y: b.y + 1, size: 1 }), '#ffffff');
          break;
        case 4:
          g.fillStyle = colour;
          g.fillRect(b.x * px, b.y * px, b.w * px, b.h * px);
          break;
        case 6:
          g.beginPath();
          g.arc(b.x * px + px / 2, b.y * px + px / 2, 2.2 * px, 0, 2 * Math.PI);
          g.fillStyle = '#ffffff';
          g.fill();
          g.strokeStyle = hex(th.ink[1]);
          g.lineWidth = px / 2;
          g.stroke();
          break;
        case 7:
          g.strokeStyle = ink({ role: 12 });
          g.lineWidth = px / 3;
          if (b.primary) {
            g.fillStyle = ink({ role: 14 });
            g.fillRect(b.x * px, b.y * px, b.w * px, b.h * px);
          } else {
            g.strokeRect(b.x * px, b.y * px, b.w * px, b.h * px);
          }
          g.textAlign = 'center';
          text(Object.assign({}, b, { x: b.x + b.w / 2, y: b.y + (b.h - 7) / 2 }), b.primary ? hex(th.bg) : ink({ role: 13 }));
          g.textAlign = 'start';
          break;
      }
    }
  }

  /* ---- checking, the file's changes and saving (R12.9) ---- */

  async function checkDraft() {
    const { status, data } = await api('POST', '/api/check', { draft: S.draft, station: saveStation() || undefined });
    if (status !== 200) {
      S.problems = [data.error || 'The check failed.'];
    } else {
      S.problems = data.problems || [];
      S.stillToDo = data.missing || [];
      S.file = data.file || '';
    }
    renderSave();
    renderChips();
    if (S.view === 'manage' && S.manage === 'mac') renderPanel();
  }

  /** The lines of b, each marked as kept, added or removed against a (a longest common subsequence). */
  function diff(a, b) {
    const n = a.length, m = b.length, L = Array.from({ length: n + 1 }, () => new Array(m + 1).fill(0));
    for (let i = n - 1; i >= 0; i--) for (let j = m - 1; j >= 0; j--) L[i][j] = a[i] === b[j] ? L[i + 1][j + 1] + 1 : Math.max(L[i + 1][j], L[i][j + 1]);
    const out = [];
    let i = 0, j = 0;
    while (i < n || j < m) {
      if (i < n && j < m && a[i] === b[j]) { out.push([' ', a[i]]); i++; j++; }
      else if (j < m && (i === n || L[i][j + 1] >= L[i + 1][j])) { out.push(['+', b[j]]); j++; }
      else { out.push(['-', a[i]]); i++; }
    }
    return out;
  }

  function renderSave() {
    const lines = diff(S.savedFile ? S.savedFile.replace(/\n$/, '').split('\n') : [], S.file.replace(/\n$/, '').split('\n'));
    const n = lines.filter(([k]) => k !== ' ').length;
    const first = $('save-cnt').firstChild;
    first.textContent = S.file === S.savedFile ? 'No changes' : n + ' line' + (n === 1 ? '' : 's') + ' to change';
    const own = missing();
    $('save').disabled = S.file === S.savedFile || S.problems.length > 0 || own.length > 0;
    $('problems').replaceChildren(...(own.length ? own : S.problems).map((p) => h('li', {}, p)));
    $('toml').replaceChildren(...lines.map(([k, l]) => h('span', { class: k === '+' ? 'add' : k === '-' ? 'del' : l.startsWith('#') ? 'cm' : '' }, k + ' ' + l + '\n')));
    const hand = S.savedFile !== '' && !S.savedFile.split('\n')[0].endsWith('written by llm-bar setup. Never commit it.');
    const names = (S.stillToDo || []).map((id) => (STEPS.STATIONS.find((st) => st.id === id) || { name: id }).name);
    $('save-note').textContent = (hand ? 'Your file was written by hand: the first save keeps it as ' + S.state.path.split('/').pop() + '.bak, and the new file has no comments. ' : '') +
      (names.length ? 'It saves without them; still to do: ' + names.join(', ') + '.' : '');
  }

  async function save() {
    $('save').disabled = true;
    $('save').textContent = 'Checking…';
    const { status, data } = await api('POST', '/api/save', { draft: S.draft, base: S.base, station: saveStation() || undefined });
    $('save').textContent = 'Check and save';
    if (status === 200) {
      S.base = data.hash;
      S.savedFile = S.file;
      S.state.file = S.file;
      S.stillToDo = data.missing || [];
      const rl = data.reload || {};
      const serving = !!(S.status && S.status.serve);
      toast(rl.ok ? 'Saved. serve took it: the bar changes within 2 s.' : !serving ? 'Saved. serve isn’t running yet: it reads your profile when it starts.'
        : 'Saved, but serve didn’t take it: ' + (rl.error || (rl.problems || []).join('; ')));
      refreshSetup();
      if (STEPS.afterSave(S.view, saveStation()).includes('models')) loadModels().then(renderPanel); /* the terms, as saved, in either view (C21) */
    } else if (status === 409) {
      toast('Your profile changed on disk since this page read it. Reload the page to see it; nothing was saved.');
    } else if (status === 422) {
      S.problems = data.problems || [];
      toast('llm-bar check found problems: nothing was saved.');
    } else {
      toast(data.error || 'The save failed.');
    }
    renderSave();
  }

  /* ---- the session box and serve's status (R12.10, R12.8) ---- */

  function renderSession() {
    const st = S.status && S.status.status, sess = st && st.session;
    const on = !!(sess && sess.on);
    $('serve-chip').textContent = S.status && S.status.serve ? 'llm-bar serve' : 'llm-bar serve: not running';
    $('serve-dot').className = 'dot' + (S.status && S.status.serve ? '' : ' off');
    const dev = st && st.devices && st.devices[0];
    $('bar-chip').textContent = dev ? 'bar: ' + dev.name + (dev.connected ? ' · linked' : ' · not linked') : 'bar: none paired';
    $('sess-state').textContent = !S.status || !S.status.serve ? 'Session: serve isn’t running' : on ? 'On until ' + hhmm(new Date(sess.ends)) : 'Off';
    $('sess-sub').textContent = on ? Math.max(0, Math.round((new Date(sess.ends) - Date.now()) / 60000)) + ' min left · started ' + hhmm(new Date(sess.started)) : '';
    const def = minutesOf((S.draft && S.draft.session && S.draft.session.default) || '');
    const acts = on ? [h('button', { class: 'btn ghost', on: { click: () => session({ off: true }) } }, 'End now')]
      : ((S.state && S.state.choices.sessions) || []).map(minutesOf).filter((m) => m > 0).map((m) => h('button', {
        class: 'btn' + (m === def ? ' primary' : ''), on: { click: () => session({ on: m }) },
      }, (m === def ? 'Start: ' : '') + label(m)));
    $('sess-acts').replaceChildren(...acts);
  }

  async function session(body) {
    const { status, data } = await api('POST', '/api/session', body);
    if (status !== 200) return toast(data.error || 'The session didn’t change.');
    toast(data.ok ? (body.off ? 'Ended from the setup page.' : 'Started from the setup page.') : 'serve said: ' + data.error);
  }

  function onStatus(data) {
    const wasServing = !!(S.status && S.status.serve);
    try {
      S.status = JSON.parse(data);
    } catch (err) {
      return;
    }
    renderSession();
    if (S.view === 'manage' && S.manage === 'mac') renderPanel();
    /* Run at login's word on serve (phase 6's D78) follows the stream: its panel has no field to lose the focus of */
    else if (S.view === 'setup' && S.station === 'login' && wasServing !== !!S.status.serve) renderPanel();
    /* the line again, at most every LINE_REREAD_MS: serve's status moves Run at login, the bar's link and First board */
    if (Date.now() - lastSetup >= STEPS.LINE_REREAD_MS) refreshSetup();
  }

  /* ---- the live output (D49, R11): setup's steps, serve's log and the bar's USB log, each line as text ---- */

  const DOCK = { tab: 'steps', follow: true, min: false, lines: { steps: [], serve: [], bar: [] }, unseen: {} };
  const DOCK_KEEP = 500;
  const DOCK_EMPTY = {
    steps: 'What the page does appears here, in words.',
    serve: 'llm-bar serve’s log appears here once it runs (Run at login).',
    bar: 'The bar’s USB log appears here while the page holds its port, for pairing and the join watch.',
  };

  function onStreamLine(data) {
    let l;
    try {
      l = JSON.parse(data);
    } catch (e) {
      return;
    }
    const lines = DOCK.lines[l.channel];
    if (!lines) return;
    lines.push([hhmm(new Date()), String(l.line)]);
    if (lines.length > DOCK_KEEP) lines.splice(0, lines.length - DOCK_KEEP);
    if (l.channel !== DOCK.tab) DOCK.unseen[l.channel] = true;
    renderDock();
  }

  function renderDock() {
    for (const tt of ['steps', 'serve', 'bar']) {
      $('tt-' + tt).setAttribute('aria-selected', DOCK.tab === tt ? 'true' : 'false');
      $('tt-' + tt + '-n').textContent = DOCK.unseen[tt] ? '•' : '';
    }
    $('dock').className = 'dock' + (DOCK.min ? ' min' : '');
    $('t-min').textContent = DOCK.min ? '▴' : '▾';
    $('t-min').setAttribute('aria-expanded', DOCK.min ? 'false' : 'true');
    $('t-follow').setAttribute('aria-pressed', DOCK.follow ? 'true' : 'false');
    const steps = DOCK.lines.steps;
    $('dock-last').textContent = steps.length ? steps[steps.length - 1][1] : '';
    const lines = DOCK.lines[DOCK.tab], out = $('term');
    out.replaceChildren(...(lines.length ? lines.map(([t, x]) => h('div', {}, h('span', { class: 't' }, t), h('span', {}, x)))
      : [h('span', { class: 'empty' }, DOCK_EMPTY[DOCK.tab])]));
    if (DOCK.follow) out.scrollTop = out.scrollHeight;
  }

  function wireDock() {
    for (const tt of ['steps', 'serve', 'bar']) {
      $('tt-' + tt).addEventListener('click', () => { DOCK.tab = tt; DOCK.unseen[tt] = false; renderDock(); });
    }
    $('t-follow').addEventListener('click', () => { DOCK.follow = !DOCK.follow; renderDock(); });
    $('t-min').addEventListener('click', () => { DOCK.min = !DOCK.min; renderDock(); });
    $('t-copy').addEventListener('click', () => {
      const text = DOCK.lines[DOCK.tab].map(([t, x]) => t + '  ' + x).join('\n');
      if (navigator.clipboard) navigator.clipboard.writeText(text);
      toast('Copied ' + DOCK.lines[DOCK.tab].length + ' lines');
    });
    renderDock();
  }

  /** Reads a server-sent event stream at path with the page's key (D53: a fetch, since EventSource sends no header),
   * giving each event's data to on, and, as EventSource does, connects again 3 s after it ends. It gives up only when
   * the page is refused (403), or when nothing answers: the page's server has stopped (R12.1). live, if given, hears
   * whether the stream is open. The page's two streams, serve's status (/api/events) and the live output
   * (/api/streams), both read through it. */
  async function stream(path, on, live) {
    for (;;) {
      let resp;
      try {
        resp = await fetch(path, { headers: { 'X-LLMBar-Key': KEY } });
      } catch (e) {
        if (live) live(false);
        return stopped();
      }
      if (resp.status === 403) return;
      try {
        if (resp.ok && resp.body) {
          if (live) live(true);
          const reader = resp.body.getReader();
          const text = new TextDecoder();
          let buf = '';
          for (;;) {
            const { value, done } = await reader.read();
            if (done) break;
            buf += text.decode(value, { stream: true }).replace(/\r\n?/g, '\n');
            for (let end; (end = buf.indexOf('\n\n')) >= 0;) {
              const data = buf.slice(0, end).split('\n').filter((l) => l.startsWith('data:'))
                .map((l) => l.slice(5).replace(/^ /, '')).join('\n');
              buf = buf.slice(end + 2);
              if (data) on(data);
            }
          }
        }
      } catch (e) {
        /* the stream broke: connect again below */
      }
      if (live) live(false);
      await new Promise((r) => setTimeout(r, 3000));
    }
  }

  /* ---- the start ---- */

  async function start() {
    for (const t of [$('tab-setup'), $('tab-manage')]) t.addEventListener('click', () => show(t.dataset.view));
    $('save').addEventListener('click', save);
    $('diff-btn').addEventListener('click', () => {
      const t = $('toml');
      t.hidden = !t.hidden;
      $('diff-btn').textContent = t.hidden ? 'Show the file' : 'Hide the file';
    });
    if (!KEY) {
      $('panel').replaceChildren(h('p', { class: 'intro' },
        'This tab has no key for the setup page, so it can’t read or change anything. Run llm-bar setup again in Terminal, and open the new address it prints.'));
      return;
    }
    $('no-serial').hidden = hasSerial;
    const [font, state, lines, setup] = await Promise.all([fetch('/dotfont.json').then((r) => r.json()), api('GET', '/api/state'), api('GET', '/api/lines'),
      api('GET', '/api/setup'), loadKeys(), loadModels(), loadFirmware(), loadDevices(), loadLogin()]);
    S.painter = P.painter(font);
    if (state.status !== 200 || setup.status !== 200) {
      const why = state.status !== 200 ? 'The profile couldn’t be read: ' + (state.data.error || state.status) : 'The Setup line couldn’t be read: ' + (setup.data.error || setup.status);
      $('panel').replaceChildren(h('p', { class: 'intro' }, why));
      return;
    }
    S.state = state.data;
    S.draft = clone(S.state.profile);
    /* the bar's name: the one the app fits its lines to (its [surface] device), as serve expects */
    if (S.state.choices.device) S.pair.name = S.state.choices.device;
    const home = S.draft.places[0];
    if (home && home.lat !== undefined && home.lon !== undefined) S.weather = { lat: home.lat, lon: home.lon };
    S.base = S.state.hash;
    S.savedFile = S.file = S.state.file;
    S.lines = (lines.data && lines.data.lines) || [];
    S.lineError = (lines.data && lines.data.error) || '';
    $('save-path').textContent = S.state.path;
    /* Which view opens, and which station is now: steps.mjs's, from the files and the bar (R1.1, D38) */
    S.setup = setup.data;
    lastSetup = Date.now();
    S.view = STEPS.view(S.setup);
    S.station = STEPS.nowStation(S.setup);
    if (S.view === 'manage') enterManage(S.manage);
    else enter(S.station);
    render();
    renderSession();
    watchFlashing();
    wireDock();
    stream('/api/streams', onStreamLine, (on) => {
      /* a stream opens with the lines the server kept, so the page drops its own then, or it shows each twice (C23) */
      if (on) {
        for (const ch of Object.keys(DOCK.lines)) DOCK.lines[ch] = [];
        DOCK.unseen = {};
        renderDock();
      }
      $('livep').className = 'livep' + (on ? '' : ' off');
    });
    stream('/api/events', onStatus); /* serve's status, every 2 s (phase 2's D32) */
    checkDraft();
    loadPreview();
  }

  start();
})();
