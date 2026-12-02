/* The UI demo (ui.h, CONFIG_LLMBAR_UI_DEMO): the fixture render models, one per BOOT press.
 *
 * The models are written by hand, as the app core would make them (app.h's app_render_t). Their
 * words are the protocol fixtures' (testdata/protocol/to-device/valid/): card-board, card-brief-
 * template, card-notice-stale, card-answer, and setup's credits. The board's other two cards are
 * made up in the same form.
 */
#include "sdkconfig.h"

#if CONFIG_LLMBAR_UI_DEMO
#include <stdbool.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "esp_log.h"
#include "fetch.h"
#include "lcd349.h"
#include "ui.h"

static const char *TAG = "ui-demo";

static app_render_t s_model;
static int s_shown;

static void add_row(app_render_t *r, const char *id, bool stale, bool offline, int n, const char *const *lines)
{
    app_row_t *row = &r->rows[r->n_rows++];
    memset(row, 0, sizeof *row);
    snprintf(row->id, sizeof row->id, "%s", id);
    row->stale = stale;
    row->offline = offline;
    row->n_lines = (uint8_t)n;
    for (int i = 0; i < n; i++) {
        snprintf(row->lines[i], sizeof row->lines[i], "%s", lines[i]);
    }
}

static void board(app_render_t *r)
{
    r->screen = APP_SCREEN_BOARD;
    add_row(r, "arr:LTZ2137", false, false, 1, (const char *[]){"453 Marylebone  leave now  due 5"});
    add_row(r, "arr:LTZ1590", false, false, 1, (const char *[]){"88 Parliament Hill Fields  leave in 4  due 9"});
    add_row(r, "arr:LJ58AVB", false, false, 1, (const char *[]){"139 Golders Green  leave in 8  due 13"});
}

static void board_marker(app_render_t *r)
{
    board(r);
    r->marker = true;
}

/* A failing source's card on the board, not selected: the stale style as it usually shows. */
static void board_stale(app_render_t *r)
{
    board(r);
    r->rows[1].stale = true;
}

static void board_empty(app_render_t *r)
{
    r->screen = APP_SCREEN_BOARD;
}

static void brief(app_render_t *r)
{
    r->screen = APP_SCREEN_BRIEF;
    add_row(r, "brief:2026-11-02", false, false, 3,
            (const char *[]){"453 at 07:41 and 07:49, 88 at 07:44", "Dry, 9C; rain 60% from 15:00",
                             "No disruption on 453 or 88"});
}

static void notice_stale(app_render_t *r)
{
    r->screen = APP_SCREEN_NOTICE;
    add_row(r, "dis:453:a1b2c3", true, false, 1, (const char *[]){"453: diverted via Wigmore Street"});
}

static void answer(app_render_t *r)
{
    r->screen = APP_SCREEN_ANSWER;
    add_row(r, "answer", false, false, 2,
            (const char *[]){"To King's Cross St Pancras:", "453 in 4 min, then 12 min walk"});
}

static void credits(app_render_t *r)
{
    r->screen = APP_SCREEN_CREDITS;
    r->n_credits = 2;
    snprintf(r->credits[0], sizeof r->credits[0], "%s", "Powered by TfL Open Data");
    snprintf(r->credits[1], sizeof r->credits[1], "%s", "Weather data by Open-Meteo.com");
}

/* Pair again (task 17.4g, R9.8): the screen a paired bar shows when provision --pair-again asks. */
static void pair_again(app_render_t *r)
{
    r->screen = APP_SCREEN_PAIR_AGAIN;
}

/* The cut check (task 17.4b): a board row that fits, and one of 40 W's that doesn't. Phase 2's canvas lays a
 * card's line out in the big dot font (its D23), in 158 dots: 17.4b's tidied destination, "453 Victoria Bus
 * Station", is 128 dots; 40 W's, 5 dots and a 1-dot gap each, are 239, 81 over. Both worked by hand from
 * device/main/ui/fonts/big.txt. */
