/* Test hooks (testhooks.h): test builds only. */
#include "sdkconfig.h"

#if CONFIG_LLMBAR_TEST_HOOKS

#include <stdio.h>
#include <string.h>

#include "esp_attr.h"
#include "esp_log.h"
#include "esp_system.h"
#include "esp_heap_caps.h"
#include "esp_memory_utils.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "layout.h" /* ui/core: the layout's touch targets, for testhooks_drawn */
#include "lcd349.h"
#include "platform.h"
#include "testhooks.h"
#include "ui.h" /* ui_frames: whether ui_render drew a frame, for testhooks_draw_end */

static const char *TAG = "testhooks";

#define ARRAY_LEN(a) (sizeof(a) / sizeof((a)[0]))
/* How long a restart waits for its log line to reach the Mac (as exec.c's REBOOT_DRAIN_MS). */
#define REBOOT_DRAIN_MS 250

static unsigned long long ms(app_ms_t t)
{
    return (unsigned long long)t;
}

/* Whether c is a plain word's: a letter, a digit, "_", or one of extra. */
static bool word_char(char c, const char *extra)
{
    return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' ||
           (c != '\0' && strchr(extra, c) != NULL);
}

/* The string value of "key" in the first limit bytes of a JSON line, into out, only when it's a plain word
 * (word_char), so nothing else from the line reaches the log; else "". A key inside another string can't
 * match: its quotes are escaped there. */
static void json_word(const char *data, size_t len, size_t limit, const char *key, const char *extra, char *out,
                      size_t size)
{
    char pat[24];
    size_t klen = (size_t)snprintf(pat, sizeof(pat), "\"%s\":\"", key), n = len < limit ? len : limit, i = 0;
    const char *p = data, *end = data + n;
    for (; klen < sizeof(pat) && p + klen <= end && memcmp(p, pat, klen) != 0; p++) {
    }
    if (klen < sizeof(pat) && p + klen <= end) {
        for (p += klen; p < end && *p != '"' && i + 1 < size; p++) {
            if (!word_char(*p, extra)) {
                i = 0;
                break;
            }
            out[i++] = *p;
        }
    }
    out[i] = '\0';
}

/* A line's "t" (card, setup, status, ...): the protocol puts it first, so the start of the line is
 * enough. Only letters, digits and "_" are kept, so nothing else from the line reaches the log. */
static void line_type(const char *data, size_t len, char *out, size_t size)
{
    json_word(data, len, 64, "t", "", out, size);
}

/* What a touch is on, as the UI's layout hit-tested it: "none", "title", "row <i>" or "action <i>". */
static const char *hit_name(app_hit_t hit, char *buf, size_t size)
{
    switch (hit.kind) {
    case APP_HIT_ROW:
        snprintf(buf, size, "row %u", (unsigned)hit.index);
        return buf;
    case APP_HIT_ACTION:
        snprintf(buf, size, "action %u", (unsigned)hit.index);
        return buf;
    case APP_HIT_TITLE:
        return "title";
    default:
        return "none";
    }
}

void testhooks_event(const app_event_t *ev, app_ms_t now)
{
    static const char *const links[] = {
        [APP_LINK_DOWN] = "down",
        [APP_LINK_CONNECTING] = "connecting",
        [APP_LINK_CONNECTED] = "connected",
        [APP_LINK_AUTH_REFUSED] = "auth_refused",
        [APP_LINK_HOST_KEY_CHANGED] = "host_key_changed",
    };
    char t[16];
    switch (ev->kind) {
    case APP_EV_BOOT:
        ESP_LOGI(TAG, "@L %llu boot %s", ms(now), ev->boot->unpaired ? "unpaired" : "paired");
        break;
    case APP_EV_BUTTON:
        ESP_LOGI(TAG, "@L %llu button %s %s", ms(ev->button.t), ev->button.btn == APP_BTN_BOOT ? "BOOT" : "PWR",
                 ev->button.down ? "down" : "up");
        break;
    case APP_EV_LINK:
        ESP_LOGI(TAG, "@L %llu link %s", ms(now), (unsigned)ev->link < ARRAY_LEN(links) ? links[ev->link] : "?");
        break;
    case APP_EV_LINE:
        line_type(ev->line.data, ev->line.len, t, sizeof(t));
        ESP_LOGI(TAG, "@L %llu line %s", ms(now), t[0] ? t : "?");
        break;
    case APP_EV_FETCH:
        ESP_LOGI(TAG, "@L %llu fetch %s %u", ms(now), ev->fetch.ok ? "ok" : "failed", (unsigned)ev->fetch.n);
        break;
    case APP_EV_PROV_LINE:
        ESP_LOGI(TAG, "@L %llu prov", ms(now));
        break;
    case APP_EV_TOUCH: {
        char hit[16];
        ESP_LOGI(TAG, "@L %llu touch %s %d %d %s", ms(now), ev->touch.pressed ? "down" : "up", (int)ev->touch.x,
                 (int)ev->touch.y, hit_name(ev->touch.hit, hit, sizeof(hit)));
        break;
    }
    default:
        break;
    }
}

