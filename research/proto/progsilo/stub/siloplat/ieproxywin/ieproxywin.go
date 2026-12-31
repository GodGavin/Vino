// Package ieproxywin is the compile-time API of the platform module myos/siloplat/ieproxywin.
package ieproxywin

func GetIEProxyConfig() (proxy, proxyBypass, autoConfigURL string, autoDetect bool, err error) {
	return "", "", "", false, nil
}

func GetDefaultProxyConfig() (proxy, proxyBypass string, err error) { return "", "", nil }

func GetProxyForURL(pacfileURL, URL string) (string, error) { return "", nil }

func ReadRegedit() (proxyServer, proxyOverride, autoConfigURL string, proxyEnable uint64, err error) {
	return "", "", "", 0, nil
}
