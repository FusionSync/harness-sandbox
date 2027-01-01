package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
)

func doJSONWithLang(t *testing.T, method, url, token, acceptLang string, body any) (int, map[string]any) {
	t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if acceptLang != "" {
		req.Header.Set("Accept-Language", acceptLang)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, url, err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestAPII18nErrorMessagesAndCapabilities(t *testing.T) {
	env := newTestEnv(t)
	base := env.ts.URL

	// Setup admin user first
	st, setupResp := doJSONWithLang(t, http.MethodPost, base+"/v1/auth/setup", "", "en-US", map[string]any{
		"username":    "i18nadmin",
		"password":    "Secret123!",
		"displayName": "I18N Admin",
	})
	if st != http.StatusCreated {
		t.Fatalf("setup failed: %d %v", st, setupResp)
	}
	adminTok := setupResp["token"].(string)

	// 1. Setup-locked 409 error in en-US, zh-CN, and missing/unknown Accept-Language
	st, enDup := doJSONWithLang(t, http.MethodPost, base+"/v1/auth/setup", "", "en-US", map[string]any{
		"username": "second",
		"password": "Secret123!",
	})
	if st != http.StatusConflict || enDup["code"] != "already_initialized" || enDup["message"] != "Control plane administrator is already initialized." {
		t.Fatalf("en-US duplicate setup mismatch: %d %v", st, enDup)
	}

	st, zhDup := doJSONWithLang(t, http.MethodPost, base+"/v1/auth/setup", "", "zh-CN", map[string]any{
		"username": "second",
		"password": "Secret123!",
	})
	if st != http.StatusConflict || zhDup["code"] != "already_initialized" || zhDup["message"] != "控制面初始管理员已完成初始化，无法重复创建。" {
		t.Fatalf("zh-CN duplicate setup mismatch: %d %v", st, zhDup)
	}

	st, defaultDup := doJSONWithLang(t, http.MethodPost, base+"/v1/auth/setup", "", "fr-FR", map[string]any{
		"username": "second",
		"password": "Secret123!",
	})
	if st != http.StatusConflict || defaultDup["message"] != "Control plane administrator is already initialized." {
		t.Fatalf("unknown locale should default to English: %d %v", st, defaultDup)
	}

	// 2. Auth failure in en-US vs zh-CN (and ?lang=zh-CN query override)
	st, zhBadCred := doJSONWithLang(t, http.MethodPost, base+"/v1/auth/login?lang=zh-CN", "", "en-US", map[string]any{
		"username": "i18nadmin",
		"password": "WrongPassword",
	})
	if st != http.StatusUnauthorized || zhBadCred["code"] != "unauthenticated" || zhBadCred["message"] != "用户名或密码错误。" {
		t.Fatalf("?lang=zh-CN login error mismatch: %d %v", st, zhBadCred)
	}

	// 3. Built-in Policy capabilities localized in en-US vs zh-CN, plus custom domain fallback
	st, _ = doJSONWithLang(t, http.MethodPost, base+"/v1/policy/capabilities", adminTok, "en-US", map[string]any{
		"domain":      "custom_app",
		"description": "Custom plugin domain",
		"capabilities": []map[string]any{
			{"action": "job:run", "label": "Run Job", "description": "Execute custom job"},
		},
	})
	if st != http.StatusOK {
		t.Fatalf("register custom capability failed: %d", st)
	}

	findCap := func(body map[string]any, domain, action string) (domDesc, label, desc string) {
		domains := body["domains"].([]any)
		for _, rawDom := range domains {
			dm := rawDom.(map[string]any)
			if dm["domain"] != domain {
				continue
			}
			domDesc, _ = dm["description"].(string)
			for _, rawCap := range dm["capabilities"].([]any) {
				cm := rawCap.(map[string]any)
				if cm["action"] == action {
					label, _ = cm["label"].(string)
					desc, _ = cm["description"].(string)
					return domDesc, label, desc
				}
			}
		}
		return "", "", ""
	}

	st, enCaps := doJSONWithLang(t, http.MethodGet, base+"/v1/policy/capabilities", adminTok, "en-US", nil)
	if st != http.StatusOK {
		t.Fatalf("GET en capabilities failed: %d", st)
	}
	enDomDesc, enLabel, enDesc := findCap(enCaps, "mesh", "connect")
	if enDomDesc != "DeviceNet peer-to-peer and relayed mesh networking" || enLabel != "Connect Peer" || enDesc != "Establish DeviceNet connection and signal peer" {
		t.Fatalf("en mesh:connect mismatch: dom=%q label=%q desc=%q", enDomDesc, enLabel, enDesc)
	}

	st, zhCaps := doJSONWithLang(t, http.MethodGet, base+"/v1/policy/capabilities", adminTok, "zh-CN", nil)
	if st != http.StatusOK {
		t.Fatalf("GET zh capabilities failed: %d", st)
	}
	zhDomDesc, zhLabel, zhDesc := findCap(zhCaps, "mesh", "connect")
	if zhDomDesc != "DeviceNet 点对点与中继网格通信能力" || zhLabel != "建立节点连接" || zhDesc != "建立 DeviceNet 连接并向对端发送信令" {
		t.Fatalf("zh mesh:connect mismatch: dom=%q label=%q desc=%q", zhDomDesc, zhLabel, zhDesc)
	}

	// Custom capability retains registered strings under zh-CN
	cDomDesc, cLabel, cDesc := findCap(zhCaps, "custom_app", "job:run")
	if cDomDesc != "Custom plugin domain" || cLabel != "Run Job" || cDesc != "Execute custom job" {
		t.Fatalf("custom capability fallback mismatch: dom=%q label=%q desc=%q", cDomDesc, cLabel, cDesc)
	}

	// Missing Accept-Language defaults to English
	st, noLangCaps := doJSONWithLang(t, http.MethodGet, base+"/v1/policy/capabilities", adminTok, "", nil)
	if st != http.StatusOK {
		t.Fatalf("GET default capabilities failed: %d", st)
	}
	_, defLabel, _ := findCap(noLangCaps, "mesh", "connect")
	if defLabel != "Connect Peer" {
		t.Fatalf("missing Accept-Language should default to English, got %q", defLabel)
	}

	// DSH extension capabilities are also localized dynamically via extension i18n registration
	_, enDshLabel, _ := findCap(enCaps, "dsh", "route:terminal/*")
	_, zhDshLabel, _ := findCap(zhCaps, "dsh", "route:terminal/*")
	if enDshLabel != "Interactive Terminals" || zhDshLabel != "交互式终端" {
		t.Fatalf("DSH extension capability localization mismatch: en=%q zh=%q", enDshLabel, zhDshLabel)
	}

	// 4. POST /v1/policy/ticket missing domain returns localized 400 in en-US and zh-CN
	st, enMissingDom := doJSONWithLang(t, http.MethodPost, base+"/v1/policy/ticket", adminTok, "en-US", map[string]any{
		"nodeId": "01950000-0000-7000-8000-000000000001",
	})
	if st != http.StatusBadRequest || enMissingDom["message"] != "Policy domain is required." {
		t.Fatalf("en-US missing ticket domain mismatch: %d %v", st, enMissingDom)
	}
	st, zhMissingDom := doJSONWithLang(t, http.MethodPost, base+"/v1/policy/ticket", adminTok, "zh-CN", map[string]any{
		"nodeId": "01950000-0000-7000-8000-000000000001",
	})
	if st != http.StatusBadRequest || zhMissingDom["message"] != "策略域（domain）为必填项。" {
		t.Fatalf("zh-CN missing ticket domain mismatch: %d %v", st, zhMissingDom)
	}
}