static void line_fits(app_render_t *r)
{
    r->screen = APP_SCREEN_BOARD;
    add_row(r, "arr:LTZ1590", false, false, 1, (const char *[]){"453 Victoria Bus Station"});
}

static void line_cut(app_render_t *r)
{
    r->screen = APP_SCREEN_BOARD;
    add_row(r, "arr:LTZ1590", false, false, 1, (const char *[]){"WWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWWW"});
}

/* Confirming a pairing at its longest (phase 3's 4.4a, D51; device/tests/pair_confirm_test.go): a Mac name of
 * APP_HOST_NAME_MAX, 64 characters, and two fingerprints of APP_FP_MAX, 50, the provisioning fixtures' host key's
 * and device key's (internal/link/testdata/provisioning/README.md), in each theme. */
static void pair_confirm(app_render_t *r, uint8_t theme)
{
    r->screen = APP_SCREEN_PAIR_CONFIRM;
    r->theme = theme;
    snprintf(r->pair.host_name, sizeof r->pair.host_name, "%s",
             "the-longest-mac-name-the-bar-takes-is-sixty-four-characters-long");
    snprintf(r->pair.host_fp, sizeof r->pair.host_fp, "%s", "SHA256:dsn3PXzY9otII88ZqYD/4URNANyDaFaYUI57pc+mMe0");
    snprintf(r->pair.dev_fp, sizeof r->pair.dev_fp, "%s", "SHA256://a7FlX9Y4t0WSS+W8ANyY4w+5+axSEVbGzNXp6txjY");
}

static void pair_confirm_platform(app_render_t *r)
{
    pair_confirm(r, APP_THEME_PLATFORM);
}

static void pair_confirm_tracker(app_render_t *r)
{
    pair_confirm(r, APP_THEME_TRACKER);
}

static void pair_confirm_map(app_render_t *r)
{
    pair_confirm(r, APP_THEME_MAP);
}

static const struct {
    const char *name;
    void (*make)(app_render_t *r);
} s_models[] = {
    {"board", board},     {"board-marker", board_marker}, {"board-stale", board_stale},
    {"board-empty", board_empty}, {"brief", brief}, {"notice-stale", notice_stale},
    {"answer", answer},   {"credits", credits}, {"pair-again", pair_again}, {"line-fits", line_fits},
    {"line-cut", line_cut}, {"pair-confirm-platform", pair_confirm_platform},
    {"pair-confirm-tracker", pair_confirm_tracker}, {"pair-confirm-map", pair_confirm_map},
};
#define N_MODELS (int)(sizeof s_models / sizeof s_models[0])

static void show(int i)
{
    memset(&s_model, 0, sizeof s_model);
    s_models[i].make(&s_model);
    ui_render(&s_model);
    s_shown = i;
    ESP_LOGI(TAG, "showing %s", s_models[i].name);
}

/* The caps check (task 9.4): a card whose lines are filled with the widest glyph, as many as the
 * caps say (caps-fill: they must all show) or one more (caps-over: they must not fit). */
static app_caps_t s_caps;
static bool s_over;

static void show_fill(bool over)
{
    memset(&s_model, 0, sizeof s_model);
    s_model.screen = APP_SCREEN_BOARD;
    app_row_t *row = &s_model.rows[s_model.n_rows++];
    snprintf(row->id, sizeof row->id, "%s", "caps");
    row->n_lines = s_caps.lines;
    for (int i = 0; i < s_caps.lines; i++) {
        int n = s_caps.chars[i] + (over ? 1 : 0);
        memset(row->lines[i], 'W', (size_t)n);
        row->lines[i][n] = '\0';
    }
    ui_render(&s_model);
    ESP_LOGI(TAG, "showing %s", over ? "caps-over" : "caps-fill");
}

