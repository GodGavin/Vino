// Package ieproxywin exposes the WinHTTP / registry calls used by go-ieproxy's
// Windows implementation (WpAD auto-config, default proxy configuration and the
// Internet Settings registry fallback).
package ieproxywin

import (
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	globalFree = kernel32.NewProc("GlobalFree")

	winHttp = windows.NewLazySystemDLL("winhttp.dll")
	winHttpGetProxyForURL = winHttp.NewProc("WinHttpGetProxyForUrl")
	winHttpOpen = winHttp.NewProc("WinHttpOpen")
	winHttpCloseHandle = winHttp.NewProc("WinHttpCloseHandle")
	winHttpGetIEProxyConfigForCurrentUser = winHttp.NewProc("WinHttpGetIEProxyConfigForCurrentUser")
	winHttpGetDefaultProxyConfiguration = winHttp.NewProc("WinHttpGetDefaultProxyConfiguration")
)

type tWINHTTP_AUTOPROXY_OPTIONS struct {
	dwFlags                uint32
	dwAutoDetectFlags      uint32
	lpszAutoConfigUrl      *uint16
	lpvReserved            *uint16
	dwReserved             uint32
	fAutoLogonIfChallenged bool
}

type tWINHTTP_PROXY_INFO struct {
	dwAccessType    uint32
	lpszProxy       *uint16
	lpszProxyBypass *uint16
}

type tWINHTTP_CURRENT_USER_IE_PROXY_CONFIG struct {
	fAutoDetect       bool
	lpszAutoConfigUrl *uint16
	lpszProxy         *uint16
	lpszProxyBypass   *uint16
}

const (
	fWINHTTP_AUTOPROXY_AUTO_DETECT    = 0x00000001
	fWINHTTP_AUTOPROXY_CONFIG_URL     = 0x00000002
	fWINHTTP_AUTO_DETECT_TYPE_DHCP    = 0x00000001
	fWINHTTP_AUTO_DETECT_TYPE_DNS_A   = 0x00000002
)

func globalFreeWrapper(ptr *uint16) {
	if ptr != nil {
		_, _, _ = globalFree.Call(uintptr(unsafe.Pointer(ptr)))
	}
}

func stringFromUTF16Ptr(s *uint16) string {
	if s == nil {
		return ""
	}
	n := 0
	for p := s; *p != 0; p = (*uint16)(unsafe.Add(unsafe.Pointer(p), 2)) {
		n++
	}
	return string(utf16.Decode(unsafe.Slice(s, n)))
}

func utf16Ptr(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		return nil
	}
	return p
}

// GetIEProxyConfig reads the current user's IE proxy configuration.
func GetIEProxyConfig() (proxy, proxyBypass, autoConfigURL string, autoDetect bool, err error) {
	if err = winHttpGetIEProxyConfigForCurrentUser.Find(); err != nil {
		return "", "", "", false, err
	}
	p := new(tWINHTTP_CURRENT_USER_IE_PROXY_CONFIG)
	r, _, e := winHttpGetIEProxyConfigForCurrentUser.Call(uintptr(unsafe.Pointer(p)))
	if r != 1 {
		return "", "", "", false, e
	}
	proxy = stringFromUTF16Ptr(p.lpszProxy)
	proxyBypass = stringFromUTF16Ptr(p.lpszProxyBypass)
	autoConfigURL = stringFromUTF16Ptr(p.lpszAutoConfigUrl)
	autoDetect = p.fAutoDetect
	globalFreeWrapper(p.lpszProxy)
	globalFreeWrapper(p.lpszProxyBypass)
	globalFreeWrapper(p.lpszAutoConfigUrl)
	return proxy, proxyBypass, autoConfigURL, autoDetect, nil
}

