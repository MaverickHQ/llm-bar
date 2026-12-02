/* Looking glyphs and icons up in the generated tables (dotfont.h). */
#include "dotfont.h"

#include <string.h>

static const dotfont_glyph_t *find(const dotfont_t *f, uint32_t cp)
{
    int lo = 0, hi = (int)f->n_glyphs - 1;
    while (lo <= hi) {
        int mid = (lo + hi) / 2;
        if (f->glyphs[mid].cp == cp) {
            return &f->glyphs[mid];
        }
        if (f->glyphs[mid].cp < cp) {
            lo = mid + 1;
        } else {
            hi = mid - 1;
        }
    }
    return NULL;
}

const dotfont_glyph_t *dotfont_glyph(const dotfont_t *f, uint32_t cp)
{
    if (f->upper && cp >= 'a' && cp <= 'z') {
        cp -= 'a' - 'A';
    }
    const dotfont_glyph_t *g = find(f, cp);
    return g != NULL ? g : find(f, f->fallback);
}

const dotfont_icon_t *dotfont_icon(const char *name)
{
    int lo = 0, hi = (int)dotfont_n_icons - 1;
    while (lo <= hi) {
        int mid = (lo + hi) / 2;
        int c = strcmp(dotfont_icons[mid].name, name);
        if (c == 0) {
            return &dotfont_icons[mid];
        }
        if (c < 0) {
            lo = mid + 1;
        } else {
            hi = mid - 1;
        }
    }
    return NULL;
}

uint32_t dotfont_next(const char **s)
{
    const unsigned char *p = (const unsigned char *)*s;
    if (*p == 0) {
        return 0;
    }
    int n = *p < 0x80 ? 1 : (*p & 0xe0) == 0xc0 ? 2 : (*p & 0xf0) == 0xe0 ? 3 : (*p & 0xf8) == 0xf0 ? 4 : 0;
    uint32_t cp = n == 1 ? *p : n == 2 ? (*p & 0x1fu) : n == 3 ? (*p & 0x0fu) : (*p & 0x07u);
    for (int i = 1; i < n; i++) {
        if ((p[i] & 0xc0) != 0x80) {
            n = 0; /* cut short: this byte alone */
            break;
        }
        cp = (cp << 6) | (p[i] & 0x3fu);
    }
    if (n == 0) {
        *s += 1;
        return 0xfffd;
    }
    *s += n;
    return cp;
}
