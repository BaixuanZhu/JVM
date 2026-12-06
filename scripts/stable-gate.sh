#!/usr/bin/env bash
# 正式版闸门: release.yml 在跑任何构建之前调用。正式 tag 只允许发在「验证通过的同版本
# 预发布」之后, 且两者之间只改了文档。
#
# 用法 (仓库根目录):
#   bash scripts/stable-gate.sh <正式 tag> [<用来比对的 ref>]
#     <正式 tag>          如 v0.19.0
#     [<用来比对的 ref>]  默认 HEAD; 本地自测时可换成别的提交或 tag
#
# 三项检查依次:
#   1. 同版本的预发布 tag (vX.Y.Z-*) 存在, 取版本号最高的那个
#   2. 预发布 tag → 正式 tag 只改了文档。动过别的文件, 说明预发布验证过的不是这份代码
#   3. 该预发布的发版 run 里, 「预发布验证」job 的结论是 success。job 名与 release.yml 里的
#      name 一致, 改名要两处同步; 对不上按未验证处理
set -euo pipefail

if [ $# -lt 1 ] || [ $# -gt 2 ]; then
    echo "用法: stable-gate.sh <正式 tag> [<用来比对的 ref>]" >&2
    exit 1
fi
stable="$1"
target="${2:-HEAD}"
fail() {
    echo "::error::$*" >&2
    exit 1
}

# ---- 1. 同版本的预发布 tag ----
rc_tag="$(git tag -l "${stable}-*" --sort=-v:refname | sed -n '1p')"
if [ -z "$rc_tag" ]; then
    fail "没有 ${stable} 的预发布 tag (${stable}-*)。先推一个预发布 tag (如 ${stable}-rc.1), 等它的验证通过后再打正式版。"
fi

# ---- 2. 预发布 → 正式版只改了文档 ----
# 白名单: 这些文件不影响发出去的包。其余路径一律算代码改动, 新增的构建输入默认落在
# 「需要重新打预发布」这一边。
allowed='^(CHANGELOG\.md|README(\.[A-Za-z-]+)?\.md|LICENSE|AGENTS\.md|docs/|\.trellis/)'
offending="$(git diff --name-only "$rc_tag" "$target" | grep -v -E "$allowed" || true)"
if [ -n "$offending" ]; then
    echo "::error::正式版相对预发布 ${rc_tag} 改了代码或构建相关的文件, 预发布验证过的不是这份代码。请重新打预发布 (${stable}-rc.N), 等验证通过后再打正式版。" >&2
    printf '%s\n' "$offending" | sed 's/^/    /' >&2
    exit 1
fi

# ---- 3. 预发布的验证通过 ----
# 按 tag 查发版 run, 再挑 headSha 等于该 tag 当前指向提交的那个 (tag 删了重推会有多个)。
rc_sha="$(git rev-parse "${rc_tag}^{commit}")"
runs="$(gh run list --workflow release.yml --branch "$rc_tag" --event push --limit 20 \
    --json databaseId,headSha --jq '.[] | [.databaseId,.headSha] | @tsv' | tr -d '\r')"
run_id="$(printf '%s\n' "$runs" | awk -v sha="$rc_sha" '$2 == sha { print $1; exit }' || true)"
if [ -z "$run_id" ]; then
    fail "找不到预发布 ${rc_tag} 的发版 run (release.yml), 它的包没有被验证过。请重新打预发布。"
fi
jobs="$(gh run view "$run_id" --json jobs --jq '.jobs[] | [.name,.conclusion] | @tsv' | tr -d '\r')"
if ! printf '%s\n' "$jobs" | grep -q -x -F "$(printf '预发布验证\tsuccess')"; then
    fail "预发布 ${rc_tag} 的「预发布验证」没有通过 (run ${run_id})。修好后重新打预发布, 等验证通过后再打正式版。"
fi

echo "正式版 ${stable}: 预发布 ${rc_tag} 已验证 (run ${run_id}), 两者之间只改了文档"
