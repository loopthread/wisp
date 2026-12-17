<p align="center">
  <img src="icons/icon.svg" alt="Wisp icon" width="88" height="88" />
</p>

# Wisp

[![Loopthread activity](https://loopthread.dev/api/badge.svg)](https://loopthread.dev/)

A small system-tray app for controlling Philips Hue lights. The tray icon
is a little glowing wisp whose colour and brightness reflect your default
room. Both the tray menu and the main window control your rooms, and the
window also controls individual lights.

Wisp talks directly to your Hue Bridge on the local network — no account,
no cloud. You need a Hue Bridge on the same network as this computer.

## Install

Download the installer or archive for your platform from the
[releases page](https://github.com/loopthread/wisp/releases):

| Platform | Download |
|---|---|
| Windows (x86_64) | `wisp-<version>-windows-amd64.exe` (installer) |
| macOS (Apple silicon) | `wisp-<version>-macos-arm64.dmg` |
| Linux (x86_64) | `wisp-<version>-linux-x86_64.AppImage` or `wisp-<version>-linux-x86_64.tar.gz` |
| Linux (arm64) | `wisp-<version>-linux-arm64.AppImage` or `wisp-<version>-linux-arm64.tar.gz` |

Run the Windows installer or open the macOS disk image and drag Wisp into
Applications. On Linux, make the AppImage executable and run it, or extract
the `.tar.gz` archive and run `./wisp` inside.

Notes:

- There are no macOS builds for Intel machines and no Windows builds for
  arm64.
- On Linux, the AppImage bundles its dependencies; the binary archive
  needs the GTK 4 and WebKitGTK 6.0 runtime libraries.
- Releases are unsigned, so your operating system may warn the first time
  you run Wisp.
- Unstable builds are plain `.tar.gz` archives for Linux x86_64, Windows
  x86_64, and macOS Apple silicon.

## Getting started

Launch Wisp and look in your system tray (menu bar on macOS):

- **Click** the tray icon to open or hide the main window.
- **Right-click** it for the tray menu.
- **Closing the window only hides it.** To quit, use “Quit Wisp” in the
  tray menu.

On first launch the window asks you to set up your Bridge:

1. Choose **Discover bridges** and select yours.
2. Choose **Pair**, then press the link button on the Bridge when prompted
   (you have about 35 seconds).
3. Wisp stores the pairing key in your operating system's keychain and
   starts showing your rooms and lights.

In the window you can switch rooms, turn them on or off, favourite rooms,
set a default room, and — where the lights support it — adjust brightness,
colour temperature, and colour per room or per light. The tray menu offers
the same controls in compact form: favourite rooms and the default room up
top, per-room brightness/temperature/colour presets under “All Rooms”, and
“All lights on/off”. Changes made elsewhere (in the Hue app, by a switch,
and so on) appear in Wisp automatically.

## Preferences and updates

The window's **Preferences** section has:

- **Start on login** — launch Wisp automatically when you sign in.
- **Update channel** — *Stable* follows tagged releases; *Unstable*
  follows the latest build from the main branch. Wisp checks for updates
  when it starts and verifies downloads before installing them. When an
  update is ready, choose **Finish update** (on Windows and macOS this
  opens the downloaded installer or disk image; on Linux Wisp restarts
  into the new build).
- The **log file path**, for troubleshooting.

Settings and the log file (`wisp.log`) live in a `wisp` folder inside your
user configuration directory; the Bridge key itself is kept in the system
keychain (or a private fallback file if no keychain is available).
**Forget bridge** in the window removes the pairing and your room
preferences and returns Wisp to setup.

## Troubleshooting

- **Bridge not discovered:** make sure this computer and the Bridge are on
  the same local network, then try **Discover bridges** again.
- **Pairing failed:** click **Pair** first, then press the link button on
  the Bridge. The window shows the error if it does not succeed.
- **“Waiting for the saved Bridge key” after login:** the desktop keychain
  (for example KWallet or GNOME Keyring) may not be ready yet. Wisp keeps
  your pairing and starts controlling the lights as soon as the key is
  readable — there is no need to pair again.
- **Bridge unreachable:** controls disable and the tray wisp flickers;
  Wisp reconnects on its own when the Bridge is back.
- **Can't find the window:** it is probably hidden. Click the tray icon,
  or launch Wisp again to bring the existing window forward.

## Bridge trust

Hue Bridges use self-signed HTTPS certificates. Wisp captures the Bridge
certificate's fingerprint during pairing, stores it with the local
configuration, and verifies it on every connection. If the certificate
changes, Wisp refuses to connect and asks you to pair again, rather than
sending your Bridge key to an unverified endpoint.

## License

Wisp is released under the [MIT License](LICENSE).

Contributors: build, test, and release instructions are in
[AGENTS.md](AGENTS.md).
