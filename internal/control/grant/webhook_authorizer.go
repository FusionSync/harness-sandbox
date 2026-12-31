package grant

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/ids"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/secret"
)

// Policy Webhook HMAC signing headers:
// Signature = hex(HMAC-SHA256(secret, timestamp + "." + body)).
const (
	HeaderPolicyTimestamp = "X-Harness-Policy-Timestamp"
	HeaderPolicySignature = "X-Harness-Policy-Signature"
)

// Default timing bounds for L3 enterprise PolicyWebhookAuthorizer.
const (
	DefaultPolicyWebhookTimeout = 1500 * time.Millisecond
	MaxPolicyWebhookTimeout     = 1500 * time.Millisecond
	DefaultPolicySWRWindow      = 60 * time.Second
)

// PolicyWebhookConfig configures the optional L3 real-time PolicyWebhookAuthorizer.
type PolicyWebhookConfig struct {
	URL                  string
	Secret               secret.Secret
	Revealer             secret.Revealer
	Timeout              time.Duration // default & hard cap 1.5s
	SWRWindow            time.Duration // default 60s (self-to-own-device non-high-risk grace only)
	AllowPrivateNetworks bool          // default false (SSRF protection ON)
	AllowedCIDRs         []string      // optional explicit internal IP/CIDR allowlist
	Clock                clock.Clock
}

type policyWebhookPayload struct {
	TenantID   string            `json:"tenantId"`
	UserID     string            `json:"userId"`
	Subject    string            `json:"subject,omitempty"`
	Roles      []string          `json:"roles,omitempty"`
	Groups     []string          `json:"groups,omitempty"`
	NodeKey    string            `json:"nodeKey"`
	NodeID     string            `json:"nodeId"`
	ExternalID string            `json:"externalId,omitempty"`
	NodeKind   string            `json:"nodeKind,omitempty"`
	Labels     map[string]string `json:"labels,omitempty"`
	Capability string            `json:"capability,omitempty"`
	Protocol   string            `json:"protocol,omitempty"`
	SessionID  string            `json:"sessionId,omitempty"`
}

type policyWebhookResponse struct {
	Allowed         bool     `json:"allowed"`
	Abstain         bool     `json:"abstain,omitempty"`
	Preset          Preset   `json:"preset,omitempty"`
	Role            Role     `json:"role,omitempty"`
	Capabilities    []string `json:"capabilities,omitempty"`
	Protocols       []string `json:"protocols,omitempty"`
	AllowedRoots    []string `json:"allowedRoots,omitempty"`
	AllowedSessions []string `json:"allowedSessions,omitempty"`
	AllowTerminal   *bool    `json:"allowTerminal,omitempty"`
	MatchedRule     string   `json:"matchedRule,omitempty"`
	Reason          string   `json:"reason,omitempty"`
}

type sfPolicyCall struct {
	done chan struct{}
	dec  AuthzDecision
	err  error
}

type swrEntry struct {
	decision  AuthzDecision
	expiresAt time.Time
}

// PolicyWebhookAuthorizer implements L3 enterprise real-time policy checks with:
//   - Hard timeout <= 1.5s
//   - Singleflight coalescing for concurrent identical queries
//   - HMAC-SHA256(ts + "." + body) request signing
//   - SSRF defenses (no HTTP redirects, blocks loopback/private/link-local/metadata IPs by default)
//   - Safe fallback: 60s SWR ONLY for previously verified self-to-own-device non-high-risk ops;
//     cross-user shares, new uncached devices, and high-risk ops strictly Fail-Closed.
type PolicyWebhookAuthorizer struct {
	cfg          PolicyWebhookConfig
	revealer     secret.Revealer
	clk          clock.Clock
	httpClient   *http.Client
	allowedCIDRs []netip.Prefix

	sfMu     sync.Mutex
	inFlight map[string]*sfPolicyCall
	swrMu    sync.RWMutex
	swrCache map[string]swrEntry
}

