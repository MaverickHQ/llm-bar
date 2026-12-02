/* The setup page's painter (phase 2's D33): the firmware's app core, layout and dot painter, ported to
 * JavaScript, so the page's preview draws a scene as the bar does. It grew from the approved mockup's bar.js,
 * reshaped to read protocol cards, and follows the firmware line for line:
 *   - Core: device/main/app/app.c and codec.c, the render model from setup, card, time and clear lines and the
 *     owner's taps, presses and waits (pairing's screen only, never its lines);
 *   - layout: device/main/ui/core/layout.c, the render model into boxes in dots and touch targets;
 *   - paintDots: device/main/ui/core/paint_dot.c, the boxes lit as 160 x 43 dots in a dot theme;
 *   - theme and lift: device/main/ui/core/theme.c, the palettes and D29's colour rule.
 * S2-3's parity test (parity.mjs, TestPreviewMatchesFirmware) holds the two to the same dots and targets for
 * every scene in testdata/screens. A change to the firmware's layout or painter is made here too.
 *
 * A classic script: it sets globalThis.LLMBarPainter, for the page's app.js and for parity.mjs under Node.
 */
(function (root) {
  'use strict';

  /* ---- the render model's words (app.h) ---- */

  const NEVER = Infinity;
  const SCREEN = { BOARD: 0, BRIEF: 1, NOTICE: 2, ANSWER: 3, CREDITS: 4, PAIR: 5, PAIR_CONFIRM: 6, NAMED: 7 };
  const STYLE = { TEXT: 0, BADGE: 1, ICON: 2, TIME: 3, CHIP: 4, TRACK: 5, CLOCK: 6 };
  const TONE_NONE = 0, TONE_DIM = 2, TONE_BAD = 7;
  const SIZE = { NONE: 0, SMALL: 1, BIG: 2, HUGE: 3 };
  const SEG = { SOLID: 0, DASH: 1, DOTS: 2 };
  const MARK = { TICK: 0, END: 1, RING: 2, ICON: 3 };
  const VERB = { NONE: 0, NEXT: 1, ACK: 2, ACT: 3, SNOOZE: 4 };
  const HIT = { NONE: 0, ROW: 1, ACTION: 2, TITLE: 3 };
  const BTN = { BOOT: 0, PWR: 1 };
  const LINK = { DOWN: 0, CONNECTING: 1, CONNECTED: 2 };

  const CARDS_MAX = 28, OFFLINE_MAX = 8; /* CARDS_MAX is APP_CARDS_MAX (app.h) */
  const CREDITS_MS = 3000, HOLD_MS = 1000, LINK_DOWN_FETCH_MS = 60000, ROW_ACTIONS_MS = 8000;
  const SWIPE_PX = 50, DIM_AFTER_MS = 60000, BLINK_MS = 1000, BLINK_FOR_MS = 10000;
  const CLOSE_LABEL = '×';

  /* ---- the codec (codec.c): a line from the host, as the core reads it; null for one it refuses ---- */

  const SCREEN_NAMES = ['board', 'brief', 'notice', 'answer'];
  const STYLES = ['text', 'badge', 'icon', 'time', 'chip', 'track', 'clock'];
  const TONES = ['fg', 'dim', 'hi', 'accent', 'warn', 'live', 'bad'];
  const SIZES = ['small', 'big', 'huge'];
  const SEG_KINDS = ['solid', 'dash', 'dots'];
  const MARK_KINDS = ['tick', 'end', 'ring', 'icon'];
  const NAME = /^[a-z]{1,12}$/;

  const str = (v) => (typeof v === 'string' ? v : '');
  const word = (v, words) => (typeof v === 'string' && v !== '' ? words.indexOf(v) + 1 : 0);
  const name = (v) => (typeof v === 'string' && NAME.test(v) ? v : '');
  function color(v) {
    return typeof v === 'string' && /^#[0-9a-fA-F]{6}$/.test(v) ? { on: true, rgb: parseInt(v.slice(1), 16) } : { on: false, rgb: 0 };
  }

  function readTrack(t) {
    const segs = (t.segs || []).map((g) => {
      const kind = word(g.kind, SEG_KINDS);
      return {
        to: Math.fround(g.to), kind: kind === 0 ? SEG.SOLID : kind - 1, w: g.w || 0,
        tone: word(g.tone, TONES), color: color(g.color), label: str(g.label),
      };
    });
    const marks = (t.marks || []).map((m) => ({
      at: Math.fround(m.at), kind: word(m.kind, MARK_KINDS) - 1, icon: name(m.icon), label: str(m.label),
    }));
    return { segs, marks };
  }

  function readRow(o) {
    const row = { cells: [], track: { segs: [], marks: [] } };
    for (const c of o.cells || []) {
      const cell = {
        style: word(c.style, STYLES) - 1, tone: word(c.tone, TONES), size: word(c.size, SIZES),
        dash: c.dash === true, blink: c.blink === true, hasTrack: c.track != null,
        color: color(c.color), icon: name(c.icon), text: str(c.text),
      };
      if (cell.hasTrack) {
        row.track = readTrack(c.track);
      }
      row.cells.push(cell);
    }
    return row;
  }

  /** A protocol card (kit/protocol's Card) as the core holds it; null for one the firmware refuses. Its order (ADR
   * 0021's decision 3) is optional, 1 to 99; one that's there but out of range refuses the card (read_opt_order). */
  function readCard(o) {
    if (o == null || typeof o.id !== 'string' || o.id === '' || SCREEN_NAMES.indexOf(o.type) < 0 ||
        (o.class !== 'show' && o.class !== 'interrupt') || !Array.isArray(o.lines) || o.lines.length < 1 ||
        (o.order !== undefined && !(Number.isInteger(o.order) && o.order >= 1 && o.order <= 99))) {
      return null;
    }
    return {
      id: o.id, type: SCREEN_NAMES.indexOf(o.type), lines: o.lines.slice(0, 3).map(str), tone: str(o.tone),
      stale: o.stale === true, isTemplate: o.template === true, expires: Number(o.expires) || 0,
      actions: (o.actions || []).slice(0, 4).map((a) => ({
        id: str(a.id), verb: a.verb === 'act' ? VERB.ACT : VERB.ACK, label: str(a.label),
      })),
      title: str(o.title), note: str(o.note), screen: name(o.screen), strip: o.slot === 'strip',
      interrupt: o.class === 'interrupt', since: 0, order: o.order !== undefined ? o.order : 0, arrived: 0,
      rows: (o.rows || []).slice(0, 3).map(readRow),
    };
  }

  function readBinding(s) {
    if (s === 'next') return { verb: VERB.NEXT, action: '' };
    if (s === 'ack') return { verb: VERB.ACK, action: '' };
    if (typeof s === 'string' && s.startsWith('act:')) return { verb: VERB.ACT, action: s.slice(4) };
    if (typeof s === 'string' && s.startsWith('snooze:')) return { verb: VERB.SNOOZE, action: '' };
    return { verb: VERB.NONE, action: '' };
  }

  const BUTTON_KEYS = [['BOOT.short', 'BOOT.hold'], ['PWR.short', 'PWR.hold']];

  /** A protocol setup line's fields as the core holds them; null for one the firmware refuses. */
  function readSetup(o, line) {
    if (!Array.isArray(o.screens) || o.screens.length < 1 || o.screens.length > 4 || typeof o.buttons !== 'object' ||
        !Array.isArray(o.credits)) {
      return null;
    }
    const buttons = BUTTON_KEYS.map((keys) => keys.map((k) => readBinding(o.buttons[k])));
    const d = o.display;
    return {
      nScreens: o.screens.length,
      screens: o.screens.map((s) => (SCREEN_NAMES.indexOf(s) >= 0 ? SCREEN_NAMES.indexOf(s) : SCREEN.NAMED)),
      screenNames: o.screens.slice(),
      display: d != null ? { on: true, theme: str(d.theme), bright: d.bright | 0, dim: d.dim | 0 } : emptyDisplay(),
      buttons,
      credits: o.credits.slice(0, 8).map(str),
      offline: o.offline != null ? { on: true, url: str(o.offline.url), format: str(o.offline.format), everyS: o.offline.every_s | 0 }
        : { on: false, url: '', format: '', everyS: 0 },
      line,
    };
  }

  /** A line from the host: {kind, ...} or null. */
  function readLine(line) {
    let o;
    try {
      o = JSON.parse(line);
    } catch (e) {
      return null;
    }
    if (o == null || typeof o !== 'object') return null;
    switch (o.t) {
      case 'card': {
        const card = readCard(o.card);
        return card && { kind: 'card', card };
      }
      case 'setup': {
        const setup = readSetup(o, line);
        return setup && { kind: 'setup', setup };
      }
      case 'time':
        return Number.isInteger(o.unix) && o.unix >= 1 ? { kind: 'time', unix: o.unix } : null;
      case 'clear':
        return typeof o.id === 'string' && o.id !== '' ? { kind: 'clear', id: o.id } : null;
    }
    return null;
  }

  /* ---- the core (app.c) ---- */

  function emptyDisplay() {
    return { on: false, theme: '', bright: 0, dim: 0 };
  }

  function emptySetup() {
    const none = { verb: VERB.NONE, action: '' };
    return {
      nScreens: 0, screens: [], screenNames: [], display: emptyDisplay(), buttons: [[none, none], [none, none]],
      credits: [], offline: { on: false, url: '', format: '', everyS: 0 }, line: '',
    };
  }

  function emptyStrip() {
    return { card: '', of: null, row: false, buttons: [] };
  }

  function emptyRender() {
    return {
      screen: SCREEN.BOARD, screenName: '', display: emptyDisplay(), theme: 'platform', blinkOff: false, dimmed: false,
      marker: false, interrupt: false, rows: [], selected: 0, strip: emptyStrip(), credits: [],
      pair: { hostName: '', hostFp: '', devFp: '' },
    };
  }

  /**
   * The app core: events in, the render model out. handle(ev, now) takes one event at time now (milliseconds on
   * the device's clock), as app_handle does, and gives {deadline, sent, stored}: the next deadline (Infinity for
   * none), the verbs the device would send, and the setup line it would store.
   */
  class Core {
    constructor() {
      this.init();
    }

    init() {
      this.render = emptyRender();
      this.cards = [];
      this.interrupts = 0;
      this.arrivals = 0; /* the cards that have come so far: a card's arrived's clock */
      this.setup = emptySetup();
      this.link = { state: LINK.DOWN, fetchAt: 0, rows: [] };
      this.screen = 0;
      this.answerOnTop = false;
      this.selected = '';
      this.creditsUntil = 0;
      this.clock = { known: false, unix: 0, atMs: 0 };
      this.dirty = false;
      this.pair = { active: false };
      this.press = [{ down: false, consumed: false, tDown: 0 }, { down: false, consumed: false, tDown: 0 }];
      this.light = { off: false, dimmed: false, apply: false, idleSince: 0 };
      this.blink = { on: false, off: false, from: 0, next: 0 };
      this.rowActions = '';
      this.rowUntil = 0;
      this.touch = { down: false, began: HIT.NONE, x: 0, y: 0, woke: false, card: '', button: null };
    }

    /* -- which cards show -- */

    interruptCard() {
      let newest = null;
      for (const c of this.cards) {
        if (c.interrupt && !c.strip && (newest === null || c.since > newest.since)) newest = c;
      }
      return newest;
    }

    cardScreen() {
      return this.setup.nScreens > 0 ? this.setup.screens[this.screen] : SCREEN.BOARD;
    }

    answerShown() {
      return this.answerOnTop && this.cards.some((c) => c.type === SCREEN.ANSWER);
    }

    shownType() {
      const held = this.interruptCard();
      if (held !== null) return held.type;
      return this.answerShown() ? SCREEN.ANSWER : this.cardScreen();
    }

    screenOf(c) {
      for (let i = 0; c.screen !== '' && i < this.setup.nScreens; i++) {
        if (this.setup.screenNames[i] === c.screen) return i;
      }
      for (let i = 0; i < this.setup.nScreens; i++) {
        if (this.setup.screens[i] === c.type) return i;
      }
      return -1;
    }

    onScreen(c) {
      const held = this.interruptCard();
      if (held !== null) return c === held;
      if (this.answerShown()) return c.type === SCREEN.ANSWER;
      if (this.setup.nScreens === 0) return c.type === SCREEN.BOARD;
      return this.screenOf(c) === this.screen;
    }

    isRow(c) {
      return this.onScreen(c) && !c.strip;
    }

    shownCard(row) {
      for (const c of this.cards) {
        if (this.isRow(c) && row-- === 0) return c;
      }
      return null;
    }

    selectedRow() {
      let c;
      for (let row = 0; (c = this.shownCard(row)) !== null; row++) {
        if (c.id === this.selected) return row;
      }
      return 0;
    }

    selectedCard() {
      return this.shownCard(this.selectedRow());
    }

    cardIndex(id) {
      let i = 0;
      while (i < this.cards.length && this.cards[i].id !== id) i++;
      return i;
    }

    /* -- the render model -- */

    putButtons(strip, c) {
      strip.card = c.id;
      strip.of = c;
      for (const a of c.actions) {
        if (a.label === '') continue;
        strip.buttons.push({ label: a.label, close: false, verb: a.verb, action: a.id });
      }
    }

    stripCard() {
      for (const c of this.cards) {
        if (this.onScreen(c) && c.strip) return c;
      }
      return null;
    }

    renderStrip() {
      const strip = emptyStrip();
      const held = this.interruptCard();
      if (held !== null) {
        this.putButtons(strip, held);
        return strip;
      }
      const board = this.shownType() === SCREEN.BOARD;
      if (board && this.rowUntil !== 0) {
        const i = this.cardIndex(this.rowActions);
        if (i < this.cards.length && this.isRow(this.cards[i])) {
          this.putButtons(strip, this.cards[i]);
          strip.buttons.push({ label: CLOSE_LABEL, close: true, verb: VERB.NONE, action: '' });
          strip.row = true;
          return strip;
        }
      }
      let c = board ? this.stripCard() : null;
      if (c === null) c = this.selectedCard();
      if (c !== null) this.putButtons(strip, c);
      return strip;
    }

    themeName(d) {
      return d.on && ['platform', 'tracker', 'map'].indexOf(d.theme) >= 0 ? d.theme : 'platform';
    }

    doRender() {
      const r = emptyRender();
      r.display = this.setup.display;
      r.theme = this.themeName(this.setup.display);
      if (this.pair.active) {
        r.screen = SCREEN.PAIR;
        this.render = r;
        return;
      }
      const type = this.shownType();
      r.screen = this.creditsUntil !== 0 ? SCREEN.CREDITS : type;
      r.screenName = this.setup.nScreens > 0 ? this.setup.screenNames[this.screen] : '';
      r.blinkOff = this.blink.off;
      r.dimmed = this.light.dimmed;
      r.interrupt = this.interruptCard() !== null;
      r.marker = this.cards.some((c) => c.isTemplate);
      for (const c of this.cards) {
        if (!this.isRow(c)) continue;
        r.rows.push({ id: c.id, lines: c.lines, stale: c.stale, offline: false, card: c });
      }
      for (let i = 0; type === SCREEN.BOARD && !r.interrupt && i < this.link.rows.length; i++) {
        r.rows.push({ id: '', lines: [this.link.rows[i]], stale: false, offline: true, card: null });
      }
      r.selected = this.selectedRow();
      r.strip = this.renderStrip();
      r.credits = this.setup.credits.slice();
      this.render = r;
    }

    /* -- touch (R2) -- */

    endRowActions() {
      if (this.rowUntil !== 0) {
        this.rowUntil = 0;
        this.dirty = true;
      }
    }

    onTouch(pressed, x, y, hit, now, out) {
      const strip = this.render.strip;
      const btn = hit.kind === HIT.ACTION && hit.index < strip.buttons.length ? strip.buttons[hit.index] : null;
      const rows = this.render.rows;
      const row = hit.kind === HIT.ROW && hit.index < rows.length && !rows[hit.index].offline ? rows[hit.index] : null;
      if (now > this.light.idleSince) this.light.idleSince = now;
      if (pressed) {
        if (this.touch.down) return;
        this.touch.down = true;
        this.touch.woke = this.brighten(out);
        this.touch.x = x;
        this.touch.y = y;
        this.touch.began = btn !== null ? HIT.ACTION : row !== null ? HIT.ROW : hit.kind === HIT.TITLE ? HIT.TITLE : HIT.NONE;
        if (btn !== null) {
          this.touch.card = strip.card;
          this.touch.button = btn;
        } else if (row !== null) {
          this.touch.card = row.id;
        }
        return;
      }
      if (!this.touch.down) return;
      this.touch.down = false;
      if (this.touch.woke) return;
      const dx = Math.abs(x - this.touch.x), dy = Math.abs(y - this.touch.y);
      if (dx >= SWIPE_PX && dx > dy) {
        this.nextScreen();
        this.endRowActions();
        return;
      }
      if (this.touch.began === HIT.ROW && row !== null && row.id === this.touch.card) {
        this.selected = row.id;
        if (this.interruptCard() === null) {
          this.rowActions = row.id;
          this.rowUntil = now + ROW_ACTIONS_MS;
        }
        this.dirty = true;
        return;
      }
      const tb = this.touch.button;
      if (this.touch.began === HIT.ACTION && btn !== null && !btn.close && tb !== null && !tb.close &&
          strip.card === this.touch.card && btn.action === tb.action) {
        out.sent.push({ verb: btn.verb, action: btn.action, card: this.touch.card });
      } else if (this.touch.began === HIT.TITLE && hit.kind === HIT.TITLE) {
        this.nextScreen();
      }
      this.endRowActions();
    }

    /* -- cards -- */

    heldAs(c) {
      const i = this.cardIndex(c.id);
      if (i === this.cards.length) return false;
      const h = this.cards[i];
      return h.lines.length === c.lines.length && h.tone === c.tone && h.lines.every((l, k) => l === c.lines[k]);
    }

    static blinks(c) {
      return c.rows.some((r) => r.cells.some((cell) => cell.blink));
    }

    blinkTimer(now) {
      if (!this.blink.on) return;
      const held = this.cards.some(Core.blinks);
      const stop = !held || now >= this.blink.from + BLINK_FOR_MS;
      const k = Math.floor((now - this.blink.from) / BLINK_MS);
      const off = !stop && k % 2 === 1;
      if (off !== this.blink.off) {
        this.blink.off = off;
        this.dirty = true;
      }
      this.blink.on = !stop;
      this.blink.next = this.blink.from + (k + 1) * BLINK_MS;
    }

    /* Whether a card of order and arrived goes before b (goes_before, ADR 0021's decision 3): by order, a card without
     * one after those with one, and ties by when they first came. */
    static goesBefore(order, arrived, b) {
      const ka = order !== 0 ? order : 255, kb = b.order !== 0 ? b.order : 255;
      return ka !== kb ? ka < kb : arrived < b.arrived;
    }

    /* take_card: in the place of the card with its id, or, new or with a new order, in its place by its order; when
     * the store is full, the card that came first makes room. */
    takeCard(c) {
      let i = this.cardIndex(c.id);
      let held = i < this.cards.length;
      const since = held && this.cards[i].interrupt ? this.cards[i].since : 0;
      const arrived = held ? this.cards[i].arrived : ++this.arrivals;
      if (held && this.cards[i].order !== c.order) {
        this.cards.splice(i, 1);
        held = false;
      } else if (!held && this.cards.length === CARDS_MAX) {
        /* the card that came first among the rows, else among the interrupts, else the strip (first_came, A5) */
        const rank = (h) => (h.strip ? 2 : h.interrupt ? 1 : 0);
        let first = 0;
        this.cards.forEach((h, k) => {
          const f = this.cards[first];
          if (rank(h) < rank(f) || (rank(h) === rank(f) && h.arrived < f.arrived)) first = k;
        });
        this.cards.splice(first, 1);
      }
      if (!held) {
        for (i = 0; i < this.cards.length && !Core.goesBefore(c.order, arrived, this.cards[i]); i++);
        this.cards.splice(i, 0, c);
      }
      c.arrived = arrived;
      c.since = !c.interrupt ? 0 : since !== 0 ? since : ++this.interrupts;
      this.cards[i] = c;
    }

    sendVerb(b, out) {
      let card = '';
      if (b.verb === VERB.ACK || b.verb === VERB.ACT) {
        const c = this.selectedCard();
        if (c === null) return;
        card = c.id;
      }
      if (b.verb !== VERB.NONE) out.sent.push({ verb: b.verb, action: b.action, card });
    }

    nextScreen() {
      if (this.interruptCard() !== null) return;
      if (this.answerShown()) {
        this.answerOnTop = false;
      } else if (this.setup.nScreens > 0) {
        this.screen = (this.screen + 1) % this.setup.nScreens;
      }
      this.dirty = true;
    }

    pressVerb(b, out) {
      this.sendVerb(b, out);
      if (b.verb === VERB.NEXT) this.nextScreen();
    }

    onButton(btn, down, wake, t, out) {
      if (t > this.light.idleSince) this.light.idleSince = t;
      const p = this.press[btn];
      if (down) {
        p.down = true;
        p.consumed = this.brighten(out) || wake;
        p.tDown = t;
        return;
      }
      if (!p.down) return;
      p.down = false;
      if (p.consumed || t - p.tDown >= HOLD_MS) return;
      this.pressVerb(this.setup.buttons[btn][0], out);
    }

    expiryMs(c) {
      if (!this.clock.known) return NEVER;
      const left = c.expires - this.clock.unix;
      if (left <= 0) {
        const past = -left * 1000;
        return past >= this.clock.atMs ? 0 : this.clock.atMs - past;
      }
      return this.clock.atMs + left * 1000;
    }

    onLine(line, now, out) {
      const m = readLine(line);
      if (m === null) return;
      switch (m.kind) {
        case 'card': {
          if (now >= this.expiryMs(m.card)) {
            const i = this.cardIndex(m.card.id);
            if (i < this.cards.length) {
              this.cards.splice(i, 1);
              this.dirty = true;
            }
            break;
          }
          const changed = !this.heldAs(m.card);
          if (changed && Core.blinks(m.card)) {
            this.blink = { on: true, off: false, from: now, next: now + BLINK_MS };
          }
          this.takeCard(m.card);
          if (m.card.type === SCREEN.ANSWER) this.answerOnTop = true;
          this.dirty = true;
          break;
        }
        case 'setup':
          this.takeSetup(m.setup);
          out.stored = m.setup.line;
          this.creditsUntil = this.setup.credits.length > 0 ? now + CREDITS_MS : 0;
          this.dirty = true;
          break;
        case 'time':
          this.clock = { known: true, unix: m.unix, atMs: now };
          break;
        case 'clear': {
          const i = this.cardIndex(m.id);
          if (i < this.cards.length) {
            this.cards.splice(i, 1);
            this.dirty = true;
          }
          break;
        }
      }
    }

    takeSetup(setup) {
      this.setup = setup;
      this.light.apply = setup.display.on;
      this.screen = 0;
    }

    onLink(state, now) {
      const wasUp = this.link.state === LINK.CONNECTED;
      this.link.state = state;
      if (state === LINK.CONNECTED) {
        this.link.fetchAt = 0;
        if (this.link.rows.length > 0) {
          this.link.rows = [];
          this.dirty = true;
        }
      } else if (wasUp) {
        this.link.fetchAt = now + LINK_DOWN_FETCH_MS;
      }
    }

    fetchTimer(now, out) {
      const o = this.setup.offline;
      if (this.link.fetchAt === 0 || now < this.link.fetchAt) return;
      if (!o.on) {
        this.link.fetchAt = 0;
        return;
      }
      out.fetch = o.url;
      this.link.fetchAt += o.everyS * 1000;
      if (this.link.fetchAt <= now) this.link.fetchAt = now + o.everyS * 1000;
    }

    onFetch(ok, rows) {
      if (!ok || this.link.state === LINK.CONNECTED) return;
      this.link.rows = rows.slice(0, OFFLINE_MAX).map(String);
      this.dirty = true;
    }

    /* -- the backlight (R5) -- */

    appOff() {
      return !this.cards.some((c) => c.strip);
    }

    waitingToDim() {
      return this.light.off && !this.light.dimmed && this.setup.display.on && !this.pair.active;
    }

    brighten() {
      if (!this.light.dimmed) return false;
      this.light.dimmed = false;
      this.dirty = true;
      return true;
    }

    lightTimer(now) {
      const off = this.appOff();
      if (off !== this.light.off) {
        this.light.off = off;
        if (off && now > this.light.idleSince) this.light.idleSince = now;
      }
      if (!off || !this.setup.display.on) {
        this.brighten();
      } else if (this.waitingToDim() && now >= this.light.idleSince + DIM_AFTER_MS) {
        this.light.dimmed = true;
        this.dirty = true;
      }
      this.light.apply = false;
    }

    runTimers(now, out) {
      this.lightTimer(now);
      this.blinkTimer(now);
      this.fetchTimer(now, out);
      if (this.creditsUntil !== 0 && now >= this.creditsUntil) {
        this.creditsUntil = 0;
        this.dirty = true;
      }
      if (this.rowUntil !== 0 && now >= this.rowUntil) this.endRowActions();
      for (let btn = 0; btn < 2; btn++) {
        const p = this.press[btn];
        if (p.down && !p.consumed && now >= p.tDown + HOLD_MS) {
          p.consumed = true;
          this.pressVerb(this.setup.buttons[btn][1], out);
        }
      }
      for (let i = this.cards.length; i-- > 0;) {
        if (now >= this.expiryMs(this.cards[i])) {
          this.cards.splice(i, 1);
          this.dirty = true;
        }
      }
    }

    nextDeadline() {
      let d = this.creditsUntil !== 0 ? this.creditsUntil : NEVER;
      if (this.rowUntil !== 0 && this.rowUntil < d) d = this.rowUntil;
      if (this.blink.on && this.blink.next < d) d = this.blink.next;
      if (this.waitingToDim() && this.light.idleSince + DIM_AFTER_MS < d) d = this.light.idleSince + DIM_AFTER_MS;
      if (this.link.fetchAt !== 0 && this.setup.offline.on && this.link.fetchAt < d) d = this.link.fetchAt;
      for (const p of this.press) {
        if (p.down && !p.consumed && p.tDown + HOLD_MS < d) d = p.tDown + HOLD_MS;
      }
      for (const c of this.cards) {
        const e = this.expiryMs(c);
        if (e < d) d = e;
      }
      return d;
    }

    /**
     * One event at time now: {kind: 'boot', setup, unpaired} (setup: a stored setup line, or ''), {kind: 'line',
     * line}, {kind: 'button', btn: 'BOOT'|'PWR', down, t}, {kind: 'link', up}, {kind: 'touch', pressed, x, y, hit:
     * {kind, index}} (x, y in panel pixels), {kind: 'deadline'} or {kind: 'fetch', ok, rows}.
     */
    handle(ev, now) {
      const out = { deadline: NEVER, sent: [], stored: null, fetch: null };
      const btnT = ev.kind === 'button' && ev.t !== undefined && ev.t < now ? ev.t : now;
      if (!this.pair.active) this.runTimers(btnT, out);
      switch (ev.kind) {
        case 'boot':
          if (ev.setup) {
            const m = readLine(ev.setup);
            if (m !== null && m.kind === 'setup') this.takeSetup(m.setup);
          }
          if (this.setup.offline.on) this.link.fetchAt = now + LINK_DOWN_FETCH_MS;
          if (ev.unpaired) {
            this.pair.active = true;
            this.dirty = true;
          }
          break;
        case 'line':
          this.onLine(ev.line, now, out);
          break;
        case 'button':
          if (!this.pair.active) {
            this.onButton(ev.btn === 'BOOT' ? BTN.BOOT : BTN.PWR, ev.down, ev.wake === true, ev.t !== undefined ? ev.t : now, out);
          }
          break;
        case 'link':
          this.onLink(ev.up ? LINK.CONNECTED : LINK.DOWN, now);
          break;
        case 'touch':
          this.onTouch(ev.pressed, ev.x, ev.y, ev.hit || { kind: HIT.NONE, index: 0 }, now, out);
          break;
        case 'fetch':
          this.onFetch(ev.ok !== false, ev.rows || []);
          break;
      }
      if (!this.pair.active) this.runTimers(now, out);
      if (this.dirty) {
        this.dirty = false;
        this.doRender();
      }
      out.deadline = this.pair.active ? NEVER : this.nextDeadline();
      return out;
    }
  }

  /* ---- the themes (theme.c) ---- */

  const INK = {
    NONE: 0, FG: 1, DIM: 2, HI: 3, ACCENT: 4, WARN: 5, LIVE: 6, BAD: 7, TIME: 8, NOW: 9, SEL: 10, BADGE: 11, BTN: 12,
    BTN_INK: 13, PRIMARY: 14, RGB: 15,
  };

  function palette(o) {
    const ink = [];
    for (const k of Object.keys(o)) ink[INK[k]] = o[k];
    return ink;
  }

  const THEMES = {
    platform: {
      name: 'platform', dots: true, badgeBlock: true, bg: 0x070504, unlit: 0x21160a,
      ink: palette({
        FG: 0xffb21e, DIM: 0xa06a12, HI: 0xfff1cf, ACCENT: 0xffb21e, WARN: 0xff7a1a, LIVE: 0xffb21e, BAD: 0xff4a3a,
        TIME: 0xffb21e, NOW: 0xffffff, SEL: 0xffffff, BADGE: 0xff3b2f, BTN: 0x8a5a10, BTN_INK: 0xffb21e, PRIMARY: 0xffb21e,
      }),
    },
    tracker: {
      name: 'tracker', dots: true, badgeBlock: false, bg: 0x050505, unlit: 0x171717,
      ink: palette({
        FG: 0xf2f2f2, DIM: 0x8d8d8d, HI: 0xffd24a, ACCENT: 0x62b6ff, WARN: 0xffb21e, LIVE: 0x3ee06b, BAD: 0xff4a3a,
        TIME: 0x62b6ff, NOW: 0xffffff, SEL: 0xffffff, BADGE: 0xf2f2f2, BTN: 0x4b4b4b, BTN_INK: 0xf2f2f2, PRIMARY: 0x62b6ff,
      }),
    },
    map: {
      name: 'map', dots: false, badgeBlock: true, bg: 0xf6f4ee, unlit: 0xf6f4ee,
      ink: palette({
        FG: 0x1b1b22, DIM: 0x6f6b64, HI: 0x1b1b22, ACCENT: 0x1b1b22, WARN: 0xc2410c, LIVE: 0x1b1b22, BAD: 0xc81e1e,
        TIME: 0x1b1b22, NOW: 0xffffff, SEL: 0x1b1b22, BADGE: 0xdc241f, BTN: 0x1b1b22, BTN_INK: 0x1b1b22, PRIMARY: 0x1b1b22,
      }),
    },
  };

  /** The theme called name; platform for one it doesn't know (R6.4). */
  function theme(n) {
    return Object.prototype.hasOwnProperty.call(THEMES, n) ? THEMES[n] : THEMES.platform;
  }

  function hueChannel(p, q, t) {
    if (t < 0) t += 1;
    if (t > 1) t -= 1;
    if (t < 1 / 6) return p + (q - p) * 6 * t;
    if (t < 0.5) return q;
    if (t < 2 / 3) return p + (q - p) * (2 / 3 - t) * 6;
    return p;
  }

  function channelByte(v) {
    const b = Math.floor(v * 255 + 0.5);
    return b < 0 ? 0 : b > 255 ? 255 : b;
  }

  /** D29's rule for a host's colour on the dot themes (ui_lift). */
  function lift(rgb) {
    const r = ((rgb >> 16) & 0xff) / 255, g = ((rgb >> 8) & 0xff) / 255, b = (rgb & 0xff) / 255;
    const mx = Math.max(r, g, b), mn = Math.min(r, g, b);
    let l = (mx + mn) / 2;
    const d = mx - mn;
    const s = d === 0 ? 0 : d / (1 - Math.abs(2 * l - 1));
    if (s < 0.1 && l < 0.2) return 0xe6e6e6;
    if (l >= 0.55) return rgb;
    let h = 0;
    if (d !== 0) {
      if (mx === r) h = (((g - b) / d + 6) % 6) / 6;
      else if (mx === g) h = ((b - r) / d + 2) / 6;
      else h = ((r - g) / d + 4) / 6;
    }
    l = 0.55;
    const q = l < 0.5 ? l * (1 + s) : l + s - l * s, p = 2 * l - q;
    return (channelByte(hueChannel(p, q, h + 1 / 3)) << 16) | (channelByte(hueChannel(p, q, h)) << 8) |
      channelByte(hueChannel(p, q, h - 1 / 3));
  }

  /** The 0xRRGGBB an ink paints in theme t (ui_ink_rgb). */
  function inkRGB(t, ink) {
    if (ink.role === INK.RGB) return t.dots ? lift(ink.rgb) : ink.rgb;
    return ink.role < INK.RGB ? t.ink[ink.role] : t.ink[INK.FG];
  }

  /* ---- the layout (layout.c) ---- */

  const GW = 160, GH = 43, DOT_PX = 4, BOXES_MAX = 160, TARGETS_MAX = 12;
  const UI = { SMALL: 0, BIG: 1, HUGE: 2 };
  const BOX = { TEXT: 0, FILL: 1, BADGE: 2, CHIP: 3, ICON: 4, LINE: 5, RING: 6, BUTTON: 7 };
  const TARGET = { ROW: 0, ACTION: 1, TITLE: 2 };
  const TARGET_NAMES = ['row', 'action', 'title'];
  const ROW_X0 = 2, ROW_X1 = 160, ROW_Y0 = 1, ROW_PITCH = 10, ROWS_MAX = 3, STRIP_Y = 29, STRIP_H = 14;
  const STRIP_X1 = 88, STRIP_BTN_X0 = 89, STRIP_TRACK_X1 = 3, STRIP_TRACK_X2 = 86;
  const BADGE_W = 25, BADGE_H = 9, CHIP_W = 3, CHIP_H = 9, GAP = 3, GAP_CHIP = 7, GAP_AFTER_CHIP = 2, GAP_RIGHT = 5;
  const GAP_ICON = 2, STRIP_BTN_W = 22, STRIP_BTN_GAP = 1, ACTION_BTN_W = 30, ACTION_BTN_GAP = 2, CLOSE_BTN_W = 18;
  const SEG_W = 2, TITLE_Y = 1, TITLE_H = 8, BODY_Y = 10, BODY_Y_BARE = 1, HUGE_GAP = 6, TRACK_LINE = 6, TRACK_INSET = 2;
  const TRACK_END_GAP = 2, INLINE_TRACK_W = 23, INLINE_TRACK_LINE = 2, CREDITS_Y = 13, CREDITS_PITCH = 7;
  const NOTE_Y = STRIP_Y + 4;
  const SMALL_LINE_DROP = 1; /* a line in the small dots, in a body with no title: its cap this far under its row's (ADR 0021's decision 1) */
  const SMALL_LINE_PITCH = 7; /* ... and under a title: the lines' caps' tops 7 apart, at 10, 17 and 24 (task 9f.1) */
  const ELLIPSIS = '…';
  const TEXT_MAX = 160; /* a text's bytes in the firmware (APP_TEXT_MAX) */

  const div = (a, b) => Math.trunc(a / b); /* C's integer division */
  const utf8Len = (cps) => cps.reduce((n, c) => n + (c.codePointAt(0) < 0x80 ? 1 : c.codePointAt(0) < 0x800 ? 2 : c.codePointAt(0) < 0x10000 ? 3 : 4), 0);
  const role = (r) => ({ role: r, rgb: 0 });

  /** A painter for the dot fonts in dotfont (internal/setup/web/dotfont.json, tools/dotfont's). */
  function painter(dotfont) {
    const fontOf = (size) => (size === UI.SMALL ? dotfont.small : dotfont.big);

    function glyph(f, ch) {
      if (f.upper && ch >= 'a' && ch <= 'z') ch = ch.toUpperCase();
      return f.glyphs[ch] || f.glyphs[f.fallback];
    }

    function icon(n) {
      return n !== '' && Object.prototype.hasOwnProperty.call(dotfont.icons, n) ? dotfont.icons[n] : null;
    }

    function textW(text, size) {
      const f = fontOf(size), k = size === UI.HUGE ? 2 : 1;
      let w = 0;
      for (const ch of text) w += (glyph(f, ch).w + f.gap) * k;
      return w > 0 ? w - f.gap * k : 0;
    }

    const iconW = (n) => (icon(n) !== null ? icon(n).w : 0);
    const iconH = (n) => icon(n).rows.length;

    /* text cut to fit maxW dots in size, with an ellipsis (fit) */
    function fit(text, size, maxW) {
      const cps = Array.from(text);
      while (utf8Len(cps) > TEXT_MAX) cps.pop();
      const out = cps.join('');
      if (textW(out, size) <= maxW) return out;
      let len = cps.length;
      while (len > 0) {
        len--;
        if (utf8Len(cps.slice(0, len)) + 4 <= TEXT_MAX + 1 && textW(cps.slice(0, len).join('') + ELLIPSIS, size) <= maxW) break;
      }
      while (len > 0 && (cps[len - 1] === ' ' || cps[len - 1] === '\t')) len--;
      const buf = cps.slice(0, len).join('') + ELLIPSIS;
      return textW(buf, size) > maxW ? '' : buf;
    }

    function layout(r, now) {
      const l = { boxes: [], targets: [] };
      const blinkOff = r.blinkOff;
      /* the body being laid out is a notice's, brief's or answer's: its lines, the text cells of the body's own (big)
       * size or the card's lines when it has no rows, are drawn in the small dots (ADR 0021's decision 1) */
      let smallLines = false;
      /* ... each line's cap this far under its row's: SMALL_LINE_DROP, or 0 under a title */
      let smallDrop = SMALL_LINE_DROP;
      /* the rows being laid out are an app's own screen's three (layListScreen): every cell in the small dots, and an
       * icon with its foot on theirs (iconY), so each row stays in its SMALL_LINE_PITCH and the third above the strip */
      let smallRows = false;

      function add(kind, x, y, w, h, ink) {
        if (l.boxes.length === BOXES_MAX) return null;
        const b = { kind, size: 0, seg: 0, round: false, dash: false, primary: false, x, y, w, h, ink, text: '' };
        l.boxes.push(b);
        return b;
      }

      function addText(x, y, text, size, ink) {
        if (text === '') return;
        const cap = size === UI.SMALL ? dotfont.small.cap : dotfont.big.cap * (size === UI.HUGE ? 2 : 1);
        const b = add(BOX.TEXT, x, y, textW(text, size), cap, ink);
        if (b !== null) {
          b.size = size;
          b.text = text;
        }
      }

      function addTarget(kind, index, x, y, w, h) {
        if (l.targets.length === TARGETS_MAX) return;
        l.targets.push({ kind, index, x, y, w, h });
      }

      function addIcon(x, y, n, ink) {
        const b = add(BOX.ICON, x, y, iconW(n), iconH(n), ink);
        if (b !== null) b.text = n;
      }

      const inkOf = (tone, c, dflt) => (c != null && c.on ? { role: INK.RGB, rgb: c.rgb }
        : role(tone !== TONE_NONE && tone <= TONE_BAD ? tone : dflt));

      function sizeOf(c, dflt) {
        switch (c.size) {
          case SIZE.SMALL: return UI.SMALL;
          case SIZE.BIG: return UI.BIG;
          case SIZE.HUGE: return UI.HUGE;
          default: return dflt;
        }
      }

      function clockText() {
        if (now == null || !now.clockKnown) return '';
        const mins = ((Math.trunc(now.unix / 60) % 1440) + 1440) % 1440;
        return String(div(mins, 60)).padStart(2, '0') + ':' + String(mins % 60).padStart(2, '0');
      }

      const cellText = (c) => (c.style === STYLE.CLOCK ? clockText() : c.text);
      const defaultInk = (c) => (c.style === STYLE.TIME ? INK.TIME : INK.FG);
      const cellInk = (c, dflt) => (c.blink && blinkOff ? role(INK.NONE) : inkOf(c.tone, null, dflt));
      const isRight = (c) => c.style === STYLE.TIME || c.style === STYLE.CLOCK || c.style === STYLE.ICON;
      /* an icon's top beside text whose cap's top is y: y; in a list screen's small rows, its foot on the small dots' */
      const iconY = (n, y) => (smallRows ? y + dotfont.small.cap - iconH(n) : y);

      function layRight(c, x1, y, dflt) {
        const size = sizeOf(c, dflt), ink = cellInk(c, defaultInk(c)), text = cellText(c);
        let x = x1 - textW(text, size);
        addText(x, y, text, size, ink);
        if (c.style === STYLE.ICON) {
          const iw = iconW(c.icon);
          if (iw > 0) {
            x -= iw + (text !== '' ? GAP_ICON : 0);
            addIcon(x, iconY(c.icon, y), c.icon, ink);
          }
        }
        return x;
      }

      function layLeft(c, track, x, limit, y, dflt) {
        const size = sizeOf(c, dflt);
        switch (c.style) {
          case STYLE.BADGE: {
            const b = add(BOX.BADGE, x, y - 1, BADGE_W, BADGE_H, inkOf(c.tone, c.color, INK.BADGE));
            if (b !== null) {
              b.size = UI.BIG;
              b.text = fit(c.text, UI.BIG, BADGE_W - 2);
            }
            return BADGE_W;
          }
          case STYLE.CHIP: {
            const b = add(BOX.CHIP, x, y - 1, CHIP_W, CHIP_H, inkOf(c.tone, c.color, INK.FG));
            if (b !== null) b.dash = c.dash;
            return CHIP_W;
          }
          case STYLE.ICON: {
            const iw = iconW(c.icon), ink = cellInk(c, INK.FG);
            let w = 0;
            if (iw > 0) {
              addIcon(x, iconY(c.icon, y), c.icon, ink);
              w = iw + (c.text !== '' ? GAP_ICON : 0);
            }
            const text = fit(c.text, size, limit - x - w);
            addText(x + w, y, text, size, ink);
            return w + textW(text, size);
          }
          case STYLE.TRACK:
            if (x + INLINE_TRACK_W > limit) return 0;
            layTrack(track, x, x + INLINE_TRACK_W - 1, y + INLINE_TRACK_LINE);
            return INLINE_TRACK_W;
          default: {
            if (smallLines && c.style === STYLE.TEXT && size === UI.BIG) { /* a line, in the small dots */
              const line = fit(c.text, UI.SMALL, limit - x);
              addText(x, y + smallDrop, line, UI.SMALL, cellInk(c, defaultInk(c)));
              return textW(line, UI.SMALL);
            }
            const text = fit(cellText(c), size, limit - x);
            addText(x, y, text, size, cellInk(c, defaultInk(c)));
            return textW(text, size);
          }
        }
      }

      function layCells(row, x0, x1, y, dflt) {
        const n = row.cells.length;
        let firstRight = n;
        while (firstRight > 0 && isRight(row.cells[firstRight - 1])) firstRight--;
        let limit = x1;
        for (let i = n - 1; i >= firstRight; i--) {
          limit = layRight(row.cells[i], i === n - 1 ? x1 : limit - GAP_RIGHT, y, dflt);
        }
        if (firstRight < n) limit -= GAP;
        let x = x0;
        for (let i = 0; i < firstRight; i++) {
          const c = row.cells[i];
          if (i > 0) {
            x += c.style === STYLE.CHIP ? GAP_CHIP : row.cells[i - 1].style === STYLE.CHIP ? GAP_AFTER_CHIP : GAP;
          }
          if (x >= limit) break;
          x += layLeft(c, row.track, x, limit, y, dflt);
        }
      }

      const trackOf = (row) => (row.cells.length === 1 && row.cells[0].style === STYLE.TRACK ? row.track : null);

      function trackX(x1, x2, f) {
        const d = Math.floor(f * 10000 + 0.5) / 10000;
        return Math.floor(x1 + (x2 - x1) * d + 0.5);
      }

      function inkAt(t, f) {
        for (let i = 0; i < t.segs.length; i++) {
          if (t.segs[i].to >= f || i === t.segs.length - 1) return inkOf(t.segs[i].tone, t.segs[i].color, INK.FG);
        }
        return role(INK.FG);
      }

      /* near the screen's edge a label is moved in, so it's whole in a row's room, dots ROW_X0 to ROW_X1 - 1 (F2, F4) */
      function addLabel(drawn, label, cx, y) {
        if (label === '') return;
        const w = textW(label, UI.SMALL);
        let x = cx - div(w, 2);
        if (x + w > ROW_X1) x = ROW_X1 - w;
        if (x < ROW_X0) x = ROW_X0;
        for (const d of drawn) {
          if (x <= d.x1 && x + w - 1 >= d.x0 && y <= d.y1 && y + dotfont.small.cap - 1 >= d.y0) return;
        }
        drawn.push({ x0: x, y0: y, x1: x + w - 1, y1: y + dotfont.small.cap - 1 });
        addText(x, y, label, UI.SMALL, role(INK.DIM));
      }

      function layTrack(t, x1, x2, y) {
        let from = 0;
        for (const s of t.segs) {
          const xa = trackX(x1, x2, from), xb = trackX(x1, x2, s.to);
          from = s.to;
          if (xb < xa) continue;
          const b = add(BOX.LINE, xa, y, xb - xa + 1, s.w !== 0 ? s.w : SEG_W, inkOf(s.tone, s.color, INK.FG));
          if (b !== null) b.seg = s.kind;
        }
        for (let pass = 0; pass < 2; pass++) {
          for (const m of t.marks) {
            const x = trackX(x1, x2, m.at);
            if ((m.kind === MARK.RING) !== (pass === 1)) continue;
            switch (m.kind) {
              case MARK.TICK:
                add(BOX.FILL, x, y - 2, 1, 2, inkAt(t, m.at));
                break;
              case MARK.END:
                add(BOX.FILL, x, y - 2, 1, 6, inkAt(t, m.at));
                break;
              case MARK.RING:
                add(BOX.RING, x, y, 5, 5, role(INK.NOW));
                break;
              case MARK.ICON: {
                const iw = iconW(m.icon);
                if (iw > 0) {
                  const ih = iconH(m.icon);
                  const ix = m.at <= 0 ? x1 - TRACK_END_GAP - iw : m.at >= 1 ? x2 + TRACK_END_GAP : x - div(iw, 2);
                  const iy = m.at <= 0 || m.at >= 1 ? y - 3 : y - 2 - ih;
                  addIcon(ix, iy, m.icon, inkAt(t, m.at));
                }
                break;
              }
            }
          }
        }
        const drawn = [];
        from = 0;
        for (const s of t.segs) {
          const xa = trackX(x1, x2, from), xb = trackX(x1, x2, s.to);
          from = s.to;
          addLabel(drawn, s.label, div(xa + xb, 2), y + 4);
        }
        for (const m of t.marks) addLabel(drawn, m.label, trackX(x1, x2, m.at), y - 7);
      }

      function layTrackIn(t, x0, x1, y) {
        let lw = 0, rw = 0;
        for (const m of t.marks) {
          const iw = m.kind === MARK.ICON ? iconW(m.icon) : 0;
          if (m.at <= 0 && iw > lw) lw = iw;
          else if (m.at >= 1 && iw > rw) rw = iw;
        }
        layTrack(t, x0 + (lw > 0 ? lw + TRACK_END_GAP : TRACK_INSET), x1 - 1 - (rw > 0 ? rw + TRACK_END_GAP : TRACK_INSET), y);
      }

      function layButtons(s, w, x, gap, size, primary) {
        s.buttons.forEach((btn, i) => {
          const b = add(BOX.BUTTON, x, STRIP_Y, w[i], STRIP_H, role(INK.BTN));
          if (b !== null) {
            b.size = size;
            b.primary = primary && i === 0 && !btn.close;
            b.text = fit(btn.label, size, w[i] - 2);
          }
          addTarget(TARGET.ACTION, i, x, STRIP_Y, w[i], STRIP_H);
          x += w[i] + gap;
        });
      }

      function layStripButtons(s) {
        const n = s.buttons.length, w = [];
        let total = 0;
        for (let i = 0; i < n; i++) {
          w[i] = Math.max(textW(s.buttons[i].label, UI.SMALL) + 5, STRIP_BTN_W);
          total += w[i] + (i > 0 ? STRIP_BTN_GAP : 0);
        }
        if (total > GW - STRIP_BTN_X0) {
          for (let i = 0; i < n; i++) w[i] = div(GW - STRIP_BTN_X0 - (n - 1) * STRIP_BTN_GAP, n);
          total = n * w[0] + (n - 1) * STRIP_BTN_GAP;
        }
        layButtons(s, w, GW - total, STRIP_BTN_GAP, UI.SMALL, false);
      }

      function layActionBar(s) {
        const n = s.buttons.length, w = [];
        let total = 0, size = UI.BIG;
        for (let pass = 0; pass < 2; pass++) {
          total = 0;
          for (let i = 0; i < n; i++) {
            const min = size === UI.BIG ? ACTION_BTN_W : STRIP_BTN_W;
            const tw = textW(s.buttons[i].label, size) + (size === UI.BIG ? 10 : 8);
            w[i] = size === UI.BIG && s.buttons[i].close ? CLOSE_BTN_W : tw < min ? min : tw;
            total += w[i] + (i > 0 ? ACTION_BTN_GAP : 0);
          }
          if (total <= GW - 2) break;
          size = UI.SMALL;
        }
        if (total > GW - 2 && n > 0) { /* still too many: share the 158 dots, as the session strip's buttons do (B3) */
          for (let i = 0; i < n; i++) w[i] = div(GW - 2 - (n - 1) * ACTION_BTN_GAP, n);
          total = n * w[0] + (n - 1) * ACTION_BTN_GAP;
        }
        const x = GW - total;
        if (s.of !== null && s.of.note !== '') {
          addText(ROW_X0, NOTE_Y, fit(s.of.note, UI.SMALL, x - 5), UI.SMALL, role(INK.DIM));
        }
        layButtons(s, w, x, ACTION_BTN_GAP, size, true);
      }

      function layStrip(c, s) {
        let textDone = false, trackDone = false;
        for (const row of c.rows) {
          const t = trackOf(row);
          if (t !== null && !trackDone) {
            layTrack(t, STRIP_TRACK_X1, STRIP_TRACK_X2, STRIP_Y + 10);
            trackDone = true;
          } else if (t === null && !textDone) {
            const small = { cells: row.cells.map((cell) => Object.assign({}, cell, { size: SIZE.SMALL })), track: row.track };
            layCells(small, ROW_X0, STRIP_X1, STRIP_Y + 1, UI.SMALL);
            textDone = true;
          }
        }
        layStripButtons(s);
      }

      function layBoardStrip(s) {
        if (s.of !== null && s.of.strip && !s.row) layStrip(s.of, s);
        else if (s.buttons.length > 0) layActionBar(s);
      }

      const boardSlots = (row) => (row.card !== null && row.card.rows.length >= 2 && trackOf(row.card.rows[1]) !== null ? 3 : 1);
      const rowTag = (row) => (row.offline ? 'offline' : row.stale ? 'stale' : null);

      /* one board row in its slots: given three, a card's track row too; in a list screen's small rows, all of it in
       * the small dots */
      function layBoardRow(row, y, slots) {
        const c = row.card, tag = rowTag(row), size = smallRows ? UI.SMALL : UI.BIG;
        let x1 = ROW_X1;
        if (tag !== null) {
          const tw = textW(tag, UI.SMALL);
          addText(ROW_X1 - tw, smallRows ? y : y + 1, tag, UI.SMALL, role(INK.DIM));
          x1 = ROW_X1 - tw - GAP_RIGHT;
        }
        if (c !== null && c.rows.length > 0) {
          const first = c.rows[0];
          const cells = first.cells.map((cell) => {
            let out = cell;
            if (row.stale && cell.style !== STYLE.BADGE && cell.style !== STYLE.CHIP) out = Object.assign({}, out, { tone: TONE_DIM });
            if (smallRows) out = Object.assign({}, out, { size: SIZE.SMALL });
            return out;
          });
          layCells({ cells, track: first.track }, ROW_X0, x1, y, size);
          if (slots === 3) layTrackIn(trackOf(c.rows[1]), ROW_X0, ROW_X1, y + ROW_PITCH + TRACK_LINE);
          return;
        }
        addText(ROW_X0, y, fit(row.lines.length > 0 ? row.lines[0] : '', size, x1 - ROW_X0), size,
          role(row.stale ? INK.DIM : INK.FG));
      }

      /* no row is dropped (ADR 0021's decision 5): each of the first slotsMax rows gets a slot, and a card with a track
       * takes its two extra slots, in row order, only from those no row needs; slots are pitch apart */
      function layBoardRows(y0, slotsMax, pitch) {
        const shown = Math.min(r.rows.length, slotsMax);
        let free = slotsMax - shown, slot = 0;
        for (let i = 0; i < shown; i++) {
          let extra = boardSlots(r.rows[i]) - 1;
          if (extra > free) extra = 0;
          free -= extra;
          const slots = 1 + extra, y = y0 + slot * pitch;
          if (r.strip.row && r.selected === i) add(BOX.FILL, 0, y - 1, 1, BADGE_H, role(INK.SEL));
          layBoardRow(r.rows[i], y, slots);
          addTarget(TARGET.ROW, i, 0, y - 1, GW, slots * pitch);
          slot += slots;
        }
      }

      function layTitleIn(title, ic, ink) {
        const clock = clockText(), cw = textW(clock, UI.SMALL), iw = ic !== null ? iconW(ic) : 0;
        let x = ROW_X0;
        addText(GW - 2 - cw, TITLE_Y, clock, UI.SMALL, role(INK.DIM));
        if (iw > 0) {
          addIcon(x, 0, ic, role(ink));
          x += iw + 3;
        }
        addText(x, TITLE_Y, fit(title, UI.SMALL, GW - 2 - cw - 6 - x), UI.SMALL, role(ink));
        addTarget(TARGET.TITLE, 0, 0, 0, GW, TITLE_H);
      }

      const layTitle = (title) => layTitleIn(title, null, INK.FG);

      function layBoard() {
        if (r.rows.some((row) => row.offline)) {
          layTitleIn('no link to the mac', 'warn', INK.WARN);
          layBoardRows(BODY_Y, 2, ROW_PITCH);
          if (r.strip.buttons.length === 0) {
            addText(ROW_X0, NOTE_Y - 1, 'times direct from tfl, every 60 s', UI.SMALL, role(INK.DIM));
            addText(ROW_X0, NOTE_Y + 5, 'leave-by waits for the mac', UI.SMALL, role(INK.DIM));
            return;
          }
        } else {
          layBoardRows(ROW_Y0, ROWS_MAX, ROW_PITCH);
        }
        layBoardStrip(r.strip);
      }

      /* a card's rows, pitch apart; a row that would end below the strip's top isn't drawn (the firmware logs it) */
      function layBody(c, y, pitch) {
        let x0 = ROW_X0;
        for (let i = 0; i < c.rows.length && y + dotfont.small.cap <= STRIP_Y; i++) {
          const t = trackOf(c.rows[i]);
          /* a titled small-dot body's third row (its cap's top at 24) has room for the small dots alone: every cell on it
           * is in the small dots, as F10's three tube rows are; a badge, a chip or a track can't shrink, so that row isn't
           * drawn (the firmware records it as a cut) */
          const smallOnly = y + dotfont.big.cap > STRIP_Y;
          if (smallOnly && (t !== null || c.rows[i].cells.some((cell) => cell.style === STYLE.BADGE || cell.style === STYLE.CHIP || cell.style === STYLE.TRACK))) {
            y += pitch;
            continue;
          }
          if (t !== null) {
            layTrackIn(t, x0, ROW_X1, y + TRACK_LINE);
            y += 2 * ROW_PITCH;
            continue;
          }
          if (smallOnly) {
            smallRows = true; /* an icon's foot on the small dots' */
            layCells({ cells: c.rows[i].cells.map((cell) => Object.assign({}, cell, { size: SIZE.SMALL })), track: c.rows[i].track }, x0, ROW_X1, y, UI.SMALL);
            smallRows = false;
            y += pitch;
            continue;
          }
          let cells = c.rows[i].cells;
          const first = cells[0];
          if (i === 0 && cells.length > 0 && first.size === SIZE.HUGE && (first.style === STYLE.TEXT || first.style === STYLE.CLOCK)) {
            const text = fit(cellText(first), UI.HUGE, ROW_X1 - x0);
            addText(x0, y, text, UI.HUGE, cellInk(first, defaultInk(first)));
            x0 += textW(text, UI.HUGE) + HUGE_GAP;
            cells = cells.slice(1);
          }
          layCells({ cells, track: c.rows[i].track }, x0, ROW_X1, y, UI.BIG);
          y += pitch;
        }
      }

      /* a card's lines, with no rows, pitch apart: in the big dots, or a notice's, brief's or answer's in the small ones;
       * a line that would end below the strip's top isn't drawn */
      function layLines(row, y, pitch) {
        const size = smallLines ? UI.SMALL : UI.BIG, drop = smallLines ? smallDrop : 0;
        const cap = smallLines ? dotfont.small.cap : dotfont.big.cap;
        for (let i = 0; i < row.lines.length; i++, y += pitch) {
          if (y + drop + cap > STRIP_Y) continue;
          addText(ROW_X0, y + drop, fit(row.lines[i], size, ROW_X1 - ROW_X0), size, role(row.stale ? INK.DIM : INK.FG));
        }
      }

      function layCardScreen() {
        const row = r.rows.length > 0 ? r.rows[r.selected < r.rows.length ? r.selected : 0] : null;
        const c = row !== null ? row.card : null;
        const title = c !== null && c.title !== '' ? c.title : r.interrupt ? '' : r.screenName;
        let y = BODY_Y_BARE;
        const titled = title !== '' && !r.dimmed;
        if (titled) {
          layTitle(title);
          y = BODY_Y;
        }
        /* a notice's, brief's or answer's lines are in the small dots; under a title, SMALL_LINE_PITCH apart, so its three
         * fit above the strip (task 9f.1); every other body's rows are ROW_PITCH apart */
        smallLines = c !== null && (c.type === SCREEN.NOTICE || c.type === SCREEN.BRIEF || c.type === SCREEN.ANSWER);
        smallDrop = titled ? 0 : SMALL_LINE_DROP;
        const pitch = smallLines && titled ? SMALL_LINE_PITCH : ROW_PITCH;
        if (c !== null && c.rows.length > 0) layBody(c, y, pitch);
        else if (row !== null) layLines(row, y, pitch);
        smallLines = false;
        if (r.dimmed) {
          if (c !== null && c.note !== '') addText(ROW_X0, NOTE_Y, fit(c.note, UI.SMALL, ROW_X1 - ROW_X0), UI.SMALL, role(INK.DIM));
        } else if (r.strip.of !== null || r.strip.buttons.length > 0) {
          layActionBar(r.strip);
        }
      }

      /* an app's own screen: two rows in the big dots, ROW_PITCH apart, as the mockup's tube screen's; more, such as three
       * tube lines, are three in the small dots, SMALL_LINE_PITCH apart, their caps' tops at 10, 17 and 24 (F10) */
      function layListScreen() {
        const c = r.rows.length > 0 ? r.rows[0].card : null;
        layTitle(c !== null && c.title !== '' ? c.title : r.screenName);
        smallRows = r.rows.length > 2;
        layBoardRows(BODY_Y, smallRows ? ROWS_MAX : 2, smallRows ? SMALL_LINE_PITCH : ROW_PITCH);
        smallRows = false;
        if (r.strip.buttons.length > 0) layActionBar(r.strip);
      }

      function addCentred(y, s, size, ink) {
        const text = fit(s, size, GW - 2 * ROW_X0);
        addText(div(GW - textW(text, size), 2), y, text, size, role(ink));
      }

      function layCredits() {
        for (let i = 0; i < r.credits.length; i++) {
          const size = i === 0 ? UI.BIG : UI.SMALL, y = i === 0 ? 2 : CREDITS_Y + (i - 1) * CREDITS_PITCH;
          if (y + dotfont.small.cap > GH) break;
          addText(ROW_X0, y, fit(r.credits[i], size, ROW_X1 - ROW_X0), size, role(i === r.credits.length - 1 && i > 1 ? INK.DIM : INK.FG));
        }
      }

      function layPair() {
        if (r.screen === SCREEN.PAIR) {
          addCentred(10, 'pair via usb', UI.BIG, INK.FG);
          addCentred(22, 'run llm-bar setup on the mac', UI.SMALL, INK.DIM);
          return;
        }
        addCentred(1, 'Pair with ' + r.pair.hostName + '?', UI.BIG, INK.FG);
        addCentred(11, 'host ' + r.pair.hostFp, UI.BIG, INK.FG);
        addCentred(21, 'dev ' + r.pair.devFp, UI.BIG, INK.FG);
        addCentred(33, 'hold boot 1 s to pair; a press cancels', UI.SMALL, INK.DIM);
      }

      switch (r.screen) {
        case SCREEN.CREDITS:
          layCredits();
          break;
        case SCREEN.PAIR:
        case SCREEN.PAIR_CONFIRM:
          layPair();
          break;
        case SCREEN.NAMED:
          layListScreen();
          break;
        case SCREEN.BOARD:
          if (!r.interrupt) {
            layBoard();
            break;
          }
          layCardScreen();
          break;
        default:
          layCardScreen();
      }
      return l;
    }

    /** The touch target at dot (x, y), or null: the last laid out is on top. */
    function targetAt(l, x, y) {
      for (let i = l.targets.length - 1; i >= 0; i--) {
        const t = l.targets[i];
        if (x >= t.x && x < t.x + t.w && y >= t.y && y < t.y + t.h) return t;
      }
      return null;
    }

    /* ---- the dot painter (paint_dot.c) ---- */

    const LIT = 0x1000000;
    const RING = ['.###.', '#...#', '#...#', '#...#', '.###.'];

    /** l's boxes lit in theme t: dots[y][x] is 0 unlit, or LIT | 0xRRGGBB. */
    function paintDots(l, t) {
      const d = [];
      for (let y = 0; y < GH; y++) d.push(new Array(GW).fill(0));
      const set = (x, y, v) => {
        if (x >= 0 && y >= 0 && x < GW && y < GH) d[y][x] = v;
      };
      const value = (ink) => (ink.role === INK.NONE ? 0 : LIT | inkRGB(t, ink));
      function fill(x, y, w, h, v, round) {
        for (let j = 0; j < h; j++) {
          for (let i = 0; i < w; i++) {
            if (round && (i === 0 || i === w - 1) && (j === 0 || j === h - 1)) continue;
            set(x + i, y + j, v);
          }
        }
      }
      function glyphAt(x, y, rows, k, v) {
        rows.forEach((row, j) => {
          for (let i = 0; i < row.length; i++) {
            if (row[i] === '#') fill(x + i * k, y + j * k, k, k, v, false);
          }
        });
      }
      function text(x, y, s, size, v) {
        const f = fontOf(size), k = size === UI.HUGE ? 2 : 1;
        for (const ch of s) {
          const g = glyph(f, ch);
          glyphAt(x, y, g.rows, k, v);
          x += (g.w + f.gap) * k;
        }
      }
      const capOf = (size) => (size === UI.SMALL ? dotfont.small.cap : dotfont.big.cap);
      for (const b of l.boxes) {
        const v = value(b.ink);
        switch (b.kind) {
          case BOX.TEXT:
            text(b.x, b.y, b.text, b.size, v);
            break;
          case BOX.FILL:
            fill(b.x, b.y, b.w, b.h, v, b.round);
            break;
          case BOX.BADGE:
            if (t.badgeBlock) {
              fill(b.x, b.y, b.w, b.h, v, true);
              text(b.x + div(b.w + 1, 2) - div(textW(b.text, UI.BIG), 2), b.y + 1, b.text, UI.BIG, 0);
            } else {
              text(b.x, b.y + 1, b.text, UI.BIG, v);
            }
            break;
          case BOX.CHIP:
            for (let j = 0; j < b.h; j++) {
              if (!b.dash || j % 5 < 3) fill(b.x, b.y + j, b.w, 1, v, false);
            }
            break;
          case BOX.ICON: {
            const ic = icon(b.text);
            if (ic !== null) glyphAt(b.x, b.y, ic.rows, 1, v);
            break;
          }
          case BOX.LINE:
            for (let i = 0; i < b.w; i++) {
              if ((b.seg === SEG.DASH && i % 5 >= 3) || (b.seg === SEG.DOTS && i % 2 !== 0)) continue;
              fill(b.x + i, b.y, 1, b.h, v, false);
            }
            break;
          case BOX.RING:
            for (let j = 0; j < 5; j++) {
              for (let i = 0; i < 5; i++) set(b.x - 2 + i, b.y - 2 + j, RING[j][i] === '#' ? v : 0);
            }
            break;
          case BOX.BUTTON: {
            const tx = b.x + div(b.w, 2) - div(textW(b.text, b.size), 2), ty = b.y + div(b.h - capOf(b.size), 2);
            if (b.primary) {
              fill(b.x, b.y, b.w, b.h, value(role(INK.PRIMARY)), true);
              text(tx, ty, b.text, b.size, 0);
            } else {
              const edge = value(role(INK.BTN));
              fill(b.x + 1, b.y, b.w - 2, 1, edge, false);
              fill(b.x + 1, b.y + b.h - 1, b.w - 2, 1, edge, false);
              fill(b.x, b.y + 1, 1, b.h - 2, edge, false);
              fill(b.x + b.w - 1, b.y + 1, 1, b.h - 2, edge, false);
              text(tx, ty, b.text, b.size, value(role(INK.BTN_INK)));
            }
            break;
          }
        }
      }
      return d;
    }

    /** The dots and targets as design §The dot text writes them: the legend, 43 rows, then the targets. */
    function dotText(l, dots) {
      const LETTERS = 'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ';
      const colours = [];
      const rows = dots.map((row) => row.map((v) => {
        if (!(v & LIT)) return '.';
        const rgb = v & 0xffffff;
        let k = colours.indexOf(rgb);
        if (k < 0) {
          k = colours.length;
          colours.push(rgb);
        }
        return LETTERS[k];
      }).join(''));
      let out = 'legend:' + colours.map((c, k) => ' ' + LETTERS[k] + '=#' + c.toString(16).padStart(6, '0')).join('') + '\n';
      out += rows.map((row) => row + '\n').join('');
      for (const t of l.targets) out += 'target: ' + TARGET_NAMES[t.kind] + ' ' + t.index + ' ' + t.x + ',' + t.y + ' ' + t.w + 'x' + t.h + '\n';
      return out;
    }

    return { layout, targetAt, paintDots, dotText, textW };
  }

  root.LLMBarPainter = {
    Core, painter, theme, lift, inkRGB, readCard, THEMES, GW, GH, DOT_PX, HIT, TARGET,
    /** A layout target as the core's touch event names it (app_hit_t). */
    hitOf(t) {
      return t === null ? { kind: HIT.NONE, index: 0 } : { kind: [HIT.ROW, HIT.ACTION, HIT.TITLE][t.kind], index: t.index };
    },
  };
})(typeof globalThis !== 'undefined' ? globalThis : this);
