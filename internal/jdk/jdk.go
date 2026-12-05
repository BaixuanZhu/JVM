// Package jdk 负责 JDK 的下载、校验、解压和安装 (发行版无关)。
//
// InstallVersion 按 VersionSpec 调 provider 适配器拿 Asset 元数据 (发行版细节
// 由适配器消化), 再交给 Install 完成取包 (缓存命中复用, 否则下载到缓存;
// 镜像优先, 无镜像则直连)、完整性校验 (SHA256/SHA1, 按 provider 提供;
// 没有校验和但 Size 已知的包改以 Asset.Size 核对字节数)、解压到数据面 versions/。
// 安装包 zip 留存缓存目录供重装复用。
// DownloadFile 是通用带进度下载, 被 upgrade 包复用。
package jdk

import (
	"archive/zip"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"jvm/internal/app"
	"jvm/internal/paths"
	"jvm/internal/provider"
)

// safeVersionDir 校验解压出的顶层目录名是否安全 (只允许字母数字._+-)
var safeVersionDir = regexp.MustCompile(`^[A-Za-z0-9._+\-]+$`)

// InstallVersion 按 spec 查询版本并安装。便捷封装: 调 provider.Resolve 拿到
// 已填好的 Asset (CDN/镜像 URL 都在适配器内化), 然后交给 Install。
//
// spec.Version 的格式由各 provider 自己解析 (ResolveReleaseName), 这里不预处理。
// provider 通过 provider.Get(spec.Distro) 由调用方传入。
func InstallVersion(p provider.Provider, spec app.VersionSpec) error {
	fmt.Printf("正在查询 %s %s ...\n", p.DisplayName(), spec.Version)
	asset, err := p.Resolve(spec)
	if err != nil {
		return err
	}
	return Install(asset, p.Name())
}

// InstallLocal 从本地 zip 包安装 (jvm install <distro@版本> <zip文件>,
// 内网/代理下手动下载的场景)。不走网络、不做远程校验和校验 (用户对自己的
// 文件负责), 目录命名与远程安装完全一致: {VersionsDir}/{spec.Distro}-{spec.Version}。
func InstallLocal(zipPath string, spec app.VersionSpec) error {
	if err := paths.EnsureDirs(); err != nil {
		return err
	}
	if !safeVersionDir.MatchString(spec.Version) {
		return fmt.Errorf("版本号含不安全字符: %s", spec.Version)
	}
	finalName := spec.Distro + "-" + spec.Version

	target := filepath.Join(paths.VersionsDir, finalName)
	if info, _ := os.Stat(target); info != nil && info.IsDir() {
		fmt.Printf("已安装 %s\n", finalName)
		fmt.Printf("   如需重装, 请先 jvm uninstall %s\n", finalName)
		return nil
	}

	info, err := os.Stat(zipPath)
	if err != nil || info.IsDir() {
		return fmt.Errorf("zip 文件不存在: %s", zipPath)
	}
	fmt.Printf("从本地包安装 %s\n", finalName)
	fmt.Printf("   源: %s (%.1f MB, 不做远程校验和校验)\n", zipPath, float64(info.Size())/1024/1024)

	// 读顶层目录。与 Install 不同, 失败不删用户的源文件。
	topFolder, err := readTopFolder(zipPath)
	if err != nil {
		return err
	}
	if topFolder == "" {
		return fmt.Errorf("zip 内未找到顶层目录")
	}
	if !safeVersionDir.MatchString(topFolder) {
		return fmt.Errorf("zip 顶层目录名不安全, 已中止: %s", topFolder)
	}

	if err := extractAndPlace(zipPath, topFolder, finalName); err != nil {
		return err
	}

	fmt.Printf("\n安装完成: %s\n", finalName)
	fmt.Printf("   运行 `jvm use %s@%s` 来切换到这个版本\n", spec.Distro, spec.Version)
	return nil
}

