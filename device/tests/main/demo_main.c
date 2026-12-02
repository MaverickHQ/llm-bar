/* The UI demo build's entry point (device/tests/CMakeLists.txt): start the kit and the default
 * event loop (esp_http_client posts its events there, spikes/fetch/RESULTS.md), then the demo. */
#include "esp_event.h"
#include "esp_log.h"
#include "lcd349.h"
#include "ui.h"

void app_main(void)
{
    lcd349_err_t err = lcd349_init(NULL);
    ESP_LOGI("ui-demo", "lcd349_init: %s", lcd349_err_str(err));
    esp_event_loop_create_default();
    ui_demo_run();
}
