/* The themes' palettes and D29's colour rule (theme.h). The colours are the approved mockup's
 * (mockup/assets/bar.js, THEMES): its `leave` is the hi tone, and its `time` a time cell's own. */
#include "theme.h"

#include <math.h>
#include <string.h>

static const ui_theme_t s_themes[] = {
    {
        .name = "platform",
        .dots = true,
        .badge_block = true,
        .bg = 0x070504,
        .unlit = 0x21160a,
        .ink = {
            [UI_INK_FG] = 0xffb21e, [UI_INK_DIM] = 0xa06a12, [UI_INK_HI] = 0xfff1cf, [UI_INK_ACCENT] = 0xffb21e,
            [UI_INK_WARN] = 0xff7a1a, [UI_INK_LIVE] = 0xffb21e, [UI_INK_BAD] = 0xff4a3a, [UI_INK_TIME] = 0xffb21e,
            [UI_INK_NOW] = 0xffffff, [UI_INK_SEL] = 0xffffff, [UI_INK_BADGE] = 0xff3b2f, [UI_INK_BTN] = 0x8a5a10,
            [UI_INK_BTN_INK] = 0xffb21e, [UI_INK_PRIMARY] = 0xffb21e,
        },
    },
    {
        .name = "tracker",
        .dots = true,
        .badge_block = false,
        .bg = 0x050505,
        .unlit = 0x171717,
        .ink = {
            [UI_INK_FG] = 0xf2f2f2, [UI_INK_DIM] = 0x8d8d8d, [UI_INK_HI] = 0xffd24a, [UI_INK_ACCENT] = 0x62b6ff,
            [UI_INK_WARN] = 0xffb21e, [UI_INK_LIVE] = 0x3ee06b, [UI_INK_BAD] = 0xff4a3a, [UI_INK_TIME] = 0x62b6ff,
            [UI_INK_NOW] = 0xffffff, [UI_INK_SEL] = 0xffffff, [UI_INK_BADGE] = 0xf2f2f2, [UI_INK_BTN] = 0x4b4b4b,
            [UI_INK_BTN_INK] = 0xf2f2f2, [UI_INK_PRIMARY] = 0x62b6ff,
        },
    },
    {
        .name = "map",
        .dots = false,
        .badge_block = true,
        .bg = 0xf6f4ee,
        .unlit = 0xf6f4ee,
        .ink = {
            [UI_INK_FG] = 0x1b1b22, [UI_INK_DIM] = 0x6f6b64, [UI_INK_HI] = 0x1b1b22, [UI_INK_ACCENT] = 0x1b1b22,
            [UI_INK_WARN] = 0xc2410c, [UI_INK_LIVE] = 0x1b1b22, [UI_INK_BAD] = 0xc81e1e, [UI_INK_TIME] = 0x1b1b22,
            [UI_INK_NOW] = 0xffffff, [UI_INK_SEL] = 0x1b1b22, [UI_INK_BADGE] = 0xdc241f, [UI_INK_BTN] = 0x1b1b22,
            [UI_INK_BTN_INK] = 0x1b1b22, [UI_INK_PRIMARY] = 0x1b1b22,
        },
    },
};

const ui_theme_t *ui_theme(const char *name)
{
    for (size_t i = 0; name != NULL && i < sizeof(s_themes) / sizeof(s_themes[0]); i++) {
        if (strcmp(s_themes[i].name, name) == 0) {
            return &s_themes[i];
        }
    }
    return &s_themes[0];
}

/* One channel of an HSL colour, by the usual formula. */
static double hue_channel(double p, double q, double t)
{
    if (t < 0) {
        t += 1;
    }
    if (t > 1) {
        t -= 1;
    }
    if (t < 1.0 / 6) {
        return p + (q - p) * 6 * t;
    }
    if (t < 0.5) {
        return q;
    }
    if (t < 2.0 / 3) {
        return p + (q - p) * (2.0 / 3 - t) * 6;
    }
    return p;
}

static uint32_t channel_byte(double v)
{
    double b = floor(v * 255 + 0.5);
    return b < 0 ? 0 : b > 255 ? 255 : (uint32_t)b;
}

uint32_t ui_lift(uint32_t rgb)
{
    double r = ((rgb >> 16) & 0xff) / 255.0, g = ((rgb >> 8) & 0xff) / 255.0, b = (rgb & 0xff) / 255.0;
    double mx = fmax(r, fmax(g, b)), mn = fmin(r, fmin(g, b));
    double l = (mx + mn) / 2, d = mx - mn;
    double s = d == 0 ? 0 : d / (1 - fabs(2 * l - 1));
    if (s < 0.1 && l < 0.2) {
        return 0xe6e6e6;
    }
    if (l >= 0.55) {
        return rgb;
    }
    double h = 0; /* 0-1 */
    if (d != 0) {
        if (mx == r) {
            h = fmod((g - b) / d + 6, 6) / 6;
        } else if (mx == g) {
            h = ((b - r) / d + 2) / 6;
        } else {
            h = ((r - g) / d + 4) / 6;
        }
    }
    l = 0.55;
    double q = l < 0.5 ? l * (1 + s) : l + s - l * s, p = 2 * l - q;
    return channel_byte(hue_channel(p, q, h + 1.0 / 3)) << 16 | channel_byte(hue_channel(p, q, h)) << 8 |
           channel_byte(hue_channel(p, q, h - 1.0 / 3));
}

uint32_t ui_ink_rgb(const ui_theme_t *t, ui_ink_t ink)
{
    if (ink.role == UI_INK_RGB) {
        return t->dots ? ui_lift(ink.rgb) : ink.rgb;
    }
    return ink.role < UI_INK_RGB ? t->ink[ink.role] : t->ink[UI_INK_FG];
}
