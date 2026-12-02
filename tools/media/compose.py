#!/usr/bin/env python3
"""Composes the README's images from the firmware's own goldens.

Every screen here is the real firmware, built for the kit's emulator and driven by
real `llm-bar serve` traffic in e2e/emu_*: the same images TestEmuScreensMatchGoldens
checks (e2e/goldens/), at the docs' example stop and routes only. This script only
frames them as the device, with its two buttons on the top edge, and writes exactly
the images the README names:

  docs/images/screen-<name>.png   the README's 2x2 table: board, notice, brief and answer,
                                  each golden on the device (the README captions them)
  docs/images/social-preview.gif  1280x640, its device playing the reel: the README's header
  docs/images/social-preview.png  the same, showing the board: GitHub's Settings > Social preview
  docs/images/how-it-works.png    the architecture: sources, serve, the LLM, the bar

Usage, from the repository's root (Pillow, and macOS's Avenir Next and Menlo):

  python3 tools/media/compose.py          # or: make media

Adapted from herdr-pager's tools/media/compose.py (the owner's own, Apache-2.0).
"""

from pathlib import Path

from PIL import Image, ImageDraw, ImageFont

ROOT = Path(__file__).resolve().parents[2]
GOLDENS = ROOT / "e2e" / "goldens"
OUT = ROOT / "docs" / "images"

AVENIR = "/System/Library/Fonts/Avenir Next.ttc"
MENLO = "/System/Library/Fonts/Menlo.ttc"
AVENIR_BOLD, AVENIR_DEMI, AVENIR_MEDIUM = 0, 2, 5  # faces in the collection

BG = (20, 18, 17)
PANEL = (34, 30, 28)
GLASS = (8, 7, 7)
TEXT = (237, 228, 219)
MUTED = (150, 138, 128)
ACCENT = (232, 116, 59)  # the bar's orange, lifted for a dark background
LLM = (217, 119, 87)  # the LLM provider's boxes: Claude or MiniMax
LINE = (88, 80, 74)
NUB = (62, 56, 52)

# The README's table, 2x2, row by row: the board and a notice, then the brief and an
# answer (phase 4's D69). Each is docs/images/screen-<name>.png.
README_SCREENS = ["board", "notice", "brief", "answer"]

# The social preview's reel, in order: (golden, ms on screen). The board, following a
# bus, a triaged notice, the brief, an answer, stale rows, the offline fetch's rows,
# the template marker, pairing and the credits.
REEL = [
    ("board", 3200),
    ("follow", 3200),
    ("notice", 3200),
    ("brief", 3000),
    ("answer", 3000),
    ("stale", 2600),
    ("offline", 3200),
    ("board-marker", 3000),
    ("pairing", 2600),
    ("credits", 2400),
]

TAGS = ["esp32-s3", "esp-idf", "lvgl", "go", "claude", "tfl", "ssh", "embedded"]

SW, SH = 640, 172  # the panel, landscape
# BOOT and PWR sit on the top edge at the right-hand (USB-C) end, BOOT rightmost.
BUTTONS = {"PWR": 0.80, "BOOT": 0.92}


def font(path, size, index=0):
    return ImageFont.truetype(path, size, index=index)


def tw(draw, text, f):
    return draw.textlength(text, font=f)


def golden(name):
    return Image.open(GOLDENS / f"{name}.png").convert("RGB")


def device(screen, scale, label_font=None):
    """The bar: a dark bezel around the screen, with BOOT and PWR on its top edge."""
    sw, sh = round(SW * scale), round(SH * scale)
    bez = round(14 * scale)
    nub_h = round(9 * scale)
    label_h = round(18 * scale) if label_font else 0
    w, h = sw + 2 * bez, sh + 2 * bez + nub_h + label_h
    im = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    d = ImageDraw.Draw(im)
    top = nub_h + label_h
    for name, at in BUTTONS.items():
        cx = bez + sw * at
        half = 22 * scale
        d.rounded_rectangle((cx - half, top - nub_h, cx + half, top + 4), radius=round(4 * scale), fill=NUB)
        if label_font:
            d.text((cx - tw(d, name, label_font) / 2, top - nub_h - label_h + 2), name, font=label_font,
                   fill=MUTED)
    d.rounded_rectangle((0, top, w - 1, h - 1), radius=round(16 * scale), fill=GLASS, outline=(48, 44, 41),
                        width=max(1, round(scale)))
    im.paste(screen.resize((sw, sh), Image.Resampling.LANCZOS if scale < 1 else Image.Resampling.NEAREST),
             (bez, top + bez))
    return im


