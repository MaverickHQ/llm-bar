/* The offline fetcher (fetch.h's fetch_run), branch A of R12.2 (spikes/fetch/RESULTS.md):
 * esp_http_client with the certificate bundle, the same on the board and in the emulator.
 *
 * The host tests (device/test_host) build every .c in this directory, and don't require
 * esp_http_client, which the parsers they test don't need: there its header isn't on the include
 * path, and this file compiles to nothing.
 */
#if __has_include("esp_http_client.h")
#include <stdbool.h>
#include <stdlib.h>
#include <string.h>

#include "esp_crt_bundle.h"
#include "esp_http_client.h"
#include "esp_log.h"
#include "fetch.h"

static const char *TAG = "fetch";

/* GETs url into body (cap bytes, NUL-terminated); returns the bytes, or -1 if the fetch failed,
 * wasn't a 200, or the body didn't arrive whole or didn't fit. */
static int get(const char *url, char *body, int cap)
{
    esp_http_client_config_t cfg = {
        .url = url,
        .method = HTTP_METHOD_GET,
        .timeout_ms = FETCH_TIMEOUT_MS,
        .crt_bundle_attach = esp_crt_bundle_attach,
    };
    esp_http_client_handle_t c = esp_http_client_init(&cfg);
    if (c == NULL) {
        return -1;
    }
    int n = -1;
    esp_err_t err = esp_http_client_open(c, 0);
    if (err == ESP_OK) {
        esp_http_client_fetch_headers(c);
        int status = esp_http_client_get_status_code(c);
        int len = 0, got;
        /* Read to the end: fixturesrv, for one, sends chunks with no Content-Length (RESULTS.md). */
        while (len < cap - 1 && (got = esp_http_client_read(c, body + len, cap - 1 - len)) > 0) {
            len += got;
        }
        body[len] = '\0';
        bool whole = esp_http_client_is_complete_data_received(c);
        ESP_LOGI(TAG, "status=%d bytes=%d whole=%d", status, len, whole);
        if (status == 200 && whole) {
            n = len;
        }
        esp_http_client_close(c);
    } else {
        ESP_LOGW(TAG, "failed: %s", esp_err_to_name(err));
    }
    esp_http_client_cleanup(c);
    return n;
}

void fetch_run(const char *url, const char *format, fetch_result_t *res)
{
    memset(&res->ev, 0, sizeof res->ev);
    res->ev.kind = APP_EV_FETCH;
    char *body = malloc(FETCH_BODY_MAX + 1);
    if (body == NULL) {
        return;
    }
    int len = get(url, body, FETCH_BODY_MAX + 1);
    fetch_row_t rows[APP_OFFLINE_MAX];
    int n = len < 0 ? -1 : fetch_parse(format, body, (size_t)len, rows, APP_OFFLINE_MAX);
    free(body);
    ESP_LOGI(TAG, "rows=%d", n);
    if (n < 0) {
        return;
    }
    fetch_fill(rows, n, res);
}
#endif
