# Experimental Responses WebSocket bridge

This branch adds an opt-in foreground transport. The managed installer, released HTTP behavior and the user's existing provider stay unchanged. Never point a shared default configuration at a test listener.

## Contract

- One downstream connection maps to one upstream connection. Establish the upstream handshake first, preserve routing headers, negotiate each transport separately and report upstream HTTP errors before switching protocols.
- Inspect whole client text messages after reassembly. Only response.create and response.append are candidates. The image engine and its memory budget are shared with HTTP.
- Preserve previous_response_id, stream_id, generate, prompt cache settings and all tool IDs. Leave server events, control JSON and binary messages alone. Control-frame ping/pong is local to each hop. A close on one side ends the pair. Never synthesize a previous response ID or replay a request after disconnection.
- The model service owns past context. If the server no longer has the referenced response, the client owns recovery. Reconnecting inside the proxy and silently resubmitting a turn risks duplication.
- A WebSocket continuation can already be very small. Do not expand it into the original history. If the client later falls back to HTTP with full history, the same engine uses the same policy for eligible images.

See [Responses WebSocket mode](https://developers.openai.com/api/docs/guides/websocket-mode), [prompt caching](https://developers.openai.com/api/docs/guides/prompt-caching) and [the Codex client](https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/core/src/client.rs).

## Isolated trial

Build the experimental binary separately. Use an upstream that actually supports WebSocket upgrades and Responses continuation. Use the original upstream URL, not the installed ImageBudget port.

```sh
go build -o bin/imagebudget-ws ./cmd/imagebudget
./bin/imagebudget-ws serve --websocket --port 17892 --upstream https://example.org/v1
```

Use a dedicated Codex profile file under CODEX_HOME. Change example to the existing custom provider ID. Do not modify the main provider during this trial.

```toml
[model_providers.example]
base_url = "http://127.0.0.1:17892/v1"
supports_websockets = true
```

If the file is named ib-ws.config.toml, start a new conversation with `codex --profile ib-ws`. The experiment does not force an HTTP-only provider to support WebSocket sessions.

## Validation

```sh
make test
python3 tests/runtime.py bin/imagebudget-ws "$(command -v codex)"
uv run tests/runtime_ws.py bin/imagebudget-ws "$(command -v codex)"
```

The Go tests cover fragmented requests, a warmup, a metadata-preserving tool delta, append, cancel forwarding, unknown text, binary pass-through, normal close, a fresh connection, 429 handshake propagation and opt-in gating. The Python test uses a local synthetic service and an isolated app-server. Substitute the path of the bundled binary to exercise a different client runtime. The WebSocket integration test downloads a pinned test-only Python dependency through uv.

In a macOS sample, all three runtimes sent the tool image once. A subsequent text-only continuation was about 18 KB and referenced the previous response. Warmup behavior varied between runs. This is an observation, not a provider guarantee. The comparison is about request bytes, not model token billing.

## Before enabling in a managed service

Validate each production upstream's real continuation behavior, routing headers, advertised size, idle timeouts, interruption, reconnection and HTTP fallback. Test multiplexing under load and graceful shutdown of upgraded sockets. Verify the model's reported cached tokens and time to first token. The current experiment buffers a whole message up to 96 MiB per connection, does not pool sockets or enable per-message compression, and does not implement automatic replay or conversion to SSE. Do not use it for large concurrent workloads.

### Recovery checks

Run `go test -race -count=3 -timeout 75s -run Socket ./internal/gateway` to repeat the socket tests. In addition to normal close and handshake failure, the recovery suite interrupts an active stream, checks that the bridge did not submit a second request, and explicitly replays the input over HTTP. It compares the decoded request bytes after stripping the WebSocket event envelope. A second test interleaves two synthetic streams and cancels one while the other finishes.

An HTTP fallback here is initiated by the test client. This test does not promise automatic recovery inside Codex or guarantee that every provider implements cancellation. A successful local WebSocket upgrade is also insufficient to infer the protocol used by a gateway's next hop. Confirm that separately with its transport metrics.