// Asset 没有校验和时, 校验那一步打印的提示 (替换掉"校验 ... 通过"): 说清楚没有做完整性校验, 以及
// 实际核对过的只有什么。括号里按实际情况写 (见 noChecksumNotice): 尺寸已知的包下载后走过尺寸闸门,
// 尺寸未知的只剩 zip 结构检查。两者都防不了篡改, 文案里不说满。
const (
	noChecksumNoticeWithSize = "没有官方校验和，跳过完整性校验（只核对了尺寸与 zip 结构）"
	noChecksumNoticeBare     = "没有官方校验和，跳过完整性校验（只核对了 zip 结构）"
)

// noChecksumNotice 返回没有校验和的 Asset 在校验那一步应打印的提示: 以尺寸为闸门的包
// (needsSizeGate: Size 已知) 核对过字节数, 其余只核对过 zip 结构。
func noChecksumNotice(asset *app.Asset) string {
	if needsSizeGate(asset) {
		return noChecksumNoticeWithSize
	}
	return noChecksumNoticeBare
}

// Install 下载并安装一个已查好的 Asset (发行版无关)。
//
// name 是发行版标识 (用作目录命名前缀和文案), 通常传 asset.Distro;
// 单独传参是为了让调用方在目录命名上不被 asset.Distro 绑死。
//
// 流程: 检查已装 → 取包 (缓存命中直接用, 否则下载到缓存; MirrorURL 非空走
// 双源, 否则直连 ZipURL) → 尺寸闸门 (仅没有校验和且 Size 已知的包, 见 sizeGate)
// → SHA256 校验 → 解压 → 原子替换到
// {dataRoot}/versions/{name}-{ReleaseName}。安装包 zip 留在缓存目录
// ({dataRoot}/cache/{finalName}.zip), 卸载后重装同版本免重新下载。
//
// 镜像: 动手之前先 HEAD 探测 (mirrorUnusable), 探测不通直接走官方源; 镜像下来的文件内容不对 (zip 结构坏、
// 校验和不对) 时删掉、改从官方源重下一次再核对一遍, 两边都不对才报错 (verifyZip)。
func Install(asset *app.Asset, name string) error {
	if err := paths.EnsureDirs(); err != nil {
		return err
	}

	// 最终目录名: {distro}-{ReleaseName}。ReleaseName 由 provider 用 ShortSemver 产出,
	// 与 available/list/use/uninstall 完全对齐。name 默认取 asset.Distro。
	if name == "" {
		name = asset.Distro
	}
	finalName := name + "-" + asset.ReleaseName

	// 检查这个版本是否已装过 (按最终目录名精确判断)
	target := filepath.Join(paths.VersionsDir, finalName)
	if info, _ := os.Stat(target); info != nil && info.IsDir() {
		fmt.Printf("已安装 %s\n", finalName)
		fmt.Printf("   如需重装, 请先 jvm uninstall %s\n", finalName)
		return nil
	}

	// 缓存文件以最终目录名命名: 镜像/官方双源内容一致 (校验和相同), 同键复用。
	// cmd/cache_zip.go 的 cacheZipPath 按此约定反向定位 (卸载/升级联动清理缓存), 改命名须两处同步。
	cacheFile := filepath.Join(paths.CacheDir, finalName+".zip")
	fromMirror := false // 这次的缓存文件是不是刚从镜像下来的 (是的话内容不对还可以回退官方源)

	if cacheHit(cacheFile, asset) {
		fmt.Printf("将安装 %s %s\n", name, asset.Semver)
		fmt.Println("命中下载缓存, 跳过下载:", filepath.Base(cacheFile))
	} else {
		// Size 已知时 "大小约 X MB" 直接取元数据, 不再对官方直链发 HEAD (镜像可用时
		// 也就不必先去碰官方源); 未知 (Size <= 0) 时照旧探测。
		var sizeMB float64
		if asset.Size > 0 {
			sizeMB = float64(asset.Size) / 1024 / 1024
		} else {
			sizeMB = remoteSizeMB(asset.ZipURL)
		}
		fmt.Printf("将安装 %s %s\n", name, asset.Semver)
		if sizeMB > 0 {
			fmt.Printf("   大小约 %.1f MB\n", sizeMB)
		}

		// 下载: Asset.MirrorURL 非空 → 镜像优先, 失败回退官方; 否则直连官方。
		// (镜像/CDN 直链的解析已由 provider 适配器内化填入 asset, 这里只消费。
		// 下载直接落到缓存路径, DownloadFile 的 .part→rename 语义保证只有完整
		// 下载成功后才会出现最终 zip 文件。没有校验和且 Size 已知的包在每个源
		// 下载完后还要过一道尺寸闸门, 见 sizeGate。)
		fmt.Print("解析下载地址...\n")
		if asset.MirrorURL != "" {
			var err error
			if fromMirror, err = downloadWithFallback(cacheFile, asset); err != nil {
				return fmt.Errorf("下载失败: %w", err)
			}
		} else {
			fmt.Print("下载 (无国内镜像, 直连官方源)...\n")
			if err := downloadOfficial(cacheFile, asset); err != nil {
				return fmt.Errorf("下载失败: %w", err)
			}
		}
		fmt.Println("下载完成")
	}
	zipPath := cacheFile

	topFolder, err := verifyZip(zipPath, asset)
	if err != nil && fromMirror {
		// 镜像下来的文件内容不对 (zip 结构坏、校验和不对): 清华上的文件损坏或被换过时, 官方源上的多半
		// 是好的。删掉后改从官方源重下一次再核对一遍, 两边都不对才报错。缓存命中的文件不认来源, 不走这条。
		fmt.Printf("\n镜像下载的文件有问题 (%s), 回退官方源重新下载...\n", strings.SplitN(err.Error(), "\n", 2)[0])
		removeDownload(zipPath)
		if err = downloadOfficial(zipPath, asset); err != nil {
			return fmt.Errorf("下载失败: %w", err)
		}
		fmt.Println("下载完成")
		topFolder, err = verifyZip(zipPath, asset)
	}
	if err != nil {
		return err
	}
	if asset.Checksum == "" {
		// 没有官方校验和 (Corretto 的历史版本、zulu 的部分老版本): verifyZip 不算摘要, 也不打印"校验 ... 通过"——
		// 那一行在无校验和时什么都没比对, 会让人以为校验过了。这时只剩前面的尺寸闸门 (Size 已知时) 与
		// zip 结构检查, 都防不了篡改, 文案里不说满: 核对过什么就写什么。
		fmt.Println(noChecksumNotice(asset))
	}

	// 有校验和的包以校验和为准, 不设尺寸闸门 (理由见 needsSizeGate): 元数据里的
	// 尺寸与实际不符时, 校验和已经证明文件没问题, 只提示一行。缓存命中与刚下载的
	// 文件同样对待, 两种来源都可能带着过期的尺寸。
	if asset.Checksum != "" && asset.Size > 0 {
		if info, statErr := os.Stat(zipPath); statErr == nil && info.Size() != asset.Size {
			fmt.Printf("尺寸与元数据不符 (期望 %d 字节, 实际 %d 字节), 校验和一致\n", asset.Size, info.Size())
		}
	}

	// 解压 (先解到临时目录, 成功后原子替换, 避免半解压状态 / 文件占用)。
	// 解压/落位失败保留缓存 zip (内容已校验过, 是好的, 重试不该重新下载)。
	if err := extractAndPlace(zipPath, topFolder, finalName); err != nil {
		return err
	}

	fmt.Printf("\n安装完成: %s\n", finalName)
	fmt.Printf("   运行 `jvm use %s` 来切换到这个版本\n", app.UseTarget(asset.Distro, asset.Major))
	return nil
}