/* The offline fetch (task 9.5), when LLMBAR_FETCH_URL names one: the fetcher's result event goes
 * through the app core, link down and no setup, and the board shows what the core renders. The URL
 * stands in for setup's offline spec, and the format is the one testdata/protocol's setup names. */
static app_state_t s_core;
static app_out_t s_out;
static fetch_result_t s_fetch;

/* ---- Phase 2's scenes (seam S1-14, tasks 3.7-3.9): testdata/screens, played through the app core ----
 *
 * A BOOT hold (1 s or more) plays the next scene, from a fresh core on a clock of its own, as the host
 * harness plays it (device/test_host/test_ui_scenes.c), and shows it: "ui-demo: showing <scene> in <theme>".
 * A PWR hold plays it again in the next theme: platform, tracker, map. After it's shown, a touch goes to the
 * core with what the layout has under it (ui_hit), and every line the core sends is logged:
 * "ui-demo: sent <line>". The scenes are read from LLMBAR_SCENES_DIR, which the demo's build sets on the
 * emulator (device/tests/main/CMakeLists.txt). */
#ifdef LLMBAR_SCENES_DIR
#include "cJSON.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"

static const char *const SCENES[] = {"off",   "start",  "board",  "board-selected", "leave",   "follow",
                                     "tube",  "notice", "brief",  "answer",         "warn",    "confirm",
                                     "offline", "credits", "pairing", "stale"};
#define N_SCENES (int)(sizeof SCENES / sizeof SCENES[0])
static const char *const THEMES[] = {"platform", "tracker", "map"};

static int s_scene = -1, s_theme;
static bool s_playing;        /* a scene is being played: its renders wait for its end */
static app_ms_t s_vnow;       /* the scene's clock */
static app_ms_t s_deadline;
static uint32_t s_shown_ms;   /* lcd349_time_ms() when the scene was shown */
static uint32_t s_frames0;    /* ui_frames() before it was shown */
static int s_reports;         /* the frame counts logged since */
static char s_line[APP_LINE_MAX + 2];
static char s_stored[APP_LINE_MAX]; /* the setup the core stored, for a restart unpaired */
static size_t s_stored_len;
static const char PUBKEY[] = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFakeKeyForTheHostHarnessOnlyNotARealKey00";

static void scene_handle(const app_event_t *ev, app_ms_t now)
{
    app_handle(&s_core, ev, now, &s_out);
    s_deadline = s_out.deadline;
    for (size_t i = 0; i < s_out.n; i++) {
        const app_action_t *a = &s_out.a[i];
        if (a->kind == APP_ACT_SEND) {
            ESP_LOGI(TAG, "sent %s", a->text);
        } else if (a->kind == APP_ACT_RTC) {
            lcd349_rtc_set(a->unix_s); /* as the glue does: the clock cells read the scene's time */
        } else if (a->kind == APP_ACT_STORE && strcmp(a->key, APP_KEY_SETUP) == 0 && a->len <= sizeof s_stored) {
            memcpy(s_stored, a->data, a->len);
            s_stored_len = a->len;
        } else if (a->kind == APP_ACT_RENDER && !s_playing) {
            ui_render(app_render(&s_core));
        }
    }
}

/* The scene's clock moves on to `to`, with every deadline due on the way. */
static void advance(app_ms_t to)
{
    while (s_deadline != APP_NEVER && s_deadline <= to && s_deadline > s_vnow) {
        s_vnow = s_deadline;
        scene_handle(&(app_event_t){.kind = APP_EV_DEADLINE}, s_vnow);
    }
    s_vnow = to;
}

static void scene_boot(const char *setup, size_t len, bool unpaired)
{
    app_init(&s_core);
    s_deadline = APP_NEVER;
    app_boot_t b = {.setup = setup, .setup_len = len, .fw = "demo", .unpaired = unpaired, .pubkey = PUBKEY};
    scene_handle(&(app_event_t){.kind = APP_EV_BOOT, .boot = &b}, s_vnow);
    if (!unpaired) {
        scene_handle(&(app_event_t){.kind = APP_EV_LINK, .link = APP_LINK_CONNECTED}, s_vnow);
    }
}

