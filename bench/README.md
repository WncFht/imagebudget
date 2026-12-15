# ImageBudget benchmarks

[Published samples](m4.json) · [Harness](run.py) · [Plot source](plot.py) · [HTTP gateway](../internal/gateway/http.go)

## Reproduce

Run from the repository root with Go 1.27.4 or newer, make and uv. The scripts declare their own Python dependencies. The benchmark starts disposable gateways and test receivers on random IPv4 loopback ports. It never touches a Codex configuration, starts a user service, or calls a model. Only dependency installation and fetching missing Git objects may require network access.

```sh
make bench         # HTTP only, writes bin/run.json
make bench-ws      # HTTP and experimental WebSocket, writes bin/run.json
make bench-chart   # render the published data in bench/m4.json
uv run bench/plot.py bin/run.json bin/charts
```

The combined run requires the [experimental revision](https://github.com/WncFht/imagebudget/commit/45b9e1f5026a0b27535fabc65962d5a46bc76abf) in your Git object store. For a shallow or single-branch clone, fetch it first with `git fetch origin experimental/responses-websocket`. The target exports that revision under `bin/` and builds it separately. The working branch and installed proxy stay untouched. An HTTP-only result renders the latency chart alone.

## What was measured

The reference run used an Apple M4, macOS arm64, Go 1.27.5 and ImageBudget 0.2.0-rc.1 with the default 32 MiB local cache. The HTTP implementation was [d5b8037](https://github.com/WncFht/imagebudget/commit/d5b8037), and the experimental adapter revision is recorded in the JSON. This is a controlled synthetic workload. It measures bytes received at the next hop and elapsed time on one machine. Internet bandwidth, headers, WebSocket framing, model inference, token billing and remote prompt cache hit rates are outside these measurements.

### Nine requests with eight images

The generator draws eight distinct 1280 × 720 RGB skyline previews with seeded luminance noise, one per tool result (seeds 0–7). All eight inline PNGs use `detail: high`. The ninth request is a text follow-up. They represent an image-heavy workload suitable for JPEG encoding. Already compressed or protected inputs can have zero savings.

The receiver measures UTF-8 JSON bytes including Base64. There is no HTTP content encoding or WebSocket message compression. Direct and optimized runs send the same input for each protocol. HTTP sends the growing full history each time. WebSocket sends a new tool result with a simulated previous response ID, then a final 140-byte text-only delta on both paths. This is a transport fixture, not a live inference trace. Compare each row horizontally to isolate the effect of ImageBudget.

| Input pattern | Direct bytes | With ImageBudget | Reduction |
| --- | ---: | ---: | ---: |
| HTTP full history | 58,726,963 | 16,693,511 | 71.6% |
| WebSocket incremental input (experimental) | 10,704,868 | 3,033,920 | 71.7% |

Savings equal one minus the ratio of **summed** request sizes. MB means 1,000,000 bytes. At an illustrative 8 MiB threshold (8,388,608 bytes), three direct HTTP requests exceeded the threshold and zero optimized requests did. This comparison uses observed sizes. The server did not impose an 8 MiB limit or return a 413. ImageBudget's reporting target is not a hard ceiling.

### What the receiver verified

- All eight images retained their original pixel dimensions. The harness decodes the received images and calculates RGB PSNR from the mean squared error across all pixels and channels. The range was **37.77–37.94 dB**. Pixel similarity does not measure OCR accuracy or model quality.
- The 44 image appearances included 8 first views and 36 repeats. All 36 repeats matched the previously emitted image bytes. The local service reported 36 cache hits. The HTTP test also checks every non-image field, and the WebSocket test checks the complete JSON messages against those same optimized images.
- The default gateway passed five separate controls through byte-for-byte: a protected original-detail PNG, a JPEG, a translucent PNG, a full-color noise image and a user attachment. The controls are outside the totals above.
- For a distinct real-world sample with `detail: original`, the default mode preserved the entire 58.46 MB request. Opting in to `--include-original` reduced that sample to 12.50 MB. See the [separate local replay report](../docs/tests.zh-CN.md). The underlying private images are not distributed.

### HTTP round-trip latency

The client sends a prebuilt body over a persistent loopback connection. Timing starts immediately before the POST and ends after reading the server's tiny byte-count reply. The direct path has one HTTP hop, the gateway path has two. No model is involved. Values are milliseconds. P50 and P95 are linearly interpolated percentiles of one run.

| Request | Samples | P50 | P95 |
| --- | ---: | ---: | ---: |
| Text, direct | 500 | 0.076 | 0.104 |
| Text, through gateway | 500 | 0.114 | 0.156 |
| One image, direct | 30 | 0.418 | 0.534 |
| One image, first view through gateway | 30 | 45.87 | 46.91 |
| Same image, cached replay through gateway | 30 | 5.72 | 5.98 |

For text, the runner alternates order and discards the first 20 pairs. For images, each of 30 distinct synthetic previews (seeds 100–129) runs directly, then through the proxy twice. First view means a new image in a running process. The script checks that all 30 replays hit the local cache and both gateway passes reduced the input. Timing excludes fixture generation. The local CPU trade-off is visible in the direct image row. Network savings depend on actual uplink speed and provider limits.

![Median HTTP round trip on first view and local replay of 30 synthetic previews](../docs/bench/replay.svg)
