# pixmagpie

A desktop companion for Divoom Pixoo displays. Connect your Pixoo once, then work with it from your computer:

- turn any picture or GIF into pixel art and send it to the screen
- check and change the brightness and the channel
- run actions from a hotkey or from an icon in the menu bar (macOS)
- coming next: catch the art you like as it plays (go back, pin it, save it, or like it in the Divoom app with one key), and a web panel

The command is `magpie`.

> **Status:** early. The commands below work on a Pixoo-64 with recent firmware. v0.2.0 is released, but without ready-made downloads, so you install it with `go install` or build it yourself.

## Unofficial

pixmagpie is not made by or affiliated with Divoom. It uses the Pixoo's local HTTP API and the Divoom cloud API, which are not officially documented and may change with a firmware or app update.

## What works with what

| Device | Status |
|---|---|
| Pixoo-64 on recent firmware (local API on port 9000) | tested |
| Pixoo-64 on old firmware (`/post` on port 80) | not yet |
| Other Divoom displays | not yet |

macOS, Linux and Windows are built and tested in CI. Day-to-day use has been on macOS.

## Install

You need [Go](https://go.dev/dl/) 1.26 or newer.

```sh
go install github.com/sudeatesoglu/pixmagpie/cmd/magpie@latest
```

This puts `magpie` in `$(go env GOPATH)/bin`; add that folder to your `PATH` if it is not there yet. Ready-made downloads will come with a later release.

## Use

Your computer and the Pixoo must be on the same Wi-Fi.

```sh
magpie device find          # look for the Pixoo on your network and remember it
magpie status               # does it answer, which channel, how bright
magpie brightness 60        # 0 to 100; with no number, shows the current value
magpie channel clock        # clock, cloud, visualizer or custom
magpie show cat.png         # turn a picture or GIF into 64x64 pixel art and show it
```

### Finding the Pixoo

`magpie device find` asks every address on your local network whether it is a Pixoo. This takes about ten seconds. If it finds one, it saves its address; if it finds several, it lists them. Routers sometimes give the Pixoo a new address. When the saved address stops answering, magpie tries a few more times, then looks for the Pixoo on the network once; if the same Pixoo answers elsewhere, it saves the new address and carries on. It recognises your Pixoo by the identity the device reports, so another Pixoo in the house is never taken for it (run `magpie device find` once if your address was saved by v0.1).

You can also give the address yourself: the Divoom app shows it in the device settings.

```sh
magpie device set 192.168.1.50
```

For one command or one terminal session, `--device <address>` or the `MAGPIE_DEVICE` environment variable take precedence over the saved address.

### Showing pictures

```sh
magpie show photo.jpg                              # keeps the middle square
magpie show logo.png --fit --background '#203040'  # whole picture, bars in this colour
magpie show party.gif --colors 32                  # at most 32 colours
magpie show sketch.png --colors 8 --dither         # few colours, spread as dots
magpie show photo.jpg --preview check.png          # write the result instead of sending it
```

- PNG, JPEG and GIF files up to 32 MB. Phone photos are turned upright.
- Transparent parts become black, which means the LEDs stay off.
- An animation arrives one frame at a time, about 1.5 seconds each. The Pixoo shows a loading screen until the last one, then plays it in a loop. At most 60 frames are sent. Ctrl-C stops between frames.
- `--preview` needs no device. A name ending in `.gif` gets the whole animation.

### The background service

```sh
magpie serve            # runs until Ctrl-C
magpie actions          # what it can run
magpie run brightness level=40      # any action by name, for launchers and hotkey tools
```

On macOS, `magpie service install` starts it now, at every login and again if it stops (a launchd agent in `~/Library/LaunchAgents`, with its log in `~/Library/Logs/pixmagpie/serve.log`). `magpie service status` shows whether it runs and answers; `magpie service uninstall` removes it. Install a lasting copy of magpie first (for example with `go install`), since the agent runs that file.

### Hotkeys (macOS)

While `magpie serve` runs, a key combination can run any action, from any app:

```sh
magpie hotkey set brightness ctrl+alt+b level=40
magpie hotkey set show ctrl+alt+c file=~/Pictures/cat.png
magpie hotkey set channel ctrl+alt+k channel=clock
magpie hotkey list
magpie hotkey remove ctrl+alt+b
```

Modifiers are `ctrl`, `alt` (Option), `shift` and `cmd`. Two are enough (`ctrl+alt+b`); a key needs at least one, except F13 to F20. Keys name positions on a US keyboard. Changes apply within a few seconds. Hotkeys need no extra macOS permission. Other systems save them for later: use `magpie run <action>` from your own hotkey tool there.

**Keys macOS already holds.** magpie cannot get a combination that macOS or another app has taken. From Apple's [list of Mac keyboard shortcuts](https://support.apple.com/en-us/102650):

- `cmd+tab`: switch apps
- `ctrl+cmd+q`: lock the screen
- `cmd+shift+3`, `cmd+shift+4`, `cmd+shift+5`: screenshots and screen recording
- `cmd+space`: Spotlight

Shortcuts set in System Settings > Keyboard > Keyboard Shortcuts are taken too (for example `ctrl+up` and `ctrl+down` for Mission Control, if they are on there). That is where to check a combination, or to change it.

`magpie hotkey set` only saves a hotkey; it does not check whether the combination is free. `magpie serve` finds out when it registers the key: it writes "another app already uses this key combination" in its log, shows one notice at start (see Notifications), and skips that key. It tries that key again about every 30 seconds, so when the other app lets go, the key starts working without a restart; the log says so once.

**macOS Local Network permission.** macOS 15 and later ask before a program talks to devices on your home network. Run from a terminal, magpie uses the terminal app's permission; started by launchd, it needs its own. If commands through the service say "no route to host" or "host is down" while `magpie status --direct` works, turn on magpie in System Settings > Privacy & Security > Local Network, then run `magpie service install` again to restart it. A new build of magpie may have to be allowed again.

`magpie serve` is the one program that talks to the Pixoo; hotkeys and the menu bar send it actions. While it runs, the commands above go through it, so nothing else sends to the Pixoo at the same time; when it does not run, they talk to the Pixoo themselves. `--direct` (or `--device <address>`) skips the service for one command; `$MAGPIE_DEVICE` does not, so a variable left in a shell profile never races the service. It listens on `127.0.0.1:47264` only, so other machines cannot reach it, and every request needs a token kept in `service.json` next to the settings file, readable only by you. Requests from web pages are refused, and pictures are sent as bytes: the service never opens a file it is told to. Before a command sends the token, the service proves it knows the token without seeing it, so another program that takes the port while the service is stopped never gets it.

### Notifications (macOS)

After a hotkey runs, or after you click an action in the menu bar menu, `magpie serve` shows a short notice: what was done ("Brightness set to 40.", "Shown on the Pixoo: cat.png.") or what went wrong in a few plain words ("The Pixoo did not answer."). It never shows an address or a folder name. The same notice is shown only once within a few seconds. Also, once at start, it tells you when another app already holds one of your key combinations.

```
magpie notifications test   # show one notice, to see that it gets through
magpie notifications off    # no notices (on is the default); applies at once
magpie notifications on
```

macOS shows these notices as coming from Script Editor (magpie has no app of its own yet) and may ask you once to allow that. If you see nothing after `magpie notifications test`, open System Settings > Notifications > Script Editor and allow them.

### Menu bar (macOS)

While `magpie serve` runs, a small bird icon sits in the menu bar. It needs no extra setup; it is part of `magpie serve`, and the background service (`magpie service install`) shows it after every login.

The menu has:

- a status line: "Pixoo: connected" or "Pixoo: not found", then the last action that ran (such as "last: brightness"). It never shows an address.
- Brightness 25, 50 and 100, and Clock.
- Hotkeys: your saved hotkeys, so you can run one with a click. A picture whose file has gone is greyed out.
- Notifications: a check mark when notices are on. Clicking it turns them on or off and saves it, the same as `magpie notifications on|off`.
- Pause hotkeys: a check mark while paused. The keys stay registered but a press does nothing, until you click it again. A pause lasts until `magpie serve` stops. While hotkeys are paused the icon is greyed out; it looks normal again when you resume.

There is no Quit line: stop `magpie serve` the way you started it.

If `magpie serve` has no window server session (for example it was started over ssh, or as a background job outside your login), it still runs and answers other commands, but the hotkeys and the icon are off. Its log says "no window server session: hotkeys and the menu bar icon are off".

To hide the icon:

```sh
magpie tray off   # no icon (on is the default); applies the next time magpie serve starts
magpie tray on
```

The icon is macOS only. Elsewhere `magpie serve` runs as before and the setting is only saved.

### Nest

The nest is a folder of artworks kept on this computer. `magpie nest list` shows what is in it (name, author, gallery id, when it was kept and the total size on disk) and `magpie nest remove <gallery id>` deletes one. Keeping an artwork comes in a later version, so for now the nest starts empty.

The files are in a `nest` folder next to the settings file (see "Your data"), readable only by you, with no size limit. It may move in a later version.

### Feed commands

`magpie now`, `next`, `back`, `pin` and `keep` steer the feed of cloud artworks: `now` says what is showing, `next` and `back` move through it, `pin` stops the feed moving on (run it again to let it go), and `keep` saves the artwork on screen in the nest. They also work as hotkey actions, for example `magpie hotkey set next ctrl+alt+n`.

They work through `magpie serve`, once the feed runs there, which comes in a later version. Until then each one says "the feed is not running".

## Your data

- The settings file holds the device address, your hotkeys and the notifications and menu bar switches. Only you can read it. It is at `~/Library/Application Support/pixmagpie/config.json` on macOS, `~/.config/pixmagpie/config.json` on Linux, `%AppData%\pixmagpie\config.json` on Windows.
- Error messages leave out the device address, so you can paste them into an issue.
- The commands above talk only to your Pixoo on your local network.

## Development

You need Go 1.26 or newer; the Go version this project pins downloads itself on first use.

```sh
make build   # bin/magpie
make check   # format, vet, staticcheck, govulncheck, cross-build, tests
```

`make wasm` builds the picture converter for a web browser: `dist/pixoo.wasm` and Go's `dist/wasm_exec.js`. A page loads them and calls `pixooConvert(bytes)` with the bytes of a PNG, JPEG or GIF; it gets back 64x64 RGBA bytes, converted the way `magpie show` does with no flags (a GIF gives its first frame). It does not throw: on a bad picture it returns an `Error` object, so check `result instanceof Error`. A big picture can take a moment, so call it from a Web Worker to keep the page responsive.

See [CONTRIBUTING.md](CONTRIBUTING.md) for how changes are made, and [SECURITY.md](SECURITY.md) to report a security problem.

## License

[MIT](LICENSE)
