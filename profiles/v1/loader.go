package profilesv1

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

var (
	// ErrInvalidProfile indicates a runtime profile failed schema or security validation.
	ErrInvalidProfile = errors.New("profiles/v1: invalid runtime profile")
	// ErrProfileNotFound indicates a requested runtime profile name is not loaded.
	ErrProfileNotFound = errors.New("profiles/v1: runtime profile not found")
)

var (
	profileNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	envKeyRe      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// TemplateVars holds values available for placeholder substitution in profile
// commands, arguments, and environment variables.
type TemplateVars struct {
	Profile       string
	ProfileDir    string
	InstanceID    string
	Slot          int
	Mode          string
	SlotRunDir    string
	IngressSocket string
	IngressPort   int
	Mounts        MountMapping
	Limits        ResourceDefaults
	FusionRoot    string
	NodeBin       string
	Bootstrap     string
	OverlayDir    string
}

// ParseYAML decodes a YAML or JSON runtime profile, applies defaults, and validates it.
func ParseYAML(data []byte) (Profile, error) {
	var p Profile
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&p); err != nil {
		return Profile{}, fmt.Errorf("%w: parse yaml: %v", ErrInvalidProfile, err)
	}
	p = p.ApplyDefaults()
	if err := Validate(p); err != nil {
		return Profile{}, err
	}
	return p, nil
}

// LoadFile reads, parses, and validates a single runtime profile file from disk.
func LoadFile(path string) (Profile, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Profile{}, fmt.Errorf("profiles/v1: resolve %q: %w", path, err)
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return Profile{}, fmt.Errorf("profiles/v1: read %q: %w", abs, err)
	}
	p, err := ParseYAML(raw)
	if err != nil {
		return Profile{}, fmt.Errorf("%s: %w", abs, err)
	}
	p.SourceDir = filepath.Dir(abs)
	return p, nil
}

