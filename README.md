# ImageBudget

**Experimental branch.** [WebSocket bridge and isolated tests](docs/websocket.md). The managed service still uses HTTP.

A local gateway for image-heavy Codex conversations on macOS and Linux. It reduces large PNG tool results without deleting messages, changing pixel dimensions or rewriting transcripts.

[中文安装指南](docs/guide.zh-CN.md) · [Benchmarks](#benchmarks) · [Tests and measurements](docs/tests.zh-CN.md) · [Contributing](CONTRIBUTING.md)

**Release candidate.** The installer targets an existing custom HTTP Responses provider. Check which host actually runs Codex before installing. A local CLI, VS Code extension and desktop app can share one provider. Remote SSH may use a different host and configuration.

## Benchmarks

**71.6% fewer HTTP request bytes, with all 8 images kept at full resolution.** A local test server received 16.69 MB instead of 58.73 MB over nine requests. Using 8 MiB as an example limit, 3 of 9 requests exceeded it before optimization and none did afterward.

![Nine synthetic requests. HTTP full history fell from 58.73 to 16.69 MB. Experimental WebSocket incremental input fell from 10.70 to 3.03 MB.](docs/bench/payload.svg)

Compare the two bars **within each transport**. [Experimental WebSocket](https://github.com/WncFht/imagebudget/blob/experimental/responses-websocket/docs/websocket.md) sends only new input after the first request. The main release uses HTTP. These figures measure JSON at the next hop. Actual transfer savings depend on your images and transport.

- **Stable replay.** All 36 replays of the eight images matched their first optimized output byte-for-byte. The synthetic tool PNGs measured 37.77–37.94 dB RGB PSNR after conversion.
- **Low text overhead.** Median loopback time rose from 0.076 to 0.114 ms across 500 requests per path.
- **Explicit protection.** User attachments and original-detail tool images passed through unchanged under the default policy.

<details>
<summary>Local image cache performance on Apple M4</summary>

For 30 distinct synthetic images, the median local HTTP round trip fell from **45.87 ms on first view to 5.72 ms on replay**. Direct transmission without image processing took 0.42 ms on loopback. The cache saves encoding work. This test excludes remote inference.

![Thirty paired image requests. Median first view was 45.87 ms and median cached replay was 5.72 ms.](docs/bench/replay.svg)

</details>

[Method and P95 results](bench/README.md) · [Raw samples](bench/m4.json) · Reproduce locally with `make bench` or `make bench-ws`.

## Try it

Build with Go 1.27.4 or later. The executable needs no language runtime.

```sh
make build
./bin/imagebudget install --dry-run
```

For a single-user Mac or a Linux user session with systemd, review the dry run and choose **one** install mode.

| Command | Behavior |
| --- | --- |
| `./bin/imagebudget install --observe` | Measure eligible images while forwarding the original bodies |
| `./bin/imagebudget install` | Optimize eligible large tool PNGs, protecting original-detail images |
| `./bin/imagebudget install --include-original` | Also allow lossy encoding of original-detail tool PNGs, including their first use |

Restart the relevant client after changing its provider. Run `./bin/imagebudget doctor` and check `./bin/imagebudget status` before and after a new task. The request counter should increase. Local health alone cannot prove the upstream route or the model's cache hit rate.

The installer starts a per-user service, confirms its identity and updates only the selected provider's base URL. It retains the original field under `~/.local/share/imagebudget`. It does not install an executable on your PATH. Keep the CLI for maintenance.

## Run without changing global settings

```sh
./bin/imagebudget serve --upstream https://example.org/v1
```

Replace the example with the existing API base. Keep credentials in the client. The process handles request headers and image data in memory, so use a trusted host and keep its port private. It listens on IPv4 loopback at port 17891 by default. For a CLI-only trial, adapt [the profile](examples/imagebudget.config.toml) and run `codex --profile imagebudget`.

On shared storage, leave the shared default unchanged unless **every** consuming host has its own reliable service at that address. Use a host-local configuration or a profile. For containers without systemd, supervise the foreground command externally. Only use `install --external` with an independent configuration and a running instance with matching settings.

## What changes on the wire

- Only inline PNG images in supported tool outputs are eligible. User attachments, remote URLs, existing JPEGs and transparent images pass through unchanged.
- Each image is evaluated independently, with a minimum 25% saving and global and local RGB error checks. JPEG is lossy. For pixel-sensitive tasks use the direct provider or observe mode.
- Deterministic output keeps an older image stable as later turns are added. The local cache defaults to 32 MiB of replacement bytes and 128 decisions. It is volatile. Decoder and request buffers consume additional memory.
- The default 12 MiB target is a reporting threshold. We never drop an image to force a request under budget. The local processing ceiling is 96 MiB for both encoded and decoded HTTP bodies.
- The HTTP adapter accepts Responses, compact and model-list paths, gzip, Zstd and SSE. Unknown endpoints and signed-body workflows are outside the supported scope.

## Stop, update or remove

```sh
./bin/imagebudget disable
./bin/imagebudget enable
./bin/imagebudget uninstall
```

These are separate actions. Disable or uninstall restores the saved URL before stopping the managed service. Conflicting edits are preserved. A stopped proxy cannot transparently restore connectivity to a client still pointing at it. Restart clients after changing the route.

For an update, keep the previous executable. Disable the current service, run `update` with the newly verified executable, then run `enable` and `doctor`. Roll back using the same steps with the old executable. No automatic downloads.

Third-party license texts are in [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt). No project-wide open-source license has been selected yet.
