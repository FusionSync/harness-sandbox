package profilesv1

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSchemaJSONValid(t *testing.T) {
	var schema map[string]any
	if err := json.Unmarshal(SchemaJSON, &schema); err != nil {
		t.Fatalf("embedded profile.schema.json invalid JSON: %v", err)
	}
	if schema["$schema"] == "" {
		t.Fatal("missing $schema")
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("missing properties in schema")
	}
	for _, key := range []string{
		"apiVersion", "kind", "metadata", "command", "args", "optionalArgs",
		"workingDir", "env", "envSecrets", "mounts", "tmpfs", "ingress",
		"control", "healthCheck", "secrets", "maskedPaths", "logRedaction",
		"resources", "idleSuspendSeconds",
	} {
		if _, exists := props[key]; !exists {
			t.Errorf("profile.schema.json missing top-level property %q", key)
		}
	}
}

func TestParseAndValidateYAML(t *testing.T) {
	raw := []byte(`
apiVersion: fusion.supervisor/v1
kind: RuntimeProfile
metadata:
  name: web-app
  description: Generic HTTP service profile
command:
  - /usr/bin/python3
args:
  - -m
  - http.server
  - "{{.IngressPort}}"
workingDir: /home/sandbox/workspace
env:
  APP_HOME: "{{.Mounts.AppHome}}"
  PORT: "{{.IngressPort}}"
envSecrets:
  - name: APP_TOKEN_FILE
    secret: ingressToken
mounts:
  app-home: /home/sandbox/.webapp
  workspace: /home/sandbox/workspace
  cache: /home/sandbox/.cache
  shared: /home/sandbox/shared
ingress:
  type: tcp
  port: 0
  auth: bearer
healthCheck:
  type: http
  path: /healthz
  expectedStatus: 200
  auth: none
  readinessTimeoutSeconds: 5
secrets:
  fd3:
    enabled: true
    version: 1
    fields:
      - key: ingressToken
        secret: ingressToken
    includePort: true
  files:
    - path: /run/fusion/slot/secrets/ingress.token
      secret: ingressToken
      mode: "0600"
maskedPaths:
  - mount: app-home
    path: credentials.json
    kind: ro-bind-empty
logRedaction:
  - name: app-cookie
    pattern: '(app-session-[A-Za-z0-9_-]*=)[^;\s]+'
    replacement: '${1}[REDACTED]'
resources:
  memoryMiB: 512
  cpuMilli: 500
  pids: 128
  tmpMiB: 64
idleSuspendSeconds: 900
`)

	p, err := ParseYAML(raw)
	if err != nil {
		t.Fatalf("ParseYAML: %v", err)
	}
	if p.Metadata.Name != "web-app" {
		t.Fatalf("name = %q", p.Metadata.Name)
	}
	if p.Mounts.AppHome != "/home/sandbox/.webapp" {
		t.Fatalf("mounts.app-home = %q", p.Mounts.AppHome)
	}
	masks, err := p.ResolveMaskedPaths()
	if err != nil {
		t.Fatalf("ResolveMaskedPaths: %v", err)
	}
	wantMasks := []ResolvedMask{{Kind: MaskROBindEmpty, Target: "/home/sandbox/.webapp/credentials.json"}}
	if !reflect.DeepEqual(masks, wantMasks) {
		t.Fatalf("masks = %+v, want %+v", masks, wantMasks)
	}

	rendered := p.RenderCommand(TemplateVars{IngressPort: 18080})
	wantCmd := []string{"/usr/bin/python3", "-m", "http.server", "18080"}
	if !reflect.DeepEqual(rendered, wantCmd) {
		t.Fatalf("rendered cmd = %v, want %v", rendered, wantCmd)
	}
}

