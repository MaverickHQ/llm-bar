/* The event pump (platform.h): kit, link, console and fetch events into the app core, one at a time,
 * on the app task, whose actions exec.c carries out.
 *
 *   buttons (the kit's event task)  raw edges, with the edge's own time
 *   touch (the kit's event task)    a touch's first sample and its lift, hit-tested on the app task
 *   Wi-Fi (the kit's event task)    joined or not: the link is dialled only on a network
 *   net/ssh_link (its own task)     link states and the host's lines
 *   the console task                "@P " lines to the core (pairing); in a test build, "@T " lines to
 *                                   the test hooks (device/main/testhooks); every other line ignored
 *   the fetch task                  APP_ACT_FETCH's GET and parse, which block; then APP_EV_FETCH
 *   the app task                    boot, then the core's deadline, and when to dial
 *
 * The core has no link actions, so dialling is the pump's: on joining a network, and again after the
 * link drops, backing off from 2 s to 30 s.
 *
 * Adapted from herdr-pager's firmware/main/platform/pump.c at 988a8e9 (device/main/ORIGIN.md). */
#include <stdio.h>
#include <string.h>

#include "esp_attr.h"
#include "esp_log.h"
#include "evq.h"
#include "fetch.h"
#include "freertos/FreeRTOS.h"
#include "freertos/queue.h"
#include "freertos/semphr.h"
#include "freertos/task.h"
#include "lcd349.h"
#include "platform.h"
#include "ssh_link.h"
#include "testhooks.h"
#include "ui.h"

static const char *TAG = "pump";

#define QUEUE_LEN 32
#define FETCH_QUEUE_LEN 2
/* The emulator's tasks share the C library's locks unprotected: stay at app_main's priority (kit docs/sdk.md). */
#define TASK_PRIO 1
#define APP_STACK 8192
#define CONSOLE_STACK 4096
#define FETCH_STACK 8192
#define MAX_WAIT_MS 60000
#define DIAL_BACKOFF_MIN_MS 2000
#define DIAL_BACKOFF_MAX_MS 30000

typedef enum {
    ITEM_EVENT, /* .ev, for the core */
    ITEM_WIFI,  /* .wifi_up: the pump's own */
} item_kind_t;

typedef struct {
    item_kind_t kind;
    app_event_t ev;
    bool wifi_up;
    void *copy; /* what .ev points into (a line, a fetch's rows), freed after handling */
} item_t;

typedef struct {
    char url[APP_URL_MAX + 1];
    char format[APP_FORMAT_MAX + 1];
} fetch_req_t;

static QueueHandle_t s_queue;
static QueueHandle_t s_fetches;

/* The link's latest state when the queue couldn't take it (evq.h, F22), and its lock: the link's
 * task sets it, the app task takes it. */
static evq_latch_t s_link_latch;
static SemaphoreHandle_t s_link_lock;

/* Whether the core asked for a render in this batch: the screen is drawn once a batch (F22). */
static bool s_render;

/* The core's state and its actions: static, and in PSRAM on the board (N4). */
static EXT_RAM_BSS_ATTR app_state_t s_state;
static EXT_RAM_BSS_ATTR app_out_t s_out;
static EXT_RAM_BSS_ATTR item_t s_batch[QUEUE_LEN];
static app_boot_t s_boot;

/* Dialling: the app task's alone. */
static struct {
    bool wifi_up;
    bool dialling;    /* a dial is under way: its states are still coming */
    bool connected;
    app_ms_t dial_at; /* the next dial, once on a network */
    uint32_t backoff_ms;
} s_dial = {.backoff_ms = DIAL_BACKOFF_MIN_MS};

app_ms_t pump_now(void)
{
    return lcd349_time_us() / 1000;
}

/* The kit stamps edges with lcd349_time_ms(), which wraps; place them on the core's clock. */
static app_ms_t from_kit_ms(uint32_t t_ms)
{
    app_ms_t now = pump_now();
    uint32_t age = (uint32_t)now - t_ms;
    return age <= now ? now - age : 0;
}

/* Whether the queue takes it now: a button edge may use the slots kept for buttons (evq.h, F22). */
static bool admitted(const item_t *it)
{
    bool button = it->kind == ITEM_EVENT && it->ev.kind == APP_EV_BUTTON;
    return evq_admit(uxQueueMessagesWaiting(s_queue), QUEUE_LEN, button);
}

