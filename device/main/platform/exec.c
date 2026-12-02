/* The core's actions, carried out (platform.h). Adapted from herdr-pager's
 * firmware/main/platform/executor.c at 988a8e9. */
#include <stdio.h>
#include <string.h>
#include <unistd.h>

#include "esp_attr.h"
#include "esp_log.h"
#include "esp_system.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "lcd349.h"
#include "platform.h"
#include "ssh_link.h"
#include "testhooks.h"
#include "ui.h"

static const char *TAG = "exec";

#define ARRAY_LEN(a) (sizeof(a) / sizeof((a)[0]))
#define VOLUME 70
/* How long a restart waits for the console's last line (pairing's ok) to reach the host. */
#define REBOOT_DRAIN_MS 250
/* The lines sent that are also logged, neither holding a secret: the status line (`status {...}`), for
 * the board's heap check, and the hello (`hello {...}`), one a session, so a link that drops shows as
 * more than one (task 15.12). */
#define STATUS_PREFIX "{\"t\":\"status\","
#define HELLO_PREFIX "{\"t\":\"hello\","

/* The tones a card can name (its tone, which the host's router chose); hz 0 is a rest. Any other
 * name plays the plain one. */
static const lcd349_tone_t TONE_INTERRUPT[] = {{1200, 90}, {0, 60}, {1200, 90}, {0, 60}, {1500, 160}};
static const lcd349_tone_t TONE_PLAIN[] = {{880, 150}};
/* A BOOT press's click (APP_TONE_CLICK, ADR 0020's decision 5): one short step, at the tones' volume. */
static const lcd349_tone_t TONE_CLICK[] = {{2000, 20}};

/* Plays the tone named name, and logs it with the kit's answer (R4.7, ADR 0020, task 17.4j): "tone
 * <name>: ok" at INFO, or the error at WARN, so a tone that didn't sound can be told from one that
 * never came. The name is the host's, a-z, 0-9 and _ only (the codec's rule), or the click. */
static void tone(const char *name)
{
    lcd349_err_t err;
    if (strcmp(name, "interrupt") == 0) {
        err = lcd349_tone_seq(TONE_INTERRUPT, ARRAY_LEN(TONE_INTERRUPT), VOLUME);
    } else if (strcmp(name, APP_TONE_CLICK) == 0) {
        err = lcd349_tone_seq(TONE_CLICK, ARRAY_LEN(TONE_CLICK), VOLUME);
    } else {
        err = lcd349_tone_seq(TONE_PLAIN, ARRAY_LEN(TONE_PLAIN), VOLUME);
    }
    if (err == LCD349_OK) {
        ESP_LOGI(TAG, "tone %s: ok", name);
    } else {
        ESP_LOGW(TAG, "tone %s: %s", name, lcd349_err_str(err));
    }
}

/* Forgets the pairing (APP_ACT_UNPAIR, R9.8, ADR 0020's decision 6), in llm-bar's own namespace only:
 * the host's key first, since it's what makes the device paired, so an erase cut short leaves it unpaired;
 * then the host, port and Wi-Fi networks; then the device's own key, which the next boot makes anew.
 * Nothing in any other namespace is touched, and the flash is never erased (R9.9). */
static void forget(void)
{
    const char *keys[] = {APP_KEY_HOST_KEY, APP_KEY_HOST, APP_KEY_PORT, APP_KEY_WIFI_N};
    int failed = 0;
    for (size_t i = 0; i < ARRAY_LEN(keys); i++) {
        lcd349_err_t err = lcd349_kv_erase(APP_NVS_NS, keys[i]);
        failed += err != LCD349_OK && err != LCD349_ERR_NOT_FOUND;
    }
    for (int i = 0; i < APP_NETS_MAX; i++) {
        char key[APP_STORE_KEY_MAX + 1];
        for (int pass = 0; pass < 2; pass++) {
            snprintf(key, sizeof(key), pass ? "wifi%d_pass" : "wifi%d_ssid", i);
            lcd349_err_t err = lcd349_kv_erase(APP_NVS_NS, key);
            failed += err != LCD349_OK && err != LCD349_ERR_NOT_FOUND;
        }
    }
    lcd349_err_t err = lcd349_kv_erase(APP_NVS_NS, SSH_LINK_KEY_DEV);
    failed += err != LCD349_OK && err != LCD349_ERR_NOT_FOUND;
    if (failed) {
        ESP_LOGW(TAG, "pair again: %d keys not erased", failed);
    } else {
        ESP_LOGI(TAG, "pair again: the pairing is forgotten");
    }
}