// verifyZip 是下载之后、解压之前的内容核对: 先看 zip 结构 (顶层目录名要读得出、要安全), 再比校验和
// (asset 没有校验和时跳过, 不算摘要, 提示由调用方打印)。失败说明 zip 内容可疑 (下载损坏、镜像文件被换过),
// 这里已经删掉缓存文件; 调用方拿到错误可以直接上报, 也可以换一个源重下 (Install 对镜像下来的文件就是这样做的)。
func verifyZip(zipPath string, asset *app.Asset) (string, error) {
	topFolder, err := readTopFolder(zipPath)
	if err == nil && topFolder == "" {
		err = fmt.Errorf("zip 内未找到顶层目录")
	}
	if err == nil && !safeVersionDir.MatchString(topFolder) {
		err = fmt.Errorf("zip 顶层目录名不安全, 已中止: %s", topFolder)
	}
	if err != nil {
		os.Remove(zipPath)
		return "", err
	}
	if asset.Checksum != "" {
		algo := asset.ChecksumAlgo
		if algo == "" {
			algo = "sha256"
		}
		fmt.Printf("校验 %s... ", strings.ToUpper(algo))
		got, err := fileHash(zipPath, algo)
		if err != nil {
			os.Remove(zipPath)
			return "", err
		}
		if got != asset.Checksum {
			os.Remove(zipPath)
			return "", fmt.Errorf("校验失败 (%s)\n   期望: %s\n   实际: %s", algo, asset.Checksum, got)
		}
		fmt.Println("通过")
	}
	return topFolder, nil
}