static void post(item_t *it)
{
    if (!admitted(it) || xQueueSend(s_queue, it, 0) != pdTRUE) {
        ESP_LOGW(TAG, "queue full: event %d dropped", (int)it->ev.kind);
        lcd349_free(it->copy);
    }
}

static void post_line(app_event_kind_t kind, const char *data, size_t len)
{
    item_t it = {.kind = ITEM_EVENT, .ev.kind = kind};
    it.copy = lcd349_alloc(len ? len : 1, LCD349_MEM_ANY);
    if (it.copy == NULL) {
        ESP_LOGW(TAG, "no memory: line dropped");
        return;
    }
    memcpy(it.copy, data, len);
    it.ev.line.data = it.copy;
    it.ev.line.len = len;
    post(&it);
}

void pump_button(app_btn_t btn, bool down, app_ms_t t)
{
    item_t it = {.kind = ITEM_EVENT, .ev.kind = APP_EV_BUTTON};
    it.ev.button.btn = btn;
    it.ev.button.down = down;
    it.ev.button.t = t;
    post(&it);
}

static void on_button(const lcd349_btn_event_t *e, void *ctx)
{
    pump_button(e->btn == LCD349_BTN_BOOT ? APP_BTN_BOOT : APP_BTN_PWR, e->down, from_kit_ms(e->t_ms));
}

/* Touch (phase 2's R2): the kit's samples, one each touch period while a finger is down and one as it
 * lifts. The core acts on a touch's first sample and its lift (app.c's on_touch), so the samples between
 * aren't queued. What the layout has there is looked up on the app task (batch_hit), in the screen the
 * core's render model draws: evq_batch draws the batch's pending frame first. Only the kit's event task
 * calls this. */
static void on_touch(const lcd349_touch_sample_t *sample, void *ctx)
{
    static bool down;
    if (sample->pressed && down) {
        return;
    }
    down = sample->pressed;
    item_t it = {.kind = ITEM_EVENT, .ev.kind = APP_EV_TOUCH};
    it.ev.touch.pressed = sample->pressed;
    it.ev.touch.x = (int16_t)sample->x;
    it.ev.touch.y = (int16_t)sample->y;
    post(&it);
}

static void on_wifi(const lcd349_wifi_status_t *st, void *ctx)
{
    item_t it = {.kind = ITEM_WIFI, .wifi_up = st->state == LCD349_WIFI_CONNECTED};
    post(&it);
}

/* A link state goes into the queue, or, when the queue can't take it, waits latched beside it for
 * the app task, the newest replacing any before it: never dropped (F22). */
static void on_link_state(app_link_t state, void *ctx)
{
    item_t it = {.kind = ITEM_EVENT, .ev.kind = APP_EV_LINK, .ev.link = state};
    xSemaphoreTake(s_link_lock, portMAX_DELAY);
    if (evq_link_route(&s_link_latch, admitted(&it), (int)state) && xQueueSend(s_queue, &it, 0) != pdTRUE) {
        evq_link_route(&s_link_latch, false, (int)state);
    }
    xSemaphoreGive(s_link_lock);
}

/* The latched link state, if one waits: true and *state. */
static bool take_link_latch(app_link_t *state)
{
    int st = 0;
    xSemaphoreTake(s_link_lock, portMAX_DELAY);
    bool ok = evq_latch_take(&s_link_latch, &st);
    xSemaphoreGive(s_link_lock);
    *state = (app_link_t)st;
    return ok;
}

static void on_link_line(const char *line, size_t len, void *ctx)
{
    testhooks_recv(line, len, pump_now()); /* the moment the line is the device's (R9.5's start) */
    post_line(APP_EV_LINE, line, len);
}

void pump_fetch(const char *url, const char *format)
{
    fetch_req_t req;
    snprintf(req.url, sizeof(req.url), "%s", url);
    snprintf(req.format, sizeof(req.format), "%s", format);
    if (xQueueSend(s_fetches, &req, 0) != pdTRUE) {
        ESP_LOGW(TAG, "fetch: one is already waiting, so this one is dropped");
    }
}

/* Runs one event through the core and carries out its actions. A test build logs both (testhooks.h). */
static void handle(const app_event_t *ev)
{
    app_ms_t now = pump_now();
    testhooks_event(ev, now);
    app_handle(&s_state, ev, now, &s_out);
    testhooks_actions(&s_state, &s_out, pump_now());
    if (exec_run(&s_state, &s_out)) {
        s_render = true;
    }
}

