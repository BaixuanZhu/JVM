# Frequently Asked Questions (FAQ)

English | [简体中文](faq.zh-CN.md)

Back to [README](../README.en.md) · See [Command reference](commands.md)

## How do I point an IDE (IntelliJ / VS Code / Eclipse) at jvm?

Point your IDE's JDK / Java Home to the global `current` junction so switching with `jvm use` does not require updating IDE paths every time. Run `jvm home` to print the exact path:

```powershell
jvm home
# Example output: C:\Users\<your-name>\.jvm\current
```

- **IntelliJ IDEA / Android Studio**: under Project Structure → SDKs, add the directory printed by `jvm home`. If a legacy project must stay pinned regardless of global switches, add its specific directory under `%USERPROFILE%\.jvm\versions\<dir>` instead (run `jvm list` to inspect installed directory names):
  ```bash
  jvm list
  ```
- **VS Code (Language Support for Java)**: set `java.jdt.ls.java.home` in `settings.json` to the `jvm home` path, or configure `java.configuration.runtimes` with individual subdirectories under `~/.jvm/versions/`.
- **Eclipse**: Window → Preferences → Java → Installed JREs → Add → Standard VM, and enter the `jvm home` path.

## Why does `jvm use` or auto-switching affect other open terminals and IDEs?

Both `jvm use` and `cd` auto-switching re-point the single global `~/.jvm/current` junction. Every terminal and **newly spawned child processes from running IDEs** pick up that switched version (already-running Java processes stay untouched, but any new build/subprocess launched afterwards uses the new version).

If you only want a temporary version in one terminal or for one command without affecting anything else:

```bash
jvm use 17 --session             # overrides JAVA_HOME / PATH for this PowerShell / Git Bash session only (jvm use --reset to revert)
jvm exec 17 -- mvn test          # injects JDK 17 only into this child process (also works in CMD)
```

If you want to prevent `cd` from switching the global version automatically:

```powershell
$env:JVM_AUTOSWITCH = "0"        # disable for the current shell
# or set autoswitch = false in ~/.jvm/config.toml
```

## Windows Defender or antivirus blocks `jvm.exe` or junction creation

`jvm.exe` is an unsigned Go binary and creates NTFS junctions, which some endpoint protection tools flag by default.

1. Add `jvm.exe`'s directory and `%USERPROFILE%\.jvm` to Windows Security exclusions (from an elevated PowerShell):
   ```powershell
   Add-MpPreference -ExclusionPath "$env:USERPROFILE\.jvm", (Split-Path (Get-Command jvm).Source)
   ```
2. Verify that junction creation and `java.exe` resolution pass afterwards:
   ```bash
   jvm doctor
   ```

If corporate policy blocks non-admin reparse points / junctions completely, `jvm use` cannot create the symlink and IT policy will need to allow it (or extract packages manually without `use`).

## Does `HTTPS_PROXY` work behind a corporate proxy?

**Yes.** All HTTP calls made by jvm (foojay metadata queries, JDK zip and checksum downloads, self-updates) use Go's standard `http.DefaultTransport` (`http.ProxyFromEnvironment`):

- **Reads environment variables**: `HTTPS_PROXY`, `HTTP_PROXY`, `NO_PROXY` (case-insensitive on Windows).
- **Does NOT automatically read Windows system / WinHTTP proxy settings** from Internet Options.

Set the proxy environment variables in your terminal before running jvm:

```powershell
$env:HTTPS_PROXY = "http://127.0.0.1:7890"
$env:NO_PROXY = "localhost,127.0.0.1"
jvm install 21
```

If direct downloads still hit network restrictions or browser auth, download the archive separately and install from disk with zero network access:

```powershell
jvm install temurin@21.0.5+11 D:\downloads\OpenJDK21U-jdk_x64_windows_hotspot.zip
```

## Why does Temurin default to the Tsinghua TUNA mirror, and how do I disable it?

By default, Temurin downloads use the Tsinghua TUNA mirror (Temurin only; all other distributions connect directly to their official vendor URLs). Before downloading, jvm runs a `HEAD` probe and verifies the downloaded archive checksum/structure afterwards — if the mirror is unreachable or serves a bad response, jvm automatically falls back to upstream.

To disable the mirror permanently (for example, outside mainland China):

```toml
# ~/.jvm/config.toml
mirror = "none"
```

Or bypass it for a single command:

```powershell
$env:JVM_MIRROR = "none"
jvm install 21
```

## Why doesn't `jvm use` take effect immediately in Command Prompt (`cmd.exe`)?

`cmd.exe` has no startup profile hook equivalent to PowerShell `$PROFILE` or bash `~/.bashrc`, and `doskey` macros cannot reliably update the parent shell's `PATH` and `JAVA_HOME`. Shell integration is therefore provided for PowerShell and Git Bash only.

In `cmd.exe`, either open a new Command Prompt window after switching, or use `jvm exec`:

```bat
jvm use 21
:: Open a new cmd window to pick up the switched version

:: Or run one command with a chosen JDK without changing global state:
jvm exec 21 -- java -version
```

## Installed a JDK, but `java -version` still shows an old version

Another JDK (such as a system-wide `javapath` or an older installer) usually appears earlier in `PATH` than `~/.jvm/current/bin`. Troubleshoot in three steps:

1. Check for `PATH` conflicts and leftover registry entries:
   ```bash
   jvm doctor
   ```
2. Clean up stale user `PATH` entries automatically (prompts before removing each one):
   ```bash
   jvm doctor --fix
   ```
3. Inspect which `java.exe` Windows actually resolves first:
   ```bat
   where.exe java
   ```
   If the first line is not `%USERPROFILE%\.jvm\current\bin\java.exe`, remove or reorder that entry in Windows System Environment Variables (`HKLM`) and reopen your terminal.

## How do I see which JDK is currently active when multiple versions are installed?

```bash
jvm current   # prints the active directory name and runs java -version
jvm home      # prints JAVA_HOME (single line for scripts)
jvm list      # table of all installed versions, marking the active one
```
