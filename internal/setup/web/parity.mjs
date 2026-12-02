// The preview's parity (seam S2-3, phase 2's D33, N9): every scene in testdata/screens played through the
// page's painter (painter.js), as device/test_host/test_ui_scenes.c plays it through the firmware, printed as
// dot text and touch targets. TestPreviewMatchesFirmware runs it and compares each with the firmware's golden.
//
//   node parity.mjs     prints {"<theme>": {"<scene>": "<dot text>"}} for platform, tracker and map
//
// It reads only its own directory's painter.js and dotfont.json and the repository's testdata/screens.
import { readFileSync, readdirSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import vm from 'node:vm';

const here = dirname(fileURLToPath(import.meta.url));
const screens = join(here, '..', '..', '..', 'testdata', 'screens');

vm.runInThisContext(readFileSync(join(here, 'painter.js'), 'utf8'), { filename: 'painter.js' });
const P = globalThis.LLMBarPainter;
const paint = P.painter(JSON.parse(readFileSync(join(here, 'dotfont.json'), 'utf8')));

// One scene in one theme, as the harness plays it (test_ui_scenes.c's play_in): from a fresh boot, paired,
// with nothing stored and the link up; each setup naming the theme in place of platform.
function play(lines, theme) {
  const S = { core: new P.Core(), now: 0, deadline: Infinity, clockKnown: false, unix: 0, atMs: 0, stored: '' };
  const handle = (ev) => {
    const out = S.core.handle(ev, S.now);
    if (out.stored !== null) S.stored = out.stored;
    S.deadline = out.deadline;
  };
  const advance = (to) => {
    for (let guard = 0; S.deadline !== Infinity && S.deadline <= to && guard < 100000; guard++) {
      if (S.deadline > S.now) S.now = S.deadline;
      const was = S.deadline;
      handle({ kind: 'deadline' });
      if (S.deadline === was && was <= S.now) break;
    }
    if (to > S.now) S.now = to;
  };
  const nowOf = () => ({ clockKnown: S.clockKnown, unix: S.clockKnown ? S.unix + Math.floor((S.now - S.atMs) / 1000) : 0 });
  const layOut = () => paint.layout(S.core.render, nowOf());
  const boot = (setup, unpaired) => {
    S.core = new P.Core();
    S.deadline = Infinity;
    handle({ kind: 'boot', setup, unpaired });
    if (!unpaired) handle({ kind: 'link', up: true });
  };
  const touch = (pressed, x, y) => {
    const hit = P.hitOf(paint.targetAt(layOut(), x, y));
    handle({ kind: 'touch', pressed, x: x * P.DOT_PX + P.DOT_PX / 2, y: y * P.DOT_PX + P.DOT_PX / 2, hit });
  };
  const button = (btn, down) => handle({ kind: 'button', btn, down, t: S.now });

  boot('', false);
  for (let line of lines) {
    if (theme !== 'platform') line = line.replace('"theme":"platform"', '"theme":"' + theme + '"');
    const o = JSON.parse(line);
    if (o.t === 'scene') {
      switch (o.event) {
        case 'wait':
          advance(S.now + o.ms);
          break;
        case 'tap':
          touch(true, o.x, o.y);
          advance(S.now + 100);
          touch(false, o.x, o.y);
          break;
        case 'press':
          button(o.button, true);
          advance(S.now + 100);
          button(o.button, false);
          break;
        case 'link':
          handle({ kind: 'link', up: false });
          break;
        case 'fetch':
          handle({ kind: 'fetch', ok: true, rows: o.rows });
          break;
        case 'unpaired':
          boot(S.stored, true);
          break;
        default:
          throw new Error('a scene event the harness doesn\'t know: ' + line);
      }
      continue;
    }
    if (o.t === 'time') {
      S.clockKnown = Number.isFinite(o.unix);
      S.unix = o.unix;
      S.atMs = S.now;
    }
    handle({ kind: 'line', line });
  }
  const l = layOut();
  return paint.dotText(l, paint.paintDots(l, P.theme(theme)));
}

const out = {};
for (const theme of ['platform', 'tracker', 'map']) {
  out[theme] = {};
  for (const file of readdirSync(screens).filter((f) => f.endsWith('.ndjson')).sort()) {
    const lines = readFileSync(join(screens, file), 'utf8').split('\n').map((l) => l.replace(/\r$/, '')).filter((l) => l !== '');
    out[theme][file.replace(/\.ndjson$/, '')] = play(lines, theme);
  }
}
process.stdout.write(JSON.stringify(out) + '\n');
