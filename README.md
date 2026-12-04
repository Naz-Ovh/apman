<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/brand/banner-dark.png">
    <img src="assets/brand/banner-light.png" alt="apman: install, integrate and update your AppImages, effortlessly." width="100%">
  </picture>
</p>

<p align="center">
  <a href="https://github.com/Naz-Ovh/apman/releases/latest"><img alt="Download .deb for Debian / Ubuntu" src="https://img.shields.io/badge/Debian%20%2F%20Ubuntu-.deb-FF5B2E?style=for-the-badge&logo=debian&logoColor=white&labelColor=15161B"></a>
  <a href="https://github.com/Naz-Ovh/apman/releases/latest"><img alt="Download .rpm for Fedora / openSUSE" src="https://img.shields.io/badge/Fedora%20%2F%20openSUSE-.rpm-FF5B2E?style=for-the-badge&logo=fedora&logoColor=white&labelColor=15161B"></a>
  <a href="https://github.com/Naz-Ovh/apman/releases/latest"><img alt="Download .pkg.tar.zst for Arch Linux" src="https://img.shields.io/badge/Arch%20Linux-.pkg.tar.zst-FF5B2E?style=for-the-badge&logo=archlinux&logoColor=white&labelColor=15161B"></a>
</p>

**apman** is an AppImage manager for Linux: one small native app (with a full CLI) that installs your AppImages, adds them to your app menu, and keeps them up to date.

AppImages are great until you have a dozen of them scattered across `~/Downloads`, none of them in your launcher and all of them out of date. apman gives them a home.

## Features

- **One-click install.** Open or double-click any `.AppImage`: apman shows what it is and installs it into its own apps folder.
- **Desktop integration.** Installed apps get a menu entry and icon, like any native app.
- **Updates, with deltas.** apman reads each AppImage's embedded update information and checks GitHub, GitLab and Forgejo releases, zsync feeds or a static URL. zsync updates download only the changed blocks.
- **CLI symlinks.** Link any app into `~/.local/bin` to run it from the terminal.
- **File handler.** Register apman as the default app for `.AppImage` files.
- **GUI and CLI.** Run `apman` for the desktop app, or `apman <command>` for scripting, with `--json` output where it matters.
- **One small binary.** Statically built in Go; the desktop app uses your system's GTK 3.

## Install

### Install script (any distro)

```sh
curl -fsSL https://raw.githubusercontent.com/Naz-Ovh/apman/main/install.sh | bash
```

This downloads the latest release for your architecture (x86_64 or aarch64), verifies its SHA-256 checksum, and installs the binary, desktop entry and icons to `/usr/local` (using `sudo`). Options:

```sh
curl -fsSL https://raw.githubusercontent.com/Naz-Ovh/apman/main/install.sh | bash -s -- --user            # no sudo, installs to ~/.local
curl -fsSL https://raw.githubusercontent.com/Naz-Ovh/apman/main/install.sh | bash -s -- --version v0.2.0  # a specific release
curl -fsSL https://raw.githubusercontent.com/Naz-Ovh/apman/main/install.sh | bash -s -- --uninstall
```

### Packages

Download the package for your distro from the [latest release](https://github.com/Naz-Ovh/apman/releases/latest) using the badges above (pick `amd64`/`x86_64` or `arm64`/`aarch64`), then install it:

| Distro | Install the downloaded file |
|---|---|
| Debian, Ubuntu, Mint, Pop!_OS | `sudo apt install ./apman_*_amd64.deb` |
| Fedora, RHEL, openSUSE | `sudo dnf install ./apman-*.x86_64.rpm` (openSUSE: `sudo zypper install ./apman-*.x86_64.rpm`) |
| Arch, Manjaro, EndeavourOS | `sudo pacman -U ./apman-*-x86_64.pkg.tar.zst` |

### From source

Needs Go 1.27+ and [just](https://github.com/casey/just).

```sh
git clone https://github.com/Naz-Ovh/apman.git && cd apman
just install   # builds and installs to ~/.local/bin/apman
```

## Usage

Run `apman` with no arguments to open the desktop app, or pass it `.AppImage` files to preview and install them. To open AppImages with apman when you double-click them:

```sh
apman register
```

Everything is also available from the command line:

| Command | What it does |
|---|---|
| `apman install [--move] [--replace] [--bin <name>] <file>...` | Install AppImages (copies by default; `--move` moves them) |
| `apman list [--json]` | List installed apps |
| `apman info [--json] <id>` | Show details for one app |
| `apman check [--json] [id...]` | Check for updates |
| `apman update --all` or `apman update <id>...` | Apply updates |
| `apman remove [--keep-file] <id>...` | Uninstall apps |
| `apman link [--remove] <id> [name]` | Add or remove a `~/.local/bin` command for an app |
| `apman set-source <id> <update-info>` | Set the update source for an app without one |
| `apman config [set <key> <value>]` | View or change settings |
| `apman register [--unregister]` | Make apman the `.AppImage` file handler (or undo it) |

### Update sources

Most AppImages embed their own update information, and apman uses it automatically. For one that doesn't, set it yourself with `apman set-source`, using the standard AppImage update-information format, for example:

```sh
apman set-source myapp "gh-releases-zsync|owner|repo|latest|MyApp-*x86_64.AppImage.zsync"
```

Supported: `gh-releases-zsync`, `zsync`, `github`, `gitlab`, `forgejo`, and a plain static URL.

### Settings

| Key | Default | Meaning |
|---|---|---|
| `apps-dir` | `~/.local/share/apman/apps` | Where installed AppImages are kept |
| `check-on-startup` | `true` | Check for updates when the app opens |
| `keep-old-versions` | `false` | Keep the previous version after an update |

```sh
apman config set apps-dir ~/Applications
```

## Uninstall

Remove apman the way you installed it: `install.sh --uninstall`, your package manager (`apt remove apman`, `dnf remove apman`, `pacman -R apman`), or `just uninstall` for source installs. Your installed AppImages stay in the apps folder until you remove them.

## Development

```sh
just run      # build and launch
just check    # gofmt check, go vet and tests
just package  # .tar.gz, .deb, .rpm and .pkg.tar.zst into dist/ (needs nFPM)
```

Releases are built by GitHub Actions when a `vX.Y.Z` tag is pushed.

## License

MIT