// NewPolicyWebhookAuthorizer constructs an L3 PolicyWebhookAuthorizer.
func NewPolicyWebhookAuthorizer(cfg PolicyWebhookConfig) (*PolicyWebhookAuthorizer, error) {
	u, err := url.Parse(strings.TrimSpace(cfg.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("%w: invalid webhook url %q", ErrSSRFBlocked, cfg.URL)
	}
	if cfg.Timeout <= 0 || cfg.Timeout > MaxPolicyWebhookTimeout {
		cfg.Timeout = DefaultPolicyWebhookTimeout
	}
	if cfg.SWRWindow <= 0 {
		cfg.SWRWindow = DefaultPolicySWRWindow
	}
	rev := cfg.Revealer
	if rev == nil {
		rev = secret.NewRevealer()
	}
	clk := cfg.Clock
	if clk == nil {
		clk = clock.Real()
	}

	var cidrs []netip.Prefix
	for _, raw := range cfg.AllowedCIDRs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if !strings.Contains(raw, "/") {
			if addr, err := netip.ParseAddr(raw); err == nil {
				cidrs = append(cidrs, netip.PrefixFrom(addr, addr.BitLen()))
				continue
			}
		}
		if pfx, err := netip.ParsePrefix(raw); err == nil {
			cidrs = append(cidrs, pfx)
		}
	}

	a := &PolicyWebhookAuthorizer{
		cfg:          cfg,
		revealer:     rev,
		clk:          clk,
		allowedCIDRs: cidrs,
		inFlight:     make(map[string]*sfPolicyCall),
		swrCache:     make(map[string]swrEntry),
	}

	dialer := &net.Dialer{Timeout: cfg.Timeout}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return a.safeDialContext(ctx, dialer, network, addr)
		},
		MaxIdleConns:          16,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   cfg.Timeout,
		ResponseHeaderTimeout: cfg.Timeout,
	}
	a.httpClient = &http.Client{
		Transport: transport,
		Timeout:   cfg.Timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return fmt.Errorf("%w: http redirects are forbidden", ErrSSRFBlocked)
		},
	}
	return a, nil
}

// Name implements Authorizer.
func (a *PolicyWebhookAuthorizer) Name() string { return "policy-webhook" }

// Authorize queries the enterprise policy webhook with singleflight coalescing and
// safe SWR/Fail-Closed semantics on upstream outage.
func (a *PolicyWebhookAuthorizer) Authorize(ctx context.Context, req AuthzRequest) (AuthzDecision, error) {
	sfKey := buildPolicyCacheKey(req)

	a.sfMu.Lock()
	if call, ok := a.inFlight[sfKey]; ok {
		a.sfMu.Unlock()
		select {
		case <-call.done:
			return call.dec, call.err
		case <-ctx.Done():
			return a.handleFailure(req, sfKey, ctx.Err()), nil
		}
	}
	call := &sfPolicyCall{done: make(chan struct{})}
	a.inFlight[sfKey] = call
	a.sfMu.Unlock()

	callCtx, cancel := context.WithTimeout(ctx, a.cfg.Timeout)
	dec, err := a.callWebhook(callCtx, req, sfKey)
	cancel()

	if err != nil {
		dec = a.handleFailure(req, sfKey, err)
		err = nil
	}

	call.dec = dec
	call.err = err
	a.sfMu.Lock()
	delete(a.inFlight, sfKey)
	a.sfMu.Unlock()
	close(call.done)
	return dec, err
}