// extractAndPlace 解压并原子落位: 先解到临时目录, 再把 zip 内顶层目录
// (topFolder, 发行版原始命名如 jdk-21.0.12+8) 重命名归一化为最终目录名
// ({distro}-{ReleaseName})。被远程 Install 与本地 InstallLocal 共用。
func extractAndPlace(zipPath, topFolder, finalName string) error {
	fmt.Print("解压中... ")
	tmpExtract := filepath.Join(paths.Root, ".tmp-extract-"+topFolder)
	os.RemoveAll(tmpExtract)
	if err := unzipTo(zipPath, tmpExtract); err != nil {
		os.RemoveAll(tmpExtract)
		return fmt.Errorf("解压失败: %w", err)
	}
	extractedDir := filepath.Join(tmpExtract, topFolder) // zip 内原始目录名
	finalDir := filepath.Join(paths.VersionsDir, finalName)
	if _, err := os.Stat(finalDir); err == nil {
		os.RemoveAll(finalDir) // 重装场景
	}
	if err := os.Rename(extractedDir, finalDir); err != nil {
		os.RemoveAll(tmpExtract)
		return fmt.Errorf("移动解压目录失败: %w", err)
	}
	os.RemoveAll(tmpExtract)
	fmt.Println("完成")

	if _, err := os.Stat(finalDir); err != nil {
		return fmt.Errorf("解压后未找到 %s: %w", finalName, err)
	}
	return nil
}

// cacheHit 判断缓存文件是否可直接复用: 文件存在且非空 (DownloadFile 只在
// 完整下载成功后才 rename 出最终文件, 存在即完整), 且校验和匹配
// (asset 未提供校验和时跳过内容比对)。
// 没有校验和但 Size 已知的包改核对字节数 (与下载后的 sizeGate 是同一道闸门):
// 没有校验和可比, 这是缓存路径上唯一的完整性闸门, 缓存里的文件若是截断的、
// 字节数对不上的, 视为未命中、重新下载 (字节数相同的被换包发现不了, 防不了篡改)。
func cacheHit(file string, asset *app.Asset) bool {
	info, err := os.Stat(file)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return false
	}
	if asset.Checksum == "" {
		// Size 未知 (<= 0) 时保持原行为: 存在非空即命中。
		return !needsSizeGate(asset) || info.Size() == asset.Size
	}
	algo := asset.ChecksumAlgo
	if algo == "" {
		algo = "sha256"
	}
	got, err := fileHash(file, algo)
	return err == nil && got == asset.Checksum
}

// remoteSizeMB 用 HEAD 请求拿文件大小 (MB); 失败返回 0
func remoteSizeMB(url string) float64 {
	req, err := http.NewRequest("HEAD", url, nil)
	if err != nil {
		return 0
	}
	req.Header.Set("User-Agent", app.UserAgent())
	resp, err := app.HTTPClient.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.ContentLength > 0 {
		return float64(resp.ContentLength) / 1024 / 1024
	}
	return 0
}