def screens():
    """The README's table: each of README_SCREENS on the device, at 1x, with no caption
    (the README's table has it): docs/images/screen-<name>.png."""
    label = font(MENLO, 10, 1)
    for name in README_SCREENS:
        dev = device(golden(name), 1.0, label)
        im = Image.new("RGB", (dev.width + 40, dev.height + 28), BG)
        im.paste(dev, (20, 14), dev)
        im.save(OUT / f"screen-{name}.png", optimize=True)
    return len(README_SCREENS)


def preview_frame(name):
    """The 1280x640 social preview, its device showing golden `name`."""
    W, H = 1280, 640
    im = Image.new("RGB", (W, H), BG)
    d = ImageDraw.Draw(im)
    title = font(AVENIR, 92, AVENIR_BOLD)
    tag = font(AVENIR, 30, AVENIR_MEDIUM)
    small = font(MENLO, 19, 0)
    d.text((80, 58), "llm-bar", font=title, fill=TEXT)
    d.text((80 + tw(d, "llm-bar", title) + 18, 104), "the LLM pager kit", font=font(AVENIR, 34, AVENIR_DEMI), fill=ACCENT)
    d.text((82, 178), "Code decides. The LLM advises. Two buttons do the rest.", font=tag, fill=MUTED)
    dev = device(golden(name), 1.3, font(MENLO, 13, 1))
    im.paste(dev, ((W - dev.width) // 2, 240), dev)
    x = 80
    for t in TAGS:
        wdt = tw(d, t, small) + 26
        d.rounded_rectangle((x, 572, x + wdt, 606), radius=17, fill=PANEL)
        d.text((x + 13, 578), t, font=small, fill=MUTED)
        x += wdt + 12
    return im


def social():
    """docs/images/social-preview.gif (the reel on the device) and .png (the board)."""
    preview_frame("board").save(OUT / "social-preview.png", optimize=True)
    frames, durations = [], []
    for name, ms in REEL:
        frames.append(preview_frame(name).quantize(colors=256, method=Image.Quantize.MEDIANCUT,
                                                   dither=Image.Dither.NONE))
        durations.append(ms)
    frames[0].save(OUT / "social-preview.gif", save_all=True, append_images=frames[1:], duration=durations,
                   loop=0, disposal=1, optimize=True)


def box(d, xy, title, lines, f_title, f_line, edge=LINE, fill=PANEL, title_colour=TEXT):
    x0, y0, x1, y1 = xy
    d.rounded_rectangle(xy, radius=14, fill=fill, outline=edge, width=2)
    d.text((x0 + 18, y0 + 14), title, font=f_title, fill=title_colour)
    y = y0 + 14 + f_title.size + 12
    for ln in lines:
        d.text((x0 + 18, y), ln, font=f_line, fill=MUTED)
        y += f_line.size + 9


def arrow(d, a, b, label=None, f=None, colour=ACCENT, above=True):
    (x0, y0), (x1, y1) = a, b
    d.line((x0, y0, x1, y1), fill=colour, width=3)
    if x1 >= x0:
        d.polygon([(x1, y1), (x1 - 12, y1 - 7), (x1 - 12, y1 + 7)], fill=colour)
    else:
        d.polygon([(x1, y1), (x1 + 12, y1 - 7), (x1 + 12, y1 + 7)], fill=colour)
    if label and f:
        w = tw(d, label, f)
        d.text(((x0 + x1) / 2 - w / 2, y0 - f.size - 8 if above else y0 + 8), label, font=f, fill=TEXT)


def how_it_works():
    """docs/images/how-it-works.png: sources → serve (packs, ops, guards, router) → the bar."""
    W, H = 1780, 720
    im = Image.new("RGB", (W, H), BG)
    d = ImageDraw.Draw(im)
    f_h = font(AVENIR, 26, AVENIR_DEMI)
    f_t = font(AVENIR, 22, AVENIR_DEMI)
    f_l = font(AVENIR, 18, AVENIR_MEDIUM)
    f_s = font(AVENIR, 16, AVENIR_MEDIUM)

    # Sources.
    d.text((40, 30), "Sources", font=f_h, fill=TEXT)
    box(d, (40, 80, 330, 220), "TfL", ["arrivals at your stop", "line status, disruptions", "stop search (for ask)"], f_t, f_l)
    box(d, (40, 245, 330, 345), "Open-Meteo", ["the next hours' weather"], f_t, f_l)
    box(d, (40, 370, 330, 470), "Your agents", ["llm-bar notify (a hook)"], f_t, f_l)
    box(d, (40, 495, 330, 595), "A schedule", ["the brief, at 07:35"], f_t, f_l)

    # serve.
    sx0, sx1 = 400, 1110
    d.rounded_rectangle((sx0, 60, sx1, 660), radius=20, outline=ACCENT, width=3, fill=(27, 24, 22))
    d.text((sx0 + 24, 76), "llm-bar serve", font=f_h, fill=TEXT)
    d.text((sx0 + 24 + tw(d, "llm-bar serve", f_h) + 12, 82), "Go, one binary, on your Mac", font=f_s, fill=MUTED)
    box(d, (sx0 + 24, 130, sx0 + 330, 285), "Packs and processors",
        ["signals: facts + untrusted text", "leave-by, ghost bus, follow", "dedupe, digest, thresholds"], f_t, f_l)
    box(d, (sx0 + 380, 130, sx1 - 24, 285), "Ops, only when needed",
        ["triage a free-text notice", "write the morning brief", "answer a question (ask)"], f_t, f_l,
        edge=LLM)
    box(d, (sx0 + 380, 315, sx1 - 24, 470), "Guards",
        ["schema, grounding: every number", "and time must be in the facts", "fit, refusal, budget ($1 a day)"], f_t, f_l)
    box(d, (sx0 + 24, 315, sx0 + 330, 470), "Templates",
        ["deterministic wording, used", "when an op fails a guard,", "with TEMPLATE on the bar"], f_t, f_l)
    box(d, (sx0 + 24, 500, sx1 - 24, 640), "Router: code decides",
        ["CEL policy gives every card a class: interrupt, show, queue, log or drop",
         "ceilings per source, quiet hours, a tone cap, expiry, clears"], f_t, f_l)
    arrow(d, (sx0 + 330, 208), (sx0 + 380, 208))
    arrow(d, (sx0 + 560, 285), (sx0 + 560, 315))
    arrow(d, (sx0 + 380, 392), (sx0 + 330, 392), colour=MUTED)
    arrow(d, (sx0 + 177, 470), (sx0 + 177, 500))
    arrow(d, (sx0 + 560, 470), (sx0 + 560, 500))

    # The LLM provider the profile names; under No AI, none is called.
    box(d, (sx0 + 400, 8, sx1 - 40, 52), "Claude or MiniMax", [], f_t, f_l, edge=LLM, fill=(44, 30, 25),
        title_colour=LLM)
    d.line((sx0 + 560, 52, sx0 + 560, 130), fill=LLM, width=2)

    # Sources into serve.
    for y in (150, 295, 420, 545):
        arrow(d, (330, y), (sx0, y))

    # The bar.
    bar = device(golden("board"), 0.6, font(MENLO, 9, 1))
    bx, by = 1330, 250
    im.paste(bar, (bx, by), bar)
    d.text((bx, by - 70), "The bar", font=f_h, fill=TEXT)
    d.text((bx, by - 36), "ESP32-S3, 640x172, two buttons and touch", font=f_s, fill=MUTED)
    ya, yb = by + 55, by + 115
    arrow(d, (sx1, ya), (bx - 6, ya), "cards, over SSH", f_s)
    arrow(d, (bx - 6, yb), (sx1, yb), "verbs: next, ack, act", f_s, colour=MUTED, above=False)
    d.text((bx, by + bar.height + 30), "Mac away for a minute?", font=f_l, fill=TEXT)
    d.text((bx, by + bar.height + 56), "the bar fetches TfL's Countdown", font=f_l, fill=MUTED)
    d.text((bx, by + bar.height + 80), "feed itself, over HTTPS", font=f_l, fill=MUTED)
    im.save(OUT / "how-it-works.png", optimize=True)


def main():
    OUT.mkdir(parents=True, exist_ok=True)
    n = screens()
    social()
    how_it_works()
    print(f"wrote {n} screens, social-preview.gif ({len(REEL)} frames, "
          f"{sum(ms for _, ms in REEL) / 1000:.1f} s) and .png, how-it-works.png in {OUT.relative_to(ROOT)}")


if __name__ == "__main__":
    main()
