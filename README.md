# Termipug

**English** | [Tiếng Việt](README.vi.md)

A small, fast SSH manager for Windows. One exe, an encrypted list of your servers, and a terminal one click away. Sync and sharing go through your own Google Drive, so there is no Termipug server and no account to create.

![The host list](docs/images/hosts-en.png)

## Features

**Hosts**
- Groups you can rename, share and drag into any order; a host can be in several, and its card names them
- Windows VPS too: a click opens the Remote Desktop window of Windows, signed in with the saved password
- One button checks which servers answer on SSH or Remote Desktop: a green or red dot on each card, without logging in
- Search as you type, or type `user@ip:port` to connect without saving anything first
- The logo of the server's Linux distribution, detected on each connection (Ubuntu, Debian, AlmaLinux, Rocky, CentOS, Fedora, Alpine, Arch and more)
- An expiry date per VPS: the card and a banner warn you before the rent runs out

**Terminal**

![A terminal](docs/images/terminal-en.png)

- Tabs you can drag, each with its own session; works with vim, htop and tmux
- Grey command suggestions from what you have typed before, as in PowerShell
- Saved commands for all servers, one group or one server: click to type, ▶ to run. Those of a shared group are shared too
- Split a tab into up to four terminals, and type once into all the ones you tick
- Drop files or folders onto the terminal to upload them into the current directory
- A file panel next to the terminal: browse the VPS, download files, whole folders or a folder as one .zip, upload, edit config files in place, rename and delete
- SSH tunnels: connect HeidiSQL, DBeaver and other programs on your computer to a database that is only open inside the VPS, with presets for MySQL, PostgreSQL and Redis
- CPU, RAM and disk use of the VPS in the footer, with a warning color when it runs high or a disk fills up
- Opens the Linux systems on your own computer (WSL) too, without SSH
- Reconnects by itself after the network drops, and keeps the output on screen
- Seven color schemes: Termipug, Dark green, Dracula, One Dark, Nord, Tokyo Night, Catppuccin Mocha
- IP addresses, errors and warnings stand out; search, font size, copy on select

**Keys and security**
- Shows the SSH key of this computer with its fingerprint, creates one if there is none, and installs it on a VPS for you
- Asks before trusting a new server, and blocks the connection when a known server's key changes, before any password is sent
- Logs of every session, encrypted and kept on this computer only

**Sync and sharing**
- Log in with Google on another computer and your list is back
- Share a group with other Gmail accounts, each as View (connect and use saved commands) or Edit (also add hosts to the group and change them, for everyone in it). You choose which VPS of the group are shared, and everybody gets the changes automatically

The interface is in English and Vietnamese: switch with **EN | VI** in the title bar.

## Install

Copy `Termipug.exe` anywhere and run it. It needs Windows 10 or 11 with the WebView2 runtime, which Windows 11 already has; on a computer without it, the app offers to install it.

The exe is not signed, so Windows SmartScreen may warn you the first time. Choose **More info**, then **Run anyway**.

On first start you set a master password and get a recovery code. Keep the code somewhere safe: without the password and the code, nobody can open the list, including you.

## Keyboard shortcuts

| Keys | Action |
|---|---|
| `→` or `End` | Accept the whole suggestion |
| `Ctrl` `→` | Accept the next word |
| `F2` | Show suggestions as a list |
| `Ctrl` `Shift` `C` / `V` | Copy / paste |
| `Ctrl` `F` | Search in the terminal |
| `Ctrl` `+` / `-` / `0` | Font size |
| `Ctrl` `Tab`, `Ctrl` `1`…`9` | Switch tabs |
| `Alt` `←` `→` `↑` `↓` | Switch panes in a split tab |

## Build

You need:
- [Go](https://go.dev/dl/) 1.27 or newer
- [Node.js](https://nodejs.org/) 24 or newer
- Wails CLI: `go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.3`

No C compiler is needed. Then:

```powershell
git clone https://github.com/thucpug/Termipug.git
cd Termipug
wails build -webview2 embed -trimpath
```

The result is `build\bin\Termipug.exe`.

### Google sync and sharing (optional)

Without this step everything works except sync and sharing.

1. Create an OAuth client of your own by following [docs/google-setup.md](docs/google-setup.md) (in Vietnamese).
2. Save the downloaded JSON as `internal/gdrive/client/oauth_client.json`. Git ignores this file.
3. Build again.

### Development

```powershell
wails dev                            # run with live reload
go run -C test .                     # backend tests
cd frontend; npm run check           # type check
node scripts/check-i18n.mjs          # every text has a translation
pwsh scripts/bench.ps1               # startup time, size, memory
```

## Where your data is

| What | Where |
|---|---|
| Hosts, groups, keys, trusted servers | `%APPDATA%\Termipug\vault.tpv`, with the last 5 versions in `backups\` |
| Logs, command history, tunnels, Google token | `%LOCALAPPDATA%\Termipug`, never synced |

The vault is encrypted with XChaCha20-Poly1305 under a random key, which is itself locked by your master password (Argon2id) and by the recovery code. "Remember on this computer" keeps that key with Windows DPAPI, so it only opens under your Windows account. Google Drive only ever receives the encrypted file. Programs running under your own Windows account are outside what this protects against.

## How it is made

Go and [Wails](https://wails.io) with a Svelte 5 interface and [xterm.js](https://xtermjs.org). [docs/architecture.md](docs/architecture.md) describes the parts (in Vietnamese). Distribution logos come from [Simple Icons](https://simpleicons.org) and belong to their owners.

## License

[MIT](LICENSE): use it, change it and share it, as long as the copyright notice stays.
