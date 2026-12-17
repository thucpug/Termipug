# Termipug

**English** | [Tiếng Việt](README.vi.md)

A small, fast SSH/VPS manager for Windows, for yourself or a small team. One exe, an encrypted list of your servers, and a terminal or Remote Desktop one click away. Sync and sharing go through your own Google Drive, so there is no Termipug server and no account to create.

![The host list](docs/images/hosts-en.png)

**Contents:** [Features](#features) · [Install](#install) · [How to use](#how-to-use) · [Shortcuts](#shortcuts) · [Questions](#questions) · [Build](#build) · [Where your data is](#where-your-data-is)

## Features

**Server list**
- Linux servers (SSH) and Windows servers (Remote Desktop), opened and signed in with one click
- Groups you can drag into any order; a server can be in several, and its card names them
- One button checks which servers are alive: a green or red dot on each card, without logging in
- Search as you type, or type `user@ip:port` to connect without saving anything first
- Finds out the operating system and shows its logo (Ubuntu, Debian, AlmaLinux, Rocky, CentOS, Fedora, Alpine, Arch, Windows and more)
- An expiry date and a note per server, with a reminder before the rent runs out
- Export chosen servers to a file with a password, and import it into Termipug on another computer

**Terminal**
- Tabs you can drag; works with vim, htop and tmux
- Split a tab into up to four terminals, and type once into all the ones you tick
- Grey command suggestions from what you have typed before, as in PowerShell
- Saved commands for all servers, one group or one server
- CPU, RAM and disk use in the footer, with a warning color when it runs high or a disk fills up
- Reconnects by itself after the network drops, and keeps the output on screen
- Opens the Linux systems on your own computer (WSL) too, without SSH
- Seven color schemes; IP addresses, errors and warnings stand out; search, font size, copy on select

**Files on the server**
- Browse next to the terminal, without logging in again
- Upload by dropping or choosing files; download files, whole folders or one .zip
- Edit config files in the app; it tells you when somebody else has just changed the file
- Unpack .zip, .tar, .tar.gz, .tar.bz2 and .tar.xz on the server
- Choose several items at once, create folders, rename, change permissions (chmod), delete

**SSH tunnels**
- Connect HeidiSQL, DBeaver and other programs on your computer to a service that is only open inside the server, with presets for MySQL, PostgreSQL and Redis

**Teams**
- Share a group with several Gmail accounts, each as View or Edit, and choose which servers in it they see
- When one person changes a password, everybody gets it; see who changed what and when, and go back to the previous password
- Sign in with Google on another computer and your list is back

**Security**
- The list and its passwords are encrypted on your computer and open only with your master password
- Asks before trusting a new server, and blocks the connection when a known server's key changes, before any password is sent
- Shows the SSH key of this computer with its fingerprint, creates one if there is none, and installs it on a server for you
- Logs of every session, encrypted and kept on this computer only

The interface is in English and Vietnamese: switch with **EN | VI** in the title bar.

## Install

1. Copy `Termipug.exe` anywhere and run it; there is nothing to install. It needs Windows 10 or 11 with the WebView2 runtime, which Windows 11 already has; on a computer without it, the app offers to install it.
2. The exe is not signed, so Windows SmartScreen may warn you the first time. Choose **More info**, then **Run anyway**.
3. Set a master password and keep the **recovery code** somewhere safe. Without both, nobody can open the list, including you.

To update, quit the app and replace the exe. Your list stays.

## How to use

### Add and open a server

1. Choose **Add host**, then **Connect with**: **SSH** for Linux, **Remote Desktop (Windows)** for Windows.
2. Enter the IP, user and password. With SSH you can log in with a password, the key of this computer or a key kept in the app.
3. Choose **Save and connect**. From then on, click the card.

![A terminal](docs/images/terminal-en.png)

The first time, the app shows the server's fingerprint for you to confirm. A Windows server opens in a Remote Desktop window of its own; Windows may ask once whether you trust it.

To use a key instead of a password, open **SSH keys** on the left, create a key if there is none, and install it on the server from there.

### Files

![The file panel](docs/images/files-en.png)

Open a Linux server and choose **Files** in the footer of the terminal.

| To | Do this |
|---|---|
| Open a folder, edit a file | Click its name. Text files up to 1 MB open in the app; `Ctrl` `S` saves |
| Upload | Drop files onto the panel, or use the arrow pointing up at its top |
| Download | **⋯** → **Download**, or **Download as .zip** |
| Unpack | **⋯** next to an archive → **Unpack…**, into a new folder or right there |
| Permissions, name, delete | **⋯** → **Permissions**, **Rename**, **Delete** |
| Choose several | Tick the boxes. `Ctrl` + click adds or removes one, `Shift` + click takes a range. The buttons for all of them are above the list |

The app can only do what the user you are logged in as may do; there is no sudo yet. Downloading as .zip needs no `zip` on the server. Unpacking a .zip needs `unzip` or `python3` there.

### Split view and typing to all

![Split view](docs/images/split-en.png)

1. Choose the icon with two panes (**Split**) in the footer, then an open tab or a server. Up to four panes.
2. Choose **Type to all**. Keys, pastes and saved commands now go to every pane with a yellow border.
3. Untick **Gets shared typing** on a pane to leave it out.

A pane that loses its connection is unticked. Once it is back, look at which folder it is in before you tick it again.

### SSH tunnels

For a database that is only open inside the server.

1. Open the server, choose **Tunnel** in the footer → **Add tunnel** → a preset such as MySQL → **Save**.
2. Choose **Turn on**.
3. In HeidiSQL or DBeaver, enter host `127.0.0.1` and the port of this computer, for example `13306`.

A tunnel runs while the tab is open, and only your computer can use it.

### Saved commands

Choose **Commands** in the footer → **Save command**, and whether it is for all servers, a group or just this one. Click a name to type the command, **▶** to run it. For dangerous ones, turn on asking before running.

### Share with a team

This needs a Termipug with a Google client built in, see [Build](#google-sync-and-sharing-optional).

**To share**
1. Open **Settings** → **Sign in with Google**.
2. Choose **⋮** next to the group → **Share group**.
3. Enter the Gmail address, choose **View** or **Edit**, tick the servers and choose **Share**.
4. Send them the share code in a chat.

**To receive**
1. Choose **Enter share code** and sign in with the Gmail account that was invited.
2. Paste the code and pick the file on the Google page that opens.

After that, changes arrive by themselves. Both View and Edit can read the passwords of the shared servers.

### Take servers to another computer as a file

For when you do not want to use Google.

1. Choose the two arrows **⇅** next to **Check** → **Export VPS to a file…**
2. Tick the servers, set a password for the file (at least 8 characters) and choose where to save it.
3. On the other computer, choose **⇅** → **Import VPS from a file…**, pick the file and enter that password.

This is a one-time copy and is not kept up to date. Servers that are already on the other computer stay as they are. The personal key of this computer does not go into the file. Send the file and its password in different ways.

## Shortcuts

| Keys | What they do |
|---|---|
| `→` or `End` | Take the whole suggestion |
| `Ctrl` `→` | Take one word |
| `F2` | Show suggestions as a list |
| `Ctrl` `Shift` `C` / `V` | Copy / paste |
| `Ctrl` `F` | Search in the terminal |
| `Ctrl` `+` / `-` / `0` | Font size |
| `Ctrl` `Tab`, `Ctrl` `1`…`9` | Switch tabs |
| `Alt` `←` `→` `↑` `↓` | Switch panes in a split tab |
| `Ctrl` `S` | Save the file you are editing |

## Questions

**Forgot the master password?** Use the recovery code on the unlock screen. Without the code there is no way back in.

**A server changed its key and was blocked?** That is normal if you have just reinstalled it: confirm that on the same screen. If you have not, ask your provider first.

**No Files or Tunnel button?** They are only there in an SSH tab that is connected, not for WSL or Windows servers.

**The tunnel says that the server does not allow port forwarding?** Set `AllowTcpForwarding yes` in `/etc/ssh/sshd_config` on the server and restart its SSH service.

**Google asks you to sign in again every few days?** The Google client is in Testing mode. See step 6 in [docs/google-setup.md](docs/google-setup.md).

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
