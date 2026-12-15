# Contributing to ImageBudget

Keep changes small and document what the receiver observes. Start with an issue or a pull request that includes a synthetic input and an expected result. Keep credentials, real conversations, service logs and private images out of public reports.

## Development

Use Go 1.27.4 or newer, make and Python 3.9 or newer. Go is the only language needed to build the gateway. Optional WebSocket integration tests and benchmarks use uv to resolve test dependencies.

```sh
make check
go test -bench Hot -run '^$' .
```

The first command verifies modules, runs vet and the race detector, builds the CLI and tests installation and restoration with a temporary configuration and a separate local server. It does not install the gateway in your real user configuration.

## Integration

When Codex is installed, use either the CLI or an absolute path to a bundled app-server binary.

```sh
python3 tests/runtime.py bin/imagebudget "$(command -v codex)"
uv run tests/runtime_ws.py bin/imagebudget "$(command -v codex)"
```

Both tests start an isolated app-server with a synthetic provider. To exercise a real temporary launchd or systemd user unit, run `python3 tests/lifecycle.py bin/imagebudget` on a development host with a user service manager. Do not omit the `--external` option on a shared production machine.

## Review checklist

- Verify stable replay for identical input under a fixed policy, pixel dimensions, untouched non-image fields and cache eviction.
- Test cancellation, streaming and restoration after a configuration conflict. Avoid automatic replay across a broken connection.
- For performance changes, include the workload, direct baseline, units and [reproduction steps](bench/README.md). Separate local cache hits from model-reported cached tokens.
- Update both guides when commands change. Use Conventional Commits and add tests with each behavior change.

## Release checks

Run `make dist` to cross-compile for macOS and Linux on arm64 and amd64. Run `make package` to also produce portable archives and their checksum file. Use a clean checkout, verify the target version in the CLI and Makefile, review third-party licenses and test the binaries on native hosts. Cross-compilation alone cannot verify native behavior.
