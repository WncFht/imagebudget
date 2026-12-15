# Changelog

## 0.2.0-rc.2

- Included the experimental WebSocket bridge in the main executable, with explicit opt-in for foreground use.
- Added cancellation, partial-disconnect and HTTP replay tests.
- Unified the benchmark targets so they work from one checkout.
- Added installation guides in English and Chinese and adopted the MIT license.

## 0.2.0-rc.1

- Added user-service management for launchd and systemd, plus externally supervised operation.
- Added a volatile LRU cache and local counters.
- Replaced request-size-dependent image changes with a deterministic per-image policy. The budget now reports oversized requests.
- Added replay, image quality, streaming, configuration restoration and service lifecycle checks.
