/* The dot fonts and icons (phase 2's D26, R6.3): the tables tools/dotfont generates into dotfont_gen.c
 * from device/main/ui/fonts/ (big.txt, small.txt and icons.txt), and how to look a glyph up. Plain C: no LVGL, so the host tests build
 * it (design §The look and the setup page).
 *   - big: 7 dots to the cap, 2 more for descenders; a headline (huge) draws it doubled;
 *   - small: 5 dots, capitals only;
 *   - icons: by name; a name with no icon draws nothing (R8.7).
 * A glyph row is a byte, its leftmost dot the top bit (0x80).
 */
#pragma once

#include <stdbool.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

typedef struct {
    uint32_t cp;  /**< its code point */
    uint8_t w;    /**< dots wide */
    uint8_t h;    /**< rows, from the cap's top: more than the cap for a descender */
    uint16_t row; /**< its first row in the font's rows */
} dotfont_glyph_t;

typedef struct {
    uint8_t cap;       /**< the cap's height, in dots */
    uint8_t gap;       /**< dots between glyphs */
    bool upper;        /**< capitals only: a-z draw as A-Z */
    uint32_t fallback; /**< the glyph for a character the font lacks */
    uint16_t n_glyphs;
    const dotfont_glyph_t *glyphs; /**< sorted by code point */
    const uint8_t *rows;
} dotfont_t;

typedef struct {
    const char *name;
    uint8_t w;
    uint8_t h;
    uint16_t row; /**< its first row in dotfont_icon_rows */
} dotfont_icon_t;

extern const dotfont_t dotfont_big;
extern const dotfont_t dotfont_small;
extern const dotfont_icon_t dotfont_icons[]; /**< sorted by name */
extern const uint16_t dotfont_n_icons;
extern const uint8_t *const dotfont_icon_rows;

/** The glyph f draws for code point cp: capitals for a capitals-only font, and its fallback for one it lacks. */
const dotfont_glyph_t *dotfont_glyph(const dotfont_t *f, uint32_t cp);

/** The icon called name, or NULL for none. */
const dotfont_icon_t *dotfont_icon(const char *name);

/** Whether row j of a glyph or icon whose rows start at rows has its dot i lit. */
static inline bool dotfont_lit(const uint8_t *rows, int j, int i)
{
    return (rows[j] & (0x80u >> i)) != 0;
}

/**
 * The next code point of the UTF-8 text at *s, which it steps past. A byte that doesn't start a valid
 * sequence is one code point of its own, U+FFFD, so every font draws its fallback for it. 0 at the end.
 */
uint32_t dotfont_next(const char **s);

#ifdef __cplusplus
}
#endif
