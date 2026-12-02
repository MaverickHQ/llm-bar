/*
 * llm-bar's firmware entry point (design D7, ADR 0004): it starts the kit and the default event loop
 * (esp_http_client posts there: lane ui's note), then the pump, which boots the app core with what
 * the device has stored and carries out its actions (platform.h).
 *
 * LVGL for the UI and the lcd349 API for everything physical, so it builds unchanged for the board
 * and the emulator (R1.1, R1.3).
 *
 * Adapted from herdr-pager's firmware/main/platform/main.c at 988a8e9 (device/main/ORIGIN.md).
 */
#include "esp_event.h"
#include "esp_log.h"
#include "lcd349.h"
#include "platform.h"
#include "ssh_link.h"

static const char *TAG = "llm-bar";

void app_main(void)
{
    lcd349_err_t err = lcd349_init(NULL);
    ESP_LOGI(TAG, "llm-bar %s, lcd349_init: %s, status 0x%03x, %s", LLMBAR_FW_VERSION, lcd349_err_str(err),
             (unsigned)lcd349_board_status(), ssh_link_library_version());
    esp_err_t loop = esp_event_loop_create_default();
    if (loop != ESP_OK && loop != ESP_ERR_INVALID_STATE) {
        ESP_LOGE(TAG, "the default event loop: %s", esp_err_to_name(loop));
    }
    pump_start();
}