static const char *screen_name(app_screen_t screen)
{
    static const char *const names[] = {
        [APP_SCREEN_BOARD] = "board",
        [APP_SCREEN_BRIEF] = "brief",
        [APP_SCREEN_NOTICE] = "notice",
        [APP_SCREEN_ANSWER] = "answer",
        [APP_SCREEN_CREDITS] = "credits",
        [APP_SCREEN_PAIR] = "pair",
        [APP_SCREEN_PAIR_CONFIRM] = "pair_confirm",
        [APP_SCREEN_PAIR_AGAIN] = "pair_again",
        [APP_SCREEN_NAMED] = "named",
    };
    return (unsigned)screen < ARRAY_LEN(names) && names[screen] ? names[screen] : "?";
}

void testhooks_actions(const app_state_t *s, const app_out_t *out, app_ms_t now)
{
    char t[16];
    for (size_t i = 0; i < out->n; i++) {
        const app_action_t *a = &out->a[i];
        switch (a->kind) {
        case APP_ACT_RENDER: {
            const app_render_t *r = app_render(s);
            unsigned offline = 0;
            for (unsigned k = 0; k < r->n_rows; k++) {
                offline += r->rows[k].offline;
            }
            ESP_LOGI(TAG, "@L %llu screen %s rows %u offline %u", ms(now), screen_name(r->screen), (unsigned)r->n_rows,
                     offline);
            break;
        }
        case APP_ACT_SEND:
            line_type(a->text, a->len, t, sizeof(t));
            if (strcmp(t, "verb") == 0) { /* which verb, and an act's action: the touch check's (10.1) */
                char verb[16], action[APP_ACTION_MAX + 1];
                json_word(a->text, a->len, a->len, "verb", "", verb, sizeof(verb));
                json_word(a->text, a->len, a->len, "action", ":-.", action, sizeof(action));
                ESP_LOGI(TAG, "@L %llu send verb %s%s%s", ms(now), verb[0] ? verb : "?", action[0] ? " " : "", action);
                break;
            }
            ESP_LOGI(TAG, "@L %llu send %s", ms(now), t[0] ? t : "?");
            break;
        case APP_ACT_FETCH:
            ESP_LOGI(TAG, "@L %llu fetch", ms(now));
            break;
        case APP_ACT_REBOOT:
            ESP_LOGI(TAG, "@L %llu reboot", ms(now));
            break;
        default:
            break;
        }
    }
}

/* A frame's touch map, as testhooks_drawn logs it: it logs a frame only when this differs from the last. */
typedef struct {
    uint8_t screen, selected, n;
    bool row, dimmed;
    struct {
        uint8_t kind, index;
        int16_t x, y, w, h; /* panel px */
        char action[APP_ACTION_MAX + 1];
        char label[APP_LABEL_BYTES + 1];
    } t[UI_TARGETS_MAX];
} drawn_t;

/* The layout, laid out again from the render model, and the frames' touch maps: the one drawn now, and the
 * one logged last. In PSRAM on the board, as the core's state (N4). */
static EXT_RAM_BSS_ATTR ui_layout_t s_layout;
static EXT_RAM_BSS_ATTR drawn_t s_now, s_logged;
static bool s_logged_any;

