//go:build windows && (amd64 || arm64)

package win32

import "testing"

func TestPromptWebView2UnusableOpensDownloadOnYes(t *testing.T) {
	var gotTitle, gotBody, gotURL string
	var gotFlags uintptr
	promptWebView2Unusable(
		MsgWebView2Missing,
		func(title, body string, flags uintptr) int {
			gotTitle, gotBody, gotFlags = title, body, flags
			return idYes
		},
		func(url string) {
			gotURL = url
		},
	)
	if gotTitle != webview2PromptTitle {
		t.Errorf("title = %q, want %q", gotTitle, webview2PromptTitle)
	}
	if gotBody != MsgWebView2Missing {
		t.Errorf("body mismatch: got %q", gotBody)
	}
	if gotFlags != mbYesNo|mbIconWarning|mbSetForeground|mbTopmost {
		t.Errorf("flags = 0x%X, unexpected", gotFlags)
	}
	if gotURL != webview2DownloadURL {
		t.Errorf("url = %q, want %q", gotURL, webview2DownloadURL)
	}
}

func TestPromptWebView2UnusableSkipsDownloadOnNo(t *testing.T) {
	opened := false
	promptWebView2Unusable(
		MsgWebView2InitFailed,
		func(_, _ string, _ uintptr) int { return 7 }, // IDNO
		func(string) { opened = true },
	)
	if opened {
		t.Error("用户点否时不应打开下载页")
	}
}
