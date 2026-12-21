package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"
)

func TestFileVersionParsing(t *testing.T) {
	got, err := fileVersion("2.0.2-rc.1")
	if err != nil {
		t.Fatalf("fileVersion 失败: %v", err)
	}
	want := [4]uint16{2, 0, 2, 0}
	if got != want {
		t.Errorf("got %v, want %v", got, want)
	}
	if fixedString(got) != "2.0.2.0" {
		t.Errorf("fixedString = %q, want 2.0.2.0", fixedString(got))
	}

	for _, bad := range []string{"1.2.3.4.5", "1.a.0", "1.70000.0"} {
		if _, err := fileVersion(bad); err == nil {
			t.Errorf("非法版本号 %q 应当报错", bad)
		}
	}
}

func makeValidResourceSet(t *testing.T, ver string, iconID winres.Identifier) *winres.ResourceSet {
	t.Helper()
	vi := version.Info{}
	vi.Type = version.App
	if err := vi.Set(0x409, version.ProductName, "Type"); err != nil {
		t.Fatalf("Set ProductName 失败: %v", err)
	}
	vi.SetFileVersion("2.0.2.0")
	vi.SetProductVersion(ver)

	f, err := os.Open(filepath.Join("..", "..", "assets", "icon.ico"))
	if err != nil {
		t.Fatalf("打开 icon.ico 失败: %v", err)
	}
	defer f.Close()
	ico, err := winres.LoadICO(f)
	if err != nil {
		t.Fatalf("LoadICO 失败: %v", err)
	}

	rs := &winres.ResourceSet{}
	if err := rs.SetIconTranslation(iconID, 0x409, ico); err != nil {
		t.Fatalf("SetIconTranslation 失败: %v", err)
	}
	rs.SetVersionInfo(vi)
	rs.SetManifest(winres.AppManifest{
		ExecutionLevel: winres.AsInvoker,
		DPIAwareness:   winres.DPIPerMonitorV2,
	})
	return rs
}

func TestResourceChecksPassAndRejectMismatch(t *testing.T) {
	rs := makeValidResourceSet(t, "2.0.2", winres.ID(1))
	if err := checkVersion(rs, "2.0.2"); err != nil {
		t.Errorf("checkVersion 应当通过: %v", err)
	}
	if err := checkManifest(rs); err != nil {
		t.Errorf("checkManifest 应当通过: %v", err)
	}
	if err := checkIcon(rs); err != nil {
		t.Errorf("checkIcon 应当通过: %v", err)
	}

	// 反例: 版本不匹配
	if err := checkVersion(rs, "2.0.3"); err == nil {
		t.Error("版本不一致时 checkVersion 应当报错")
	}
	// 反例: 图标 ID 不是数字 1
	badIconRS := makeValidResourceSet(t, "2.0.2", winres.Name("IDI_ICON1"))
	if err := checkIcon(badIconRS); err == nil {
		t.Error("图标 ID 为字符串名时 checkIcon 应当报错")
	}
	// 反例: 空资源集
	empty := &winres.ResourceSet{}
	if err := checkVersion(empty, "2.0.2"); err == nil {
		t.Error("缺失版本资源时应当报错")
	}
	if err := checkManifest(empty); err == nil {
		t.Error("缺失 manifest 时应当报错")
	}
	if err := checkIcon(empty); err == nil {
		t.Error("缺失图标时应当报错")
	}
}
