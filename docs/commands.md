# Command reference

English | [简体中文](commands.zh-CN.md)

Back to [README](../README.en.md)

Every subcommand accepts `-h` / `--help` (or `jvm help <command>`) to print its usage, options and examples.

## Version management

```bash
jvm install 21                  # latest Temurin JDK 21 (default distribution)
jvm install 21 --use            # install and switch the global version immediately (short: -u)
jvm install 21.0                # dotted prefix: install latest 21.0.x patch (prints resolved version)
jvm install lts                 # latest LTS major of the default distro (use latest for newest GA)
jvm install corretto@21         # Amazon Corretto 21
jvm install microsoft@21        # Microsoft Build of OpenJDK 21
jvm install zulu@21             # Azul Zulu 21
jvm install liberica@21         # BellSoft Liberica 21
jvm install graalvm@21          # Oracle GraalVM 21 (CPU LTS line)
jvm install dragonwell@21       # Alibaba Dragonwell 21 (Standard)
jvm install kona@21             # Tencent Kona 21
jvm install semeru@21           # IBM Semeru 21 (OpenJ9)
jvm install temurin-ea@28       # Temurin 28 early access (pre-GA preview)
jvm install 21.0.12+8           # exact Temurin version, build number included
jvm install temurin@21.0.5+11 D:\jdk.zip   # from a local zip — no network at all

jvm use 21                      # switch to 21 (latest patch in that major; global current — affects other terminals & new IDE child processes)
jvm use 21.0                    # dotted prefix: switch to newest installed 21.0.x
jvm use corretto@21             # switch to Corretto 21
jvm use                         # no argument: read .jvmrc from the current directory
jvm use 17 --session            # switch in the current shell session only (shell integration required, keeps global untouched)
jvm use --reset                 # clear the session override and return to the global version

jvm pin corretto@21             # pin this directory to Corretto 21 (writes .jvmrc)
jvm pin                         # write the currently active version to .jvmrc

jvm uninstall 21                # asks for confirmation; -y skips it (aliases: rm, remove).
                                # Uninstalling the active version falls back to the newest remaining one
jvm uninstall temurin@21 --all -y   # remove every installed patch in that major group

jvm exec 17 -- mvn test         # run with JDK 17 without touching the global version
jvm update 21 -y                # install the newest patch, switch, clean up the old one
jvm update --all -y             # upgrade every outdated group, one confirmation, failures don't block the rest
```

## Query

```bash
jvm list                    # installed versions in a table (distro / version / status; alias: ls)
jvm list --size             # calculate and display per-version disk usage and total size
jvm available               # installable majors, LTS marked, cached for 10 minutes
jvm available corretto      # versions available for Corretto
jvm available -a            # every sub-version of every major
jvm available --major 21    # every sub-version of JDK 21
jvm available -r            # bypass the cache and query live
jvm current                 # active version (runs java -version; reflects active session override and notes global version)
jvm current --short         # fast mode: print single-line version identifier only without launching java.exe
jvm home                    # print current JAVA_HOME, for scripts and IDE configuration
jvm home 17                 # print the installation root of JDK 17 (without switching global state)
jvm outdated                # which installed versions have a newer patch
jvm cache                   # download cache with file dates
jvm cache clean             # empty the cache
jvm cache clean --older-than 30d   # only files modified more than 30 days ago
jvm doctor                  # 14 checks: PATH, junction, JAVA_HOME, integration, leftovers
jvm doctor --fix            # diagnose and repair what can be repaired (-y skips prompts)
jvm doctor --strict         # exit 1 if any check fails (combines with --json or --fix for CI)
```

## Machine-readable output

`list`, `available`, `outdated` and `doctor` accept `--json` (short form `-j`). Only the output format changes — exit codes and cache behaviour are identical. Errors still go to stderr with a non-zero exit; stdout is always pure JSON or empty.

```bash
jvm list --json             # {"installed":[{distro,version,major,dir,current}...]}
jvm available --json        # flat rows; -a / --major return groups with LTS flags
jvm outdated --json         # {"groups":[{distro,major,local,latest,upgradable,failed}...]}
jvm doctor --json           # {"ok":bool,"checks":[{name,ok,detail,fix}...]} (mutually exclusive with --fix)
```

```bash
jvm list --json | jq '.installed[].version'
jvm outdated --json | jq '.groups[] | select(.upgradable)'
jvm doctor --json | jq -e '.ok'
```

`doctor` exits 0 even when checks fail, so read the `ok` field rather than the exit code.

## Project-level versions

Put a `.jvmrc` in the project root. Anyone running `jvm use` with no argument in that directory — or any subdirectory — gets the pinned version.

```bash
jvm pin corretto@21         # write .jvmrc in the current directory

# or create it by hand, one line, same syntax as the CLI:
#   21                    # latest Temurin 21
#   corretto@21.0.12.8.1  # distribution plus full version
```

The format is `[distro@]version`, `#` starts a comment.

`jvm use` walks up from the current directory to the nearest `.jvmrc`, so monorepos work.

`jvm pin` only writes the file; run `jvm use` to apply it. The version must already be installed — `use` reports the install command rather than downloading silently.

## Compatibility with sdkman / asdf / mise

Your teammates may use other version managers, and the files they commit are in their own formats. jvm reads them directly:

