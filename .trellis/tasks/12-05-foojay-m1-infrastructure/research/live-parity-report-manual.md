# live 对拍的手写部分（2026-12-05）

结论与数字见 `live-parity-report.md`。这里只记过程里非自动生成的东西。

## 1. `parity_live_test.go` 在首次真跑时的四处修正

这个文件由子代理写出，只做过 `go vet -tags parity` 与人工走查。主会话第一次联网跑时暴露了下面几处，**都是测试文件自身的缺陷，适配器与规则层一行没动**：

1. **GA 的列表被按大版本重复收集。** `listForMajor` 对 GA 回的是整份列表（不分大版本），测试却对每个大版本各收一遍，第二个大版本起全部撞成「名字重复」。改成 GA 只收一次，EA 仍按大版本各收一次。
2. **graalvm 的 legacy 报错措辞不同被判成「未完成」。** 两边都是「该架构下没有 Windows 构建」的拒绝，但 legacy graalvm 写的是「官方未提供 Windows ARM64 … 构建 (仅 Linux/macOS 有 AArch64)」，判定函数只认「暂未提供 Windows」。补上这一种措辞。
3. **白名单内的不同包仍去比校验和。** zulu 的重建包两边本是两个不同的文件，校验和必然不同，却因此被记成违规（8 处）。校验和改为只在两边是同一个包时才比；镜像直链照比。
4. **给 `api.github.com` 的重复 GET 挂进程内记忆**（`memoGitHubTransport`）。legacy 的 semeru 每解析一个名字就重取一次同一大版本的 release 列表（dragonwell、kona 的 legacy 自带进程内缓存，semeru 没有），6 个不同的地址要占 200 多次 GitHub 额度，而未认证只有 60 次/小时。子代理为此加了分片（`JVM_PARITY_LIVE_SHARD=i/n`，仍可用），要跨三四个小时窗口；记忆之后一轮 13 次。只记 200 响应，其余原样透传，测试结束还原。

## 2. 环境上的两件事

- **GitHub 额度要走直连。** 本机默认的多出口代理，出口节点的额度被共用者用光（实测 0/60，刚重置就是 0）；`NO_PROXY=api.github.com` 直连是满的 60/60，但直连慢（三家 lists 档一轮约 5 分钟）。
- **必须带 `-run TestParityLive`。** `capture_test.go` 的 `TestParityCapture` 对它不认识的 `JVM_PARITY` 值是 `t.Fatalf`。

## 3. 主会话对子代理留的两个问题的确认

1. **temurin-ea 也声明 `jdk-` 别名**：同意。legacy 的 EA 适配器同样接受带前缀的输入，决定只点了 temurin 与 semeru，补上才对齐。
2. **LTS 标记不同只记录、不计违规**：同意。与离线对拍的 P1 一致。

## 4. 第 9 步「全量核对」的做法

按用户 2026-12-05 的决定（当天 token 超额），不派复核代理，由主会话用命令核对：`gofmt -l .` 为空、`go vet ./...`、`go vet -tags parity ./internal/provider/foojay/`、`go test -count=1 ./...`、`go test -race`（foojay、jdk、checksum）、`go build ./...`、`go list -deps .` 不含 foojay 与 internal/checksum（0）。错误文案（第 7 步）是把 `client.go` / `adapter.go` 的全部报错原文列出来对照 `design.md` §8 的表，没有另写「打印五种文案」的用例；各场景的错误路径由 `client_test.go` / `adapter_test.go` / `resolve_checksum_test.go` / `adapter_resolve_test.go` / `adapter_ea_test.go` 的 194 处断言覆盖。
