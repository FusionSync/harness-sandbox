package contract_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"text/template"

	"github.com/harness-sandbox/harness-sandbox/internal/control/autoscale"
	"github.com/harness-sandbox/harness-sandbox/internal/control/scheduler"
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

	requiredFiles := []string{
		"Chart.yaml",
		"values.yaml",
		"templates/_helpers.tpl",
		"templates/configmap.yaml",
		"templates/secret.yaml",
		"templates/control-deployment.yaml",
		"templates/control-service.yaml",
		"templates/control-pdb.yaml",
		"templates/control-rbac.yaml",
		"templates/supervisor-pool-deployment.yaml",
		"templates/supervisor-service.yaml",
		"templates/supervisor-pdb.yaml",
		"templates/keda-scaledobject.yaml",
		"templates/storage-pvc.yaml",
		"templates/NOTES.txt",
	}
	for _, rel := range requiredFiles {
		p := filepath.Join(chartDir, rel)
		if info, err := os.Stat(p); err != nil || info.Size() == 0 {
			t.Fatalf("expected non-empty chart file %s (err=%v)", rel, err)
		}
	}

	chartYAML := readRepoFile(t, "deploy/helm/harness-sandbox/Chart.yaml")
	for _, want := range []string{"apiVersion: v2", "name: harness-sandbox", "type: application"} {
		if !strings.Contains(chartYAML, want) {
			t.Errorf("Chart.yaml missing %q", want)
		}
	}

	// Verify Go template delimiter, block balance, and real Go text/template AST parsing across all templates.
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
		path := filepath.Join(tplDir, entry.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read template %s: %v", entry.Name(), err)
		}
		content := string(raw)
		if err := validateHelmTemplateSyntax(content); err != nil {
			t.Errorf("template %s syntax error: %v", entry.Name(), err)
		}
		if _, err := template.New(entry.Name()).Funcs(helmFuncs).Parse(content); err != nil {
			t.Errorf("template %s Go text/template parse error: %v", entry.Name(), err)
		}
		// Security red line: never runAsUser: 0 in any Helm template.
		if regexp.MustCompile(`(?m)\brunAsUser:\s*0\b`).MatchString(content) {
			t.Errorf("template %s violates red line: contains runAsUser: 0", entry.Name())
		}
	}

	// Verify least-privilege RBAC in control-rbac.yaml (namespace Role only, pods get/list/patch).
	rbac := readRepoFile(t, "deploy/helm/harness-sandbox/templates/control-rbac.yaml")
	if strings.Contains(rbac, "ClusterRole") {
		t.Errorf("control-rbac.yaml must not grant ClusterRole permissions")
	}
	for _, want := range []string{"kind: Role", "kind: RoleBinding", `resources: ["pods"]`, `verbs: ["get", "list", "patch"]`, "pod-deletion-cost"} {
		if !strings.Contains(rbac, want) {
			t.Errorf("control-rbac.yaml missing %q", want)
		}
	}

	// Verify L1 / L0 securityProfile switching, preStop drain hook, 180s grace, RWX PVC.
	helpers := readRepoFile(t, "deploy/helm/harness-sandbox/templates/_helpers.tpl")
	for _, want := range []string{
		`eq $profile "L0"`,
		`eq $profile "L1"`,
		"procMount: Unmasked",
		"runAsUser: 1000",
		"runAsNonRoot: true",
		"readOnlyRootFilesystem: true",
	} {
		if !strings.Contains(helpers, want) {
			t.Errorf("_helpers.tpl missing %q", want)
		}
	}

	supDeploy := readRepoFile(t, "deploy/helm/harness-sandbox/templates/supervisor-pool-deployment.yaml")
	for _, want := range []string{
		"hostUsers: false",
		"terminationGracePeriodSeconds:",
		"180",
		"preStop:",
		"persistentVolumeClaim:",
		"harness-sandbox.supervisorSecurityContext",
	} {
		if !strings.Contains(supDeploy, want) {
			t.Errorf("supervisor-pool-deployment.yaml missing %q", want)
		}
	}

	pvc := readRepoFile(t, "deploy/helm/harness-sandbox/templates/storage-pvc.yaml")
	if !strings.Contains(pvc, "ReadWriteMany") {
		t.Errorf("storage-pvc.yaml must enforce ReadWriteMany")
	}

	keda := readRepoFile(t, "deploy/helm/harness-sandbox/templates/keda-scaledobject.yaml")
	for _, want := range []string{
		"apiVersion: keda.sh/v1alpha1",
		"kind: ScaledObject",
		"type: metrics-api",
		"/v1/scaler/metrics",
		"harness_warm_slots_deficit",
		"pod-deletion-cost",
	} {
		if !strings.Contains(keda, want) {
			t.Errorf("keda-scaledobject.yaml missing %q", want)
		}
	}

	// Verify L0 seccomp JSON parses cleanly.
	seccompRaw := readRepoFile(t, "deploy/k8s/security/seccomp/harness-bwrap.json")
	var seccompObj map[string]any
	if err := json.Unmarshal([]byte(seccompRaw), &seccompObj); err != nil {
		t.Errorf("deploy/k8s/security/seccomp/harness-bwrap.json invalid JSON: %v", err)
	}
}