/* in, only when it's all printable ASCII and fits, else "?". */
static void plain(const char *in, char *out, size_t size)
{
    size_t i = 0;
    for (; in[i]; i++) {
        if (in[i] < 0x20 || in[i] > 0x7e || i + 1 >= size) {
            snprintf(out, size, "?");
            return;
        }
        out[i] = in[i];
    }
    out[i] = '\0';
    if (i == 0) {
        snprintf(out, size, "?");
    }
}

/* in, only when it's a plain word (word_char, with extra) and fits, else "?". */
static void plain_word(const char *in, const char *extra, char *out, size_t size)
{
    size_t i = 0;
    for (; in[i]; i++) {
        if (!word_char(in[i], extra) || i + 1 >= size) {
            snprintf(out, size, "?");
            return;
        }
        out[i] = in[i];
    }
    out[i] = '\0';
    if (i == 0) {
        snprintf(out, size, "?");
    }
}

void testhooks_drawn(const app_render_t *r, app_ms_t now)
{
    static const char *const kinds[] = {[UI_TARGET_ROW] = "row", [UI_TARGET_ACTION] = "action",
                                        [UI_TARGET_TITLE] = "title"};
    int64_t unix_s = 0;
    bool known = lcd349_rtc_get(&unix_s) == LCD349_OK && unix_s > 1600000000; /* before unix_s is read below */
    ui_now_t wall = {.clock_known = known, .unix_s = unix_s};
    drawn_t *d = &s_now;
    memset(d, 0, sizeof(*d));
    lcd349_ui_lock(); /* as ui_render lays out: the layout keeps some state of its own while it works */
    ui_layout(r, &wall, &s_layout);
    lcd349_ui_unlock();
    d->screen = (uint8_t)r->screen;
    d->selected = r->selected;
    d->row = r->strip.row;
    d->dimmed = r->dimmed;
    d->n = s_layout.n_targets < UI_TARGETS_MAX ? s_layout.n_targets : UI_TARGETS_MAX;
    for (uint8_t i = 0; i < d->n; i++) {
        const ui_target_t *tg = &s_layout.targets[i];
        d->t[i].kind = tg->kind;
        d->t[i].index = tg->index;
        d->t[i].x = (int16_t)(tg->x * UI_DOT_PX);
        d->t[i].y = (int16_t)(tg->y * UI_DOT_PX);
        d->t[i].w = (int16_t)(tg->w * UI_DOT_PX);
        d->t[i].h = (int16_t)(tg->h * UI_DOT_PX);
        if (tg->kind != UI_TARGET_ACTION) {
            continue;
        }
        const app_button_t *b = tg->index < r->strip.n_buttons ? &r->strip.buttons[tg->index] : NULL;
        if (b == NULL) {
            snprintf(d->t[i].action, sizeof(d->t[i].action), "?");
            snprintf(d->t[i].label, sizeof(d->t[i].label), "?");
        } else if (b->close) {
            snprintf(d->t[i].action, sizeof(d->t[i].action), "-");
            snprintf(d->t[i].label, sizeof(d->t[i].label), "x");
        } else {
            plain_word(b->action, ":-.", d->t[i].action, sizeof(d->t[i].action));
            plain(b->label, d->t[i].label, sizeof(d->t[i].label));
        }
    }
    if (s_logged_any && memcmp(d, &s_logged, sizeof(*d)) == 0) {
        return;
    }
    s_logged = *d;
    s_logged_any = true;
    ESP_LOGI(TAG, "@L %llu drawn %s selected %u strip %s dimmed %d targets %u", ms(now), screen_name(r->screen),
             (unsigned)d->selected, d->row ? "row" : "card", d->dimmed ? 1 : 0, (unsigned)d->n);
    for (uint8_t i = 0; i < d->n; i++) {
        const char *kind = d->t[i].kind < ARRAY_LEN(kinds) && kinds[d->t[i].kind] ? kinds[d->t[i].kind] : "?";
        if (d->t[i].kind == UI_TARGET_ACTION) {
            ESP_LOGI(TAG, "@L %llu target %s %u %d %d %d %d %s %s", ms(now), kind, (unsigned)d->t[i].index, d->t[i].x,
                     d->t[i].y, d->t[i].w, d->t[i].h, d->t[i].action, d->t[i].label);
        } else {
            ESP_LOGI(TAG, "@L %llu target %s %u %d %d %d %d", ms(now), kind, (unsigned)d->t[i].index, d->t[i].x,
                     d->t[i].y, d->t[i].w, d->t[i].h);
        }
    }
}