/* Writes a line and its \n in one stdio call, so no other task's log line lands inside it. */
static void serial_line(const char *text, size_t len)
{
    char buf[APP_SEND_MAX + 2];
    if (len > APP_SEND_MAX) {
        len = APP_SEND_MAX;
    }
    memcpy(buf, text, len);
    buf[len] = '\n';
    fwrite(buf, 1, len + 1, stdout);
    fflush(stdout);
}

/* Writes a stored value as a string: the link and the next boot read them so. */
static void store(const app_action_t *a)
{
    static EXT_RAM_BSS_ATTR char value[APP_LINE_MAX + 1];
    if (a->len >= sizeof(value) || a->len > LCD349_KV_VALUE_MAX - 1) {
        ESP_LOGE(TAG, "store %s: %u bytes is too long", a->key, (unsigned)a->len);
        return;
    }
    memcpy(value, a->data, a->len);
    value[a->len] = '\0';
    lcd349_err_t err = lcd349_kv_set_str(a->ns, a->key, value);
    if (err != LCD349_OK) {
        ESP_LOGE(TAG, "store %s: %s", a->key, lcd349_err_str(err));
    }
    memset(value, 0, a->len); /* a Wi-Fi password, maybe */
}

bool exec_run(const app_state_t *s, const app_out_t *out)
{
    bool render = false;
    for (size_t i = 0; i < out->n; i++) {
        const app_action_t *a = &out->a[i];
        switch (a->kind) {
        case APP_ACT_RENDER:
            render = true; /* the pump renders once, after the batch (F22) */
            break;
        case APP_ACT_SEND:
            if (ssh_link_send(a->text, a->len) != 0) {
                ESP_LOGW(TAG, "send: the link is down, so the line is dropped");
            } else if (strncmp(a->text, STATUS_PREFIX, sizeof(STATUS_PREFIX) - 1) == 0) {
                ESP_LOGI(TAG, "status %s", a->text); /* no secret in it; task 16.4 reads the heap here */
            } else if (strncmp(a->text, HELLO_PREFIX, sizeof(HELLO_PREFIX) - 1) == 0) {
                ESP_LOGI(TAG, "hello %s", a->text); /* the version and caps: no secret */
            }
            break;
        case APP_ACT_STORE:
            store(a);
            break;
        case APP_ACT_TONE:
            tone(a->text);
            testhooks_tone(a->text, pump_now()); /* a test build: the kit has taken the tone */
            break;
        case APP_ACT_FETCH:
            pump_fetch(a->text, a->format);
            break;
        case APP_ACT_RTC:
            lcd349_rtc_set(a->unix_s);
            break;
        case APP_ACT_BACKLIGHT:
            lcd349_backlight_set(a->level); /* dimmed while off, bright otherwise: the core decides */
            testhooks_backlight(a->level, pump_now()); /* a test build: the level the kit took (phase 2's 10.2) */
            break;
        case APP_ACT_SERIAL:
            serial_line(a->text, a->len);
            break;
        case APP_ACT_UNPAIR:
            forget();
            break;
        case APP_ACT_REBOOT:
            /* A restart resets the board's USB console: a line still on its way to the Mac arrives cut
             * short (herdr-pager's desk checkpoint, 2026-10-24). So the console drains first. */
            ESP_LOGI(TAG, "restarting");
            fflush(stdout);
            fsync(fileno(stdout));
            vTaskDelay(pdMS_TO_TICKS(REBOOT_DRAIN_MS));
            esp_restart();
            break;
        }
    }
    return render;
}
