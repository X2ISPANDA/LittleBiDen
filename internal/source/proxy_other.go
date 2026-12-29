//go:build !windows

package source

// readPlatformSystemProxy 在非 Windows 平台不读取系统代理；代理通过 HTTP_PROXY / HTTPS_PROXY 环境变量配置。
func readPlatformSystemProxy() (proxyConfig, bool) {
	return proxyConfig{}, false
}
