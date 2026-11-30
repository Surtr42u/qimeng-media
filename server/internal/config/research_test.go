package config

import (
	"strings"
	"testing"
)

// TestLoadResearchProviderProxyDefaultsAndOverrides 锁定显式代理配置默认空、
// yaml 覆盖、QIMENG_RESEARCH_PROVIDER_PROXY 优先覆盖，且绝不读取系统代理环境变量。
func TestLoadResearchProviderProxyDefaultsAndOverrides(t *testing.T) {
	// 系统代理环境变量不得被研究配置自动继承（D-17 硬约束）。
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:9999")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9999")
	t.Setenv("ALL_PROXY", "socks5://127.0.0.1:9999")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load(\"\") 报错: %v", err)
	}
	if cfg.Research.ProviderProxy != "" {
		t.Fatalf("默认 ProviderProxy = %q, 期望空串（不得继承环境代理）", cfg.Research.ProviderProxy)
	}

	path := writeYAML(t, "research:\n  provider_proxy: \"http://127.0.0.1:7890\"\n")
	cfg, err = Load(path)
	if err != nil {
		t.Fatalf("Load(yaml) 报错: %v", err)
	}
	if cfg.Research.ProviderProxy != "http://127.0.0.1:7890" {
		t.Errorf("yaml ProviderProxy = %q, 期望 http://127.0.0.1:7890", cfg.Research.ProviderProxy)
	}

	t.Setenv("QIMENG_RESEARCH_PROVIDER_PROXY", "socks5h://[::1]:7891")
	cfg, err = Load(path)
	if err != nil {
		t.Fatalf("Load(env) 报错: %v", err)
	}
	if cfg.Research.ProviderProxy != "socks5h://[::1]:7891" {
		t.Errorf("env ProviderProxy = %q, 期望 socks5h://[::1]:7891", cfg.Research.ProviderProxy)
	}
}

// TestResearchProviderProxyValidationRejectsInvalid 锁定非法代理 URL 在配置加载期
// fail-closed 拒绝，且报错消息绝不泄露 userinfo 凭据。
func TestResearchProviderProxyValidationRejectsInvalid(t *testing.T) {
	bad := []string{
		"ftp://127.0.0.1:7890",
		"socks4://127.0.0.1:1080",
		"ws://127.0.0.1:7890",
		"127.0.0.1:7890",
		"http://",
		"http://:7890",
		"http://127.0.0.1",
		"https://proxy.example.com",
		"http://[::1]",
		"http://127.0.0.1:0",
		"http://127.0.0.1:65536",
		"http://127.0.0.1:abc",
		"http://127.0.0.1:7890/",
		"http://127.0.0.1:7890/proxy",
		"http://127.0.0.1:7890?k=v",
		"http://127.0.0.1:7890?",
		"http://127.0.0.1:7890#frag",
		"http://127.0.0.1:7890#",
		"http:127.0.0.1:7890",
		"http://代理.local:7890",
		"http://user-tag:synthetic-secret-999@bad host:7890",
		"ftp://user-tag:synthetic-secret-999@127.0.0.1:7890/path",
	}
	for _, raw := range bad {
		yaml := "research:\n  provider_proxy: \"" + raw + "\"\n"
		_, err := Load(writeYAML(t, yaml))
		if err == nil {
			t.Errorf("provider_proxy %q 应被拒绝", raw)
			continue
		}
		if strings.Contains(err.Error(), "synthetic-secret-999") || strings.Contains(err.Error(), "user-tag") {
			t.Errorf("provider_proxy %q 报错泄露了凭据: %v", raw, err)
		}
	}
}

// TestParseResearchProviderProxyNormalizesAndRedacts 校验合法代理规范化与凭据脱敏。
func TestParseResearchProviderProxyNormalizesAndRedacts(t *testing.T) {
	cases := []struct {
		raw          string
		wantScheme   string
		wantHost     string
		wantRedacted string
		wantHasUser  bool
	}{
		{"http://127.0.0.1:7890", "http", "127.0.0.1:7890", "http://127.0.0.1:7890", false},
		{" HTTP://Host.Docker.Internal:07890 ", "http", "host.docker.internal:7890", "http://host.docker.internal:7890", false},
		{"https://proxy.internal:8443", "https", "proxy.internal:8443", "https://proxy.internal:8443", false},
		{"http://[::1]:7890", "http", "[::1]:7890", "http://[::1]:7890", false},
		{"socks5://127.0.0.1:7890", "socks5", "127.0.0.1:7890", "socks5://127.0.0.1:7890", false},
		{"socks5h://alice:synthetic-pw@127.0.0.1:1080", "socks5h", "127.0.0.1:1080", "socks5h://127.0.0.1:1080", true},
		{"http://alice:synthetic-pw@[::1]:7890", "http", "[::1]:7890", "http://[::1]:7890", true},
	}
	for _, tc := range cases {
		u, err := ParseResearchProviderProxy(tc.raw)
		if err != nil {
			t.Errorf("ParseResearchProviderProxy(%q) 报错: %v", tc.raw, err)
			continue
		}
		if u.Scheme != tc.wantScheme || u.Host != tc.wantHost {
			t.Errorf("ParseResearchProviderProxy(%q) = %s://%s, 期望 %s://%s", tc.raw, u.Scheme, u.Host, tc.wantScheme, tc.wantHost)
		}
		if (u.User != nil) != tc.wantHasUser {
			t.Errorf("ParseResearchProviderProxy(%q) User!=nil = %v, 期望 %v", tc.raw, u.User != nil, tc.wantHasUser)
		}
		redacted := RedactResearchProxyURL(u)
		if redacted != tc.wantRedacted {
			t.Errorf("RedactResearchProxyURL(%q) = %q, 期望 %q", tc.raw, redacted, tc.wantRedacted)
		}
		if strings.Contains(redacted, "alice") || strings.Contains(redacted, "synthetic-pw") {
			t.Errorf("脱敏结果仍包含凭据: %q", redacted)
		}
	}
	if got := RedactResearchProxyURL(nil); got != "" {
		t.Errorf("RedactResearchProxyURL(nil) = %q, 期望空串", got)
	}
}