// GetDefaultProxyConfig reads the WinHTTP default proxy configuration.
func GetDefaultProxyConfig() (proxy, proxyBypass string, err error) {
	pInfo := new(tWINHTTP_PROXY_INFO)
	if err = winHttpGetDefaultProxyConfiguration.Find(); err != nil {
		return "", "", err
	}
	r, _, e := winHttpGetDefaultProxyConfiguration.Call(uintptr(unsafe.Pointer(pInfo)))
	if r != 1 {
		return "", "", e
	}
	proxy = stringFromUTF16Ptr(pInfo.lpszProxy)
	proxyBypass = stringFromUTF16Ptr(pInfo.lpszProxyBypass)
	globalFreeWrapper(pInfo.lpszProxy)
	globalFreeWrapper(pInfo.lpszProxyBypass)
	return proxy, proxyBypass, nil
}

// GetProxyForURL resolves a URL through WinHTTP (WPAD / PAC).
func GetProxyForURL(pacfileURL, URL string) (string, error) {
	pacfileURLPtr := utf16Ptr(pacfileURL)
	URLPtr := utf16Ptr(URL)

	handle, _, err := winHttpOpen.Call(0, 0, 0, 0, 0)
	if handle == 0 {
		return "", err
	}
	defer winHttpCloseHandle.Call(handle)

	dwFlags := uint32(fWINHTTP_AUTOPROXY_CONFIG_URL)
	dwAutoDetectFlags := uint32(0)
	pfURLptr := pacfileURLPtr
	if pacfileURL == "" {
		dwFlags = fWINHTTP_AUTOPROXY_AUTO_DETECT
		dwAutoDetectFlags = fWINHTTP_AUTO_DETECT_TYPE_DNS_A | fWINHTTP_AUTO_DETECT_TYPE_DHCP
		pfURLptr = nil
	}

	options := tWINHTTP_AUTOPROXY_OPTIONS{
		dwFlags:                dwFlags,
		dwAutoDetectFlags:      dwAutoDetectFlags,
		lpszAutoConfigUrl:      pfURLptr,
		fAutoLogonIfChallenged: true,
	}
	info := new(tWINHTTP_PROXY_INFO)
	ret, _, e := winHttpGetProxyForURL.Call(
		handle,
		uintptr(unsafe.Pointer(URLPtr)),
		uintptr(unsafe.Pointer(&options)),
		uintptr(unsafe.Pointer(info)),
	)
	if ret > 0 {
		e = nil
	}
	proxy := stringFromUTF16Ptr(info.lpszProxy)
	globalFreeWrapper(info.lpszProxy)
	globalFreeWrapper(info.lpszProxyBypass)
	return proxy, e
}

// ReadRegedit reads the Internet Settings proxy values from the registry.
func ReadRegedit() (proxyServer, proxyOverride, autoConfigURL string, proxyEnable uint64, err error) {
	var proxySettingsPerUser uint64 = 1
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `Software\Policies\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err == nil {
		tempPrxUsrSettings, _, err := k.GetIntegerValue("ProxySettingsPerUser")
		if err == nil {
			proxySettingsPerUser = tempPrxUsrSettings
		}
		k.Close()
	}
	var hkey registry.Key
	if proxySettingsPerUser == 0 {
		hkey = registry.LOCAL_MACHINE
	} else {
		hkey = registry.CURRENT_USER
	}
	k, err = registry.OpenKey(hkey, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return "", "", "", 0, err
	}
	defer k.Close()
	proxyServer, _, err = k.GetStringValue("ProxyServer")
	if err != nil && err != registry.ErrNotExist {
		return "", "", "", 0, err
	}
	proxyOverride, _, err = k.GetStringValue("ProxyOverride")
	if err != nil && err != registry.ErrNotExist {
		return "", "", "", 0, err
	}
	proxyEnable, _, err = k.GetIntegerValue("ProxyEnable")
	if err != nil && err != registry.ErrNotExist {
		return "", "", "", 0, err
	}
	autoConfigURL, _, err = k.GetStringValue("AutoConfigURL")
	if err != nil && err != registry.ErrNotExist {
		return "", "", "", 0, err
	}
	return proxyServer, proxyOverride, autoConfigURL, proxyEnable, nil
}
