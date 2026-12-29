//go:build windows

package source

import "golang.org/x/sys/windows/registry"

// internetSettingsPath 是当前用户 Internet 设置（系统代理）的注册表路径。
const internetSettingsPath = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

// readPlatformSystemProxy 读取 Windows 当前用户的系统代理设置：
// ProxyEnable=1 时解析 ProxyServer 与 ProxyOverride；未启用或读取失败返回 false。
// 说明：只识别手动/代理软件写入的固定代理；PAC 脚本（AutoConfigURL）不在支持范围内。
func readPlatformSystemProxy() (proxyConfig, bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, internetSettingsPath, registry.QUERY_VALUE)
	if err != nil {
		return proxyConfig{}, false
	}
	defer k.Close()
	enabled, _, err := k.GetIntegerValue("ProxyEnable")
	if err != nil || enabled == 0 {
		return proxyConfig{}, false
	}
	server, _, err := k.GetStringValue("ProxyServer")
	if err != nil {
		return proxyConfig{}, false
	}
	cfg := parseProxyServer(server)
	if cfg == nil {
		return proxyConfig{}, false
	}
	if override, _, err := k.GetStringValue("ProxyOverride"); err == nil {
		cfg.override = parseProxyOverride(override)
	}
	return *cfg, true
}
