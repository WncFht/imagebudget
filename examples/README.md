# Optional CLI profiles

Copy one template to a new file under `$CODEX_HOME` (usually `~/.codex`). Replace `example` with your existing custom provider ID, preserving its capitalization. These overlays do not contain credentials. Use the original API base as the upstream URL.

| Profile | Local listener | CLI |
| --- | --- | --- |
| [HTTP](imagebudget.config.toml) | 127.0.0.1:17891 | `codex --profile imagebudget` |
| [Experimental WebSocket](ib-ws.config.toml) | 127.0.0.1:17892 | `codex --profile ib-ws` |

Start the corresponding foreground service before using the profile. See the [main guide](../README.md) and [WebSocket trial](../docs/websocket.md). If you already use the managed installer, launching the CLI without a profile still uses the installed route.
