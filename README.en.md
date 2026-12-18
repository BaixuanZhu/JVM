# jvm — JDK version manager for Windows

English | [简体中文](README.md)

jvm installs and manages multiple JDKs on Windows and switches between them without admin rights. It supports Temurin, Corretto, Microsoft, Zulu, Liberica, GraalVM, Dragonwell, Kona, and Semeru.

Version metadata for every distribution comes from the [foojay Disco API](https://github.com/foojayio/discoapi). Thanks to foojay.

<!-- TODO: GIF of `java -version` changing after `jvm use 21` -->

## Compared with other tools

| Approach | Notes |
|---|---|
| Editing `JAVA_HOME` by hand | Restart the terminal and the IDE on every switch |
| sdkman | Bash only; JDKs installed inside WSL cannot be used by Windows IDEs |
| jabba | Unmaintained |
| Chocolatey / Scoop | Can install several versions; switching is manual |
| `setx` for `PATH` | Truncates `PATH` past 1024 characters |
| jvm | Switching re-points one junction; the current terminal updates immediately, new terminals pick it up automatically, no admin rights |

## Install

```powershell
iwr -useb "https://raw.githubusercontent.com/BaixuanZhu/JVM/main/install.ps1" | iex
```

Reopen the terminal once afterwards. Windows 10+, no admin rights, no Go toolchain.

The installer and the portable zip are on [Releases](https://github.com/BaixuanZhu/JVM/releases).

## Usage

```bash
jvm install 21              # latest Temurin JDK 21
jvm install 21.0            # dotted numeric prefixes and lts / latest keywords are also accepted
jvm use 21                  # switch; the current terminal updates immediately
jvm install corretto@21     # another distribution, written as distro@version
```

Temurin is the default when the prefix is omitted.

Put a `.jvmrc` with a version number in the project root. `jvm use` with no argument walks up from the current directory to find it. `.java-version`, `.tool-versions` (asdf / mise) and `.sdkmanrc` are also supported.

Full command reference, `--json` output and configuration: [docs/commands.md](docs/commands.md). Frequently asked questions: [docs/faq.md](docs/faq.md).

## How it works

```
~/.jvm/
  versions/                 one directory per installed version
    temurin-21.0.12+8/
    corretto-21.0.12.8.1/
  current/                  junction pointing at the selected version
  config.toml
```

`PATH` and `JAVA_HOME` are written once at install time, to `~/.jvm/current/bin` and `~/.jvm/current`. Switching re-points `current` at another version directory, so new terminals use the new version without further changes.

Open terminals are handled by the shell integration: jvm adds a wrapper function to the PowerShell `$PROFILE` and to `~/.bashrc`, and it refreshes `JAVA_HOME` and `PATH` in the current session after `jvm use`.

> Note: both `jvm use` and `cd` auto-switching re-point the single **global** `current` junction, affecting other open terminals and any new child processes started by already-open IDEs. To switch only in the **current terminal**, use `jvm use <version> --session` (`jvm use --reset` to revert); to run a single command with another JDK, use `jvm exec <version> -- <command>`; to turn off `cd` auto-switching, set `autoswitch = false` or `JVM_AUTOSWITCH=0`.

## Supported distributions

| Distribution | Prefix | Windows ARM64 |
|---|---|---|
| Eclipse Temurin | `temurin` (default) | Partial |
| Temurin early access | `temurin-ea` | Partial |
| Amazon Corretto | `corretto` | — |
| Microsoft Build of OpenJDK | `microsoft` | Yes |
| Azul Zulu | `zulu` | Yes |
| BellSoft Liberica | `liberica` | Yes |
| Oracle GraalVM | `graalvm` | — |
| Alibaba Dragonwell (Standard) | `dragonwell` | — |
| Tencent Kona | `kona` | — |
| IBM Semeru (OpenJ9) | `semeru` | — |

## Build

Needs Go 1.26+ and GNU Make.

```bash
make build       # → dist/<arch>/jvm.exe (dev build, does not touch PATH or profile)
make build-dist  # release build, keeps startup self-bootstrap
make installer   # NSIS installer, requires scoop install nsis
```

Releases are built by GoReleaser. Pushing a `v*` tag triggers the workflow. A `vX.Y.Z-beta.N` or `-rc.N` tag ships as a GitHub pre-release; `jvm upgrade` only ever offers stable releases, so pre-releases are installed by downloading them from the Releases page.

## Licence

[MIT](LICENSE)
