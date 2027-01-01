package contract_test

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"text/template"

	ctlapi "github.com/harness-sandbox/harness-sandbox/internal/control/api"
	"github.com/harness-sandbox/harness-sandbox/internal/control/auth"
	"github.com/harness-sandbox/harness-sandbox/internal/control/ice"
	"github.com/harness-sandbox/harness-sandbox/internal/control/instance"
	"github.com/harness-sandbox/harness-sandbox/internal/control/lease"
	"github.com/harness-sandbox/harness-sandbox/internal/control/mesh"
	"github.com/harness-sandbox/harness-sandbox/internal/control/policy"
	ctlsignal "github.com/harness-sandbox/harness-sandbox/internal/control/signal"
	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/controlv1"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/meshv1"
	"github.com/harness-sandbox/harness-sandbox/pkg/sdk/supervisorv1"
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
	chartDir := filepath.Join(root, "deploy", "helm", "harness-sandbox")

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

	seccompRaw := readRepoFile(t, "deploy/k8s/security/seccomp/harness-bwrap.json")
	var seccompObj map[string]any
	if err := json.Unmarshal([]byte(seccompRaw), &seccompObj); err != nil {
		t.Errorf("deploy/k8s/security/seccomp/harness-bwrap.json invalid JSON: %v", err)
	}
}

// -----------------------------------------------------------------------------
// 2. Dockerfile & Docker Compose compliance checks (PostgreSQL 16 + Redis 7)
// -----------------------------------------------------------------------------