/* A frame's drawing, on the app task, and LVGL's refreshes, on the kit's UI task (testhooks_draw_end). */
static uint32_t s_draw_frames;
static uint64_t s_draw_t0;
static bool s_refr_hooked;
static uint64_t s_refr_t0, s_flush_t0, s_flush_us;
static bool s_rendered;

static const char *theme_name(uint8_t theme)
{
    static const char *const names[] = {[APP_THEME_PLATFORM] = "platform", [APP_THEME_TRACKER] = "tracker",
                                        [APP_THEME_MAP] = "map"};
    return theme < ARRAY_LEN(names) && names[theme] ? names[theme] : "?";
}

/* LVGL's display events, on the kit's UI task with the LVGL lock held: a refresh's start and end, whether it
 * rendered anything, and its flushes. */
static void on_refresh(lv_event_t *e)
{
    uint64_t now = lcd349_time_us();
    switch (lv_event_get_code(e)) {
    case LV_EVENT_REFR_START:
        s_refr_t0 = now;
        s_flush_us = 0;
        s_rendered = false;
        break;
    case LV_EVENT_RENDER_START:
        s_rendered = true;
        break;
    case LV_EVENT_FLUSH_START:
        s_flush_t0 = now;
        break;
    case LV_EVENT_FLUSH_FINISH:
        s_flush_us += now - s_flush_t0;
        break;
    case LV_EVENT_REFR_READY:
        if (s_rendered) {
            ESP_LOGI(TAG, "@L %llu refresh %llu %llu", ms(now / 1000), (unsigned long long)(now - s_refr_t0),
                     (unsigned long long)s_flush_us);
        }
        break;
    default:
        break;
    }
}

/* The UI lock is held from here to testhooks_draw_end, across ui_render, which takes it again (it's recursive): so
 * the time is ui_render's own. Without it, the time took in a wait for LVGL's refresh before ui_render could start,
 * and, once ui_render let go, the refresh the kit's UI task ran at once, before ui_render's caller ran again (10.3's
 * second run: a 57 ms "drawing" was 23 ms of drawing and the 34 ms refresh after it). */
void testhooks_draw_begin(void)
{
    lv_display_t *disp = lcd349_display();
    lcd349_ui_lock();
    if (!s_refr_hooked && disp != NULL) {
        lv_display_add_event_cb(disp, on_refresh, LV_EVENT_ALL, NULL);
        s_refr_hooked = true;
    }
    s_draw_frames = ui_frames();
    s_draw_t0 = lcd349_time_us();
}

void testhooks_draw_end(const app_render_t *r)
{
    uint64_t end = lcd349_time_us();
    bool drew = ui_frames() != s_draw_frames;
    lcd349_ui_unlock();
    if (!drew) {
        return; /* the same screen: ui_render drew nothing (N7) */
    }
    ESP_LOGI(TAG, "@L %llu draw %llu %s %s", ms(end / 1000), (unsigned long long)(end - s_draw_t0),
             screen_name(r->screen), theme_name(r->theme));
    uint32_t parts[3];
    ui_parts(parts);
    ESP_LOGI(TAG, "@L %llu parts %u %u %u", ms(end / 1000), (unsigned)parts[0], (unsigned)parts[1], (unsigned)parts[2]);
}

void testhooks_recv(const char *data, size_t len, app_ms_t now)
{
    char t[16], tone[APP_TONE_MAX + 1] = "";
    line_type(data, len, t, sizeof(t));
    if (strcmp(t, "card") == 0) {
        /* The card's own "tone": the tone's name, "" for none. The protocol puts it before the card's rows, whose
         * cells' "tone" is a colour, so the line's first is the card's. The tone check pairs each tone with the last
         * card that asked for one: since phase 4 a poll brings two or three cards 10 ms apart, and a tone's line can
         * come after a later card's (phase 4's 8.1). */
        json_word(data, len, len, "tone", "-", tone, sizeof(tone));
    }
    ESP_LOGI(TAG, "@L %llu recv %s%s%s", ms(now), t[0] ? t : "?", tone[0] ? " " : "", tone);
}

