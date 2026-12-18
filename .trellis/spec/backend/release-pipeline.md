# Release Pipeline (GoReleaser 混合模式)

> Source of truth for the release pipeline introduced 2026-10-31 (task `10-31-goreleaser-migration`).
> Read this before touching `.goreleaser.yaml`, `.github/workflows/release.yml`, `Makefile` release targets, or adding release assets.

## Scenario: GoReleaser hybrid release pipeline

### 1. Scope / Trigger

- Trigger: any change to release assets, asset names, checksums, NSIS installer wiring, or the release workflow.
- Division of labor: **goreleaser** owns compile (amd64+arm64) / portable zip / `checksums.txt` / GitHub Release creation; **Makefile** owns the NSIS installer (`installer/jvm.nsi` custom logic goreleaser templates cannot cover). NSIS runs inside goreleaser `before.hooks` (`make installer ×2`), artifacts uploaded via `release.extra_files`.

### 2. Signatures (asset name contract — three consumers, do not break)

| Asset | Consumer(s) |
|---|---|
| `jvm-windows-{amd64,arm64}.zip` | `internal/upgrade/upgrade.go` `expectedAssetName()` exact match; `install.ps1` `releases/latest/download/` |
| `checksums.txt` | `upgrade.go` `parseChecksum` + `install.ps1` `Get-ExpectedChecksum`, both line-match by filename |
| `jvm-windows-{amd64,arm64}-setup.exe` / `install.ps1` | humans / one-line install |

- `checksums.txt` must contain exactly the two zips (GNU sha256sum text format). `extra_files` do NOT enter checksums (goreleaser default) — that is the contract, not an accident.
- Future 4th consumers (winget manifest / scoop manifest) must point at the same URLs (see parent task `10-31-release-automation`).

### 3. Contracts (goreleaser-specific, empirically verified on v2.19.0)

- `dist: release-dist` — goreleaser requires its own dist dir to be EMPTY after `before.hooks`. `jvm.nsi` hardcodes `..\dist\` and must not change → goreleaser gets its own dir. Makefile `clean` removes both.
- `{{ .Version }}` DOES expand inside `before.hooks` commands (verified: `make installer VERSION={{ .Version }}` receives the tag version). Design fallback (pre-step in workflow) not needed.
- `release.header` from-file loading (`from_file`) is **Pro-only**; OSS writes the path literally. Release body = CI post-step `gh release edit "$GITHUB_REF_NAME" --notes-file dist/release-header.md`, only when the file is non-empty (empty → keep goreleaser default changelog).
- `archives.files: [none*]` is the documented empty-glob trick to produce a zip containing ONLY `jvm.exe` (default glob pulls LICENSE/README/CHANGELOG in).
- checksum file name must be forced: `checksum.name_template: "checksums.txt"` (default is `<project>_checksums.txt`, invisible to consumers).
- Version pinning: workflow pins goreleaser CLI `version: v2.19.0` + action major `@v7` (v6 hits GitHub's Node 20 deprecation; v7 inputs unchanged, adds goreleaser binary checksum verification). Upgrade protocol: bump local goreleaser first, re-run snapshot, then bump CI.
- CHANGELOG body extraction (hard constraint in AGENTS.md): `scripts/gen-release-header.sh` awk-extracts the `## [<version>]` section; always emits the file (empty on miss, exit 0).

### 4. Validation & Error Matrix

- **CI rehearsal without tagging**: `gh workflow run release.yml --ref main` (workflow_dispatch) runs the full pipeline in snapshot mode (`--snapshot --skip=publish`) — all before hooks, both builds, archives, checksums — but creates no Release. Use this after any pipeline change; verified green 2026-11-01.
- `go vet`/`go test` red in before hooks → release aborts before creating the Release (the gate, unchanged from old pipeline).
- CHANGELOG section missing → empty header file → CI skips `gh release edit`, goreleaser default changelog body remains.
- `dist is not empty` error → someone made hooks write into goreleaser's dist dir again; keep the two dirs decoupled.

### 5. Good/Base/Bad Cases

- Good: `goreleaser release --snapshot --skip=publish --clean` from a clean tree → `release-dist/` has 2 zips + `checksums.txt` (exactly 2 lines), `dist/` has 2 setup.exe.
- Base: snapshot on a dev machine — every exe run must set `JVM_NO_BOOTSTRAP=1` (release-flavor binaries self-bootstrap: they append their own dir to user PATH + ensure shell integration).
- Bad: changing zip name_template / adding extra_files into checksums / running snapshot exes bare on a dev machine.