// downloadWithFallback 优先用镜像源, 不可用或失败则回退到官方源; 返回落位的文件是不是来自镜像。
// 续传模式下镜像→官方切换时保留 .part (两者内容一致, SHA256 相同, 可继续续传)。
// 镜像文件没过尺寸闸门是例外: 那份内容可疑, 最终文件与 .part 都已被 sizeGate 删除,
// 官方源从头下载。
func downloadWithFallback(dest string, asset *app.Asset) (fromMirror bool, err error) {
	fmt.Print("尝试国内镜像...\n")
	switch why := mirrorUnusable(asset.MirrorURL, asset); {
	case why != "":
		fmt.Printf("镜像不可用 (%s), 直连官方源 (可能较慢)...\n", why)
	default:
		if err = download(asset.MirrorURL, dest); err != nil {
			fmt.Print("国内镜像失败, 回退到官方源 (可能较慢)...\n")
		} else if err = sizeGate(dest, asset); err != nil {
			fmt.Printf("镜像%s, 回退官方源...\n", err)
		} else {
			return true, nil
		}
	}
	return false, downloadOfficial(dest, asset)
}

// mirrorUnusable 探测镜像上的安装包能不能用 (一次 HEAD): 能用返回空串, 否则返回原因。
// 三个条件都满足才算能用: 状态码 2xx; Content-Type 不是 text/html (镜像站点对不存在的路径
// 常回一个 200 的网页); 响应给了 Content-Length、元数据又知道尺寸 (Asset.Size) 时两者相等。
// 探测本身失败 (连不上、超时) 也按不可用处理。宁可多走一次官方源, 不把可疑的文件下回来。
func mirrorUnusable(url string, asset *app.Asset) string {
	req, err := http.NewRequest("HEAD", url, nil)
	if err != nil {
		return "地址无效"
	}
	req.Header.Set("User-Agent", app.UserAgent())
	resp, err := app.HTTPClient.Do(req)
	if err != nil {
		return "连不上"
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	if ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type"))); strings.HasPrefix(ct, "text/html") {
		return "返回的是网页"
	}
	if asset.Size > 0 && resp.ContentLength > 0 && resp.ContentLength != asset.Size {
		return fmt.Sprintf("文件大小 %d 与元数据记载的 %d 不符", resp.ContentLength, asset.Size)
	}
	return ""
}

// downloadOfficial 从官方直链 (asset.ZipURL) 下载到 dest, 完成后过尺寸闸门。
// 直连与镜像回退两个入口共用, 官方源只走这一处, 闸门不会漏。
func downloadOfficial(dest string, asset *app.Asset) error {
	if err := download(asset.ZipURL, dest); err != nil {
		return err
	}
	if err := sizeGate(dest, asset); err != nil {
		// 官方源的包也没过闸门, 多半是元数据里的尺寸过期了。这类包没有校验和可比, 远程安装
		// 对这一个版本会一直失败, 所以给一条出路: 本地包安装 (InstallLocal) 不核对尺寸。
		fmt.Printf("官方源的安装包没通过尺寸核对, 元数据记载的尺寸可能已过期。"+
			"可手动下载安装包后本地安装: jvm install %s <zip文件>\n", localInstallTarget(asset))
		return err
	}
	return nil
}

// localInstallTarget 是本地包安装命令里的版本参数 ("[distro@]版本"), 默认发行版省略前缀
// (与 UseTarget 同一口径)。
func localInstallTarget(asset *app.Asset) string {
	if asset.Distro == "" || asset.Distro == app.DefaultDistro {
		return asset.ReleaseName
	}
	return asset.Distro + "@" + asset.ReleaseName
}

// sizeGate 是尺寸闸门: 只对 needsSizeGate 的包生效, 核对刚下载落位的文件字节数
// 等于 asset.Size。不符时删除最终文件与 .part 并返回带期望/实际字节数的错误,
// 调用方据此不再往下走 (来自镜像 → 回退官方源; 来自官方 → 报错, 不进入解压)。
// 无需核对或相符时返回 nil。
//
// 只核对最终文件, 不核对 .part: .part 本来就是半截。DownloadFile 续传完成、把 .part
// 改名成最终文件之后才会走到这里, 所以首传与续传不必区分。
func sizeGate(dest string, asset *app.Asset) error {
	if !needsSizeGate(asset) {
		return nil
	}
	info, err := os.Stat(dest)
	if err != nil {
		return fmt.Errorf("读取下载文件大小失败: %w", err)
	}
	if info.Size() == asset.Size {
		return nil
	}
	removeDownload(dest)
	return fmt.Errorf("文件尺寸不符 (期望 %d 字节, 实际 %d 字节)", asset.Size, info.Size())
}

