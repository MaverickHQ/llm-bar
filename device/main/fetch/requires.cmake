# The offline fetcher's ESP-IDF components (device/main/CMakeLists.txt includes this): esp_http_client,
# over esp-tls, with mbedTLS's certificate bundle (mbedtls is already in the firmware's list).
list(APPEND llmbar_requires esp_http_client)