### 6. Tests Required

- Local snapshot run is the release gate before any `.goreleaser.yaml` change: matrix check (zip names, zip contains single root-level `jvm.exe`, checksums exactly 2 lines `sha256sum -c` OK, setup.exe ×2).
- Full end-to-end (tag → 5 assets → old `jvm upgrade` self-update → `install.ps1`) lives in the parent task integration checklist — only verifiable at a real release window.

### 7. Wrong vs Correct

#### Wrong

```yaml
# header from file (Pro-only; OSS writes the path literally into the body)
release:
  header: dist/release-header.md
```

#### Correct

```yaml
# CI post-step does: gh release edit "$GITHUB_REF_NAME" --notes-file dist/release-header.md
dist: release-dist          # own dir; Makefile/NSIS keep dist/
checksum:
  name_template: "checksums.txt"
```

## Common Mistake: verifying release-flavor binaries on a dev machine

**Symptom**: user PATH gains `<repo>\dist\<arch>` (HKCU\Environment), `$PROFILE`/`~/.bashrc` may gain/upgrade integration blocks.

**Cause**: release flavor keeps bootstrap ON (only `make build`/`make run` inject `Bootstrap=off`); any bare run self-bootstraps.

**Fix**: remove the entry via `internal/env.RemoveFromUserPath` (one-off `go run` main inside the repo — type-preserving registry write + broadcast). Do NOT `setx`/PowerShell-direct-write PATH (type truncation/downgrade risk).

**Prevention**: always run snapshot/dist binaries with `JVM_NO_BOOTSTRAP=1` (+ `JVM_HOME` pointing at a temp dir when you want full isolation). A single deliberate bare run is the only way to *verify* bootstrap-on semantics — plan its cleanup in the same step.

## Pre-releases (2026-12-05)

**Contract**

- Tag shape: stable `vX.Y.Z`; pre-release `vX.Y.Z-<semver pre-release>` (`v0.19.0-beta.1`, `-rc.1`, `-alpha.1`). `release.yml` validates the shape (`^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z]+(\.[0-9A-Za-z]+)*)?$`) before any build runs.
- `.goreleaser.yaml` sets `release.prerelease: auto` **explicitly**. Verified against the v2.19.0 source (`internal/pipe/release/release.go`): the default is NOT auto — with no key, `ctx.PreRelease` stays false and a `-beta.N` tag ships as a regular release. With `auto`, `ctx.PreRelease = true` iff the parsed `Semver.Prerelease` is non-empty; `internal/client/github.go` then forces `make_latest = "false"` for pre-releases.
- Consumers only ever see stable releases: `/releases/latest` excludes pre-releases, so `jvm upgrade`, the startup update check (`internal/updatecheck`) and `install.ps1` (`releases/latest/download/`) are unaffected. `internal/upgrade.stableVersion` additionally rejects a response carrying `prerelease: true` / `draft: true`.
- Comparing jvm's own version numbers uses `app.CompareReleaseVersions` (pre-release < same-number stable, > older stable; `git describe` dev builds are newer than their tag). Never `CompareVersions` for this: it is the JDK comparator and treats `-beta.1` as a larger version.
- Pre-release builds are installed by manual download from the Releases page. No `upgrade --pre`; never submit a pre-release to winget / scoop.
- CHANGELOG section heading for a pre-release: `## [0.19.0-beta.1] - YYYY-MM-DD` (`scripts/gen-release-header.sh` looks up `## [<version>]`).

**Validation**: `goreleaser check`; `make installer VERSION=0.19.0-beta.1` (NSIS accepts the suffix, verified 2026-12-05); tests `TestCompareReleaseVersions` (app), `TestStableVersion` (upgrade), `TestCheckPrereleaseCurrent` (updatecheck).

## Pre-release verification and the stable gate (2026-12-06)

**Contract**

- Release order is pre-release first, stable second. `scripts/stable-gate.sh` runs in the `goreleaser` job right after the tag-shape check (`if: github.event_name == 'push' && !contains(github.ref_name, '-')`) and before any build. A stable tag is refused unless all three hold:
  1. a `vX.Y.Z-*` tag exists; the highest one by `git tag --sort=-v:refname` is taken;
  2. `git diff --name-only <pre-release> <stable>` only touches the docs allow-list `CHANGELOG.md`, `README*.md`, `LICENSE`, `AGENTS.md`, `docs/`, `.trellis/`. It is an allow-list on purpose: a build input that is not listed defaults to "cut a new pre-release";
  3. the pre-release's `release.yml` run (`gh run list --branch <tag> --event push`, the entry whose `headSha` equals the tag's commit) has a job named exactly `预发布验证` with conclusion `success`. No such job — a pre-release published before the job existed, a renamed job, a failed or skipped run — counts as unverified. The gate fails closed.
