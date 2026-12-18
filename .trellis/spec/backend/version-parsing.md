# Version String Parsing Guideline

> Single source of truth for version-string semantics across providers.
> Born from the v0.16.x `jdk8u512-b09` / `8u504+1` routing bugs: version
> parsing was re-implemented per provider with drifting semantics, and the
> first dot-less version format broke all copies at once.

## Contract

All version-string judgments live in `internal/app/version.go`. Providers
MUST NOT implement their own extraction or classification:

| Helper | Semantics | Use for |
|---|---|---|
| `IsPureMajor(s)` | all digits, positive ("8"/"21") | routing: "latest of this major" |
| `IsDottedPrefix(s)` | `^\d+(\.\d+)+$`, at least two numeric segments ("21.0" / "21.0.13") | gating dotted prefix matching (excludes pure majors, `+build`, and dot-less `8u512`) |
| `HasVersionPrefix(name, prefix)` | segment-boundary match after optional `jdk-` strip (`.`/`+`/`-`/`_` or end) | selecting newest matching release in `Resolve` / `ResolveVersion` |
| `MajorOfVersion(s)` | lenient extract: strip optional `jdk-`/`jdk`/`JDK-`/`JDK` prefix, then leading digits; 0 on failure | getting a major from any version form |
| `ParseMajorOfVersion(s)` | `MajorOfVersion` + unified「无效的版本号」error | provider `Resolve` pre-step |
| `ParseMajorVersion(s)` (pre-existing) | strict validation, errors on anything non-integer | commands that REQUIRE a major (`update`/`uninstall --all`) |

### Prefix Matching & `lts` / `latest` Contract

- **Dotted prefix matching (`install` / `use` / `exec` / `pin` warning / `.jvmrc`)**: only triggered when `IsDottedPrefix(v)` is true AND exact matching + provider loose matching both missed AND `v` is NOT in `app.LegacyReleaseName` (preserving upgrade hints for dot-shaped legacy spellings such as `kona 8.0.11` and `dragonwell 11.0.32.28`). Selects the candidate with the greatest `app.CompareVersions` (or provider `OrderKey` on remote `Resolve`).
- **Commands rejecting prefixes**: `uninstall` (uses `junction.ResolveVersionExact`), `update` (requires pure major via `ParseMajorVersion`), and local zip `install <spec> <zip>` (verbatim directory name).
- **`lts` / `latest` keywords (`install`-only)**: resolved in `cmd.installRemote` via `availableReleases` (reusing `available-cache.json` `Tables` skeleton, using foojay `term_of_support == "lts"`), before handing the resolved pure major to `Resolve`. Rejected on `use` / `exec` / `pin` / `.jvmrc` (and `temurin-ea`).

## Provider Resolve routing rule

Every `Resolve` branches as:

```go
if app.IsPureMajor(v) {
    // latest-of-major path
} else {
    // 1. exact name match
    // 2. profile Loose match (AliasPrefix / ShortTail)
    // 3. dotted prefix match (when IsDottedPrefix(v) && not in LegacyReleaseName)
}
```

A new distro or a new upstream naming format only requires that distro's
`ResolveReleaseName` to recognize the form. If you find yourself adding a
`strings.ContainsAny(v, ".")`-style condition to routing, stop and extend
`ResolveReleaseName` instead.

## Known real-world version forms (regression registry)

`internal/app/version_test.go` is the form registry. Verified against live
upstream APIs — extend it, not provider-local tests:

- Temurin: `21.0.5+11`, `25.0.4.1+1` (4-segment), `jdk-21.0.12+8`, **`jdk8u512-b09`** (JDK 8, dot-less)
- Corretto: `8.452.09.1`, `21.0.12.8.1`, `26.0.2.10.1` (dotted, variable length)
- Zulu: `8.0.452+9` (assembled from `java_version` array)
- Liberica: `21.0.5+11`, **`8u504+1`** (JDK 8, dot-less)
- Semeru: `21.0.13.0` (new 4-segment since 2026-04), `21.0.5+11_openj9-0.48.0` (legacy, `_openj9` tail omittable in Resolve), `8u402-b06_openj9-0.43.0` (JDK 8 legacy), `8.0.492.0`
- Dragonwell: `21.0.12.0.12.8`, `25.0.4.0.4.7` (dotted build segment — names come from the package
  file names since 2026-12-05; the `+` spellings are gone), `11.0.32.28.9`, `8.30.29`
- Kona: `21.0.13.0.3` (5-segment since 2026-10), `17.0.4.b2` (rebuilt package; was `17.0.4.1` before
  2026-12-05), `11.0.33`, `8.0.28`
- Microsoft: LTS only, dotted; **`21.0.13.1-1`** (re-spin label, 2026-11-27: Microsoft re-issued all LTS builds to fix a cacerts vulnerability; the `-N` suffix exists only in the aka.ms label, the CDN zip keeps the original filename — microsoft.go keys version AND sidecar on the aka.ms label); GraalVM: 21/25, dotted; temurin-ea: `28+14-ea-beta`