func validateHelmTemplateSyntax(src string) error {
	// Strip Helm comments {{/* ... */}} first.
	commentRe := regexp.MustCompile(`(?s)\{\{-?\s*/\*.*?\*/\s*-?\}\}`)
	cleaned := commentRe.ReplaceAllString(src, "")

	depth := 0
	pos := 0
	for {
		openIdx := strings.Index(cleaned[pos:], "{{")
		if openIdx < 0 {
			if strings.Contains(cleaned[pos:], "}}") {
				return os.ErrInvalid
			}
			break
		}
		openAbs := pos + openIdx
		if strings.Contains(cleaned[pos:openAbs], "}}") {
			return os.ErrInvalid
		}
		closeRel := strings.Index(cleaned[openAbs+2:], "}}")
		if closeRel < 0 {
			return os.ErrInvalid
		}
		expr := strings.TrimSpace(cleaned[openAbs+2 : openAbs+2+closeRel])
		expr = strings.TrimPrefix(expr, "-")
		expr = strings.TrimSuffix(expr, "-")
		expr = strings.TrimSpace(expr)

		fields := strings.Fields(expr)
		if len(fields) > 0 {
			switch fields[0] {
			case "if", "range", "with", "define", "block":
				depth++
			case "end":
				depth--
				if depth < 0 {
					return os.ErrInvalid
				}
			}
		}
		pos = openAbs + 2 + closeRel + 2
	}
	if depth != 0 {
		return os.ErrInvalid
	}
	return nil
}

// -----------------------------------------------------------------------------
// 2. Dockerfile & Docker Compose compliance checks
// -----------------------------------------------------------------------------

