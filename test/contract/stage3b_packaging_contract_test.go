package contract_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"text/template"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	root := filepath.Clean(filepath.Join(wd, "..", ".."))
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("failed to locate repo root from %s: %v", wd, err)
	}
	return root
}

func readRepoFile(t *testing.T, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(raw)
}

// -----------------------------------------------------------------------------
// 1. Helm Chart template syntax, block balance, and security red-line checks
// -----------------------------------------------------------------------------

func TestHelmChartTemplatesAndRedLines(t *testing.T) {
	root := repoRoot(t)
	chartDir := filepath.Join(root, "deploy", "helm", "fusion-supervisor")

	tplDir := filepath.Join(chartDir, "templates")
	entries, err := os.ReadDir(tplDir)
	if err != nil {
		t.Fatalf("readdir templates: %v", err)
	}
	helmFuncs := template.FuncMap{
		"include":    func(name string, data any) string { return "" },
		"nindent":    func(spaces int, s string) string { return s },
		"toYaml":     func(v any) string { return "" },
		"quote":      func(v ...any) string { return `""` },
		"default":    func(def any, given ...any) any { return def },
		"trunc":      func(c int, s string) string { return s },
		"trimSuffix": func(suffix, s string) string { return strings.TrimSuffix(s, suffix) },
		"contains":   func(substr, s string) bool { return strings.Contains(s, substr) },
		"replace":    func(old, new, s string) string { return strings.ReplaceAll(s, old, new) },
		"join":       func(sep string, v any) string { return "" },
		"dict":       func(v ...any) map[string]any { return map[string]any{} },
		"fail":       func(msg string) (string, error) { return "", nil },
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(tplDir, entry.Name()))
		if err != nil {
			t.Fatalf("read template %s: %v", entry.Name(), err)
		}
		content := string(raw)
		if _, err := template.New(entry.Name()).Funcs(helmFuncs).Parse(content); err != nil {
			t.Errorf("template %s Go text/template parse error: %v", entry.Name(), err)
		}
		if regexp.MustCompile(`(?m)\brunAsUser:\s*0\b`).MatchString(content) {
			t.Errorf("template %s violates red line: contains runAsUser: 0", entry.Name())
		}
	}

	seccompRaw := readRepoFile(t, "deploy/k8s/security/seccomp/fusion-bwrap.json")
	var seccompObj map[string]any
	if err := json.Unmarshal([]byte(seccompRaw), &seccompObj); err != nil {
		t.Errorf("deploy/k8s/security/seccomp/fusion-bwrap.json invalid JSON: %v", err)
	}
}

// -----------------------------------------------------------------------------
// 2. Runtime Dockerfile & Full-Stack Compose compliance checks
// -----------------------------------------------------------------------------

func TestDockerfilesAndCompose(t *testing.T) {
	baseDF := readRepoFile(t, "runtime/base/Dockerfile")
	for _, want := range []string{
		"golang:1.23",
		"CGO_ENABLED=0",
		"./cmd/fusion-supervisor",
		"./cmd/fusion-inner-bwrap",
		"bubblewrap",
		"USER 1000:1000",
		`ENTRYPOINT ["/opt/fusion/bin/fusion-supervisor"]`,
	} {
		if !strings.Contains(baseDF, want) {
			t.Errorf("runtime/base/Dockerfile missing %q", want)
		}
	}
	if strings.Contains(baseDF, "./cmd/fusion-control") {
		t.Errorf("runtime/base/Dockerfile must not build fusion-control (execution-only repo)")
	}

	compose := readRepoFile(t, "deploy/docker/docker-compose.yml")
	for _, want := range []string{
		"nginx:",
		"derper:",
		"postgres:",
		"postgres:16",
		"redis:",
		"redis:7",
		"fusion-supervisor:",
		"fusion-control:",
		"FUSION_MODULE_COMPUTE",
		"FUSION_CONTROL_DB_DRIVER",
		"FUSION_CONTROL_DB_DSN",
		"FUSION_CONTROL_REDIS_URL",
		`user: "1000:1000"`,
		"read_only: true",
		"healthcheck:",
	} {
		if !strings.Contains(compose, want) {
			t.Errorf("deploy/docker/docker-compose.yml missing %q", want)
		}
	}
	for _, forbidden := range []string{"/var/run/docker.sock", ":/proc"} {
		if strings.Contains(compose, forbidden) {
			t.Errorf("deploy/docker/docker-compose.yml violates red line: contains %q", forbidden)
		}
	}

	nginxConf := readRepoFile(t, "deploy/docker/nginx.conf")
	for _, want := range []string{"/console", "/v1/signal/ws", "/v1/", "/derp"} {
		if !strings.Contains(nginxConf, want) {
			t.Errorf("deploy/docker/nginx.conf missing route %q", want)
		}
	}
}