/* A touch sample on dot (x, y), at its middle, with what the layout of the screen shown has there. */
static void scene_touch(bool pressed, int x, int y)
{
    ui_render(app_render(&s_core));
    int16_t px = (int16_t)(x * 4 + 2), py = (int16_t)(y * 4 + 2);
    app_event_t ev = {.kind = APP_EV_TOUCH, .touch = {.pressed = pressed, .x = px, .y = py, .hit = ui_hit(px, py)}};
    scene_handle(&ev, s_vnow);
}

/* One scene event (testdata/screens/README.md §Format). */
static void scene_event(const cJSON *o)
{
    const cJSON *e = cJSON_GetObjectItem(o, "event");
    const char *name = cJSON_IsString(e) ? e->valuestring : "";
    if (strcmp(name, "wait") == 0) {
        advance(s_vnow + (app_ms_t)cJSON_GetObjectItem(o, "ms")->valuedouble);
    } else if (strcmp(name, "tap") == 0) {
        int x = cJSON_GetObjectItem(o, "x")->valueint, y = cJSON_GetObjectItem(o, "y")->valueint;
        scene_touch(true, x, y);
        advance(s_vnow + 100);
        scene_touch(false, x, y);
    } else if (strcmp(name, "press") == 0) {
        const cJSON *b = cJSON_GetObjectItem(o, "button");
        app_btn_t btn = cJSON_IsString(b) && strcmp(b->valuestring, "BOOT") == 0 ? APP_BTN_BOOT : APP_BTN_PWR;
        scene_handle(&(app_event_t){.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = true, .t = s_vnow}}, s_vnow);
        advance(s_vnow + 100);
        scene_handle(&(app_event_t){.kind = APP_EV_BUTTON, .button = {.btn = btn, .down = false, .t = s_vnow}}, s_vnow);
    } else if (strcmp(name, "link") == 0) {
        scene_handle(&(app_event_t){.kind = APP_EV_LINK, .link = APP_LINK_DOWN}, s_vnow);
    } else if (strcmp(name, "fetch") == 0) {
        app_event_t ev = {.kind = APP_EV_FETCH, .fetch = {.ok = true}};
        const cJSON *r;
        cJSON_ArrayForEach(r, cJSON_GetObjectItem(o, "rows"))
        {
            if (cJSON_IsString(r) && ev.fetch.n < APP_OFFLINE_MAX) {
                ev.fetch.rows[ev.fetch.n++] = r->valuestring;
            }
        }
        scene_handle(&ev, s_vnow);
    } else if (strcmp(name, "unpaired") == 0) {
        static char stored[APP_LINE_MAX];
        size_t len = s_stored_len;
        memcpy(stored, s_stored, len);
        scene_boot(len > 0 ? stored : NULL, len, true);
    }
}