- The verification job is `prerelease-test` with `name: 预发布验证`, `needs: goreleaser`. The display name is what the gate matches on; rename both places together. It runs for pre-release tag pushes and for `workflow_dispatch` with `verify_tag` set (rehearsal first, then verification of an already published pre-release). Steps: `gh release download` the amd64 zip, `checksums.txt` and the amd64 setup.exe; check the zip with `sha256sum -c` against its line in `checksums.txt`; unzip to `dist/amd64/`; run `scripts/integration-test.sh` with `JVM_BIN` (the same script the weekly `ci.yml` run uses; only the binary under test differs); then silent-install the setup.exe (`/S`), read `HKCU\Software\jvm\InstallDir` and assert `jvm version` prints `jvm <tag without v>`.
- Permissions: the workflow needs `actions: read` for the gate's `gh run list` / `gh run view`; `prerelease-test` narrows itself to `contents: read`. `setup.exe` is not in `checksums.txt` (`extra_files` are excluded), so it is not checksum-verified.
- The Pre-release is published before it is verified: a failed verification only turns the run red. The pre-release is still not offered to `upgrade` / `install.ps1`, which only ever see stable releases.
- Not covered: the ARM64 `jvm.exe` is never executed (amd64 runner; the integration script only exercises the ARM64 JDK download chain); `install.ps1` is not exercised; the real self-replace path of `jvm upgrade` is not exercised.
- A step `name` must not contain an unquoted `: ` (PyYAML rejects it as a mapping). Quote the name or use a full-width colon.

**Validation**: `bash -n scripts/stable-gate.sh`; parse the workflow with PyYAML (`yaml.safe_load`); `bash scripts/stable-gate.sh <stable tag> <ref>` against real tags exercises every rejection path — missing pre-release tag, code changed since the pre-release, pre-release without a passing `预发布验证` job. The pass path needs a pre-release that was verified by the job; `v0.19.0-beta.1` predates the job and is therefore rejected as unverified. To exercise the verification job itself without cutting a tag: `gh workflow run release.yml --ref main -f verify_tag=<published pre-release tag>`.

## Icon resources (2026-12-18)

**Contract**

- `installer/jvm.ico` is the single icon source (multi-size 16/24/32/48/64/128/256; DIB for small sizes, PNG for 256). `rsrc_windows_amd64.syso` and `rsrc_windows_arm64.syso` in the repo root are committed COFF resource objects generated by `make winres` (`go-winres@v0.3.3 simply --arch amd64,arm64 --out rsrc --icon installer/jvm.ico --manifest none` — icon only, no manifest, no static VersionInfo; version stays ldflags-only). Go auto-selects the matching `_windows_<arch>.syso`, so `make build` / `make build-dist` and GoReleaser embed the icon without adding tools or network access to normal builds. Changing the icon means replacing `installer/jvm.ico`, running `make winres`, and committing the ico plus both `.syso` files together.
- `installer/jvm.nsi` defines `MUI_ICON` and `MUI_UNICON` as `jvm.ico` (paths resolve relative to the script's `installer/` directory), giving `setup.exe` and `uninstall.exe` the same icon. The Uninstall registry entry's `DisplayIcon` already points at `$INSTDIR\jvm.exe`, so no extra `.ico` is installed into `$INSTDIR`.
- Icon/syso files are build inputs; like code they are not in the stable-gate docs allow-list, so changing them between a pre-release and stable tag requires a new pre-release.
- Validation: root `icon_test.go` asserts ICO structure/required sizes and both `.syso` files' COFF machine (0x8664 / 0xaa64) and `.rsrc` section; build both arches and inspect `dist/<arch>/jvm.exe` and `setup.exe` with `go-winres extract`; `goreleaser release --snapshot --skip=publish --clean` must keep zip names/structure/checksums unchanged. Never run release-flavor exes bare (bootstrap). Windows caches Explorer/Search/Apps icons; a refresh after upgrade (restart Explorer / rebuild icon cache) is expected system behavior, not a regression.