func (a *PolicyWebhookAuthorizer) callWebhook(ctx context.Context, req AuthzRequest, cacheKey string) (AuthzDecision, error) {
	payload := policyWebhookPayload{
		TenantID:   string(req.Principal.TenantID),
		UserID:     string(req.Principal.UserID),
		Subject:    req.Principal.Subject,
		Roles:      req.Principal.Roles,
		Groups:     req.Principal.Groups,
		NodeKey:    req.Resource.NodeKey.String(),
		NodeID:     string(req.Resource.NodeKey.NodeID),
		ExternalID: string(req.Resource.ExternalID),
		NodeKind:   req.Resource.Kind,
		Labels:     req.Resource.Labels,
		Capability: req.Capability,
		Protocol:   req.Protocol,
		SessionID:  req.SessionID,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return AuthzDecision{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.URL, bytes.NewReader(body))
	if err != nil {
		return AuthzDecision{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")

	ts := strconv.FormatInt(a.clk.Now().UTC().Unix(), 10)
	httpReq.Header.Set(HeaderPolicyTimestamp, ts)
	if !a.cfg.Secret.IsZero() {
		rawSec := a.revealer.Reveal(a.cfg.Secret)
		sig := SignPolicyWebhook(rawSec, ts, body)
		secret.Zeroize(rawSec)
		httpReq.Header.Set(HeaderPolicySignature, sig)
	}

	resp, err := a.httpClient.Do(httpReq)
	if err != nil {
		return AuthzDecision{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return AuthzDecision{}, fmt.Errorf("policy webhook http %d", resp.StatusCode)
	}
	var out policyWebhookResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return AuthzDecision{}, err
	}
	if out.Abstain {
		return AuthzDecision{
			Outcome: OutcomeAbstain,
			Source:  SourceWebhook,
			Reason:  out.Reason,
		}, nil
	}
	if !out.Allowed {
		reason := out.Reason
		if reason == "" {
			reason = "denied by policy webhook"
		}
		return AuthzDecision{
			Outcome:     OutcomeDeny,
			Allowed:     false,
			MatchedRule: out.MatchedRule,
			Source:      SourceWebhook,
			Reason:      reason,
		}, nil
	}

	preset, role, caps, allowTerm := ResolveEffectivePolicy(out.Preset, out.Role, out.Capabilities, nil, out.AllowTerminal)
	reason := out.Reason
	if reason == "" {
		reason = "allowed by policy webhook"
	}
	dec := AuthzDecision{
		Outcome:         OutcomeAllow,
		Allowed:         true,
		Preset:          preset,
		Role:            role,
		Capabilities:    caps,
		Protocols:       out.Protocols,
		AllowedRoots:    out.AllowedRoots,
		AllowedSessions: out.AllowedSessions,
		AllowTerminal:   allowTerm,
		MatchedRule:     out.MatchedRule,
		Source:          SourceWebhook,
		Reason:          reason,
	}

	// Cache ONLY verified self-to-own-device non-high-risk decisions for 60s SWR grace.
	if isSelfOwnDevice(req) && !isHighRiskCapability(req.Capability) {
		a.swrMu.Lock()
		a.swrCache[cacheKey] = swrEntry{
			decision:  dec,
			expiresAt: a.clk.Now().UTC().Add(a.cfg.SWRWindow),
		}
		a.swrMu.Unlock()
	}
	return dec, nil
}

func (a *PolicyWebhookAuthorizer) handleFailure(req AuthzRequest, cacheKey string, cause error) AuthzDecision {
	// SSRF blocks must NEVER be served from SWR cache.
	if !errors.Is(cause, ErrSSRFBlocked) && isSelfOwnDevice(req) && !isHighRiskCapability(req.Capability) {
		now := a.clk.Now().UTC()
		a.swrMu.RLock()
		entry, ok := a.swrCache[cacheKey]
		a.swrMu.RUnlock()
		if ok && now.Before(entry.expiresAt) {
			dec := entry.decision
			dec.Reason = fmt.Sprintf("policy webhook unavailable (%v): served via 60s self-device SWR grace", cause)
			return dec
		}
	}
	return AuthzDecision{
		Outcome:     OutcomeDeny,
		Allowed:     false,
		MatchedRule: "policy_webhook:fail_closed",
		Source:      SourceWebhook,
		Reason:      fmt.Sprintf("policy webhook unavailable (fail-closed): %v", cause),
	}
}

func (a *PolicyWebhookAuthorizer) safeDialContext(ctx context.Context, dialer *net.Dialer, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("%w: bad address %q", ErrSSRFBlocked, addr)
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(ips) == 0 {
		return nil, fmt.Errorf("%w: dns lookup failed for %q", ErrSSRFBlocked, host)
	}
	var allowedAddr string
	for _, ipAddr := range ips {
		parsed, ok := netip.AddrFromSlice(ipAddr.IP)
		if !ok {
			continue
		}
		parsed = parsed.Unmap()
		if !a.isIPAllowed(parsed) {
			return nil, fmt.Errorf("%w: destination IP %s is restricted", ErrSSRFBlocked, parsed.String())
		}
		if allowedAddr == "" {
			allowedAddr = net.JoinHostPort(parsed.String(), port)
		}
	}
	if allowedAddr == "" {
		return nil, fmt.Errorf("%w: no permitted IP addresses for %q", ErrSSRFBlocked, host)
	}
	return dialer.DialContext(ctx, network, allowedAddr)
}

func (a *PolicyWebhookAuthorizer) isIPAllowed(ip netip.Addr) bool {
	if a.cfg.AllowPrivateNetworks {
		return true
	}
	for _, pfx := range a.allowedCIDRs {
		if pfx.Contains(ip) {
			return true
		}
	}
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	// Block CGNAT 100.64.0.0/10 and cloud metadata IPv6 fd00:ec2::254/128.
	cgnat := netip.MustParsePrefix("100.64.0.0/10")
	if cgnat.Contains(ip) {
		return false
	}
	return true
}

// SignPolicyWebhook computes hex(HMAC-SHA256(secret, timestamp + "." + body)).
func SignPolicyWebhook(secretKey []byte, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, secretKey)
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyPolicyWebhookSignature verifies an inbound policy webhook request signature.
func VerifyPolicyWebhookSignature(secretKey []byte, timestamp, signature string, body []byte) bool {
	if len(secretKey) == 0 || timestamp == "" || signature == "" {
		return false
	}
	expected := SignPolicyWebhook(secretKey, timestamp, body)
	return hmac.Equal([]byte(expected), []byte(strings.ToLower(strings.TrimSpace(signature))))
}

func isSelfOwnDevice(req AuthzRequest) bool {
	return req.Resource.NodeKey.Owner != (ids.Owner{}) && req.Principal.Owner() == req.Resource.NodeKey.Owner
}

func isHighRiskCapability(capName string) bool {
	switch capName {
	case CapSettingsAdmin, CapTerminalExec:
		return true
	default:
		return false
	}
}

func buildPolicyCacheKey(req AuthzRequest) string {
	return strings.Join([]string{
		req.Principal.Owner().String(),
		req.Resource.NodeKey.String(),
		string(req.Resource.ExternalID),
		req.Capability,
		req.Protocol,
		req.SessionID,
	}, "|")
}