## Comparison contract

`app.CompareVersions` is the only version comparator. It splits each input at
the **first `+`** into three parts and compares them in order:

1. **Version segments** — the part before `+`, split on non-digits, compared
   segment by segment, the shorter side zero-padded (unchanged legacy rule).
2. **Build number** — the first digit run after `+`; absent means `0`.
3. **Rest** — the remaining digit runs after the build number (semeru's
   `_openj9-0.48.0` tail), zero-padded like the version segments; only
   consulted when the first two parts are equal.

Consequences:

- A build number never collides with an extra version segment:
  `21.0.13+9 < 21.0.13.1+2`, `21+35 < 21.0.1+12`, `25.0.4+1 < 25.0.4.1`.
  Inputs without `+`, or with equal version-segment counts, compare exactly
  as before.
- `junction.semverLess` is a thin wrapper: it strips the distro / `jdk-`
  prefix and delegates. Do not re-introduce a second comparator for directory
  names.
- Distro-specific normalization is NOT part of the comparator. It belongs to
  the distro's ordering key (microsoft `17.35.1` ≈ `17.0.0`, semeru's legacy
  8 line `8uNNN-bNN_…` ≈ `8.0.NNN+NN_…`), applied by the provider before
  comparing remote "latest" candidates only. Local directory selection stays
  on the generic rule.
- Known limitation (unchanged, deliberately not special-cased): digits
  inside alphabetic tokens still take part in the split, so semeru's
  transitional `21.0.10+7` vs `21.0.10+7.1` pair sorts in reverse order
  (the `9` of `openj9` outranks the sub-build digit).

## Foojay profile contract (rule layer)

Applies to the profiles in `internal/provider/foojay` and to any distro added
on top of the Disco API. The parity gate (`TestParityOffline`, offline, against
`testdata/oracle`) enforces most of it mechanically.

- **`Classify` returns a reason, not a boolean.** `""` means accept; anything
  else is a known reason constant that MUST be listed in the profile's
  `Rejects`. Runtime drops `reasonUnknown` entries silently — a new upstream
  variant must not fail `jvm install 21` for everyone. Fixture tests fail on
  any `reasonUnknown` entry, so an upstream rename surfaces when fixtures are
  re-recorded, on the developer side.
- **Every recorded entry must be classifiable.** `TestClassifyFixtures` walks
  all list fixtures and asserts each entry is accepted or falls into a declared
  reason. Adding a reject reason without declaring it, or re-recording fixtures
  that contain an unclassified shape, fails the test.
- **Names come from list fields only** (`filename`, plus `java_version` for
  build numbers zulu / early liberica filenames lack). Never from `/ids`
  details (release tags): fetching `/ids` per package just to keep legacy's
  spelling is not worth it (decision 2026-12-05), which is why dragonwell
  (`21.0.13.1.14.2`, not `21.0.13.1.14+2`), kona rebuilds (`17.0.4.b2`, not
  `17.0.4.1`) and one semeru same-zip alias differ from legacy — the only
  exception to D1. `TestNamesNeedNoDetails` asserts the name set is identical
  with and without details. `java_version` and `distribution_version` are
  lossy on their own (trailing zeros dropped, 4th segment dropped): zulu only
  borrows the build number and cross-checks the version core against the
  filename.
- **A name that cannot be derived is an error** carrying the filename. Never
  guess, never fall back to a "close enough" form: directory names are the
  compatibility contract (D1).
- **Dedupe order for same-name entries**: profile `Prefer` hook → entry with an
  inline checksum → greater filename in natural order → smaller direct URL.
  `Resolve` must fetch `/ids` for every same-name entry before choosing;
  without details the rule degrades to filename order and may pick the entry
  without a checksum.
- **Checksum chain order is per profile.** A distro with a vendor sidecar goes
  sidecar-first: foojay's inline `checksum` is an index snapshot and goes stale
  after the vendor re-uploads a package (17 stale entries recorded on
  2026-12-05).
- **List requests carry no `javafx_bundled` parameter.** Variant filtering is
  done by filename in `Classify`; the server-side flag silently drops packages
  (15 liberica versions legacy can install).
- **Parity differences need evidence.** A diff outside the whitelists fails the
  test; a whitelist entry that is not hit also fails it (remove it when the
  difference is gone). After any rename, re-run the `roundtrip` capture stage.

### Runtime conventions (adapter)

Applies to `client.go` / `adapter.go` / `register.go`. The adapter implements
`provider.Provider` + `Configurable`; `register.go`'s `init()` creates one
instance per profile and registers it (the only implementation — the nine
per-vendor adapters were removed on 2026-12-05; "legacy" below means those,
as measured by the parity runs before the switch). `TestLayering` confines
`init` / `provider.Register` / the provider and checksum imports to
`adapter.go` and `register.go`; `TestRegisteredNames` pins the registry.

