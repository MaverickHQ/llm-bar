/* What the device has stored, in namespace APP_NVS_NS ("llmbar", R9.9), read at boot (platform.h).
 * Adapted from herdr-pager's firmware/main/platform/settings.c at 988a8e9. */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "esp_attr.h"
#include "esp_log.h"
#include "lcd349.h"
#include "esp_heap_caps.h"
#include "mbedtls/platform_util.h" /* mbedtls_platform_zeroize: a wipe the compiler keeps */
#include "platform.h"
#include "prov.h"
#include "ui.h"

static const char *TAG = "settings";

static EXT_RAM_BSS_ATTR char s_setup[APP_LINE_MAX + 1]; /* the stored setup line */
static char s_pubkey[APP_KEY_MAX + 1];                    /* the device's public key */

/* Reads the string at key into out; false, and out "", when it isn't stored. */
static bool get_str(const char *key, char *out, size_t size)
{
    size_t len = size;
    if (lcd349_kv_get_str(APP_NVS_NS, key, out, &len) != LCD349_OK) {
        out[0] = '\0';
        return false;
    }
    return true;
}

/* The status line's numbers (app_status_fn): the free internal heap (N4: at least 30 KB on the board),
 * the network's RSSI, and offline when there's no network. The emulator has no heap of the board's:
 * ESP-IDF's heap_caps on the linux target reports none (R1.3: no target check here). */
static void status(uint32_t *heap, int8_t *rssi, bool *offline)
{
    *heap = (uint32_t)heap_caps_get_free_size(MALLOC_CAP_INTERNAL);
    lcd349_wifi_status_t st;
    bool up = lcd349_wifi_status(&st) == LCD349_OK && st.state == LCD349_WIFI_CONNECTED;
    *rssi = up && st.rssi <= 0 ? st.rssi : -127;
    *offline = !up;
}

void settings_load_boot(app_boot_t *b)
{
    char buf[APP_KEY_MAX + 1];
    memset(b, 0, sizeof(*b));
    b->fw = LLMBAR_FW_VERSION;
    b->measure = ui_measure;
    b->status = status;
    /* Pairing stores the pinned host key last, so a pairing cut short leaves the device unpaired. */
    b->unpaired = !get_str(APP_KEY_HOST_KEY, buf, sizeof(buf)) || !get_str(APP_KEY_HOST, buf, sizeof(buf));
    if (get_str(APP_KEY_SETUP, s_setup, sizeof(s_setup))) {
        b->setup = s_setup;
        b->setup_len = strlen(s_setup);
    }
    if (prov_identity(s_pubkey, sizeof(s_pubkey)) != 0) {
        ESP_LOGW(TAG, "no device key");
    }
    b->pubkey = s_pubkey;
    int64_t rtc_s;
    if (lcd349_rtc_get(&rtc_s) == LCD349_OK) {
        b->rtc_s = rtc_s;
    }
}

void settings_start_wifi(void)
{
    char n_text[4];
    get_str(APP_KEY_WIFI_N, n_text, sizeof(n_text));
    long n = strtol(n_text, NULL, 10);
    if (n < 1 || n > LCD349_WIFI_MAX_NETWORKS) {
        ESP_LOGW(TAG, "wifi: no network stored, so not started");
        return;
    }
    lcd349_wifi_net_t nets[LCD349_WIFI_MAX_NETWORKS];
    memset(nets, 0, sizeof(nets));
    for (long i = 0; i < n; i++) {
        char key[APP_STORE_KEY_MAX + 1];
        snprintf(key, sizeof(key), "wifi%ld_ssid", i);
        get_str(key, nets[i].ssid, sizeof(nets[i].ssid));
        snprintf(key, sizeof(key), "wifi%ld_pass", i);
        get_str(key, nets[i].password, sizeof(nets[i].password));
    }
    lcd349_err_t err = lcd349_wifi_set_networks(nets, (size_t)n);
    if (err == LCD349_OK) {
        err = lcd349_wifi_start();
    }
    ESP_LOGI(TAG, "wifi: %ld networks, %s", n, lcd349_err_str(err));
    mbedtls_platform_zeroize(nets, sizeof(nets)); /* the passwords */
}
