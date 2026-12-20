# Contributing

Thanks for helping. Issues and pull requests are welcome; for anything bigger than a small fix, please open an issue first so we can agree on the shape.

## Branches

- `dev` is where work lands. Open pull requests against `dev`.
- `main` is the released state; it only takes merges from `dev`.
- Name your branch `<type>/<issue>-<short-name>`, for example `feat/42-old-api`.

## Commits and pull requests

- Use [Conventional Commits](https://www.conventionalcommits.org/) for commit and pull request titles: `feat(cli): ...`, `fix(device): ...`, `docs: ...`. CI checks the pull request title.
- Explain why in the body, then what changed.
- Keep a pull request to one topic.

## Before you push

```sh
make check
```

This runs formatting, `go vet`, staticcheck, govulncheck, a build for every supported platform and the tests with the race detector. CI runs the same on Linux, macOS and Windows.

## How the code is laid out

- `cmd/magpie`: the program's entry point; it only connects the process to `internal/cli`.
- `internal/cli`: commands, flags and terminal output.
- `internal/core/...`: the logic, with no network or file access (for example the image converter and the device interface).
- `internal/adapters/...`: the outside world: the Pixoo's HTTP API, the settings file, picture files.

Dependencies point inward: the CLI uses adapters and core, adapters use core, core uses neither. `internal/archtest` fails the build if an import breaks this.

## Tests

- Tests never talk to a real Pixoo or to the Divoom cloud. Use the fake device in `internal/core/device/devicetest` or an `httptest` server.
- Use pictures you draw in the test or generate in code. Do not add artwork made by other people, including art from the Divoom gallery.
- If you checked something on a real device, say which model and firmware in the pull request.

## Personal data

Never commit device addresses, account names, tokens or captured network traffic. When you describe how a Divoom API behaves, write down command and field names, not the values from your own device or account.