// needsSizeGate 报告是否以 asset.Size 作为下载后的硬闸门: 仅当包没有校验和
// (Checksum 为空) 且尺寸已知 (Size > 0)。这类包 (Corretto 的历史版本、zulu 的部分
// 老版本) 没有别的完整性依据, 字节数核对是唯一的主动护栏 (防截断与损坏, 防不了篡改)。
//
// 有校验和的包以校验和为准, 不设这道闸门: 元数据里的尺寸会过期 (厂商重传包后
// 字节数变了, 而 foojay 的索引不更新), 不能让一个可能过期的字段把校验和通过的
// 合法包拦在外面。
func needsSizeGate(asset *app.Asset) bool {
	return asset.Checksum == "" && asset.Size > 0
}

// removeDownload 删除一次下载留下的最终文件与续传分片 .part (不存在时忽略)。
// 用在下载内容可疑的时候, 不留给下一次续传或缓存命中。
func removeDownload(dest string) {
	os.Remove(dest)
	os.Remove(dest + ".part")
}

// download 是 jdk 包内部的统一下载入口: 3 次重试 + 断点续传。
// 收敛 downloadWithFallback 和直连两处的下载调用, 避免 options 散落。
func download(url, dest string) error {
	return DownloadFile(url, dest, WithRetries(3), WithResume(true))
}

// DownloadOption 配置 DownloadFile 的行为 (重试次数、是否断点续传)。
// 采用 functional options 模式, 让现有零参调用方 (如 upgrade 包) 无需改动。
type DownloadOption func(*downloadConfig)

type downloadConfig struct {
	retries int  // 瞬时错误重试次数 (0 = 不重试)
	resume  bool // 是否启用断点续传
}

// WithRetries 设置瞬时错误重试次数。
func WithRetries(n int) DownloadOption {
	return func(c *downloadConfig) { c.retries = n }
}

// WithResume 启用断点续传: 下载中断后保留 .part, 下次从断点继续。
func WithResume(b bool) DownloadOption {
	return func(c *downloadConfig) { c.resume = b }
}

// DownloadFile 从 url 下载到 dest, 带进度百分比显示。
// 导出以供 upgrade 包复用 (下载自更新 zip)。
//
// 续传 (resume=true) 时, 数据写入 dest+".part", 成功后原子 rename 为 dest,
// 失败保留 .part 供下次续传; 故调用方拿到的 dest 永远是完整文件, 无需感知续传。
// 续传依赖服务端支持 Range 请求 (响应 206); 不支持时自动回退全量下载。
func DownloadFile(url, dest string, opts ...DownloadOption) error {
	cfg := downloadConfig{}
	for _, opt := range opts {
		opt(&cfg)
	}

	// resume 模式下用 .part 作临时文件; 非 resume 直接写 dest。
	// 重试循环: 瞬时错误 (网络/5xx/停滞看门狗) 最多 cfg.retries 次, 指数退避。
	var lastErr error
	for attempt := 0; attempt <= cfg.retries; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(1<<(attempt-1)) * time.Second // 1s, 2s, 4s...
			if cfg.resume {
				fmt.Printf("下载中断/停滞, %v 后重试 (断点续传)...\n", backoff)
			} else {
				fmt.Printf("下载中断/停滞, %v 后重试...\n", backoff)
			}
			time.Sleep(backoff)
		}
		lastErr = downloadOnce(url, dest, cfg.resume)
		if lastErr == nil {
			return nil
		}
	}
	return lastErr
}