| File | Tool | Example | Read as |
|---|---|---|---|
| `.java-version` | long-standing convention | `21.0.2` | `21.0.2` |
| `.tool-versions` | asdf / mise | `java temurin-21.0.2+11` | `temurin@21.0.2+11` |
| `.sdkmanrc` | sdkman | `java=21.0.2-tem` | `temurin@21.0.2` |

When several coexist, precedence is `.jvmrc` > `.java-version` > `.tool-versions` > `.sdkmanrc`. Files without a Java entry (a `.tool-versions` with only `nodejs`, say) are skipped.

sdkman vendor suffixes map automatically: `-tem` → temurin, `-amzn` → corretto, `-ms` → microsoft, `-zul` → zulu, `-librca` → liberica, `-graal` → graalvm.

These ecosystems usually omit the build number, so jvm falls back to the newest installed version within the same major when exact and dotted-prefix matching both miss. `.jvmrc` and CLI arguments support majors, dotted numeric prefixes (without falling back across minor releases) and full versions; `lts` / `latest` keywords are restricted to `jvm install`.

`jvm pin` only ever writes `.jvmrc`; it does not touch other tools' files.

## Automatic switching on cd

With a current integration script (rewritten automatically when jvm updates), entering a directory that has a `.jvmrc` or one of the compatible files switches the **global** `current` junction to that version (affecting other terminals and new IDE child processes; use `jvm use <version> --session`, `jvm exec <version> -- <command>` or disable auto-switching to avoid side effects), and leaving restores what you had selected by hand.

```bash
jvm use 21          # manual selection: 21
cd D:\proj\legacy   # that directory has .jvmrc = 8  → switches to 8
cd ~                # leaving the project → back to 21
```

- No cost when neither the directory nor the rc file changed (two-layer cache, the shell does not spawn jvm on every prompt)
- If the pinned version is not installed, one line suggests `jvm install` instead of spamming
- A manual `jvm use` always wins and becomes the new restore baseline
- While a `use --session` override is active, `cd` auto-switching leaves this terminal's session `JAVA_HOME`/`PATH` intact
- Disable it with `autoswitch = false` in `~/.jvm/config.toml`, or `JVM_AUTOSWITCH=0` for one session

## Per-terminal switching (`--session`)

To temporarily switch JDKs inside one PowerShell or Git Bash terminal without changing the global `~/.jvm/current` (leaving other terminals and IDEs untouched):

```bash
jvm use 17 --session   # apply JDK 17 only in this terminal and its child processes
jvm use --reset        # exit session override and restore the global version
```

| Mode | Scope | Modifies global junction / registry | Best for |
|---|---|---|---|
| `jvm use <version>` | All terminals and IDEs | Yes | Switching your everyday default JDK |
| `jvm use <version> --session` | Current terminal & children | No | Temporary per-terminal testing/building (PowerShell / Git Bash) |
| `jvm exec <version> -- <cmd>` | Single child command | No | One-off runs, CMD, or scripts |

- Requires v4+ of the shell integration block (updated automatically when opening a terminal, or run `jvm init <shell> --install`)
- Running an explicit global switch (e.g. `jvm use 21`) clears any active session override in the current terminal
- `cmd.exe` has no mutable wrapper layer, so `jvm use --session` errors there and directs you to `jvm exec <version> -- <command>`

## Shell integration

jvm writes a wrapper into `$PROFILE` (PowerShell 5.x and 7+) and `~/.bashrc` on first run, so `jvm use` refreshes `JAVA_HOME` and `PATH` in the **current** session. Reopen the terminal once after installation; after that there is nothing to configure.

The injection is idempotent — checked silently on every start, added only if missing. To opt out, delete the block marked `jvm shell init` from your profile.

```bash
jvm init powershell             # print the integration script
jvm init powershell --install   # write it to $PROFILE
jvm init bash --install         # write it to ~/.bashrc
```

COMMAND PROMPT is not supported: `cmd.exe` has no equivalent of `$PROFILE`, and doskey macros are a poor fit. Open a new window after switching.

## Configuration

Optional, at `~/.jvm/config.toml`:

```toml
# Download mirror (default: Tsinghua TUNA; only Temurin uses it)
# "none" skips the mirror and downloads straight from the vendor.
mirror = "https://mirrors.tuna.tsinghua.edu.cn/Adoptium"

# Target architecture, defaults to the architecture of the jvm binary itself.
# Also accepts amd64 / arm64.
arch = "aarch64"

# Automatic switching on cd (default true)
autoswitch = true

# Silent update check on startup (default true; set false to disable completely)
update_check = true

# Move JDK storage to another volume. The control plane (config.toml, current/,
# registry entries) stays in ~/.jvm. Existing versions must be moved by hand;
# jvm doctor will remind you.
# install_dir = "D:\\jdks"
```

Environment variables override the file, for one-off use:

```powershell
$env:JVM_MIRROR = "https://your.mirror/Adoptium"
$env:JVM_ARCH = "aarch64"
$env:JVM_AUTOSWITCH = "0"
$env:JVM_NO_UPDATE_CHECK = "1"
$env:JVM_INSTALL_DIR = "D:\jdks"
jvm install 21
```

## Self-update

```bash
jvm upgrade     # check GitHub Releases and update jvm itself
jvm version
jvm help
```

`jvm upgrade` reads `githubRepo` from `internal/upgrade/upgrade.go` (`BaixuanZhu/JVM`) and pulls the portable zip matching the current binary architecture. Pushing a `v*` tag triggers the release workflow.
