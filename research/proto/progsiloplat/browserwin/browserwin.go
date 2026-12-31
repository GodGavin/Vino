// Package browserwin is the Windows "open URL in the default browser"
// implementation (verbatim from pkg/browser/browser_windows.go).
package browserwin

import "golang.org/x/sys/windows"

func OpenBrowser(url string) error {
	return windows.ShellExecute(0, nil, windows.StringToUTF16Ptr(url), nil, nil, windows.SW_SHOWNORMAL)
}