func TestDockerfilesAndCompose(t *testing.T) {
	baseDF := readRepoFile(t, "runtime/base/Dockerfile")
	for _, want := range []string{
		"golang:1.23",
		"CGO_ENABLED=0",
		"go.sum",
		"migrations",
		"./cmd/harness-supervisor",
		"./cmd/harness-control",
		"./cmd/harness-inner-bwrap",
		"bubblewrap",
		"USER 1000:1000",
		`ENTRYPOINT ["/opt/harness/bin/harness-supervisor"]`,
	} {
		if !strings.Contains(baseDF, want) {
			t.Errorf("runtime/base/Dockerfile missing %q", want)
		}
	}

	ctrlDF := readRepoFile(t, "runtime/base/Dockerfile.control")
	for _, want := range []string{
		"golang:1.23",
		"CGO_ENABLED=0",
		"go.sum",
		"migrations",
		"./cmd/harness-control",
		"distroless",
		"alpine:",
		`ENTRYPOINT ["/usr/local/bin/harness-control"]`,
	} {
		if !strings.Contains(ctrlDF, want) {
			t.Errorf("runtime/base/Dockerfile.control missing %q", want)
		}
	}

	compose := readRepoFile(t, "deploy/docker/docker-compose.yml")
	for _, want := range []string{
		"postgres:",
		"postgres:16",
		"redis:",
		"redis:7",
		"harness-supervisor:",
		"harness-control:",
		"HARNESS_CONTROL_DB_DRIVER",
		"HARNESS_CONTROL_DB_DSN",
		"HARNESS_CONTROL_REDIS_URL",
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
}

// -----------------------------------------------------------------------------
// 3. OpenAPI 3.1 exact live Gin route alignment & Go DTO field alignment
// -----------------------------------------------------------------------------

func TestOpenAPISupervisorV1Alignment(t *testing.T) {
	spec := readRepoFile(t, "api/openapi/supervisor-v1.yaml")
	if !strings.HasPrefix(spec, "openapi: 3.1.0") {
		t.Fatalf("supervisor-v1.yaml must declare openapi: 3.1.0")
	}
	paths := extractYAMLTopLevelMapKeys(spec, "paths:")
	expectedRoutes := []string{
		supervisorv1.RouteHealthz,
		supervisorv1.RouteReadyz,
		supervisorv1.RouteSandboxes,
		supervisorv1.RouteSandbox,
		supervisorv1.RouteSandboxDrain,
		supervisorv1.RouteSandboxCtrl,
		supervisorv1.RouteCapacity,
		supervisorv1.RouteMetrics,
		"/v1/sandboxes/{id}/proxy",
		"/v1/sandboxes/{id}/proxy/{path}",
	}
	for _, route := range expectedRoutes {
		if !paths[route] {
			t.Errorf("supervisor-v1.yaml missing route %q", route)
		}
	}
	verifyInternalRefs(t, "supervisor-v1.yaml", spec)
}

func TestOpenAPIControlV1LiveGinRouteAlignment(t *testing.T) {
	spec := readRepoFile(t, "api/openapi/control-v1.yaml")
	if !strings.HasPrefix(spec, "openapi: 3.1.0") {
		t.Fatalf("control-v1.yaml must declare openapi: 3.1.0")
	}

	// Build a real Gin Server instance and introspect its live registered routes!
	ctx := context.Background()
	db, err := store.Open(ctx, store.DBConfig{Driver: store.DriverSQLite, DSN: ":memory:", QuietLog: true})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	authSvc, _ := auth.NewService(auth.Config{DB: db.GORM})
	iceSvc, _ := ice.NewService(db.GORM, nil, 0, nil)
	signer, _ := policy.NewTicketSigner(nil, nil, nil)
	polEngine := policy.NewEngine(db.GORM, policy.NewRegistry(), signer, nil)
	hub, _ := ctlsignal.NewHub("/v1/signal/ws", nil, nil)
	meshSvc := mesh.NewService(db.GORM, lease.NewMemoryPresence(nil), polEngine, hub, nil)
	hosts := instance.NewHostRegistry(nil)
	instSvc := instance.NewService(instance.Config{DB: db.GORM, Hosts: hosts, Mesh: meshSvc, Policy: polEngine, Hub: hub})

	srv := ctlapi.NewServer(ctlapi.Deps{
		Auth:           authSvc,
		Mesh:           meshSvc,
		ICE:            iceSvc,
		Policy:         polEngine,
		Signal:         hub,
		Instances:      instSvc,
		Hosts:          hosts,
		CompatPrefixes: []string{"/client"},
	})

	// Convert Gin `:param` / `*param` syntax to OpenAPI `{param}` syntax and assert 100% bijective equality!
	ginPaths := make(map[string]bool)
	paramRe := regexp.MustCompile(`[:*]([A-Za-z0-9_]+)`)
	for _, ri := range srv.Engine().Routes() {
		oaPath := paramRe.ReplaceAllString(ri.Path, `{$1}`)
		ginPaths[oaPath] = true
	}

	openAPIPaths := extractYAMLTopLevelMapKeys(spec, "paths:")

	for route := range ginPaths {
		if !openAPIPaths[route] {
			t.Errorf("control-v1.yaml missing live Gin route %q", route)
		}
	}
	for route := range openAPIPaths {
		if !ginPaths[route] {
			t.Errorf("control-v1.yaml contains stale/unregistered route %q not present in Gin router", route)
		}
	}

	verifyInternalRefs(t, "control-v1.yaml", spec)

	dtoTypes := map[string]reflect.Type{
		"Error":                  reflect.TypeOf(controlv1.Error{}),
		"UserView":               reflect.TypeOf(controlv1.UserView{}),
		"AuthTokenResponse":      reflect.TypeOf(controlv1.AuthTokenResponse{}),
		"NodeView":               reflect.TypeOf(controlv1.NodeView{}),
		"RelayView":              reflect.TypeOf(controlv1.RelayView{}),
		"ConnectionRecordView":   reflect.TypeOf(controlv1.ConnectionRecordView{}),
		"InstanceLimits":         reflect.TypeOf(controlv1.InstanceLimits{}),
		"InstanceMount":          reflect.TypeOf(controlv1.InstanceMount{}),
		"InstanceSpec":           reflect.TypeOf(controlv1.InstanceSpec{}),
		"InstanceView":           reflect.TypeOf(controlv1.InstanceView{}),
		"HostView":               reflect.TypeOf(controlv1.HostView{}),
		"PolicyRuleView":         reflect.TypeOf(controlv1.PolicyRuleView{}),
		"MeshChallengeRequest":   reflect.TypeOf(meshv1.ChallengeRequest{}),
		"MeshChallengeResponse":  reflect.TypeOf(meshv1.ChallengeResponse{}),
		"MeshRegisterRequest":    reflect.TypeOf(meshv1.RegisterRequest{}),
		"MeshControlPlane":       reflect.TypeOf(meshv1.ControlPlane{}),
		"MeshICEServer":          reflect.TypeOf(meshv1.ICEServer{}),
		"MeshRelayService":       reflect.TypeOf(meshv1.RelayService{}),
		"MeshRegisterResponse":   reflect.TypeOf(meshv1.RegisterResponse{}),
		"MeshEndpointsRequest":   reflect.TypeOf(meshv1.EndpointsRequest{}),
		"MeshReadyRequest":       reflect.TypeOf(meshv1.ReadyRequest{}),
		"MeshTokenResponse":      reflect.TypeOf(meshv1.TokenResponse{}),
		"MeshICEServersResponse": reflect.TypeOf(meshv1.ICEServersResponse{}),
		"MeshDevice":             reflect.TypeOf(meshv1.Device{}),
		"MeshDevicesResponse":    reflect.TypeOf(meshv1.DevicesResponse{}),
		"MeshSignalRequest":      reflect.TypeOf(meshv1.SignalRequest{}),
		"MeshSignalResponse":     reflect.TypeOf(meshv1.SignalResponse{}),
		"MeshCloseRequest":       reflect.TypeOf(meshv1.CloseRequest{}),
		"MeshAuditReport":        reflect.TypeOf(meshv1.AuditReport{}),
	}
	verifyGoDTOFieldsInOpenAPI(t, "control-v1.yaml", spec, dtoTypes)
}

func extractYAMLTopLevelMapKeys(doc, sectionHeader string) map[string]bool {
	out := make(map[string]bool)
	lines := strings.Split(doc, "\n")
	inSection := false
	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if !strings.HasPrefix(raw, " ") {
			inSection = (trimmed == sectionHeader)
			continue
		}
		if !inSection {
			continue
		}
		if strings.HasPrefix(raw, "  ") && !strings.HasPrefix(raw, "   ") {
			if idx := strings.IndexByte(trimmed, ':'); idx > 0 {
				key := strings.Trim(trimmed[:idx], `"'`)
				out[key] = true
			}
		}
	}
	return out
}