// downloadStallTimeout 是下载停滞看门狗的阈值: 距最后一次收到数据超过该时长
// 即 cancel 本次请求 (计入可重试错误, .part 保留续传)。包级 var 便于测试调小。
// DownloadClient 不设整体超时 (大文件不能一刀切), 原先连接半死 (不断开但不再
// 传数据) 会让 io.Copy 永久挂起, 看门狗把这种情况转成一次可重试失败。
var downloadStallTimeout = 30 * time.Second

// downloadOnce 执行一次下载尝试。
// resume=true 时探测 .part 已有大小, 发 Range 请求续传; 失败保留 .part。
func downloadOnce(url, dest string, resume bool) error {
	partPath := dest
	offset := int64(0)

	if resume {
		partPath = dest + ".part"
		if info, err := os.Stat(partPath); err == nil {
			offset = info.Size() // 已下载的部分, 从此处续
		}
	}

	// ctx 供停滞看门狗剪断挂起的读 (见 downloadStallTimeout)。
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", app.UserAgent())
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}

	// 计时器在请求发出前武装, 每读到数据在下方的读循环里 Reset;
	// 回调只调 cancel (幂等并发安全), 与 Reset 分属不同 goroutine 是
	// AfterFunc 计时器的合法用法。
	timer := time.AfterFunc(downloadStallTimeout, cancel)

	resp, err := app.DownloadClient.Do(req)
	if err != nil {
		return err // 网络错误 (可重试)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusOK:
		// 全量响应: 服务端不支持 Range 或首次请求。从头写, 丢弃已有 .part。
		offset = 0
	case resp.StatusCode == http.StatusPartialContent:
		// 续传响应, offset 保持。若之前不是续传请求却收到 206, 视为异常。
		if offset == 0 {
			return fmt.Errorf("意外的 206 响应 (未请求 Range)")
		}
	default:
		// 4xx 不重试 (客户端错误, 重试无意义); 5xx 可重试。
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	// 打开文件: 续传时追加写, 全量时覆盖写。
	flags := os.O_CREATE | os.O_WRONLY
	if offset > 0 {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	out, err := os.OpenFile(partPath, flags, 0o644)
	if err != nil {
		return err
	}

	// 写入数据; 走 progressReader 显示进度。
	// 注意: out 必须在 rename 前 Close —— Windows 不允许 rename 仍打开的文件,
	// 故不用 defer, 而是显式关闭并处理错误。
	//
	// total (完整文件大小) 的确定优先级:
	//  1. 206 响应的 Content-Range 头 (最可靠, 如 "bytes 131072-262143/262144");
	//  2. offset + resp.ContentLength (200 响应或 ContentLength 已知时);
	//  3. 0 = 未知, 不显示进度百分比。
	total := resolveTotalSize(resp, offset)
	writeErr := func() error {
		defer out.Close()
		defer timer.Stop()
		var body io.Reader = resp.Body
		if total > 0 {
			pr := newProgressReader(resp.Body, total, offset)
			defer pr.Close()
			body = pr
		}
		// 手写读循环替代 io.Copy: 每读到数据重置停滞计时器, 无进度超时即由
		// AfterFunc 回调 cancel → Read 以 context.Canceled 返回, 计入可重试
		// 错误。total 未知 (无 progressReader) 时同样受看门狗保护。
		buf := make([]byte, 32*1024)
		for {
			n, rerr := body.Read(buf)
			if n > 0 {
				timer.Reset(downloadStallTimeout)
				if _, werr := out.Write(buf[:n]); werr != nil {
					return werr
				}
			}
			if rerr != nil {
				if rerr == io.EOF {
					return nil
				}
				return rerr
			}
		}
	}()
	if writeErr != nil {
		return writeErr // 写入错误 (可重试, .part 已保留)
	}

	// 续传模式: 完成后原子 rename .part → dest (此时 out 已 Close)。
	if resume {
		if err := os.Rename(partPath, dest); err != nil {
			return err
		}
	}
	return nil
}

// resolveTotalSize 推算完整文件大小, 用于进度条显示。
//
// 206 续传响应里 resp.ContentLength 常为 -1 (服务端用 chunked 编码),
// 直接 offset + ContentLength 会算错 (出现 >100% 的进度条)。故优先从
// Content-Range 头解析完整大小; 解析失败回退到 offset + ContentLength;
// 仍未知 (返回 0) 则不显示百分比。
func resolveTotalSize(resp *http.Response, offset int64) int64 {
	// 206: 优先从 Content-Range 头解析完整大小。
	// 格式 "bytes 131072-262143/262144", 末段是完整文件大小。
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		if i := strings.LastIndexByte(cr, '/'); i >= 0 {
			if n, err := strconv.ParseInt(cr[i+1:], 10, 64); err == nil && n > 0 {
				return n
			}
		}
	}
	// 回退: offset + 本次 ContentLength (200 响应 offset=0 时即 ContentLength)。
	if resp.ContentLength > 0 {
		return offset + resp.ContentLength
	}
	return 0 // 未知, 不显示进度
}

