[Português](README.md) · **English**

<div align="center">

<img src="docs/readme/banner.svg" width="100%" alt="Whats-Go: WhatsApp on Linux/Windows, built with Go and GTK 4, with no embedded browser">

**Lightweight, native WhatsApp, built to use little memory.**
Talks to WhatsApp directly as a linked device, without opening WhatsApp Web
and with no embedded browser: just a GTK window and an SQLite file.

![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)
![GTK](https://img.shields.io/badge/GTK-4-4A86CF?logo=gtk&logoColor=white)
![SQLite](https://img.shields.io/badge/SQLite-FTS5-003B57?logo=sqlite&logoColor=white)
![whatsmeow](https://img.shields.io/badge/protocol-whatsmeow-7c3aed)
![Whisper](https://img.shields.io/badge/transcription-whisper.cpp-f59e0b)
![Ubuntu](https://img.shields.io/badge/Ubuntu-.deb-E95420?logo=ubuntu&logoColor=white)
![Fedora](https://img.shields.io/badge/Fedora-.rpm-51A2DA?logo=fedora&logoColor=white)
![Windows](https://img.shields.io/badge/Windows-planned-6b7280)
![license](https://img.shields.io/badge/license-Apache%202.0-6b7280)

<img src="docs/readme/tour.webp" width="92%" alt="Whats-Go screens: chat, unread, stickers, events and labels, tasks, contact note, dark theme and blue theme">

</div>

## What it does

| Area | What you get |
| --- | --- |
| **Chats** | text, media, documents, audio, polls, reactions, quotes, editing and forwarding; pin to the top and keep disappearing messages; opens at the first unread message |
| **Organization** | colored labels with a filter in the chat list and a private note about each contact |
| **Events** | invitations with date and place, answered with Going, Maybe or Not going |
| **Groups** | creation, invitations and admin tools, mentions and **reply privately** to a group message |
| **Stickers** | recent, favorite, most used and received ones, including those from your phone; animated stickers only use the processor while visible |
| **Audio transcription** | done on your own computer, without sending the audio to any service |
| **Tasks** | turns a message into a task, with a comment, due date and notes (text, checklist, image and code), kept only on your computer |
| **Spell checker** | Portuguese and English, with suggestions on right-click |
| **Status** | view and post |
| **Appearance** | light and dark themes, green or blue accent and a wallpaper with Linux distro symbols |
| **Language** | interface in Portuguese and English, picked automatically from the system or set in Settings › Language |

It doesn't make voice or video calls (it can only decline them, if you turn that option on), and it has no bulk sending or message
automation.

## Memory

It's the reason the project exists. Values measured on the same machine:

| Situation | Memory |
| --- | --- |
| Previous client, built on Electron, 50 s after opening | about 1.1 GB, adding up the processes |
| Whats-Go in use, with a real account | 141 MiB (RSS) |
| Whats-Go in the self-test, chat list only | 113 MiB (RSS) |

To stay that way: messages are read from disk in pages, the chat keeps a
limited number of rows on screen, switching chats frees the previous one and
media is cached on disk, with a size cap.

## How it's built

| Layer | Technology | Why |
| --- | --- | --- |
| Language | [Go](https://go.dev) | the mature protocol library is in Go; a single binary |
| Protocol | [whatsmeow](https://github.com/tulir/whatsmeow) | connects as a linked device, by QR code or pairing code |
| Interface | [GTK 4](https://gtk.org) with [gotk4](https://github.com/diamondburned/gotk4) | native, no webview |
| Data | [SQLite](https://sqlite.org) with FTS5 | history and search on disk, read on demand |
| Transcription | [whisper.cpp](https://github.com/ggml-org/whisper.cpp) | runs locally: graphics card (Vulkan), NPU (OpenVINO, optional) or processor |
| Spell checker | Hunspell dictionaries in a [vellum](https://github.com/blevesearch/vellum) index | read straight from disk, takes a few MB |
| Stickers | libwebp and rlottie (optional) | one frame decoded at a time |
| Audio and video | FFmpeg and GStreamer | recording, conversion and playback |

## Contents

```
cmd/whats-go/          entry point and command-line options
internal/
  model/               contracts between the layers
  wa/                  WhatsApp connection: events, sending and downloading
  store/               SQLite: chats, messages, tasks and migrations
  ui/                  GTK 4 interface
  media/               disk cache, audio and transcription
  anim/                animated stickers
  spell/               spell checker
  demo/                fictional data for developing without an account
packaging/             building the .deb and .rpm packages
scripts/               whisper.cpp, transcription model and dictionaries
```

## Install

Download the package from [Releases](https://github.com/mazzottti/whats-go/releases) and
install it:

| System | Status | How to install |
| --- | --- | --- |
| **Ubuntu** and derivatives | available | `sudo apt install ./whats-go_<version>_amd64.deb` |
| **Fedora** | experimental | `sudo dnf install ./whats-go-<version>-1.x86_64.rpm` |
| **Windows** | planned | no installer yet |

The Linux packages are built for current distro releases (glibc 2.43
or newer).

Open **Whats-Go** from the menu and scan the QR code under *Linked devices* on
your phone. To update, install the new package over the old one: chats and
pairing are kept.

The library for Lottie stickers (rlottie) is installed along with it. If it
isn't available, the app works normally and only those stickers stay
still.

| What | Where |
| --- | --- |
| Chats and session | `~/.local/share/whatsapp-linux/` |
| Cache | `~/.cache/whatsapp-linux/` |

## Build

On Ubuntu or Debian, with Go 1.27:

```bash
sudo apt install build-essential pkg-config libgtk-4-dev libgirepository1.0-dev libwebp-dev
go build -tags sqlite_fts5 -o bin/whats-go ./cmd/whats-go
```

The first build takes a while because of the GTK bindings. To open it with
fictional data, without an account and without network access:

```bash
bin/whats-go --demo
```

To build the full package:

```bash
scripts/build-whisper.sh                        # transcription
scripts/fetch-whisper-model.sh medium-q5_0      # model, about 514 MiB
scripts/build-spell-dicts.sh                    # spell checker
packaging/build-deb.sh                          # builds the .deb in dist/
packaging/build-rpm.sh                          # builds the .rpm with the same files
```

`packaging/build-deb.sh --sem-modelo` builds a small package, without the
transcription model.

### Tests

```bash
go test -tags sqlite_fts5 ./internal/...
bin/whats-go --demo --selftest-ui         # runs the interface actions
bin/whats-go --demo --selftest            # measures memory screen by screen
```

## Versions and tags

Each published version is a `vMAJOR.MINOR.PATCH` tag, such as `v0.6.2`:

| Part | When it goes up | Example |
| --- | --- | --- |
| **MAJOR** | a change that breaks data or usage from earlier versions | `v0.9.3` → `v1.0.0` |
| **MINOR** | a new feature | `v0.6.2` → `v0.7.0` |
| **PATCH** | a fix or tweak, with no new feature | `v0.6.1` → `v0.6.2` |

The repository has two protections:

| Rule | Applies to | What it prevents |
| --- | --- | --- |
| `Proteger main` | default branch (`master`) | deleting, rewriting history and changing it without a pull request with one approval; only the owner can skip the approval, and only in a pull request |
| `proteger-versoes` | `v*` tags | moving, overwriting and deleting, **with no exception for anyone** |

That's why a published tag is final. If it went out wrong, the fix is a
new version, never the same tag again.

To publish:

1. Update the version in `packaging/build-deb.sh`, `packaging/build-rpm.sh`,
   `packaging/build-deb-npu.sh` and `cmd/whats-go/main.go` (the latter with the
   `-dev` suffix).
2. Run the tests and build the packages.
3. Bring the change into `master` through a pull request.
4. With `master` up to date, create the annotated tag and push **only it**:

   ```bash
   git switch master && git pull
   git tag -a v1.1.0 -m "Whats-Go 1.1.0"
   git push origin v1.1.0
   ```

5. Create the release from the tag and attach the `.deb` and the `.rpm`. Built files go in the
   release, never in the repository (`dist/` and `bin/` are in `.gitignore`).

The tag has the `v`; the package and the About screen show only the number. Don't use
`git push --tags`: it pushes every local `v*` tag, even test ones, and afterwards
there's no way to delete them.

## Licenses

Whats-Go is distributed under the [Apache 2.0](LICENSE) license. whatsmeow and gotk4 use
the MPL 2.0; whisper.cpp, the MIT. The dictionary licenses ship with the
package, in `/usr/share/doc/whats-go/dicionarios/`.

The icon mascot is an original drawing, inspired by the
[Go Gopher](https://go.dev/blog/gopher) by Renée French, licensed under
[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).

Independent project, not affiliated with WhatsApp or Meta.

<div align="center">

Created by [@mazzottti](https://github.com/mazzottti)

</div>