/* Plays the scene s_scene in the theme s_theme (its setup's theme replaced), then shows it. */
static void play_scene(void)
{
    char path[256];
    snprintf(path, sizeof path, "%s/%s.ndjson", LLMBAR_SCENES_DIR, SCENES[s_scene]);
    FILE *f = fopen(path, "rb");
    if (f == NULL) {
        ESP_LOGE(TAG, "no scene %s", path);
        return;
    }
    s_playing = true;
    s_vnow = 0;
    s_stored_len = 0;
    scene_boot(NULL, 0, false);
    while (fgets(s_line, sizeof s_line, f) != NULL) {
        size_t len = strcspn(s_line, "\r\n");
        s_line[len] = '\0';
        static const char platform[] = "\"theme\":\"platform\"";
        char *at = strstr(s_line, platform);
        if (at != NULL) {
            static char rest[APP_LINE_MAX + 2];
            snprintf(rest, sizeof rest, "%s", at + sizeof platform - 1);
            snprintf(at, sizeof s_line - (size_t)(at - s_line), "\"theme\":\"%s\"%s", THEMES[s_theme], rest);
            len = strlen(s_line);
        }
        if (len == 0) {
            continue;
        }
        if (strstr(s_line, "\"t\":\"scene\"") != NULL) {
            cJSON *o = cJSON_ParseWithLength(s_line, len);
            if (o != NULL) {
                scene_event(o);
                cJSON_Delete(o);
            }
            continue;
        }
        scene_handle(&(app_event_t){.kind = APP_EV_LINE, .line = {.data = s_line, .len = len}}, s_vnow);
    }
    fclose(f);
    s_playing = false;
    s_frames0 = ui_frames();
    s_reports = 0;
    ui_render(app_render(&s_core));
    s_shown_ms = lcd349_time_ms();
    ESP_LOGI(TAG, "showing %s in %s", SCENES[s_scene], THEMES[s_theme]);
}

/* The scene's clock, after it's shown: every 20 ms, the core's deadline if it's due (a blink's turn, say), on the
 * scene's clock moved on by the time since it was shown; and at 5.5, 10.5 and 15.5 s after, the frames drawn
 * since: "ui-demo: <scene>: frames by <t> s: <n>" (task 3.8). */
static void scene_clock(void *arg)
{
    (void)arg;
    for (;;) {
        vTaskDelay(pdMS_TO_TICKS(20));
        lcd349_ui_lock();
        if (s_scene >= 0 && !s_playing) {
            uint32_t since = lcd349_time_ms() - s_shown_ms;
            app_ms_t now = s_vnow + since;
            if (s_deadline != APP_NEVER && s_deadline <= now) {
                scene_handle(&(app_event_t){.kind = APP_EV_DEADLINE}, now);
            }
            while (s_reports < 3 && since >= 5500u + 5000u * (uint32_t)s_reports) {
                ESP_LOGI(TAG, "%s: frames by %d.5 s: %u", SCENES[s_scene], 5 + 5 * s_reports,
                         (unsigned)(ui_frames() - s_frames0));
                s_reports++;
            }
        }
        lcd349_ui_unlock();
    }
}

/* A touch on the scene shown: to the core, on the scene's clock moved on by the time since it was shown. */
static void on_touch(const lcd349_touch_sample_t *t, void *ctx)
{
    (void)ctx;
    lcd349_ui_lock();
    if (s_scene >= 0 && !s_playing) {
        app_ms_t now = s_vnow + (app_ms_t)(t->t_ms - s_shown_ms);
        app_event_t ev = {.kind = APP_EV_TOUCH,
                          .touch = {.pressed = t->pressed, .x = (int16_t)t->x, .y = (int16_t)t->y, .hit = ui_hit((int16_t)t->x, (int16_t)t->y)}};
        scene_handle(&ev, now);
    }
    lcd349_ui_unlock();
}
#endif

/* BOOT's release shows the next model, after the last the first again; PWR's shows caps-fill, then
 * caps-over, in turn. With scenes, a BOOT hold plays the next scene, and a PWR hold the next theme. */
static uint32_t s_down_ms[LCD349_BTN_COUNT];

static void on_button(const lcd349_btn_event_t *ev, void *ctx)
{
    (void)ctx;
    if (ev->down) {
        s_down_ms[ev->btn] = ev->t_ms;
        return;
    }
    bool held = ev->t_ms - s_down_ms[ev->btn] >= 1000;
#ifdef LLMBAR_SCENES_DIR
    if (held) {
        lcd349_ui_lock();
        if (ev->btn == LCD349_BTN_BOOT) {
            s_scene = (s_scene + 1) % N_SCENES;
        } else {
            s_theme = (s_theme + 1) % 3;
            ESP_LOGI(TAG, "theme %s", THEMES[s_theme]);
        }
        if (s_scene >= 0) {
            play_scene();
        }
        lcd349_ui_unlock();
        return;
    }
#endif
    (void)held;
    if (ev->btn == LCD349_BTN_BOOT) {
        show((s_shown + 1) % N_MODELS);
    } else if (ev->btn == LCD349_BTN_PWR) {
        show_fill(s_over);
        s_over = !s_over;
    }
}

