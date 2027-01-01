package i18n_test

import (
	"testing"

	"github.com/harness-sandbox/harness-sandbox/internal/control/i18n"
)

func TestNegotiateLocale(t *testing.T) {
	cases := []struct {
		lang   string
		header string
		want   string
	}{
		{"", "", i18n.LocaleEn},
		{"", "en-US,en;q=0.9", i18n.LocaleEn},
		{"", "zh-CN,zh;q=0.9,en;q=0.8", i18n.LocaleZhCN},
		{"", "zh-Hans", i18n.LocaleZhCN},
		{"zh-CN", "en-US", i18n.LocaleZhCN},
		{"en", "zh-CN", i18n.LocaleEn},
		{"", "fr-FR,de;q=0.8", i18n.LocaleEn},
	}
	for _, tc := range cases {
		got := i18n.NegotiateLocale(tc.lang, tc.header)
		if got != tc.want {
			t.Errorf("NegotiateLocale(%q, %q) = %q, want %q", tc.lang, tc.header, got, tc.want)
		}
	}
}

func TestLocalizerMessagesAndCapabilities(t *testing.T) {
	en := i18n.NewLocalizer(i18n.LocaleEn)
	zh := i18n.NewLocalizer(i18n.LocaleZhCN)

	if got := en.T("err.invalid_credential", nil, ""); got != "Invalid username or password." {
		t.Fatalf("en invalid_credential = %q", got)
	}
	if got := zh.T("err.invalid_credential", nil, ""); got != "用户名或密码错误。" {
		t.Fatalf("zh invalid_credential = %q", got)
	}

	if got := en.T("err.forbidden_reason", map[string]any{"Reason": "security_quarantine"}, ""); got != "Permission denied: security_quarantine" {
		t.Fatalf("en forbidden_reason = %q", got)
	}
	if got := zh.T("err.forbidden_reason", map[string]any{"Reason": "security_quarantine"}, ""); got != "访问被拒绝：security_quarantine" {
		t.Fatalf("zh forbidden_reason = %q", got)
	}

	enLabel, enDesc := en.LocalizeCapability("mesh", "connect", "Connect Peer", "fallback")
	if enLabel != "Connect Peer" || enDesc != "Establish DeviceNet connection and signal peer" {
		t.Fatalf("en mesh:connect = (%q, %q)", enLabel, enDesc)
	}
	zhLabel, zhDesc := zh.LocalizeCapability("mesh", "connect", "Connect Peer", "fallback")
	if zhLabel != "建立节点连接" || zhDesc != "建立 DeviceNet 连接并向对端发送信令" {
		t.Fatalf("zh mesh:connect = (%q, %q)", zhLabel, zhDesc)
	}

	// Custom unregistered capability falls back gracefully
	cLabel, cDesc := zh.LocalizeCapability("custom_plugin", "run", "Run Custom", "Custom description")
	if cLabel != "Run Custom" || cDesc != "Custom description" {
		t.Fatalf("custom capability fallback = (%q, %q)", cLabel, cDesc)
	}

	// Core catalog must NOT pre-register extension-owned DSH messages
	coreCat := i18n.NewCatalog()
	if coreCat.NewLocalizer(i18n.LocaleEn).HasMessage("cap.domain.dsh.description") {
		t.Fatal("core i18n catalog must not pre-register extension domain cap.domain.dsh.description")
	}

	// Dynamic catalog registration merges extension strings cleanly per catalog
	if err := coreCat.RegisterMessages(i18n.LocaleEn, map[string]string{
		"cap.domain.ext_demo.description": "Extension Demo Domain",
		"cap.ext_demo.run.label":          "Run Demo",
	}); err != nil {
		t.Fatalf("RegisterMessages en: %v", err)
	}
	if err := coreCat.RegisterMessages(i18n.LocaleZhCN, map[string]string{
		"cap.domain.ext_demo.description": "扩展演示域",
		"cap.ext_demo.run.label":          "运行演示",
	}); err != nil {
		t.Fatalf("RegisterMessages zh-CN: %v", err)
	}
	if got := coreCat.NewLocalizer(i18n.LocaleZhCN).LocalizeDomainDescription("ext_demo", "fallback"); got != "扩展演示域" {
		t.Fatalf("expected dynamic zh-CN domain description, got %q", got)
	}
	if gotLabel, _ := coreCat.NewLocalizer(i18n.LocaleZhCN).LocalizeCapability("ext_demo", "run", "Run Demo", ""); gotLabel != "运行演示" {
		t.Fatalf("expected dynamic zh-CN capability label, got %q", gotLabel)
	}
}