func TestDockerfilesAndCompose(t *testing.T) {
	baseDF := readRepoFile(t, "runtime/base/Dockerfile")
	for _, want := range []string{
		"golang:1.23",
		"CGO_ENABLED=0",
		"./cmd/harness-supervisor",
		"./cmd/harness-control",
		"./cmd/harness-inner-bwrap",
		"debian:bookworm-slim",
		"bubblewrap",
		"ca-certificates",
		"git",
		"node:22",
		"sandbox",
		"/opt/harness/empty",
		"/opt/harness/bin/harness-supervisor",
		"/opt/harness/serve/bootstrap.mjs",
		"/opt/harness/base/cordis.base.yml",
		"find / -xdev -perm /6000 -type f -exec chmod a-s {} +",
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
		"harness-supervisor:",
		"harness-control:",
		"harness-storage:",
		`user: "1000:1000"`,
		"read_only: true",
		"healthcheck:",
		"HARNESS_SUPERVISOR_API_KEY_FILE",
		"HARNESS_CONTROL_SUPERVISOR_TOKEN_FILE",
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
// 3. OpenAPI 3.1 route coverage, $ref integrity, and Go DTO field alignment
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

	// Verify Go DTO JSON tags exist in supervisor-v1.yaml schemas.
	dtoTypes := map[string]reflect.Type{
		"Mount":           reflect.TypeOf(supervisorv1.Mount{}),
		"Limits":          reflect.TypeOf(supervisorv1.Limits{}),
		"Lease":           reflect.TypeOf(supervisorv1.Lease{}),
		"IdlePolicy":      reflect.TypeOf(supervisorv1.IdlePolicy{}),
		"AuthInjection":   reflect.TypeOf(supervisorv1.AuthInjection{}),
		"EnsureRequest":   reflect.TypeOf(supervisorv1.EnsureRequest{}),
		"EnsureResponse":  reflect.TypeOf(supervisorv1.EnsureResponse{}),
		"Usage":           reflect.TypeOf(supervisorv1.Usage{}),
		"RuntimeSnapshot": reflect.TypeOf(supervisorv1.RuntimeSnapshot{}),
		"SandboxStatus":   reflect.TypeOf(supervisorv1.SandboxStatus{}),
		"DrainRequest":    reflect.TypeOf(supervisorv1.DrainRequest{}),
		"Capacity":        reflect.TypeOf(supervisorv1.Capacity{}),
		"Error":           reflect.TypeOf(supervisorv1.Error{}),
	}
	verifyGoDTOFieldsInOpenAPI(t, "supervisor-v1.yaml", spec, dtoTypes)
}

func TestOpenAPIControlV1Alignment(t *testing.T) {
	spec := readRepoFile(t, "api/openapi/control-v1.yaml")
	if !strings.HasPrefix(spec, "openapi: 3.1.0") {
		t.Fatalf("control-v1.yaml must declare openapi: 3.1.0")
	}

	paths := extractYAMLTopLevelMapKeys(spec, "paths:")
	expectedRoutes := []string{
		controlv1.RouteHealthz,
		controlv1.RouteReadyz,
		"/metrics",
		controlv1.RouteMetrics,
		"/v1/signal/ws",
		meshv1.PrefixV1 + "/signal/ws",
		"/v1/pair/start",
		"/v1/pair/exchange",
		controlv1.RouteIntents,
		controlv1.RouteSandboxes,
		controlv1.RouteSandbox,
		controlv1.RouteSandboxEnsure,
		controlv1.RouteSandboxSuspend,
		controlv1.RouteSandboxStop,
		controlv1.RouteSandboxRevoke,
		"/v1/sandboxes/{id}/proxy/{path}",
		"/v1/tunnel/{id}/{path}",
		controlv1.RouteNodes,
		controlv1.RouteNodesBatchStatus,
		controlv1.RouteNode,
		controlv1.RouteNodeByExternal,
		controlv1.RouteNodeBan,
		controlv1.RouteNodeUnban,
		controlv1.RouteNodeByExternalBan,
		controlv1.RouteNodeByExternalUnban,
		controlv1.RouteTopology,
		"/v1/grants",
		"/v1/grants/{id}",
		controlv1.RouteGrantsByRef,
		"/v1/grants/ticket",
		controlv1.RoutePrincipalRevoke,
		controlv1.RoutePolicySimulate,
		controlv1.RoutePolicyPresets,
		controlv1.RouteConsole,
		"/v1/supervisors",
		"/v1/supervisors/register",
		"/v1/supervisors/heartbeat",
		controlv1.RouteScalerMetrics,
		"/v1/autoscale/metrics",
		"/v1/autoscale/deletion-costs",
	}

	meshSubpaths := []string{
		meshv1.PathChallenge,
		meshv1.PathRegister,
		meshv1.PathEndpoints,
		meshv1.PathReady,
		meshv1.PathToken,
		meshv1.PathICEServers,
		meshv1.PathDevices,
		meshv1.PathSignal,
		meshv1.PathClose,
		meshv1.PathAuditReport,
		meshv1.PathTerminalDetail,
		meshv1.PathTerminalUpdate,
		meshv1.PathReportRegister,
		meshv1.PathReportHeartbeat,
		meshv1.PathReportClose,
	}
	for _, sub := range meshSubpaths {
		expectedRoutes = append(expectedRoutes, meshv1.PrefixV1+sub)
		expectedRoutes = append(expectedRoutes, meshv1.PrefixCompat+sub)
	}

	for _, route := range expectedRoutes {
		if !paths[route] {
			t.Errorf("control-v1.yaml missing route %q", route)
		}
	}

	verifyInternalRefs(t, "control-v1.yaml", spec)

	dtoTypes := map[string]reflect.Type{
		"Owner":                       reflect.TypeOf(controlv1.Owner{}),
		"SandboxIntent":               reflect.TypeOf(controlv1.SandboxIntent{}),
		"SandboxView":                 reflect.TypeOf(controlv1.SandboxView{}),
		"SandboxRef":                  reflect.TypeOf(controlv1.SandboxRef{}),
		"NodeView":                    reflect.TypeOf(controlv1.NodeView{}),
		"WebhookEvent":                reflect.TypeOf(controlv1.WebhookEvent{}),
		"ScalerMetrics":               reflect.TypeOf(controlv1.ScalerMetrics{}),
		"PoolSummary":                 reflect.TypeOf(autoscale.PoolSummary{}),
		"SupervisorNode":              reflect.TypeOf(scheduler.SupervisorNode{}),
		"Error":                       reflect.TypeOf(controlv1.Error{}),
		"MeshChallengeRequest":        reflect.TypeOf(meshv1.ChallengeRequest{}),
		"MeshChallengeResponse":       reflect.TypeOf(meshv1.ChallengeResponse{}),
		"MeshRegisterRequest":         reflect.TypeOf(meshv1.RegisterRequest{}),
		"MeshControlPlane":            reflect.TypeOf(meshv1.ControlPlane{}),
		"MeshICEServer":               reflect.TypeOf(meshv1.ICEServer{}),
		"MeshRelayService":            reflect.TypeOf(meshv1.RelayService{}),
		"MeshRegisterResponse":        reflect.TypeOf(meshv1.RegisterResponse{}),
		"MeshEndpointsRequest":        reflect.TypeOf(meshv1.EndpointsRequest{}),
		"MeshReadyRequest":            reflect.TypeOf(meshv1.ReadyRequest{}),
		"MeshTokenResponse":           reflect.TypeOf(meshv1.TokenResponse{}),
		"MeshICEServersResponse":      reflect.TypeOf(meshv1.ICEServersResponse{}),
		"MeshDevice":                  reflect.TypeOf(meshv1.Device{}),
		"MeshDevicesResponse":         reflect.TypeOf(meshv1.DevicesResponse{}),
		"MeshSignalRequest":           reflect.TypeOf(meshv1.SignalRequest{}),
		"MeshSignalResponse":          reflect.TypeOf(meshv1.SignalResponse{}),
		"MeshCloseRequest":            reflect.TypeOf(meshv1.CloseRequest{}),
		"MeshAuditReport":             reflect.TypeOf(meshv1.AuditReport{}),
		"MeshTerminalDetailRequest":   reflect.TypeOf(meshv1.TerminalDetailRequest{}),
		"MeshTerminalUpdateRequest":   reflect.TypeOf(meshv1.TerminalUpdateRequest{}),
		"MeshReportRegisterRequest":   reflect.TypeOf(meshv1.ReportRegisterRequest{}),
		"MeshReportRegisterResponse":  reflect.TypeOf(meshv1.ReportRegisterResponse{}),
		"MeshReportHeartbeatRequest":  reflect.TypeOf(meshv1.ReportHeartbeatRequest{}),
		"MeshReportHeartbeatResponse": reflect.TypeOf(meshv1.ReportHeartbeatResponse{}),
		"MeshReportCloseRequest":      reflect.TypeOf(meshv1.ReportCloseRequest{}),
		"BatchNodeStatusRequest":      reflect.TypeOf(controlv1.BatchNodeStatusRequest{}),
		"BatchNodeStatusResponse":     reflect.TypeOf(controlv1.BatchNodeStatusResponse{}),
		"TopologyEdge":                reflect.TypeOf(controlv1.TopologyEdge{}),
		"TopologyResponse":            reflect.TypeOf(controlv1.TopologyResponse{}),
		"PrincipalRevokeRequest":      reflect.TypeOf(controlv1.PrincipalRevokeRequest{}),
		"PrincipalRevokeResponse":     reflect.TypeOf(controlv1.PrincipalRevokeResponse{}),
		"PolicySimulatePrincipal":     reflect.TypeOf(controlv1.PolicySimulatePrincipal{}),
		"PolicySimulateRequest":       reflect.TypeOf(controlv1.PolicySimulateRequest{}),
		"PolicySimulateResponse":      reflect.TypeOf(controlv1.PolicySimulateResponse{}),
	}
	verifyGoDTOFieldsInOpenAPI(t, "control-v1.yaml", spec, dtoTypes)
}

// extractYAMLTopLevelMapKeys extracts 2-space indented keys under a 0-indent section header.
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
		// Match exactly 2-space indented key: "  /path:"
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
	// Collect defined component entries at 4-space indent under components/<group>.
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
		// Normalize sub-pointers like #/components/pathItems/Foo/post/responses -> #/components/pathItems/Foo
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
	// Split schemas section by 4-space indented schema names.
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
// 4. Full-repository open-source sanitization check
// -----------------------------------------------------------------------------

func TestRepositorySanitizationClean(t *testing.T) {
	root := repoRoot(t)
	secretKeyRe := regexp.MustCompile(`(?i)(sk-[A-Za-z0-9]{20,}|ghp_[A-Za-z0-9]{20,}|AKIA[0-9A-Z]{16}|-----BEGIN (RSA |EC |OPENSSH )?PRIVATE KEY-----)`)
	emailRe := regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	privateTermRe := regexp.MustCompile(`(?i)\b(baocode|deepseek-internal|internal\.corp|corp\.local|feishu|larksuite|bytedance|alibaba|tencent|huawei)\b`)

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
		// Skip this test file itself because it contains the regex patterns above.
		if rel == filepath.Join("test", "contract", "stage3b_packaging_contract_test.go") {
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
		if m := privateTermRe.FindString(text); m != "" {
			t.Errorf("sanitization failure (private term) in %s: %q", rel, m)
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