- **Checksum source chain: three failure classes, three destinations.**
  `resolveChecksum` walks the profile's `Checksum` chain and stops at the first
  hit. (1) *Miss* — the index has no entry, the field is absent: try the next
  source. (2) *Unavailable* — `checksum.ErrUnavailable` (network, non-2xx):
  also try the next source; a later hit makes it moot. (3) *Bad source* —
  `checksum.ErrBadSource` (over the size cap, unparseable, malformed index
  entry), an inline checksum whose algorithm contradicts the profile
  (`errInlineChecksumAlgo`), and unclassified errors (an unknown `format` in a
  profile declaration is a programming error): fail immediately, never degrade.
  Wrong content means the upstream or the address is wrong; degrading would
  hide it.
- **Unreachable is not "absent": tolerance does not apply.** When every source
  falls through, `TolerateMissingChecksum` (corretto, zulu) yields a
  checksum-less `Asset` only if *every* source explicitly missed. One
  unreachable source is enough to fail `Resolve` with an error wrapping
  `errNoChecksum` that names the unreachable sources. Rationale: corretto's
  chain is the official index alone; tolerating an unreachable index would turn
  an outage into unverified installs, even for the newest patch, where legacy
  errors. The adapter never prints — the notice is printed by `internal/jdk` at
  the verification step (`只核对了尺寸与 zip 结构` when `Size` is known and the
  size gate ran, `只核对了 zip 结构` otherwise; output is byte-identical to
  before when a checksum exists).
- **Same-name packages are chosen with details.** `Resolve` fetches `/ids` for
  every candidate of the name (exactly as many calls as there are entries under
  that name), then applies the same dedupe rule (`dedupeByName`) the list uses.
  Without details the rule degrades to filename order and may pick the entry
  without a checksum. `Available` / `LatestPatch` / `ListVersions` never call
  `/ids`.
- **An empty list for the architecture is an error, not an empty table.** When
  the profile's list has no entry for the configured arch, every entry point
  reports `errNoPackages`: `<DisplayName> 暂未提供 Windows <arch> 构建。\n
  可改用 temurin 或 microsoft: jvm install 21  /  jvm install microsoft@21`
  — same wording as legacy's `errNoWindowsARM64` (ARM64 is rendered as
  `ARM64 (aarch64)`). `available` must not silently render an empty table, and
  parity treats "both sides reject with this message" as not a violation.
- **`Resolve` routing: exact first, then the profile's loose spelling.** A pure
  major means latest-of-major (legacy semantics). Anything else is matched
  verbatim against the list names; only if that misses is the profile's
  optional `Loose *looseSpec` consulted — nothing else is tried:
  - `AliasPrefix` (temurin, temurin-ea: `jdk-`): strip the prefix and match the
    remainder verbatim. `jdk8u…` names are unaffected (they match exactly
    first).
  - `ShortTail` (semeru: `_openj9-`): `input + ShortTail` as a name prefix
    inside that major, exactly like legacy's short form. Exactly one hit is
    accepted; several hits are an error listing the candidates (newest first),
    zero hits falls through to "not found". Never pick one for the user.

  The loose path only selects an entry: the returned `ReleaseName` is always the
  rule-layer name, so the directory name never changes. A profile without
  `Loose` accepts nothing but exact names (`TestAdapterResolveLoose` asserts
  both the hits and the untouched distros). Not-found errors carry the install
  hint only when the major has other versions: `没有找到 <distro> 的 <input>
  版本 (最新是 <top>, 用 jvm install <distro>@<major> 装最新)`, otherwise
  `没有找到 <distro> 的 <input> 版本`.
- **Lists are memoized per process; failures are not.** Keyed by
  (arch, release_status, `version` parameter); a failed load is dropped from
  the memo so the next call retries. `temurin-ea` lists only per major and
  needs `WithGAMajors` with the **x64** GA list (EA probes max-GA + 1 / + 2; the
  aarch64 GA list is incomplete and must not be the source). External fetchers
  go through `checksumDeps` (runtime: `internal/checksum`; offline parity:
  fixture readers), so both run the same chain logic.

## Gotchas

- "No dot ⇒ pure major" is a **wrong** predicate (liberica `8u504+1` proved
  it: exact versions silently resolved to latest-of-major). Always all-digits.
- Loaded DLLs block both delete AND rename of a version dir (see uninstall
  messaging); unrelated to parsing but the same user-facing trap class.
- `CompareVersions`/`versionSegments` split on non-digits (plus the `+`
  split described in Comparison contract), so dot-less forms compare
  correctly already — never add provider-local comparison either.
- Directory names (`{distro}-{version}`) go through `junction.SplitDistro`
  first; `MajorOfVersion` does not know distro prefixes (`junction.MajorOf`
  composes the two).
