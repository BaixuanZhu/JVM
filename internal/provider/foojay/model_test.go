package foojay

import (
	"strconv"
	"strings"
	"testing"
)

// 列表项样本取自 2026-12-04 的线上响应: 26 个字段里本工具只解码其中 12 个,
// 其余原样保留在样本里, 验证多出的字段不会导致解码失败。
const samplePackages = `{"result":[
 {"id":"20c86c3c642e377bbc4d0ca4d7cb8511","distribution":"temurin","filename":"OpenJDK21U-jdk_x64_windows_hotspot_21.0.13.1_2.zip",
  "jdk_version":21,"distribution_version":"21.0.13.1","java_version":"21.0.13.1+2","java_feature_version":21,
  "operating_system":"windows","architecture":"x64","archive_type":"zip","package_type":"jdk","javafx_bundled":false,
  "directly_downloadable":true,"lib_c_type":"c8","fpu":"d64","feature":[],"aqavit_certified":false,"aqavit_version":"",
  "tck_certified":false,"tck_version":"","free_use_in_production":true,"size":205447663,"release_status":"ga",
  "term_of_support":"lts","operating_system_name":"windows","major_version":21,"latest_build_available":false,
  "links":{"pkg_info_uri":"https://api.foojay.io/disco/v3.0/ids/20c86c3c642e377bbc4d0ca4d7cb8511"}},
 {"id":"a1b2c3d4e5f60718293a4b5c6d7e8f90","distribution":"zulu","filename":"zulu21.42.19-ca-jdk21.0.5-win_x64.zip",
  "java_version":"21.0.5","distribution_version":"21.42.19","release_status":"ga","term_of_support":"lts",
  "architecture":"x64","javafx_bundled":false,"latest_build_available":true,"size":0,"major_version":21}
],"message":""}`

const sampleDetail = `{"result":[{"filename":"OpenJDK21U-jdk_x64_windows_hotspot_21.0.13.1_2.zip",
 "direct_download_uri":"https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21.0.13.1%2B2/OpenJDK21U-jdk_x64_windows_hotspot_21.0.13.1_2.zip",
 "download_site_uri":"https://adoptium.net","signature_uri":"https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21.0.13.1%2B2/OpenJDK21U-jdk_x64_windows_hotspot_21.0.13.1_2.zip.sig",
 "checksum_uri":"https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21.0.13.1%2B2/OpenJDK21U-jdk_x64_windows_hotspot_21.0.13.1_2.zip.sha256.txt",
 "checksum":"bbebea1469996b276683c9299c227b294f85c847039c82633218186a4ad4fbf2","checksum_type":"sha256"}],"message":""}`

func TestDecodePackages(t *testing.T) {
	pkgs, err := decodePackages([]byte(samplePackages))
	if err != nil {
		t.Fatalf("decodePackages 失败: %v", err)
	}
	if len(pkgs) != 2 {
		t.Fatalf("条数 = %d, want 2", len(pkgs))
	}
	p := pkgs[0]
	if p.ID != "20c86c3c642e377bbc4d0ca4d7cb8511" {
		t.Errorf("ID = %q (id 是字符串, 不能被当成整数)", p.ID)
	}
	if p.Distribution != "temurin" || p.Filename != "OpenJDK21U-jdk_x64_windows_hotspot_21.0.13.1_2.zip" {
		t.Errorf("Distribution / Filename 异常: %q / %q", p.Distribution, p.Filename)
	}
	if p.MajorVersion != 21 {
		t.Errorf("MajorVersion = %d, want 21", p.MajorVersion)
	}
	if p.JavaVersion != "21.0.13.1+2" {
		t.Errorf("JavaVersion = %q (是字符串, 不是数组或数字)", p.JavaVersion)
	}
	if p.DistributionVersion != "21.0.13.1" || p.ReleaseStatus != "ga" || p.TermOfSupport != "lts" {
		t.Errorf("DistributionVersion / ReleaseStatus / TermOfSupport 异常: %q / %q / %q",
			p.DistributionVersion, p.ReleaseStatus, p.TermOfSupport)
	}
	if p.Architecture != "x64" || p.JavafxBundled || p.LatestBuildAvailable {
		t.Errorf("Architecture / JavafxBundled / LatestBuildAvailable 异常: %q / %v / %v",
			p.Architecture, p.JavafxBundled, p.LatestBuildAvailable)
	}
	if p.Size != 205447663 {
		t.Errorf("Size = %d, want 205447663", p.Size)
	}
	if pkgs[1].Distribution != "zulu" || !pkgs[1].LatestBuildAvailable || pkgs[1].Size != 0 {
		t.Errorf("第二条异常: %+v", pkgs[1])
	}
}