/* Draws the screen if anything in the batch asked to: once, however many events did (F22). */
static void render_batch(void)
{
    if (s_render) {
        s_render = false;
        if (lcd349_display()) {
            const app_render_t *r = app_render(&s_state);
            testhooks_draw_begin(); /* a test build: the frame's drawing time (phase 2's 10.3) */
            ui_render(r);
            testhooks_draw_end(r);
            testhooks_drawn(r, pump_now()); /* a test build: the touch targets drawn (phase 2's 10.1) */
        }
    }
}

/* The pump's own view of the link, from its states, for dialling. */
static void dial_saw(app_link_t state, app_ms_t now)
{
    switch (state) {
    case APP_LINK_CONNECTING:
        s_dial.dialling = true;
        break;
    case APP_LINK_CONNECTED:
        s_dial.connected = true;
        s_dial.backoff_ms = DIAL_BACKOFF_MIN_MS;
        break;
    default: /* down, refused, or the host's key changed: dial again, later each time */
        s_dial.dialling = false;
        s_dial.connected = false;
        s_dial.dial_at = now + s_dial.backoff_ms;
        s_dial.backoff_ms = s_dial.backoff_ms * 2 > DIAL_BACKOFF_MAX_MS ? DIAL_BACKOFF_MAX_MS : s_dial.backoff_ms * 2;
        break;
    }
}

static void handle_item(item_t *it)
{
    if (it->kind == ITEM_WIFI) {
        testhooks_wifi(it->wifi_up, pump_now());
        if (it->wifi_up && !s_dial.wifi_up) {
            s_dial.dial_at = pump_now(); /* joined: dial now */
        }
        if (!it->wifi_up && s_dial.wifi_up && (s_dial.connected || s_dial.dialling)) {
            /* No network: the session's packets have nowhere to go, so close it now, rather than
             * wait 150 s for the link to fall silent; it's dialled again on joining (F29). */
            ESP_LOGI(TAG, "no network: closing the link");
            ssh_link_disconnect();
        }
        s_dial.wifi_up = it->wifi_up;
        return;
    }
    if (it->ev.kind == APP_EV_LINK) {
        dial_saw(it->ev.link, pump_now());
    }
    handle(&it->ev);
}

/* A batch's events, as evq_batch orders them. */
static evq_kind_t s_kinds[QUEUE_LEN];

/* What's under the finger in the screen ui_render last drew, which evq_batch has just brought up to the core's
 * render model: both change only on this task. */
static void batch_hit(void *ctx, size_t i)
{
    s_batch[i].ev.touch.hit = ui_hit(s_batch[i].ev.touch.x, s_batch[i].ev.touch.y);
}

static void batch_handle(void *ctx, size_t i)
{
    handle_item(&s_batch[i]);
}

static void batch_draw(void *ctx)
{
    render_batch();
}

static const evq_ops_t s_batch_ops = {.hit = batch_hit, .handle = batch_handle, .draw = batch_draw};

/* Dials when it's due: paired, on a network, the link not up or on its way. */
static void dial_if_due(app_ms_t now)
{
    if (s_boot.unpaired || !s_dial.wifi_up || s_dial.dialling || s_dial.connected || now < s_dial.dial_at) {
        return;
    }
    if (ssh_link_connect() == 0) {
        s_dial.dialling = true;
    } else {
        s_dial.dial_at = now + s_dial.backoff_ms;
    }
}

/* How long the app task may wait for an event: until the core's deadline or the next dial. */
static TickType_t until_next(void)
{
    app_ms_t next = s_out.deadline;
    if (!s_boot.unpaired && s_dial.wifi_up && !s_dial.dialling && !s_dial.connected && s_dial.dial_at < next) {
        next = s_dial.dial_at;
    }
    if (next == APP_NEVER) {
        return pdMS_TO_TICKS(MAX_WAIT_MS);
    }
    app_ms_t now = pump_now();
    if (next <= now) {
        return 0;
    }
    app_ms_t wait = next - now;
    return pdMS_TO_TICKS((uint32_t)(wait > MAX_WAIT_MS ? MAX_WAIT_MS : wait)) + 1; /* never wake early */
}