func verifyInternalRefs(t *testing.T, name, doc string) {
	t.Helper()
	defined := make(map[string]bool)
	lines := strings.Split(doc, "\n")
	inComponents := false
	currentGroup := ""
	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if !strings.HasPrefix(raw, " ") {
			inComponents = (trimmed == "components:")
			currentGroup = ""
			continue
		}
		if !inComponents {
			continue
		}
		if strings.HasPrefix(raw, "  ") && !strings.HasPrefix(raw, "   ") {
			currentGroup = strings.TrimSuffix(trimmed, ":")
			continue
		}
		if currentGroup != "" && strings.HasPrefix(raw, "    ") && !strings.HasPrefix(raw, "     ") {
			if idx := strings.IndexByte(trimmed, ':'); idx > 0 {
				item := strings.Trim(trimmed[:idx], `"'`)
				defined["#/components/"+currentGroup+"/"+item] = true
			}
		}
	}

	refRe := regexp.MustCompile(`\$ref:\s*"(#/components/[^"]+)"`)
	for _, m := range refRe.FindAllStringSubmatch(doc, -1) {
		target := m[1]
		parts := strings.Split(target, "/")
		if len(parts) < 4 {
			t.Errorf("%s: malformed $ref %q", name, target)
			continue
		}
		base := strings.Join(parts[:4], "/")
		if !defined[base] {
			t.Errorf("%s: dangling $ref %q (component %q not defined)", name, target, base)
		}
	}
}