func TestDecodePackagesEmpty(t *testing.T) {
	// 空结果: result 是空数组, message 说明原因。应返回空切片且无错误。
	pkgs, err := decodePackages([]byte(`{"result": [], "message": "No package(s) found"}`))
	if err != nil {
		t.Fatalf("空结果不应报错: %v", err)
	}
	if len(pkgs) != 0 {
		t.Errorf("空结果应返回空切片, got %d 条", len(pkgs))
	}
	// result 为 null 同样按空处理
	pkgs, err = decodePackages([]byte(`{"result": null, "message": "No package(s) found"}`))
	if err != nil || len(pkgs) != 0 {
		t.Errorf("result 为 null: pkgs=%v err=%v, want 空且无错误", pkgs, err)
	}
}

func TestDecodePackagesBadInput(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{"不是 JSON", `<html>503</html>`, "解析 packages 响应"},
		{"id 是整数 (契约破坏)", `{"result":[{"id":123}]}`, "解析 packages 响应"},
		{"size 是字符串", `{"result":[{"id":"a","size":"123"}]}`, "解析 packages 响应"},
		{"result 不是数组", `{"result":{"a":1}}`, "解析 packages 响应"},
	}
	for _, c := range cases {
		if _, err := decodePackages([]byte(c.body)); err == nil || !strings.Contains(err.Error(), c.wantErr) {
			t.Errorf("%s: err = %v, want 含 %q", c.name, err, c.wantErr)
		}
	}
}

func TestDecodeDetail(t *testing.T) {
	d, err := decodeDetail([]byte(sampleDetail))
	if err != nil {
		t.Fatalf("decodeDetail 失败: %v", err)
	}
	if d.Filename != "OpenJDK21U-jdk_x64_windows_hotspot_21.0.13.1_2.zip" {
		t.Errorf("Filename = %q", d.Filename)
	}
	if !strings.HasPrefix(d.DirectDownloadURI, "https://github.com/adoptium/temurin21-binaries/releases/download/") {
		t.Errorf("DirectDownloadURI = %q", d.DirectDownloadURI)
	}
	wantSum := "bbebea1469996b276683c9299c227b294f85c847039c82633218186a4ad4fbf2"
	if d.Checksum != wantSum || d.ChecksumType != "sha256" || !strings.HasSuffix(d.ChecksumURI, ".zip.sha256.txt") {
		t.Errorf("校验和字段异常: %q / %q / %q", d.Checksum, d.ChecksumType, d.ChecksumURI)
	}
}

func TestDecodeDetailEmptyChecksum(t *testing.T) {
	// graalvm 的 archive 托管条目: checksum_type 写着 sha256, checksum 却是空串, 只有 checksum_uri。
	// 解码后 Checksum 必须是空串, 由调用方据此判断要去取旁路文件。
	d, err := decodeDetail([]byte(`{"result":[{"filename":"graalvm-jdk-21.0.12_windows-x64_bin.zip",
		"direct_download_uri":"https://download.oracle.com/graalvm/21/archive/graalvm-jdk-21.0.12_windows-x64_bin.zip",
		"checksum_uri":"https://download.oracle.com/graalvm/21/archive/graalvm-jdk-21.0.12_windows-x64_bin.zip.sha256",
		"checksum":"","checksum_type":"sha256"}],"message":""}`))
	if err != nil {
		t.Fatalf("decodeDetail 失败: %v", err)
	}
	if d.Checksum != "" || d.ChecksumType != "sha256" {
		t.Errorf("Checksum / ChecksumType = %q / %q, want \"\" / sha256", d.Checksum, d.ChecksumType)
	}
}

func TestDecodeDetailBadCount(t *testing.T) {
	cases := []struct {
		name, body string
		wantN      int
	}{
		{"空数组 (id 不存在)", `{"result":[],"message":"No package(s) found"}`, 0},
		{"null", `{"result":null,"message":""}`, 0},
		{"两个元素", `{"result":[{"filename":"a.zip"},{"filename":"b.zip"}]}`, 2},
	}
	for _, c := range cases {
		_, err := decodeDetail([]byte(c.body))
		wantMsg := "应恰好 1 个元素, 实际 " + strconv.Itoa(c.wantN)
		if err == nil || !strings.Contains(err.Error(), wantMsg) {
			t.Errorf("%s: err = %v, want 含 %q", c.name, err, wantMsg)
		}
	}
}
