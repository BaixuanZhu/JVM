package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"
)

// TestAppIconICO 校验图标源文件 installer/jvm.ico 的 ICO 头、必需尺寸与内嵌图像数据。
func TestAppIconICO(t *testing.T) {
	data, err := os.ReadFile("installer/jvm.ico")
	if err != nil {
		t.Fatalf("读取 installer/jvm.ico 失败: %v", err)
	}
	if len(data) < 6 {
		t.Fatalf("图标文件过短: %d 字节", len(data))
	}
	if got := binary.LittleEndian.Uint16(data[0:2]); got != 0 {
		t.Errorf("ICO reserved = %d, want 0", got)
	}
	if got := binary.LittleEndian.Uint16(data[2:4]); got != 1 {
		t.Errorf("ICO type = %d, want 1 (icon)", got)
	}
	count := int(binary.LittleEndian.Uint16(data[4:6]))
	if count == 0 {
		t.Fatal("ICO 不含任何图像条目")
	}
	dirEnd := 6 + 16*count
	if len(data) < dirEnd {
		t.Fatalf("ICO 目录被截断: count=%d len=%d", count, len(data))
	}

	sizes := map[int]bool{}
	for i := 0; i < count; i++ {
		entry := data[6+16*i : dirEnd]
		w, h := int(entry[0]), int(entry[1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		if w != h {
			t.Errorf("第 %d 个条目不是正方形: %dx%d", i, w, h)
		}
		size := int(binary.LittleEndian.Uint32(entry[8:12]))
		off := int(binary.LittleEndian.Uint32(entry[12:16]))
		if size == 0 || off < dirEnd || off > len(data) || size > len(data)-off {
			t.Errorf("第 %d 个条目 (%dx%d) 数据范围非法: offset=%d size=%d fileLen=%d",
				i, w, h, off, size, len(data))
			continue
		}
		payload := data[off : off+size]
		isPNG := bytes.HasPrefix(payload, []byte("\x89PNG\r\n\x1a\n"))
		isDIB := len(payload) >= 40 && binary.LittleEndian.Uint32(payload[0:4]) == 40
		if !isPNG && !isDIB {
			t.Errorf("第 %d 个条目 (%dx%d) 图像数据既不是 PNG 也不是 DIB", i, w, h)
		}
		sizes[w] = true
	}
	for _, want := range []int{16, 24, 32, 48, 256} {
		if !sizes[want] {
			t.Errorf("ICO 缺少 %d×%d 尺寸", want, want)
		}
	}
}

// TestIconResourceObjects 校验根目录的 COFF 资源对象存在、机器类型匹配目标架构且含 .rsrc 节。
func TestIconResourceObjects(t *testing.T) {
	tests := []struct {
		arch    string
		machine uint16
	}{
		{"amd64", 0x8664},
		{"arm64", 0xaa64},
	}
	for _, tt := range tests {
		t.Run(tt.arch, func(t *testing.T) {
			data, err := os.ReadFile("rsrc_windows_" + tt.arch + ".syso")
			if err != nil {
				t.Fatalf("读取资源对象失败: %v", err)
			}
			if len(data) < 20 {
				t.Fatalf("COFF 头被截断: %d 字节", len(data))
			}
			if got := binary.LittleEndian.Uint16(data[0:2]); got != tt.machine {
				t.Errorf("COFF Machine = 0x%04x, want 0x%04x", got, tt.machine)
			}
			nsec := int(binary.LittleEndian.Uint16(data[2:4]))
			optSize := int(binary.LittleEndian.Uint16(data[16:18]))
			sectOff := 20 + optSize
			if len(data) < sectOff+40*nsec {
				t.Fatalf("COFF 节表被截断: sections=%d len=%d", nsec, len(data))
			}
			found := false
			for i := 0; i < nsec; i++ {
				name := data[sectOff+40*i : sectOff+40*i+8]
				if bytes.HasPrefix(name, []byte(".rsrc")) {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("资源对象不含 .rsrc 节")
			}
		})
	}
}
