package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFileVersionNormalization(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"2.0.2", "2.0.2.0"},
		{"1.5.0-rc.1", "1.5.0.0"},
		{"1.2.3.4", "1.2.3.4"},
		{"3", "3.0.0.0"},
	}
	for _, c := range cases {
		if got := fileVersion(c.in); got != c.want {
			t.Errorf("fileVersion(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRunGeneratesBothArchSyso(t *testing.T) {
	dir := t.TempDir()
	outPrefix := filepath.Join(dir, "version")
	iconPath := filepath.Join("..", "..", "assets", "icon.ico")

	// 预先放一个旧的 windres 产物, 验证 run 会顺手清掉
	legacy := outPrefix + ".syso"
	if err := os.WriteFile(legacy, []byte("legacy"), 0o600); err != nil {
		t.Fatalf("创建旧产物失败: %v", err)
	}

	if err := run("2.0.2", iconPath, outPrefix); err != nil {
		t.Fatalf("run 失败: %v", err)
	}
	if fileExists(legacy) {
		t.Error("旧的 version.syso 未被清理")
	}
	for _, arch := range []string{"amd64", "arm64"} {
		p := outPrefix + "_" + arch + ".syso"
		st, err := os.Stat(p)
		if err != nil || st.Size() == 0 {
			t.Errorf("缺少或为空的资源文件 %s (err=%v)", p, err)
		}
	}
}

func TestRunRejectsInvalidInput(t *testing.T) {
	dir := t.TempDir()
	outPrefix := filepath.Join(dir, "version")
	iconPath := filepath.Join("..", "..", "assets", "icon.ico")

	if err := run("not-a-version", iconPath, outPrefix); err == nil {
		t.Error("非法版本号应当报错")
	}
	if err := run("2.0.2", filepath.Join(dir, "missing.ico"), outPrefix); err == nil {
		t.Error("缺失图标文件应当报错")
	}
}