// LoadDir walks dir (up to depth 2) and loads all *.yaml, *.yml, and *.json
// runtime profile files (skipping *.schema.json files).
func LoadDir(dir string) ([]Profile, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("profiles/v1: resolve dir %q: %w", dir, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("profiles/v1: stat dir %q: %w", abs, err)
	}
	if !info.IsDir() {
		p, err := LoadFile(abs)
		if err != nil {
			return nil, err
		}
		return []Profile{p}, nil
	}

	var files []string
	err = filepath.WalkDir(abs, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			rel, _ := filepath.Rel(abs, path)
			if rel != "." && strings.Count(filepath.ToSlash(rel), "/") >= 2 {
				return filepath.SkipDir
			}
			return nil
		}
		name := strings.ToLower(d.Name())
		if strings.HasSuffix(name, ".schema.json") {
			return nil
		}
		if strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".json") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("profiles/v1: walk %q: %w", abs, err)
	}
	sort.Strings(files)

	out := make([]Profile, 0, len(files))
	for _, f := range files {
		p, err := LoadFile(f)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// ApplyDefaults returns a copy of p with safe generic defaults applied.
func (p Profile) ApplyDefaults() Profile {
	if strings.TrimSpace(p.Mounts.AppHome) == "" {
		p.Mounts.AppHome = DefaultAppHomePath
	}
	if strings.TrimSpace(p.Mounts.Workspace) == "" {
		p.Mounts.Workspace = DefaultWorkspacePath
	}
	if strings.TrimSpace(p.Mounts.Cache) == "" {
		p.Mounts.Cache = DefaultCachePath
	}
	if strings.TrimSpace(p.Mounts.Shared) == "" {
		p.Mounts.Shared = DefaultSharedPath
	}
	if strings.TrimSpace(p.WorkingDir) == "" {
		p.WorkingDir = p.Mounts.Workspace
	}
	if strings.TrimSpace(p.Ingress.Auth) == "" {
		p.Ingress.Auth = IngressAuthNone
	}
	if p.Control != nil && p.Control.Enabled {
		if strings.TrimSpace(p.Control.RuntimeStatePath) == "" {
			p.Control.RuntimeStatePath = "/internal/control/runtime-state"
		}
		if strings.TrimSpace(p.Control.DrainPath) == "" {
			p.Control.DrainPath = "/internal/control/drain"
		}
		if strings.TrimSpace(p.Control.ActionPathPrefix) == "" {
			p.Control.ActionPathPrefix = "/internal/control/"
		}
		if strings.TrimSpace(p.Control.Auth) == "" {
			p.Control.Auth = HealthAuthSupervisor
		}
	}
	if strings.TrimSpace(p.HealthCheck.Type) == "" {
		if p.Ingress.Type == IngressNone {
			p.HealthCheck.Type = HealthCheckExec
		} else {
			p.HealthCheck.Type = HealthCheckSocket
		}
	}
	if p.HealthCheck.Type == HealthCheckHTTP {
		if strings.TrimSpace(p.HealthCheck.Path) == "" {
			p.HealthCheck.Path = "/"
		}
		if strings.TrimSpace(p.HealthCheck.Method) == "" {
			p.HealthCheck.Method = "GET"
		}
		if p.HealthCheck.ExpectedStatus == 0 {
			p.HealthCheck.ExpectedStatus = 200
		}
		if strings.TrimSpace(p.HealthCheck.Auth) == "" {
			p.HealthCheck.Auth = HealthAuthNone
		}
	}
	if p.HealthCheck.IntervalMs <= 0 {
		p.HealthCheck.IntervalMs = 25
	}
	if p.Secrets.Fd3 != nil && p.Secrets.Fd3.Enabled && p.Secrets.Fd3.Version == 0 {
		p.Secrets.Fd3.Version = 1
	}
	for i := range p.MaskedPaths {
		if strings.TrimSpace(p.MaskedPaths[i].Kind) == "" {
			p.MaskedPaths[i].Kind = MaskROBindEmpty
		}
	}
	return p
}

// Validate enforces schema, path-safety, regex, and security invariants on p.
func Validate(p Profile) error {
	if p.APIVersion != APIVersionV1 {
		return fmt.Errorf("%w: unsupported apiVersion %q (want %q)", ErrInvalidProfile, p.APIVersion, APIVersionV1)
	}
	if p.Kind != KindRuntimeProfile {
		return fmt.Errorf("%w: unsupported kind %q (want %q)", ErrInvalidProfile, p.Kind, KindRuntimeProfile)
	}
	if !profileNameRe.MatchString(p.Metadata.Name) {
		return fmt.Errorf("%w: metadata.name %q must match %s", ErrInvalidProfile, p.Metadata.Name, profileNameRe.String())
	}
	if len(p.Command) == 0 || strings.TrimSpace(p.Command[0]) == "" {
		return fmt.Errorf("%w: command must contain at least one non-empty executable", ErrInvalidProfile)
	}
	for i, oa := range p.OptionalArgs {
		if strings.TrimSpace(oa.IfExists) == "" || len(oa.Args) == 0 {
			return fmt.Errorf("%w: optionalArgs[%d] requires non-empty ifExists and args", ErrInvalidProfile, i)
		}
	}

	if err := validateSlotPath("workingDir", p.WorkingDir, false); err != nil {
		return err
	}
	if err := validateSlotPath("mounts.app-home", p.Mounts.AppHome, true); err != nil {
		return err
	}
	if err := validateSlotPath("mounts.workspace", p.Mounts.Workspace, true); err != nil {
		return err
	}
	if err := validateSlotPath("mounts.cache", p.Mounts.Cache, true); err != nil {
		return err
	}
	if err := validateSlotPath("mounts.shared", p.Mounts.Shared, true); err != nil {
		return err
	}
	for i, tp := range p.Tmpfs {
		if err := validateSlotPath(fmt.Sprintf("tmpfs[%d]", i), tp, true); err != nil {
			return err
		}
	}

	switch p.Ingress.Type {
	case IngressUnix:
		if err := validateSlotRunSubpath("ingress.socket", p.Ingress.Socket); err != nil {
			return err
		}
	case IngressTCP:
		if p.Ingress.Port < 0 || p.Ingress.Port > 65535 {
			return fmt.Errorf("%w: ingress.port %d out of range", ErrInvalidProfile, p.Ingress.Port)
		}
	case IngressNone:
	default:
		return fmt.Errorf("%w: unsupported ingress.type %q", ErrInvalidProfile, p.Ingress.Type)
	}

	switch p.Ingress.Auth {
	case IngressAuthNone, IngressAuthBearer:
	default:
		return fmt.Errorf("%w: unsupported ingress.auth %q", ErrInvalidProfile, p.Ingress.Auth)
	}

	if p.Control != nil && p.Control.Enabled {
		if p.Ingress.Type == IngressNone {
			return fmt.Errorf("%w: control requires unix or tcp ingress", ErrInvalidProfile)
		}
		if !strings.HasPrefix(p.Control.RuntimeStatePath, "/") || !strings.HasPrefix(p.Control.DrainPath, "/") || !strings.HasPrefix(p.Control.ActionPathPrefix, "/") {
			return fmt.Errorf("%w: control paths must start with '/'", ErrInvalidProfile)
		}
		switch p.Control.Auth {
		case HealthAuthNone, HealthAuthSupervisor, HealthAuthIngress:
		default:
			return fmt.Errorf("%w: unsupported control.auth %q", ErrInvalidProfile, p.Control.Auth)
		}
	}

	switch p.HealthCheck.Type {
	case HealthCheckHTTP:
		if p.Ingress.Type == IngressNone {
			return fmt.Errorf("%w: http healthCheck requires unix or tcp ingress", ErrInvalidProfile)
		}
		if !strings.HasPrefix(p.HealthCheck.Path, "/") {
			return fmt.Errorf("%w: healthCheck.path %q must start with '/'", ErrInvalidProfile, p.HealthCheck.Path)
		}
		if p.HealthCheck.ExpectedStatus < 0 || p.HealthCheck.ExpectedStatus > 599 {
			return fmt.Errorf("%w: invalid healthCheck.expectedStatus %d", ErrInvalidProfile, p.HealthCheck.ExpectedStatus)
		}
		switch p.HealthCheck.Auth {
		case HealthAuthNone, HealthAuthSupervisor, HealthAuthIngress:
		default:
			return fmt.Errorf("%w: unsupported healthCheck.auth %q", ErrInvalidProfile, p.HealthCheck.Auth)
		}
	case HealthCheckSocket:
		if p.Ingress.Type == IngressNone {
			return fmt.Errorf("%w: socket healthCheck requires unix or tcp ingress", ErrInvalidProfile)
		}
	case HealthCheckExec:
		if len(p.HealthCheck.Command) == 0 || strings.TrimSpace(p.HealthCheck.Command[0]) == "" {
			return fmt.Errorf("%w: exec healthCheck requires non-empty command", ErrInvalidProfile)
		}
	default:
		return fmt.Errorf("%w: unsupported healthCheck.type %q", ErrInvalidProfile, p.HealthCheck.Type)
	}
	if p.HealthCheck.ReadinessTimeoutSeconds < 0 {
		return fmt.Errorf("%w: healthCheck.readinessTimeoutSeconds must be >= 0", ErrInvalidProfile)
	}

	for k, v := range p.Env {
		if !envKeyRe.MatchString(k) {
			return fmt.Errorf("%w: invalid env key %q", ErrInvalidProfile, k)
		}
		if looksLikeSecretValue(v) {
			return fmt.Errorf("%w: env[%q] looks like a hardcoded secret; use secrets.fd3 or secrets.files instead", ErrInvalidProfile, k)
		}
	}

	declaredFileSecrets := make(map[string]string, len(p.Secrets.Files))
	for i, sf := range p.Secrets.Files {
		if err := validateSlotRunSubpath(fmt.Sprintf("secrets.files[%d].path", i), sf.Path); err != nil {
			return err
		}
		if !isValidSecretName(sf.Secret) {
			return fmt.Errorf("%w: secrets.files[%d].secret %q is unsupported", ErrInvalidProfile, i, sf.Secret)
		}
		declaredFileSecrets[sf.Secret] = filepath.Clean(sf.Path)
	}

	for i, ref := range p.EnvSecrets {
		if !envKeyRe.MatchString(ref.Name) {
			return fmt.Errorf("%w: envSecrets[%d].name %q is not a valid env identifier", ErrInvalidProfile, i, ref.Name)
		}
		if !isValidSecretName(ref.Secret) {
			return fmt.Errorf("%w: envSecrets[%d].secret %q is unsupported", ErrInvalidProfile, i, ref.Secret)
		}
		if _, ok := declaredFileSecrets[ref.Secret]; !ok {
			return fmt.Errorf("%w: envSecrets[%d] references %q which is not declared in secrets.files", ErrInvalidProfile, i, ref.Secret)
		}
	}

	if p.Secrets.Fd3 != nil && p.Secrets.Fd3.Enabled {
		if p.Secrets.Fd3.Version < 1 {
			return fmt.Errorf("%w: secrets.fd3.version must be >= 1", ErrInvalidProfile)
		}
		seenKeys := make(map[string]bool, len(p.Secrets.Fd3.Fields))
		for i, f := range p.Secrets.Fd3.Fields {
			key := strings.TrimSpace(f.Key)
			if key == "" || key == "v" {
				return fmt.Errorf("%w: secrets.fd3.fields[%d].key %q is invalid", ErrInvalidProfile, i, f.Key)
			}
			if seenKeys[key] {
				return fmt.Errorf("%w: duplicate secrets.fd3 field key %q", ErrInvalidProfile, key)
			}
			seenKeys[key] = true
			if !isValidSecretName(f.Secret) {
				return fmt.Errorf("%w: secrets.fd3.fields[%d].secret %q is unsupported", ErrInvalidProfile, i, f.Secret)
			}
		}
	}

	if _, err := p.ResolveMaskedPaths(); err != nil {
		return err
	}

	for i, rr := range p.LogRedaction {
		if strings.TrimSpace(rr.Name) == "" {
			return fmt.Errorf("%w: logRedaction[%d].name is required", ErrInvalidProfile, i)
		}
		if strings.TrimSpace(rr.Pattern) == "" {
			return fmt.Errorf("%w: logRedaction[%d].pattern is required", ErrInvalidProfile, i)
		}
		if _, err := regexp.Compile(rr.Pattern); err != nil {
			return fmt.Errorf("%w: logRedaction[%d] (%s) invalid RE2 pattern: %v", ErrInvalidProfile, i, rr.Name, err)
		}
	}

	if p.Resources.MemoryMiB < 0 || p.Resources.CPUMilli < 0 || p.Resources.Pids < 0 || p.Resources.TmpMiB < 0 || p.Resources.HeapMiB < 0 {
		return fmt.Errorf("%w: resource defaults must be non-negative", ErrInvalidProfile)
	}
	if p.IdleSuspendSeconds < 0 {
		return fmt.Errorf("%w: idleSuspendSeconds must be >= 0", ErrInvalidProfile)
	}

	return nil
}

// ResolveMaskedPaths resolves each declared MaskedPath against the profile's mount
// mapping and verifies none escape their mount or target /proc.
func (p Profile) ResolveMaskedPaths() ([]ResolvedMask, error) {
	out := make([]ResolvedMask, 0, len(p.MaskedPaths))
	for i, mp := range p.MaskedPaths {
		kind := strings.TrimSpace(mp.Kind)
		if kind == "" {
			kind = MaskROBindEmpty
		}
		if kind != MaskROBindEmpty && kind != MaskTmpfs {
			return nil, fmt.Errorf("%w: maskedPaths[%d].kind %q unsupported", ErrInvalidProfile, i, kind)
		}
		rel := strings.TrimSpace(mp.Path)
		if rel == "" {
			return nil, fmt.Errorf("%w: maskedPaths[%d].path is required", ErrInvalidProfile, i)
		}

		var target string
		if mp.Mount == "" {
			if !filepath.IsAbs(rel) {
				return nil, fmt.Errorf("%w: maskedPaths[%d].path %q must be absolute when mount is empty", ErrInvalidProfile, i, rel)
			}
			target = filepath.Clean(rel)
		} else {
			if filepath.IsAbs(rel) {
				return nil, fmt.Errorf("%w: maskedPaths[%d].path %q must be relative when mount=%q is set", ErrInvalidProfile, i, rel, mp.Mount)
			}
			base, err := p.MountTarget(mp.Mount)
			if err != nil {
				return nil, fmt.Errorf("%w: maskedPaths[%d].mount: %v", ErrInvalidProfile, i, err)
			}
			joined := filepath.Join(base, rel)
			cleanBase := filepath.Clean(base)
			cleanJoined := filepath.Clean(joined)
			if cleanJoined != cleanBase && !strings.HasPrefix(cleanJoined, cleanBase+"/") {
				return nil, fmt.Errorf("%w: maskedPaths[%d].path %q escapes mount %q", ErrInvalidProfile, i, rel, mp.Mount)
			}
			target = cleanJoined
		}

		if target == "/proc" || strings.HasPrefix(target, "/proc/") {
			return nil, fmt.Errorf("%w: maskedPaths[%d] target %q under /proc is forbidden", ErrInvalidProfile, i, target)
		}
		out = append(out, ResolvedMask{Kind: kind, Target: target})
	}
	return out, nil
}

// MountTarget returns the concrete in-slot path for a logical mount kind.
func (p Profile) MountTarget(kind string) (string, error) {
	switch kind {
	case "app-home":
		return p.Mounts.AppHome, nil
	case "workspace":
		return p.Mounts.Workspace, nil
	case "cache":
		return p.Mounts.Cache, nil
	case "shared":
		return p.Mounts.Shared, nil
	default:
		return "", fmt.Errorf("unknown mount kind %q", kind)
	}
}

// SecretFilePath returns the in-slot tmpfs path for a named secret if declared in secrets.files.
func (p Profile) SecretFilePath(secretName string) (string, bool) {
	for _, sf := range p.Secrets.Files {
		if sf.Secret == secretName {
			return filepath.Clean(sf.Path), true
		}
	}
	return "", false
}

// RenderString performs safe deterministic placeholder substitution without executing arbitrary code.
func RenderString(s string, vars TemplateVars) string {
	if !strings.Contains(s, "{{") {
		return s
	}
	replacer := strings.NewReplacer(
		"{{.Profile}}", vars.Profile,
		"{{.ProfileDir}}", vars.ProfileDir,
		"{{.InstanceID}}", vars.InstanceID,
		"{{.Slot}}", strconv.Itoa(vars.Slot),
		"{{.Mode}}", vars.Mode,
		"{{.SlotRunDir}}", vars.SlotRunDir,
		"{{.IngressSocket}}", vars.IngressSocket,
		"{{.IngressPort}}", strconv.Itoa(vars.IngressPort),
		"{{.Mounts.AppHome}}", vars.Mounts.AppHome,
		"{{.Mounts.Workspace}}", vars.Mounts.Workspace,
		"{{.Mounts.Cache}}", vars.Mounts.Cache,
		"{{.Mounts.Shared}}", vars.Mounts.Shared,
		"{{.Limits.MemoryMiB}}", strconv.Itoa(vars.Limits.MemoryMiB),
		"{{.Limits.CPUMilli}}", strconv.Itoa(vars.Limits.CPUMilli),
		"{{.Limits.Pids}}", strconv.Itoa(vars.Limits.Pids),
		"{{.Limits.TmpMiB}}", strconv.Itoa(vars.Limits.TmpMiB),
		"{{.Limits.HeapMiB}}", strconv.Itoa(vars.Limits.HeapMiB),
		"{{.Paths.FusionRoot}}", vars.FusionRoot,
		"{{.Paths.NodeBin}}", vars.NodeBin,
		"{{.Paths.Bootstrap}}", vars.Bootstrap,
		"{{.Paths.OverlayDir}}", vars.OverlayDir,
	)
	return replacer.Replace(s)
}

// RenderCommand expands Command, Args, and any OptionalArgs whose IfExists path exists on disk.
func (p Profile) RenderCommand(vars TemplateVars) []string {
	out := make([]string, 0, len(p.Command)+len(p.Args)+len(p.OptionalArgs)*2)
	for _, tok := range p.Command {
		out = append(out, RenderString(tok, vars))
	}
	for _, tok := range p.Args {
		out = append(out, RenderString(tok, vars))
	}
	for _, oa := range p.OptionalArgs {
		checkPath := RenderString(oa.IfExists, vars)
		if checkPath == "" {
			continue
		}
		if _, err := os.Stat(checkPath); err == nil {
			for _, tok := range oa.Args {
				out = append(out, RenderString(tok, vars))
			}
		}
	}
	return out
}

// Registry stores validated runtime profiles indexed by metadata.name.
type Registry struct {
	mu       sync.RWMutex
	profiles map[string]Profile
}

// NewRegistry creates a Registry pre-populated with profiles (validating each one).
func NewRegistry(profiles ...Profile) (*Registry, error) {
	r := &Registry{profiles: make(map[string]Profile, len(profiles))}
	for _, p := range profiles {
		if err := r.Register(p); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// LoadRegistryFromPaths loads profiles from a list-separated set of files or directories
// (e.g. "/opt/fusion/profiles:/etc/fusion/profiles"). Missing paths are skipped only when
// skipMissing is true.
func LoadRegistryFromPaths(pathList string, skipMissing bool) (*Registry, error) {
	r := &Registry{profiles: make(map[string]Profile)}
	if strings.TrimSpace(pathList) == "" {
		return r, nil
	}
	for _, entry := range filepath.SplitList(pathList) {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if _, err := os.Stat(entry); errors.Is(err, os.ErrNotExist) && skipMissing {
			continue
		}
		loaded, err := LoadDir(entry)
		if err != nil {
			return nil, err
		}
		for _, p := range loaded {
			if err := r.Register(p); err != nil {
				return nil, err
			}
		}
	}
	return r, nil
}

// Register applies defaults, validates p, and adds or replaces it by metadata.name.
func (r *Registry) Register(p Profile) error {
	p = p.ApplyDefaults()
	if err := Validate(p); err != nil {
		return err
	}
	r.mu.Lock()
	r.profiles[p.Metadata.Name] = p
	r.mu.Unlock()
	return nil
}

// Get retrieves a profile by name.
func (r *Registry) Get(name string) (Profile, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.profiles[strings.TrimSpace(name)]
	return p, ok
}

// Names returns all registered profile names sorted lexicographically.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.profiles))
	for k := range r.profiles {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// Resolve selects a profile by requestedName, falling back to defaultName or a
// sole registered profile when requestedName is empty.
func (r *Registry) Resolve(requestedName, defaultName string) (Profile, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	name := strings.TrimSpace(requestedName)
	if name == "" {
		name = strings.TrimSpace(defaultName)
	}
	if name != "" {
		if p, ok := r.profiles[name]; ok {
			return p, nil
		}
		return Profile{}, fmt.Errorf("%w: %q", ErrProfileNotFound, name)
	}
	if p, ok := r.profiles["default"]; ok {
		return p, nil
	}
	if len(r.profiles) == 1 {
		for _, p := range r.profiles {
			return p, nil
		}
	}
	return Profile{}, fmt.Errorf("%w: no profile specified and no default profile configured", ErrProfileNotFound)
}

func validateSlotPath(field, p string, forbidRunFusion bool) error {
	if !filepath.IsAbs(p) {
		return fmt.Errorf("%w: %s %q must be absolute", ErrInvalidProfile, field, p)
	}
	clean := filepath.Clean(p)
	if clean == "/proc" || strings.HasPrefix(clean, "/proc/") {
		return fmt.Errorf("%w: %s %q under /proc is forbidden", ErrInvalidProfile, field, clean)
	}
	if forbidRunFusion && (clean == "/run/fusion" || strings.HasPrefix(clean, "/run/fusion/")) {
		return fmt.Errorf("%w: %s %q under /run/fusion is forbidden", ErrInvalidProfile, field, clean)
	}
	return nil
}

func validateSlotRunSubpath(field, p string) error {
	if !filepath.IsAbs(p) {
		return fmt.Errorf("%w: %s %q must be absolute", ErrInvalidProfile, field, p)
	}
	clean := filepath.Clean(p)
	if !strings.HasPrefix(clean, DefaultSlotRunDir+"/") || clean == DefaultSlotRunDir {
		return fmt.Errorf("%w: %s %q must be inside %s/", ErrInvalidProfile, field, clean, DefaultSlotRunDir)
	}
	return nil
}

func isValidSecretName(s string) bool {
	switch s {
	case SecretIngressToken, SecretSupervisorToken, SecretInternalToken:
		return true
	default:
		return false
	}
}

func looksLikeSecretValue(v string) bool {
	lower := strings.ToLower(v)
	for _, marker := range []string{"bearer ", "token=", "cookie:", "secret=", "password="} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}
