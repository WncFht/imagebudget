# Development

Use Go 1.27.4 or newer. The Python integration tests use the standard library and Python 3.9 or newer.

```sh
make test
make build
go test -bench Hot -run '^$' .
python3 tests/lifecycle.py bin/imagebudget --external
python3 tests/runtime.py bin/imagebudget "$(command -v codex)"
```

The runtime test starts the specified binary in app-server mode with a temporary home and a local synthetic provider. The lifecycle test uses an isolated configuration. Omitting `--external` exercises a real temporary launchd or systemd user unit. Run that variant only on a development host with a user service manager.

Keep the transform deterministic for identical inputs under one policy. Verify unchanged non-image fields, pixel dimensions, cancellation, stream behavior and cache eviction. Do not include real conversations, user configuration, private screenshots or service logs in fixtures or issue reports.

For a candidate build, run `make dist VERSION=<version>`. The output directory contains Darwin and Linux executables for arm64 and amd64 plus SHA-256 checksums. Validate on native hosts. Cross-compilation does not constitute native testing. Review third-party license changes before distribution.
