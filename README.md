# pixmagpie

A desktop companion for Divoom Pixoo displays. Connect your Pixoo once, then work with it from your computer:

- catch the art you like as it plays: go back, pin it, save it, or like it in the Divoom app with one key
- turn any image or GIF into pixel art and send it to the screen
- run actions from a hotkey, the menu bar, a web panel or the terminal (`magpie`)

> **Status:** early planning. Nothing to install yet.

## Unofficial

pixmagpie is not made by or affiliated with Divoom. It uses the Pixoo's local HTTP API and the Divoom cloud API, which are not officially documented and may change with a firmware or app update.

## Development

You need Go 1.26 or newer; the Go version this project pins downloads itself on first use.

```sh
make build   # bin/magpie
make check   # format, vet, staticcheck, govulncheck, cross-build, tests
```

## License

[MIT](LICENSE)