func TestValidationRejectsInvalidProfiles(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "wrong apiVersion",
			yaml: "apiVersion: wrong/v0\nkind: RuntimeProfile\nmetadata:\n  name: a\ncommand: [/bin/true]\ningress:\n  type: none\nhealthCheck:\n  type: exec\n  command: [/bin/true]\n",
		},
		{
			name: "proc mount forbidden",
			yaml: "apiVersion: fusion.supervisor/v1\nkind: RuntimeProfile\nmetadata:\n  name: a\ncommand: [/bin/true]\nmounts:\n  app-home: /proc/self\ningress:\n  type: none\nhealthCheck:\n  type: exec\n  command: [/bin/true]\n",
		},
		{
			name: "secret in env forbidden",
			yaml: "apiVersion: fusion.supervisor/v1\nkind: RuntimeProfile\nmetadata:\n  name: a\ncommand: [/bin/true]\nenv:\n  FOO: Bearer supersecret\ningress:\n  type: none\nhealthCheck:\n  type: exec\n  command: [/bin/true]\n",
		},
		{
			name: "masked path traversal",
			yaml: "apiVersion: fusion.supervisor/v1\nkind: RuntimeProfile\nmetadata:\n  name: a\ncommand: [/bin/true]\nmaskedPaths:\n  - mount: app-home\n    path: ../../etc/shadow\ningress:\n  type: none\nhealthCheck:\n  type: exec\n  command: [/bin/true]\n",
		},
		{
			name: "invalid regex in logRedaction",
			yaml: "apiVersion: fusion.supervisor/v1\nkind: RuntimeProfile\nmetadata:\n  name: a\ncommand: [/bin/true]\nlogRedaction:\n  - name: bad\n    pattern: '[unclosed'\n    replacement: x\ningress:\n  type: none\nhealthCheck:\n  type: exec\n  command: [/bin/true]\n",
		},
		{
			name: "unix socket outside slot run dir",
			yaml: "apiVersion: fusion.supervisor/v1\nkind: RuntimeProfile\nmetadata:\n  name: a\ncommand: [/bin/true]\ningress:\n  type: unix\n  socket: /tmp/evil.sock\n",
		},
		{
			name: "envSecret without declared secret file",
			yaml: "apiVersion: fusion.supervisor/v1\nkind: RuntimeProfile\nmetadata:\n  name: a\ncommand: [/bin/true]\nenvSecrets:\n  - name: TOK_FILE\n    secret: ingressToken\ningress:\n  type: tcp\n  port: 0\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseYAML([]byte(tc.yaml)); !errors.Is(err, ErrInvalidProfile) {
				t.Fatalf("expected ErrInvalidProfile for %s, got %v", tc.name, err)
			}
		})
	}
}

func TestRegistryLoadDirAndResolve(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "demo")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	profYAML := `
apiVersion: fusion.supervisor/v1
kind: RuntimeProfile
metadata:
  name: demo-web
command: ["/bin/echo", "{{.ProfileDir}}"]
ingress:
  type: tcp
  port: 0
healthCheck:
  type: socket
`
	if err := os.WriteFile(filepath.Join(sub, "profile.yaml"), []byte(profYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	// Schema file should be skipped by LoadDir.
	if err := os.WriteFile(filepath.Join(dir, "profile.schema.json"), SchemaJSON, 0o644); err != nil {
		t.Fatal(err)
	}

	reg, err := LoadRegistryFromPaths(dir, false)
	if err != nil {
		t.Fatalf("LoadRegistryFromPaths: %v", err)
	}
	if !reflect.DeepEqual(reg.Names(), []string{"demo-web"}) {
		t.Fatalf("Names = %v", reg.Names())
	}

	p, err := reg.Resolve("", "")
	if err != nil || p.Metadata.Name != "demo-web" || p.SourceDir != sub {
		t.Fatalf("Resolve sole profile: p=%+v err=%v", p, err)
	}
	if _, err := reg.Resolve("missing", ""); !errors.Is(err, ErrProfileNotFound) {
		t.Fatalf("expected ErrProfileNotFound, got %v", err)
	}
}

func TestExampleStaticWebProfileValid(t *testing.T) {
	p, err := LoadFile(filepath.Join("..", "..", "examples", "profiles", "static-web", "profile.yaml"))
	if err != nil {
		t.Fatalf("LoadFile static-web: %v", err)
	}
	if p.Metadata.Name != "static-web" || p.Ingress.Type != IngressTCP || p.HealthCheck.Type != HealthCheckHTTP {
		t.Fatalf("unexpected static-web profile: %+v", p)
	}
}