func verifyGoDTOFieldsInOpenAPI(t *testing.T, name, doc string, dtoTypes map[string]reflect.Type) {
	t.Helper()
	schemas := make(map[string]string)
	lines := strings.Split(doc, "\n")
	inComponents := false
	inSchemas := false
	curName := ""
	var curBuf strings.Builder
	flush := func() {
		if curName != "" {
			schemas[curName] = curBuf.String()
			curBuf.Reset()
		}
	}
	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if trimmed != "" && !strings.HasPrefix(raw, " ") {
			flush()
			inComponents = (trimmed == "components:")
			inSchemas = false
			curName = ""
			continue
		}
		if inComponents && strings.HasPrefix(raw, "  ") && !strings.HasPrefix(raw, "   ") {
			flush()
			inSchemas = (trimmed == "schemas:")
			curName = ""
			continue
		}
		if !inSchemas {
			continue
		}
		if strings.HasPrefix(raw, "    ") && !strings.HasPrefix(raw, "     ") && !strings.HasPrefix(trimmed, "#") {
			flush()
			if idx := strings.IndexByte(trimmed, ':'); idx > 0 {
				curName = strings.Trim(trimmed[:idx], `"'`)
			}
			continue
		}
		if curName != "" {
			curBuf.WriteString(raw)
			curBuf.WriteByte('\n')
		}
	}
	flush()

	for schemaName, rt := range dtoTypes {
		block, ok := schemas[schemaName]
		if !ok {
			t.Errorf("%s: missing schema %q", name, schemaName)
			continue
		}
		for i := 0; i < rt.NumField(); i++ {
			f := rt.Field(i)
			if !f.IsExported() {
				continue
			}
			tag := f.Tag.Get("json")
			if tag == "-" {
				continue
			}
			fieldName := f.Name
			if tag != "" {
				if cut, _, _ := strings.Cut(tag, ","); cut != "" {
					fieldName = cut
				}
			}
			needle := "        " + fieldName + ":"
			if !strings.Contains(block, needle) {
				t.Errorf("%s: schema %q missing field %q (from Go type %s)", name, schemaName, fieldName, rt.Name())
			}
		}
	}
}

// -----------------------------------------------------------------------------
// 4. Full-repository open-source sanitization check (100% preserved!)
// -----------------------------------------------------------------------------

func TestRepositorySanitizationClean(t *testing.T) {
	root := repoRoot(t)
	secretKeyRe := regexp.MustCompile(`(?i)(sk-[A-Za-z0-9]{20,}|ghp_[A-Za-z0-9]{20,}|AKIA[0-9A-Z]{16}|-----BEGIN (RSA |EC |OPENSSH )?PRIVATE KEY-----)`)
	emailRe := regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	privateTermRe := regexp.MustCompile(`(?i)\b(baocode|deepseek-internal|internal\.corp|corp\.local|feishu|larksuite|bytedance|alibaba|tencent|huawei)\b`)
	cjkRe := regexp.MustCompile(`[\p{Han}\x{3000}-\x{303F}\x{FF00}-\x{FFEF}]`)

	allowedEmails := map[string]bool{
		"fusyn.top@gmail.com": true,
	}

	// Official Chinese i18n locale catalogs and explicit i18n localization unit tests
	// are the ONLY files permitted to contain CJK characters.
	allowedCJKFiles := map[string]bool{
		filepath.Join("internal", "control", "i18n", "locales", "zh-CN.json"):              true,
		filepath.Join("internal", "control", "extensions", "dsh", "locales", "zh-CN.json"): true,
		filepath.Join("web", "console", "src", "locales", "zh-CN.json"):                    true,
		filepath.Join("internal", "control", "i18n", "i18n_test.go"):                       true,
		filepath.Join("internal", "control", "api", "i18n_test.go"):                        true,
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
			// Gin pulls in upstream open-source github.com/bytedance/sonic as an indirect dependency.
			scanText = strings.ReplaceAll(scanText, "github.com/bytedance/sonic", "")
		}
		if m := privateTermRe.FindString(scanText); m != "" {
			t.Errorf("sanitization failure (private term) in %s: %q", rel, m)
		}
		if !allowedCJKFiles[rel] {
			if m := cjkRe.FindString(text); m != "" {
				t.Errorf("sanitization failure (non-English CJK character) in %s: %q", rel, m)
			}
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