static void app_task(void *arg)
{
    app_init(&s_state);
    settings_load_boot(&s_boot);
    ESP_LOGI(TAG, "boot: %s", s_boot.unpaired ? "unpaired" : "paired");
    handle(&(app_event_t){.kind = APP_EV_BOOT, .boot = &s_boot});
    s_render = true; /* the screen at power-on, whatever the core drew */
    render_batch();
    if (!s_boot.unpaired) {
        settings_start_wifi();
    }
    for (;;) {
        size_t n = 0;
        if (xQueueReceive(s_queue, &s_batch[n], until_next()) == pdTRUE) {
            n++;
            while (n < QUEUE_LEN && xQueueReceive(s_queue, &s_batch[n], 0) == pdTRUE) {
                n++;
            }
        }
        /* Each item's kind, for evq_batch's order: every button edge first, in order, then the rest, with the
         * pending frame drawn before each touch's hit test. */
        for (size_t i = 0; i < n; i++) {
            bool event = s_batch[i].kind == ITEM_EVENT;
            s_kinds[i] = event && s_batch[i].ev.kind == APP_EV_BUTTON  ? EVQ_BUTTON
                         : event && s_batch[i].ev.kind == APP_EV_TOUCH ? EVQ_TOUCH
                                                                       : EVQ_OTHER;
        }
        evq_batch(s_kinds, n, &s_batch_ops);
        for (size_t i = 0; i < n; i++) {
            lcd349_free(s_batch[i].copy);
        }
        app_link_t latched;
        if (take_link_latch(&latched)) { /* the link's last word, which the full queue couldn't take */
            item_t it = {.kind = ITEM_EVENT, .ev.kind = APP_EV_LINK, .ev.link = latched};
            handle_item(&it);
        }
        app_ms_t now = pump_now();
        if (n == 0 && s_out.deadline != APP_NEVER && now >= s_out.deadline) {
            handle(&(app_event_t){.kind = APP_EV_DEADLINE});
        }
        render_batch();
        dial_if_due(now);
    }
}

static void console_task(void *arg)
{
    static char line[LCD349_CONSOLE_LINE_MAX + 1];
    for (;;) {
        lcd349_err_t err = lcd349_console_read_line(line, sizeof(line), 1000);
        if (err == LCD349_ERR_TIMEOUT) {
            continue;
        }
        if (err != LCD349_OK) {
            vTaskDelay(pdMS_TO_TICKS(1000));
            continue;
        }
        if (strncmp(line, "@P ", 3) == 0) {
            post_line(APP_EV_PROV_LINE, line, strlen(line));
        } else if (strncmp(line, "@T ", 3) == 0) {
            testhooks_line(line); /* a test build's hooks; a release build ignores it */
        }
    }
}

/* Runs each fetch the core asks for, which blocks for up to FETCH_TIMEOUT_MS a step, off the app task
 * (lane ui's note on fetch_run). Its result goes back as APP_EV_FETCH, rows and all. */
static void fetch_task(void *arg)
{
    fetch_req_t req;
    for (;;) {
        if (xQueueReceive(s_fetches, &req, portMAX_DELAY) != pdTRUE) {
            continue;
        }
        fetch_result_t *res = lcd349_alloc(sizeof(*res), LCD349_MEM_ANY);
        if (res == NULL) {
            ESP_LOGW(TAG, "fetch: no memory");
            continue;
        }
        fetch_run(req.url, req.format, res);
        item_t it = {.kind = ITEM_EVENT, .ev = res->ev, .copy = res};
        post(&it);
    }
}

void pump_start(void)
{
    s_queue = xQueueCreate(QUEUE_LEN, sizeof(item_t));
    s_fetches = xQueueCreate(FETCH_QUEUE_LEN, sizeof(fetch_req_t));
    s_link_lock = xSemaphoreCreateMutex();
    ssh_link_cbs_t cbs = {.on_state = on_link_state, .on_line = on_link_line};
    if (s_queue == NULL || s_fetches == NULL || s_link_lock == NULL || ssh_link_init(&cbs) != 0) {
        ESP_LOGE(TAG, "no memory for the queues or the link");
        return;
    }
    lcd349_buttons_subscribe(on_button, NULL);
    if (lcd349_touch_subscribe(on_touch, NULL) != LCD349_OK) {
        ESP_LOGW(TAG, "no touch: the buttons alone");
    }
    lcd349_wifi_subscribe(on_wifi, NULL);
    if (xTaskCreate(app_task, "llmbar_app", APP_STACK, NULL, TASK_PRIO, NULL) != pdPASS ||
        xTaskCreate(console_task, "llmbar_console", CONSOLE_STACK, NULL, TASK_PRIO, NULL) != pdPASS ||
        xTaskCreate(fetch_task, "llmbar_fetch", FETCH_STACK, NULL, TASK_PRIO, NULL) != pdPASS) {
        ESP_LOGE(TAG, "no memory for the app, console and fetch tasks");
    }
}