static void handle(const app_event_t *ev)
{
    app_handle(&s_core, ev, (app_ms_t)lcd349_time_ms(), &s_out);
    for (size_t i = 0; i < s_out.n; i++) {
        if (s_out.a[i].kind == APP_ACT_RENDER) {
            ui_render(app_render(&s_core));
        }
    }
}

static void demo_offline(const char *url)
{
    app_init(&s_core);
    app_boot_t boot = {.fw = "demo", .measure = ui_measure};
    handle(&(app_event_t){.kind = APP_EV_BOOT, .boot = &boot});
    fetch_run(url, "tfl-countdown", &s_fetch);
    handle(&s_fetch.ev);
    const app_render_t *r = app_render(&s_core);
    /* The canvas has no text the kit can read (D25): the rows, logged, each on its own line and all of them on
     * the last, which a scenario waits for in one step (the kit's wait {log} looks back only to the start of
     * the step before, and the rows come at once). */
    static char all[APP_OFFLINE_MAX * 80];
    size_t n = 0;
    all[0] = '\0';
    for (int i = 0; i < r->n_rows; i++) {
        /* the row as the board reads it: its line, then its time two spaces on ("453 Marylebone  due now") */
        const char *gap = r->rows[i].time[0] != '\0' ? "  " : "";
        const char *mark = r->rows[i].offline ? " (offline)" : "";
        ESP_LOGI(TAG, "offline row %s%s%s%s", r->rows[i].lines[0], gap, r->rows[i].time, mark);
        int w = snprintf(all + n, sizeof(all) - n, "%s%s%s%s; ", r->rows[i].lines[0], gap, r->rows[i].time, mark);
        if (w > 0 && (size_t)w < sizeof(all) - n) {
            n += (size_t)w;
        }
    }
    ESP_LOGI(TAG, "showing offline rows=%u: %s", r->n_rows, all);
}

void ui_demo_run(void)
{
    ui_measure(&s_caps);
    char adv[APP_N_ADVANCES * 4 + 1];
    size_t n = 0;
    for (int i = 0; i < APP_N_ADVANCES; i++) {
        n += (size_t)snprintf(adv + n, sizeof adv - n, i == 0 ? "%u" : ",%u", s_caps.advances[i]);
    }
    ESP_LOGI(TAG, "caps lines=%u chars=[%u,%u,%u] width_px=[%u,%u,%u] advances=[%s]", s_caps.lines, s_caps.chars[0],
             s_caps.chars[1], s_caps.chars[2], s_caps.width_px[0], s_caps.width_px[1], s_caps.width_px[2], adv);
    const char *url = getenv("LLMBAR_FETCH_URL");
    if (url != NULL && *url != '\0') {
        demo_offline(url);
        return;
    }
    /* LLMBAR_UI_MODEL names the first model shown, if not the board (device/tests/cut_test.go). */
    int first = 0;
    const char *name = getenv("LLMBAR_UI_MODEL");
    for (int i = 0; name != NULL && i < N_MODELS; i++) {
        if (strcmp(name, s_models[i].name) == 0) {
            first = i;
        }
    }
    show(first);
    lcd349_buttons_subscribe(on_button, NULL);
#ifdef LLMBAR_SCENES_DIR
    lcd349_touch_subscribe(on_touch, NULL);
    xTaskCreate(scene_clock, "scene-clock", 8192, NULL, 5, NULL);
#endif
}
#endif