// progressReader 包装 io.ReadCloser, 定期打印下载进度。
// offset 是续传时已有的字节数 (用于把进度条对齐到整体进度)。
type progressReader struct {
	reader    io.ReadCloser
	total     int64
	received  int64
	lastPrint int64
}

func newProgressReader(r io.ReadCloser, total, offset int64) *progressReader {
	return &progressReader{reader: r, total: total, received: offset, lastPrint: offset}
}

func (p *progressReader) Close() error { return p.reader.Close() }

func (p *progressReader) Read(buf []byte) (int, error) {
	n, err := p.reader.Read(buf)
	p.received += int64(n)
	step := p.total / 20
	if step == 0 {
		step = 1
	}
	if p.received-p.lastPrint >= step || (err != nil && p.received > p.lastPrint) {
		pct := p.received * 100 / p.total
		fmt.Printf("\r下载中... %d%% (%.1f / %.1f MB)   ",
			pct, float64(p.received)/1024/1024, float64(p.total)/1024/1024)
		p.lastPrint = p.received
	}
	return n, err
}

// fileHash 计算文件的哈希 (十六进制小写), 按 algo 选择算法:
// "sha1" (含 "sha-1") 用 SHA-1, "md5" 用 MD5, 其余 (空串/"sha256"/未知) 一律
// 用 SHA-256。算法选择跟随厂商官方供给取最强 (liberica 仅 sha1、kona 索引
// 滞后期仅 md5 的先例), 均强于无校验。
// 流式读取, 不全量载入内存, 适合大 JDK zip。
func fileHash(path, algo string) (string, error) {
	var h hash.Hash
	switch strings.ToLower(strings.TrimSpace(algo)) {
	case "sha1", "sha-1":
		h = sha1.New()
	case "md5", "md5-sum":
		h = md5.New()
	default: // "" / "sha256" / 未知 → 一律 SHA-256
		h = sha256.New()
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// readTopFolder 打开 zip, 返回第一个条目路径里的顶层目录名 (不含 /)
func readTopFolder(zipPath string) (string, error) {
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", err
	}
	defer reader.Close()
	for _, f := range reader.File {
		if i := strings.IndexByte(f.Name, '/'); i > 0 {
			return f.Name[:i], nil
		}
	}
	return "", nil
}

// unzipTo 把 zip 解压到目标目录
func unzipTo(zipPath, dest string) error {
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer reader.Close()
	for _, f := range reader.File {
		if err := extractZipFile(f, dest); err != nil {
			return err
		}
	}
	return nil
}

// extractZipFile 解压 zip 里的单个条目 (带 zip-slip 防护)
func extractZipFile(f *zip.File, dest string) error {
	name := filepath.FromSlash(f.Name)
	destPath := filepath.Join(dest, name)
	cleanDest := filepath.Clean(dest)
	if !strings.HasPrefix(filepath.Clean(destPath), cleanDest+string(os.PathSeparator)) {
		return fmt.Errorf("非法路径 (zip slip 拦截): %s", f.Name)
	}
	if f.FileInfo().IsDir() {
		return os.MkdirAll(destPath, 0o755)
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return err
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := os.OpenFile(destPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, f.Mode())
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, rc)
	return err
}