void testhooks_tone(const char *name, app_ms_t now)
{
    char t[APP_TONE_MAX + 1] = ""; /* the name, when it's a plain word */
    for (size_t k = 0; name[k] && k + 1 < sizeof(t); k++) {
        char c = name[k];
        if (!((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-')) {
            t[0] = '\0';
            break;
        }
        t[k] = c;
        t[k + 1] = '\0';
    }
    ESP_LOGI(TAG, "@L %llu tone %s", ms(now), t[0] ? t : "?");
}

void testhooks_wifi(bool up, app_ms_t now)
{
    ESP_LOGI(TAG, "@L %llu wifi %s", ms(now), up ? "up" : "down");
}

void testhooks_backlight(uint8_t asked, app_ms_t now)
{
    ESP_LOGI(TAG, "@L %llu backlight %u %u", ms(now), (unsigned)asked, (unsigned)lcd349_backlight_get());
}

#if CONFIG_HEAP_USE_HOOKS
/* What holds the internal heap, by task (task 12.1, N4). With CONFIG_HEAP_USE_HOOKS (tools/measure/sdkconfig.test),
 * ESP-IDF calls esp_heap_trace_alloc_hook and esp_heap_trace_free_hook on each allocation and free. Each block in
 * internal RAM goes into a table with its size and the task that allocated it, and comes out as it's freed, by
 * whichever task. So the bytes each task holds are known at any moment, and at the moment the total held was highest
 * since "@T heapreset": the internal heap's low point. The table is main's static data, so it's in PSRAM (linker.lf)
 * and takes no internal RAM; only its lock is internal. A block allocated before the table existed is never in it,
 * and its free is ignored. */
#define HT_SLOTS 4096 /* a power of 2: room for the internal blocks alive at once */
#define HT_MASK (HT_SLOTS - 1)
#define HT_LOAD (HT_SLOTS * 3 / 4)
#define HT_TASKS 32

typedef struct {
    uintptr_t ptr; /* 0: empty */
    uint32_t size;
    uint32_t task;
} ht_slot_t;

typedef struct {
    TaskHandle_t handle;
    char name[16];
    int32_t now, at_peak; /* bytes held */
} ht_task_t;

static ht_slot_t s_ht[HT_SLOTS];
static ht_task_t s_ht_tasks[HT_TASKS];
static uint32_t s_ht_used, s_ht_ntasks, s_ht_full;
static int32_t s_ht_total, s_ht_peak;
static uint64_t s_ht_peak_us;
static DRAM_ATTR portMUX_TYPE s_ht_lock = portMUX_INITIALIZER_UNLOCKED; /* a spinlock must be internal */

static uint32_t ht_home(uintptr_t p)
{
    return ((uint32_t)(p >> 2) * 2654435761u) & HT_MASK;
}

/* The task h's row, added the first time it allocates; the last row holds any beyond. */
static uint32_t ht_task(TaskHandle_t h)
{
    for (uint32_t i = 0; i < s_ht_ntasks; i++) {
        if (s_ht_tasks[i].handle == h) {
            return i;
        }
    }
    if (s_ht_ntasks == HT_TASKS) {
        return HT_TASKS - 1;
    }
    ht_task_t *t = &s_ht_tasks[s_ht_ntasks];
    t->handle = h;
    const char *name = h != NULL ? pcTaskGetName(h) : "(start)";
    size_t k = 0;
    for (; name != NULL && name[k] && k + 1 < sizeof(t->name); k++) { /* no stdio here: it might allocate */
        t->name[k] = name[k] == ' ' ? '_' : name[k];                  /* one word in the log */
    }
    t->name[k] = '\0';
    return s_ht_ntasks++;
}

/* Takes p's slot out of the table into *out, shifting the slots after it back (linear probing). */
static bool ht_take(uintptr_t p, ht_slot_t *out)
{
    uint32_t i = ht_home(p), n = 0;
    while (s_ht[i].ptr != p) {
        if (s_ht[i].ptr == 0 || ++n == HT_SLOTS) {
            return false;
        }
        i = (i + 1) & HT_MASK;
    }
    *out = s_ht[i];
    for (uint32_t j = (i + 1) & HT_MASK; s_ht[j].ptr != 0; j = (j + 1) & HT_MASK) {
        uint32_t k = ht_home(s_ht[j].ptr);
        bool stays = i <= j ? (i < k && k <= j) : (i < k || k <= j); /* its home lies after the hole */
        if (!stays) {
            s_ht[i] = s_ht[j];
            i = j;
        }
    }
    s_ht[i].ptr = 0;
    s_ht_used--;
    s_ht_tasks[out->task].now -= (int32_t)out->size;
    s_ht_total -= (int32_t)out->size;
    return true;
}

void esp_heap_trace_alloc_hook(void *ptr, size_t size, uint32_t caps)
{
    (void)caps;
    if (ptr == NULL || !esp_ptr_internal(ptr)) {
        return;
    }
    TaskHandle_t h = xTaskGetCurrentTaskHandle();
    portENTER_CRITICAL_SAFE(&s_ht_lock);
    ht_slot_t old;
    ht_take((uintptr_t)ptr, &old); /* a block whose free was never seen */
    if (s_ht_used >= HT_LOAD) {
        s_ht_full++;
    } else {
        uint32_t t = ht_task(h), i = ht_home((uintptr_t)ptr);
        while (s_ht[i].ptr != 0) {
            i = (i + 1) & HT_MASK;
        }
        s_ht[i] = (ht_slot_t){.ptr = (uintptr_t)ptr, .size = (uint32_t)size, .task = t};
        s_ht_used++;
        s_ht_tasks[t].now += (int32_t)size;
        s_ht_total += (int32_t)size;
        if (s_ht_total > s_ht_peak) {
            s_ht_peak = s_ht_total;
            s_ht_peak_us = lcd349_time_us();
            for (uint32_t k = 0; k < s_ht_ntasks; k++) {
                s_ht_tasks[k].at_peak = s_ht_tasks[k].now;
            }
        }
    }
    portEXIT_CRITICAL_SAFE(&s_ht_lock);
}

void esp_heap_trace_free_hook(void *ptr)
{
    if (ptr == NULL || !esp_ptr_internal(ptr)) {
        return;
    }
    portENTER_CRITICAL_SAFE(&s_ht_lock);
    ht_slot_t old;
    ht_take((uintptr_t)ptr, &old);
    portEXIT_CRITICAL_SAFE(&s_ht_lock);
}

/* "@T heapreset": the highest total so far is now's, so "@T heaptasks" reports the highest from here on. */
static void heap_reset(void)
{
    portENTER_CRITICAL_SAFE(&s_ht_lock);
    s_ht_peak = s_ht_total;
    s_ht_peak_us = lcd349_time_us();
    for (uint32_t k = 0; k < s_ht_ntasks; k++) {
        s_ht_tasks[k].at_peak = s_ht_tasks[k].now;
    }
    portEXIT_CRITICAL_SAFE(&s_ht_lock);
    ESP_LOGI(TAG, "@L %llu heapreset %ld", ms(pump_now()), (long)s_ht_peak);
}

/* "@T heaptasks": "@L <ms> heappeak <bytes held at the highest> at <ms> now <bytes held> blocks <n> full <n>", then
 * for each task that has allocated internal RAM, "@L <ms> heaptask <name> <bytes held now> <at the highest>". */
static void heap_tasks(void)
{
    static ht_task_t tasks[HT_TASKS];
    portENTER_CRITICAL_SAFE(&s_ht_lock);
    uint32_t n = s_ht_ntasks, used = s_ht_used, full = s_ht_full;
    int32_t total = s_ht_total, peak = s_ht_peak;
    uint64_t peak_us = s_ht_peak_us;
    memcpy(tasks, s_ht_tasks, sizeof(tasks));
    portEXIT_CRITICAL_SAFE(&s_ht_lock);
    app_ms_t now = pump_now();
    ESP_LOGI(TAG, "@L %llu heappeak %ld at %llu now %ld blocks %u full %u", ms(now), (long)peak,
             (unsigned long long)(peak_us / 1000), (long)total, (unsigned)used, (unsigned)full);
    for (uint32_t i = 0; i < n; i++) {
        ESP_LOGI(TAG, "@L %llu heaptask %s %ld %ld", ms(now), tasks[i].name, (long)tasks[i].now,
                 (long)tasks[i].at_peak);
    }
}
#endif

/* "@T board": "@L <ms> board status <hex> touch on|off", the kit's failed subsystems, for the heap check with
 * touch on (phase 2's 10.2). */
static void board(void)
{
    uint32_t st = lcd349_board_status();
    ESP_LOGI(TAG, "@L %llu board status 0x%03x touch %s", ms(pump_now()), (unsigned)st,
             (st & LCD349_SUB_TOUCH) ? "off" : "on");
}

/* "@T unpair": forgets the pinned host key in llm-bar's own namespace (APP_NVS_NS), so the next boot
 * is unpaired, then restarts. The device key and every other namespace stay. */
static void unpair(void)
{
    lcd349_err_t err = lcd349_kv_erase(APP_NVS_NS, APP_KEY_HOST_KEY);
    ESP_LOGI(TAG, "@L %llu unpair %s", ms(pump_now()), lcd349_err_str(err));
    fflush(stdout);
    vTaskDelay(pdMS_TO_TICKS(REBOOT_DRAIN_MS));
    esp_restart();
}

/* "@T heap": "@L <ms> heap <internal free> <internal largest block> <internal lowest since reset>
 * <PSRAM free>", in bytes, for N4's check (task 16.4). The emulator has no board heap: ESP-IDF's
 * heap_caps on the linux target reports none (R1.3: no target check here). */
static void heap(void)
{
    ESP_LOGI(TAG, "@L %llu heap %u %u %u %u", ms(pump_now()), (unsigned)heap_caps_get_free_size(MALLOC_CAP_INTERNAL),
             (unsigned)heap_caps_get_largest_free_block(MALLOC_CAP_INTERNAL),
             (unsigned)heap_caps_get_minimum_free_size(MALLOC_CAP_INTERNAL),
             (unsigned)heap_caps_get_free_size(MALLOC_CAP_SPIRAM));
}

#define PRESS_MAX_MS 10000

/* "@T press BOOT|PWR <ms>": the button's down edge now, and its up edge once the core's clock has
 * moved ms on, through the pump as the kit's buttons go. The console task waits it out, so presses
 * never overlap. */
static void press(app_btn_t btn, unsigned hold_ms)
{
    app_ms_t down = pump_now();
    pump_button(btn, true, down);
    vTaskDelay(pdMS_TO_TICKS(hold_ms));
    while (pump_now() < down + hold_ms) {
        vTaskDelay(1);
    }
    pump_button(btn, false, pump_now());
}

void testhooks_line(const char *line)
{
    char name[8], extra;
    unsigned hold_ms;
    if (strcmp(line, "@T unpair") == 0) {
        unpair();
        return;
    }
    if (strcmp(line, "@T heap") == 0) {
        heap();
        return;
    }
    if (strcmp(line, "@T board") == 0) {
        board();
        return;
    }
#if CONFIG_HEAP_USE_HOOKS
    if (strcmp(line, "@T heapreset") == 0) {
        heap_reset();
        return;
    }
    if (strcmp(line, "@T heaptasks") == 0) {
        heap_tasks();
        return;
    }
#endif
    if (sscanf(line, "@T press %7s %u %c", name, &hold_ms, &extra) == 2 && hold_ms >= 1 && hold_ms <= PRESS_MAX_MS &&
        (strcmp(name, "BOOT") == 0 || strcmp(name, "PWR") == 0)) {
        press(strcmp(name, "BOOT") == 0 ? APP_BTN_BOOT : APP_BTN_PWR, hold_ms);
        return;
    }
    ESP_LOGW(TAG, "not a hook: %.40s", line);
}

#endif
