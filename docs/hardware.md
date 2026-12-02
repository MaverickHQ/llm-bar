# The hardware

travel-bar runs on one board, with no soldering: Waveshare's [ESP32-S3-Touch-LCD-3.49B](https://www.waveshare.com/esp32-s3-touch-lcd-3.49.htm) ([its documentation](https://docs.waveshare.com/ESP32-S3-Touch-LCD-3.49)). Everything the firmware does with it goes through [lcd349-kit](https://github.com/MaverickHQ/lcd349-kit), the board's SDK, emulator and test harness, whose own docs have every pin and part.

## The board

| | |
|---|---|
| **Screen** | A 3.49" IPS bar, drawn as 640 × 172 in landscape, about 86 × 23 mm at 7.5 px a millimetre. It redraws whole frames only. travel-bar's dot themes draw on it a frame in about 35 ms |
| **Touch** | Capacitive, one point: taps and swipes, no pinch. Touch never wakes the screen: only a button press does |
| **Buttons** | Two, on the top edge: BOOT, at the USB-C end, and PWR beside it. Held through a reset, BOOT starts the chip's download mode, which is how a stuck board is flashed |
| **Chip** | An ESP32-S3, with 8 MB of PSRAM and 16 MB of flash |
| **Sound** | An ES8311 codec and a small speaker, for tones |
| **Clock** | A PCF85063 real-time clock |
| **Wi-Fi** | 2.4 GHz only: the ESP32-S3 has no 5 GHz radio |
| **The B listing** | The same board in Case B, 98.5 × 34.8 × 22.8 mm, with a 3.7 V Li-Po battery |

## Power

travel-bar is made to stay plugged in: by your door, any USB-C power supply will do, and it needs the Mac's USB only to be flashed, updated and paired. It doesn't show the battery's level or save power on it, so keep it on USB power.

The bar sleeps its screen, not itself. A press wakes the screen, and that press does nothing else. Outside a **session**, the screen dims, and nothing polls or plays.

## Wi-Fi

The bar joins up to four networks, saved at pairing, in order of preference. It must share a network with the Mac: it dials `serve` directly on port 2278, with no relay or cloud. So:
- the network must have a 2.4 GHz band. A dual-band network with one name works while its 2.4 GHz band is on;
- a network that keeps its devices apart, as many guest networks do, won't work;
- for an iPhone's hotspot, turn on **Maximize Compatibility** in Settings → Personal Hotspot;
- a network's name must match exactly, apostrophes included: an iPhone's hotspot is usually named with a curly apostrophe. The setup page's **Check the names** compares them with the networks the Mac has saved.

On a network with several access points on one channel, an access point sometimes drops the bar, or refuses it after a reset. The bar joins again at its next try, about a minute later. If the Mac is away for a minute, the bar fetches TfL's Countdown feed for your home stop itself, and shows those rows marked offline.

## The flash

travel-bar has the board to itself, with its own partition table (`device/partitions.csv`):

| Partition | Offset | Size | Holds |
|---|---|---|---|
| `nvs` | 0x9000 | 24 KB | The bar's pairing, its Wi-Fi networks and its settings, in llm-bar's own namespace, `llmbar` |
| `phy_init` | 0xF000 | 4 KB | The radio's calibration |
| `factory` | 0x10000 | 1,984 KB | The firmware, about 1.5 MB, so about a quarter of it is free |

**A first install may erase the whole flash,** for a clean bar: the setup page asks first. **An update never erases,** so the bar keeps its pairing and networks through every update, from the page's Manage or from `idf.py … flash`.

**The flash isn't encrypted.** Whoever holds the bar, or a computer it's plugged into, can read its Wi-Fi passwords and its key. Plug it only into computers you trust, and if it's lost, revoke it (`llm-bar devices revoke <name>`) and change those passwords. [`threat-model.md`](threat-model.md) has the rest.

## USB

The USB-C port is how the bar is flashed and paired, from the setup page in Chrome or Edge (WebSerial) or with `llm-bar provision`. On a Mac it shows as `/dev/cu.usbmodem…`: `ls /dev/cu.usbmodem*` finds it. Use a cable that carries data: some only charge.

If flashing doesn't start, put the board in download mode: hold BOOT while you plug the cable in, then let go, and flash again.

## Beside herdr-pager

The same board runs [herdr-pager](https://github.com/MaverickHQ/herdr-pager), a desk pager for coding agents. A board runs one or the other. On the Mac, the two hosts can run side by side: llm-bar's `serve` listens on port 2278, and herdr-pager's bridge on 2277.