// -----------------------------------------------------------------------------
// 3. Full-repository open-source sanitization check
// -----------------------------------------------------------------------------

func TestRepositorySanitizationClean(t *testing.T) {
	root := repoRoot(t)
	secretKeyRe := regexp.MustCompile(`(?i)(sk-[A-Za-z0-9]{20,}|ghp_[A-Za-z0-9]{20,}|AKIA[0-9A-Z]{16}|-----BEGIN (RSA |EC |OPENSSH )?PRIVATE KEY-----)`)
	emailRe := regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	privateTermRe := regexp.MustCompile(`(?i)\b(baocode|deepseek-internal|internal\.corp|corp\.local|feishu|larksuite|bytedance|alibaba|tencent|huawei)\b`)
	forbiddenOldNameRe := regexp.MustCompile(`(?i)` + "har" + "ness")
	forbiddenCoreDshRe := regexp.MustCompile(`(?i)\bdsh\b|\.dsh|dsh_home|dsh-home|dsh-auth`)
	cjkRe := regexp.MustCompile(`[\p{Han}\x{3000}-\x{303F}\x{FF00}-\x{FFEF}]`)

	allowedEmails := map[string]bool{
		"fusyn.top@gmail.com": true,
	}

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		if rel == filepath.Join("test", "contract", "stage3b_packaging_contract_test.go") || rel == "go.sum" {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := string(raw)
		if m := secretKeyRe.FindString(text); m != "" {
			t.Errorf("sanitization failure (secret pattern) in %s: %q", rel, m)
		}
		scanText := text
		if rel == "go.mod" {
			scanText = strings.ReplaceAll(scanText, "github.com/bytedance/sonic", "")
		}
		if m := privateTermRe.FindString(scanText); m != "" {
			t.Errorf("sanitization failure (private term) in %s: %q", rel, m)
		}
		noRepoName := strings.ReplaceAll(strings.ToLower(scanText), "dsh-"+"har"+"ness-mesh", "")
		if m := forbiddenOldNameRe.FindString(noRepoName); m != "" {
			t.Errorf("sanitization failure (forbidden old name outside repo name) in %s: %q", rel, m)
		}
		isCoreCode := strings.HasPrefix(rel, "cmd"+string(os.PathSeparator)) ||
			strings.HasPrefix(rel, "internal"+string(os.PathSeparator)) ||
			strings.HasPrefix(rel, "profiles"+string(os.PathSeparator)) ||
			strings.HasPrefix(rel, "runtime"+string(os.PathSeparator)) ||
			strings.HasPrefix(rel, "examples"+string(os.PathSeparator)) ||
			strings.HasPrefix(rel, "test"+string(os.PathSeparator))
		if isCoreCode {
			if m := forbiddenCoreDshRe.FindString(scanText); m != "" {
				t.Errorf("sanitization failure (DSH token in generic supervisor core) in %s: %q", rel, m)
			}
		}
		if m := cjkRe.FindString(text); m != "" {
			t.Errorf("sanitization failure (non-English CJK character) in %s: %q", rel, m)
		}
		for _, em := range emailRe.FindAllString(text, -1) {
			if allowedEmails[em] || strings.HasSuffix(em, "@example.com") || strings.HasSuffix(em, "@example.org") {
				continue
			}
			t.Errorf("sanitization failure (unexpected email) in %s: %q", rel, em)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk repo: %v", err)
	}
}
