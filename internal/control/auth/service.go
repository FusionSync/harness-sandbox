package auth

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/harness-sandbox/harness-sandbox/internal/control/lease"
	"github.com/harness-sandbox/harness-sandbox/internal/control/store"
	"github.com/harness-sandbox/harness-sandbox/internal/pkg/clock"
)

// Sentinel errors for auth and user management.
var (
	ErrUnauthenticated   = errors.New("auth: unauthenticated")
	ErrForbidden         = errors.New("auth: forbidden")
	ErrAlreadySetup      = errors.New("auth: system already initialized")
	ErrInvalidCredential = errors.New("auth: invalid username or password")
	ErrUserDisabled      = errors.New("auth: user account is disabled")
	ErrUserNotFound      = errors.New("auth: user not found")
	ErrExternalPassword  = errors.New("auth: external users cannot have local passwords")
	ErrInvalidPairing    = errors.New("auth: invalid or expired pairing code")
	ErrConflict          = errors.New("auth: conflict")
)

// Principal is the authenticated caller identity attached to every request context.
type Principal struct {
	UserID       uuid.UUID `json:"userId"`
	Username     string    `json:"username,omitempty"`
	DisplayName  string    `json:"displayName,omitempty"`
	PlatformRole string    `json:"platformRole"` // "admin" | "member"
	AuthProvider string    `json:"authProvider"`
	AuthSubject  string    `json:"authSubject"`
	Subject      string    `json:"subject,omitempty"`
	ExpiresAt    time.Time `json:"expiresAt,omitempty"`
}

// IsAdmin returns true if the caller has platform_role == "admin".
func (p Principal) IsAdmin() bool {
	return p.PlatformRole == store.PlatformRoleAdmin
}

type jwtClaims struct {
	PlatformRole string `json:"role"`
	Username     string `json:"username,omitempty"`
	AuthProvider string `json:"provider,omitempty"`
	AuthSubject  string `json:"auth_sub,omitempty"`
	NodeSubject  string `json:"node_sub,omitempty"`
	jwt.RegisteredClaims
}

type pairingPayload struct {
	UserID uuid.UUID `json:"userId"`
}

// PairingCode is returned by StartPairing.
type PairingCode struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// Service manages standalone local auth (setup/login/password), user CRUD,
// external shadow user sync, JWT issuance/verification (golang-jwt/jwt/v5),
// bcrypt password hashing, and one-time pairing codes.
type Service struct {
	db       *gorm.DB
	jwtKey   []byte
	tokenTTL time.Duration
	pairing  lease.PairingStore
	clk      clock.Clock

	mu      sync.RWMutex
	apiKeys map[string]uuid.UUID // static API key -> users.id
}

// Config configures auth.Service.
type Config struct {
	DB        *gorm.DB
	JWTSecret []byte
	TokenTTL  time.Duration
	Pairing   lease.PairingStore
	Clock     clock.Clock
}

// NewService creates an auth.Service.
func NewService(cfg Config) (*Service, error) {
	if cfg.DB == nil {
		return nil, errors.New("auth: nil DB")
	}
	key := cfg.JWTSecret
	if len(key) == 0 {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, fmt.Errorf("auth: generate jwt secret: %w", err)
		}
	}
	ttl := cfg.TokenTTL
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	clk := cfg.Clock
	if clk == nil {
		clk = clock.Real()
	}
	ps := cfg.Pairing
	if ps == nil {
		ps = lease.NewMemoryPresence(clk)
	}
	return &Service{
		db:       cfg.DB,
		jwtKey:   append([]byte(nil), key...),
		tokenTTL: ttl,
		pairing:  ps,
		clk:      clk,
		apiKeys:  make(map[string]uuid.UUID),
	}, nil
}

// IsInitialized returns true once at least one admin user exists.
func (s *Service) IsInitialized(ctx context.Context) (bool, error) {
	var count int64
	if err := s.db.WithContext(ctx).Model(&store.User{}).
		Where("platform_role = ?", store.PlatformRoleAdmin).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// Setup creates the initial local admin user. Returns ErrAlreadySetup (409) once any admin exists.
func (s *Service) Setup(ctx context.Context, username, password, displayName string) (store.User, string, time.Time, error) {
	username = strings.TrimSpace(username)
	if username == "" || len(password) < 6 {
		return store.User{}, "", time.Time{}, fmt.Errorf("username and password (min 6 chars) are required")
	}
	if displayName == "" {
		displayName = username
	}
	hashBytes, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return store.User{}, "", time.Time{}, fmt.Errorf("auth: hash password: %w", err)
	}
	hashStr := string(hashBytes)

	var created store.User
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var adminCount int64
		if err := tx.Model(&store.User{}).Where("platform_role = ?", store.PlatformRoleAdmin).Count(&adminCount).Error; err != nil {
			return err
		}
		if adminCount > 0 {
			return ErrAlreadySetup
		}
		u := store.User{
			AuthProvider: store.AuthProviderLocal,
			AuthSubject:  username,
			Username:     &username,
			PasswordHash: &hashStr,
			PlatformRole: store.PlatformRoleAdmin,
			DisplayName:  displayName,
			Status:       store.UserStatusActive,
		}
		if err := tx.Create(&u).Error; err != nil {
			return err
		}
		created = u
		return nil
	})
	if err != nil {
		return store.User{}, "", time.Time{}, err
	}
	tok, exp, err := s.IssueToken(created, "", s.tokenTTL)
	if err != nil {
		return store.User{}, "", time.Time{}, err
	}
	return created, tok, exp, nil
}

// Login authenticates a local user by username + password using bcrypt.
func (s *Service) Login(ctx context.Context, username, password string) (store.User, string, time.Time, error) {
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return store.User{}, "", time.Time{}, ErrInvalidCredential
	}
	var u store.User
	if err := s.db.WithContext(ctx).
		Where("auth_provider = ? AND username = ?", store.AuthProviderLocal, username).
		First(&u).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return store.User{}, "", time.Time{}, ErrInvalidCredential
		}
		return store.User{}, "", time.Time{}, err
	}
	if u.Status != store.UserStatusActive {
		return store.User{}, "", time.Time{}, ErrUserDisabled
	}
	if u.PasswordHash == nil || bcrypt.CompareHashAndPassword([]byte(*u.PasswordHash), []byte(password)) != nil {
		return store.User{}, "", time.Time{}, ErrInvalidCredential
	}
	tok, exp, err := s.IssueToken(u, "", s.tokenTTL)
	if err != nil {
		return store.User{}, "", time.Time{}, err
	}
	return u, tok, exp, nil
}

// ChangePassword lets a local user change their own password.
func (s *Service) ChangePassword(ctx context.Context, userID uuid.UUID, oldPassword, newPassword string) error {
	if len(newPassword) < 6 {
		return errors.New("new password must be at least 6 characters")
	}
	var u store.User
	if err := s.db.WithContext(ctx).First(&u, "id = ?", userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrUserNotFound
		}
		return err
	}
	if u.AuthProvider != store.AuthProviderLocal {
		return ErrExternalPassword
	}
	if u.PasswordHash == nil || bcrypt.CompareHashAndPassword([]byte(*u.PasswordHash), []byte(oldPassword)) != nil {
		return ErrInvalidCredential
	}
	hashBytes, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	hashStr := string(hashBytes)
	return s.db.WithContext(ctx).Model(&u).Updates(map[string]any{
		"password_hash": hashStr,
		"updated_by":    userID,
		"updated_at":    s.clk.Now().UTC(),
	}).Error
}

// ResetPassword lets an admin reset a local user's password.
func (s *Service) ResetPassword(ctx context.Context, actorID, targetID uuid.UUID, newPassword string) error {
	if len(newPassword) < 6 {
		return errors.New("new password must be at least 6 characters")
	}
	var u store.User
	if err := s.db.WithContext(ctx).First(&u, "id = ?", targetID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrUserNotFound
		}
		return err
	}
	if u.AuthProvider != store.AuthProviderLocal {
		return ErrExternalPassword
	}
	hashBytes, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	hashStr := string(hashBytes)
	return s.db.WithContext(ctx).Model(&u).Updates(map[string]any{
		"password_hash": hashStr,
		"updated_by":    actorID,
		"updated_at":    s.clk.Now().UTC(),
	}).Error
}

// CreateLocalUser creates a local user with bcrypt password hash.
func (s *Service) CreateLocalUser(ctx context.Context, actorID *uuid.UUID, username, password, displayName, role string, extra map[string]any) (store.User, error) {
	username = strings.TrimSpace(username)
	if username == "" || len(password) < 6 {
		return store.User{}, errors.New("username and password (min 6 chars) are required")
	}
	if role == "" {
		role = store.PlatformRoleMember
	}
	if role != store.PlatformRoleAdmin && role != store.PlatformRoleMember {
		return store.User{}, fmt.Errorf("invalid platform_role %q", role)
	}
	if displayName == "" {
		displayName = username
	}
	hashBytes, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return store.User{}, err
	}
	hashStr := string(hashBytes)
	var extraJSON datatypes.JSON
	if len(extra) > 0 {
		raw, _ := json.Marshal(extra)
		extraJSON = datatypes.JSON(raw)
	}
	u := store.User{
		BaseModel: store.BaseModel{
			CreatedBy: actorID,
			UpdatedBy: actorID,
			Extra:     extraJSON,
		},
		AuthProvider: store.AuthProviderLocal,
		AuthSubject:  username,
		Username:     &username,
		PasswordHash: &hashStr,
		PlatformRole: role,
		DisplayName:  displayName,
		Status:       store.UserStatusActive,
	}
	if err := s.db.WithContext(ctx).Create(&u).Error; err != nil {
		return store.User{}, err
	}
	return u, nil
}

// UpsertExternalUser idempotently maps (auth_provider, auth_subject) -> users.id.
// External users MUST have password_hash = NULL.
func (s *Service) UpsertExternalUser(ctx context.Context, actorID *uuid.UUID, provider, subject, username, displayName, role, status string, extra map[string]any) (store.User, error) {
	provider = strings.TrimSpace(provider)
	subject = strings.TrimSpace(subject)
	if provider == "" || provider == store.AuthProviderLocal {
		return store.User{}, errors.New("auth_provider must be non-empty and not 'local'")
	}
	if subject == "" {
		return store.User{}, errors.New("auth_subject is required")
	}
	if role == "" {
		role = store.PlatformRoleMember
	}
	if status == "" {
		status = store.UserStatusActive
	}
	var unamePtr *string
	if trimmed := strings.TrimSpace(username); trimmed != "" {
		unamePtr = &trimmed
	}
	var extraJSON datatypes.JSON
	if len(extra) > 0 {
		raw, _ := json.Marshal(extra)
		extraJSON = datatypes.JSON(raw)
	} else {
		extraJSON = datatypes.JSON([]byte("{}"))
	}

	var existing store.User
	err := s.db.WithContext(ctx).
		Where("auth_provider = ? AND auth_subject = ?", provider, subject).
		First(&existing).Error
	if err == nil {
		updates := map[string]any{
			"platform_role": role,
			"status":        status,
			"updated_by":    actorID,
			"updated_at":    s.clk.Now().UTC(),
		}
		if displayName != "" {
			updates["display_name"] = displayName
		}
		if unamePtr != nil {
			updates["username"] = unamePtr
		}
		if len(extra) > 0 {
			updates["extra"] = extraJSON
		}
		if uerr := s.db.WithContext(ctx).Model(&existing).Updates(updates).Error; uerr != nil {
			return store.User{}, uerr
		}
		if ferr := s.db.WithContext(ctx).First(&existing, "id = ?", existing.ID).Error; ferr != nil {
			return store.User{}, ferr
		}
		return existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return store.User{}, err
	}

	created := store.User{
		BaseModel: store.BaseModel{
			CreatedBy: actorID,
			UpdatedBy: actorID,
			Extra:     extraJSON,
		},
		AuthProvider: provider,
		AuthSubject:  subject,
		Username:     unamePtr,
		PasswordHash: nil, // strictly NULL for external users
		PlatformRole: role,
		DisplayName:  displayName,
		Status:       status,
	}
	if err := s.db.WithContext(ctx).Create(&created).Error; err != nil {
		return store.User{}, err
	}
	return created, nil
}

// GetUser fetches a user by UUID.
func (s *Service) GetUser(ctx context.Context, id uuid.UUID) (store.User, error) {
	var u store.User
	if err := s.db.WithContext(ctx).First(&u, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return store.User{}, ErrUserNotFound
		}
		return store.User{}, err
	}
	return u, nil
}

// ListUsers lists users with optional filters.
func (s *Service) ListUsers(ctx context.Context, status, provider, q string) ([]store.User, error) {
	tx := s.db.WithContext(ctx).Model(&store.User{})
	if status != "" {
		tx = tx.Where("status = ?", status)
	}
	if provider != "" {
		tx = tx.Where("auth_provider = ?", provider)
	}
	if q = strings.TrimSpace(q); q != "" {
		like := "%" + q + "%"
		tx = tx.Where("username LIKE ? OR display_name LIKE ? OR auth_subject LIKE ?", like, like, like)
	}
	var users []store.User
	if err := tx.Order("created_at ASC").Find(&users).Error; err != nil {
		return nil, err
	}
	return users, nil
}

// UpdateUser updates mutable user profile fields.
func (s *Service) UpdateUser(ctx context.Context, actorID, targetID uuid.UUID, displayName *string, role *string, status *string, extra map[string]any) (store.User, error) {
	var u store.User
	if err := s.db.WithContext(ctx).First(&u, "id = ?", targetID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return store.User{}, ErrUserNotFound
		}
		return store.User{}, err
	}
	updates := map[string]any{
		"updated_by": actorID,
		"updated_at": s.clk.Now().UTC(),
	}
	if displayName != nil {
		updates["display_name"] = *displayName
	}
	if role != nil {
		if *role != store.PlatformRoleAdmin && *role != store.PlatformRoleMember {
			return store.User{}, fmt.Errorf("invalid platform_role %q", *role)
		}
		updates["platform_role"] = *role
	}
	if status != nil {
		if *status != store.UserStatusActive && *status != store.UserStatusDisabled {
			return store.User{}, fmt.Errorf("invalid status %q", *status)
		}
		updates["status"] = *status
	}
	if extra != nil {
		raw, _ := json.Marshal(extra)
		updates["extra"] = datatypes.JSON(raw)
	}
	if err := s.db.WithContext(ctx).Model(&u).Updates(updates).Error; err != nil {
		return store.User{}, err
	}
	if err := s.db.WithContext(ctx).First(&u, "id = ?", targetID).Error; err != nil {
		return store.User{}, err
	}
	return u, nil
}

// IssueToken signs a JWT using golang-jwt/jwt/v5 (HS256) bound to user.ID.
func (s *Service) IssueToken(u store.User, nodeSubject string, ttl time.Duration) (string, time.Time, error) {
	if ttl <= 0 {
		ttl = s.tokenTTL
	}
	now := s.clk.Now().UTC()
	exp := now.Add(ttl)
	var uname string
	if u.Username != nil {
		uname = *u.Username
	}
	claims := jwtClaims{
		PlatformRole: u.PlatformRole,
		Username:     uname,
		AuthProvider: u.AuthProvider,
		AuthSubject:  u.AuthSubject,
		NodeSubject:  nodeSubject,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        store.NewUUIDv7().String(),
			Subject:   u.ID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := tok.SignedString(s.jwtKey)
	if err != nil {
		return "", time.Time{}, err
	}
	return signed, exp, nil
}

// Authenticate validates either a signed JWT or a registered static API key
// and resolves the active user record from `users`.
func (s *Service) Authenticate(ctx context.Context, rawToken string) (Principal, error) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return Principal{}, ErrUnauthenticated
	}

	// 1. Check static API keys (if configured for dev/CI/bootstrap).
	s.mu.RLock()
	uid, isAPIKey := s.apiKeys[rawToken]
	s.mu.RUnlock()
	if isAPIKey {
		u, err := s.GetUser(ctx, uid)
		if err != nil || u.Status != store.UserStatusActive {
			return Principal{}, ErrUnauthenticated
		}
		return userToPrincipal(u, u.AuthSubject, time.Time{}), nil
	}

	// 2. Verify JWT via golang-jwt/jwt/v5.
	var claims jwtClaims
	parsed, err := jwt.ParseWithClaims(rawToken, &claims, func(token *jwt.Token) (any, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return s.jwtKey, nil
	}, jwt.WithTimeFunc(func() time.Time { return s.clk.Now().UTC() }))
	if err != nil || !parsed.Valid {
		return Principal{}, ErrUnauthenticated
	}

	userID, err := uuid.Parse(claims.Subject)
	if err != nil {
		return Principal{}, ErrUnauthenticated
	}
	u, err := s.GetUser(ctx, userID)
	if err != nil {
		return Principal{}, ErrUnauthenticated
	}
	if u.Status != store.UserStatusActive {
		return Principal{}, ErrUserDisabled
	}

	subj := claims.NodeSubject
	if subj == "" {
		subj = u.ID.String()
	}
	var exp time.Time
	if claims.ExpiresAt != nil {
		exp = claims.ExpiresAt.Time
	}
	return userToPrincipal(u, subj, exp), nil
}

// RegisterStaticAPIKey binds a static API key to an existing user UUID.
func (s *Service) RegisterStaticAPIKey(rawKey string, userID uuid.UUID) {
	rawKey = strings.TrimSpace(rawKey)
	if rawKey == "" || userID == uuid.Nil {
		return
	}
	s.mu.Lock()
	s.apiKeys[rawKey] = userID
	s.mu.Unlock()
}

// LoadAPIKeysFile loads optional bootstrap API keys from JSON or key=tenant:user:roles format
// and ensures corresponding external shadow users exist in `users`.
func (s *Service) LoadAPIKeysFile(ctx context.Context, path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("auth: read api keys file: %w", err)
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil
	}

	type jsonEntry struct {
		Key     string   `json:"key"`
		UserID  string   `json:"userId"`
		Subject string   `json:"subject"`
		Roles   []string `json:"roles"`
	}
	if strings.HasPrefix(trimmed, "[") {
		var entries []jsonEntry
		if err := json.Unmarshal([]byte(trimmed), &entries); err != nil {
			return fmt.Errorf("auth: parse api keys json: %w", err)
		}
		for _, e := range entries {
			if err := s.bindBootstrapKey(ctx, e.Key, e.UserID, e.Subject, e.Roles); err != nil {
				return err
			}
		}
		return nil
	}

	sc := bufio.NewScanner(strings.NewReader(trimmed))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, rest, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		parts := strings.Split(rest, ":")
		var userSub string
		var roles []string
		if len(parts) >= 2 {
			userSub = strings.TrimSpace(parts[1])
		} else {
			userSub = strings.TrimSpace(parts[0])
		}
		if len(parts) >= 3 {
			for _, r := range strings.Split(parts[2], ",") {
				if r = strings.TrimSpace(r); r != "" {
					roles = append(roles, r)
				}
			}
		}
		if err := s.bindBootstrapKey(ctx, k, userSub, userSub, roles); err != nil {
			return err
		}
	}
	return sc.Err()
}

func (s *Service) bindBootstrapKey(ctx context.Context, key, userSub, display string, roles []string) error {
	key = strings.TrimSpace(key)
	userSub = strings.TrimSpace(userSub)
	if key == "" || userSub == "" {
		return nil
	}
	role := store.PlatformRoleMember
	for _, r := range roles {
		if r == "admin" || r == "service" {
			role = store.PlatformRoleAdmin
			break
		}
	}
	if display == "" {
		display = userSub
	}
	u, err := s.UpsertExternalUser(ctx, nil, "apikey", userSub, "", display, role, store.UserStatusActive, nil)
	if err != nil {
		return err
	}
	s.RegisterStaticAPIKey(key, u.ID)
	return nil
}

// StartPairing generates a short-lived one-time pairing code (XXXX-YYYY).
func (s *Service) StartPairing(ctx context.Context, userID uuid.UUID, ttl time.Duration) (PairingCode, error) {
	if userID == uuid.Nil {
		return PairingCode{}, ErrUnauthenticated
	}
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	code, err := generatePairingCode()
	if err != nil {
		return PairingCode{}, err
	}
	raw, _ := json.Marshal(pairingPayload{UserID: userID})
	if err := s.pairing.SetPairingCode(ctx, code, raw, ttl); err != nil {
		return PairingCode{}, err
	}
	return PairingCode{
		Code:      code,
		ExpiresAt: s.clk.Now().UTC().Add(ttl),
	}, nil
}

// ExchangePairingCode exchanges a one-time pairing code for a signed node JWT.
func (s *Service) ExchangePairingCode(ctx context.Context, code, nodeSubject string, ttl time.Duration) (string, Principal, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	if code == "" {
		return "", Principal{}, ErrInvalidPairing
	}
	raw, ok, err := s.pairing.TakePairingCode(ctx, code)
	if err != nil || !ok {
		return "", Principal{}, ErrInvalidPairing
	}
	var payload pairingPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", Principal{}, ErrInvalidPairing
	}
	u, err := s.GetUser(ctx, payload.UserID)
	if err != nil || u.Status != store.UserStatusActive {
		return "", Principal{}, ErrInvalidPairing
	}
	if ttl <= 0 {
		ttl = 7 * 24 * time.Hour
	}
	tok, exp, err := s.IssueToken(u, strings.TrimSpace(nodeSubject), ttl)
	if err != nil {
		return "", Principal{}, err
	}
	return tok, userToPrincipal(u, nodeSubject, exp), nil
}

func userToPrincipal(u store.User, subj string, exp time.Time) Principal {
	var uname string
	if u.Username != nil {
		uname = *u.Username
	}
	return Principal{
		UserID:       u.ID,
		Username:     uname,
		DisplayName:  u.DisplayName,
		PlatformRole: u.PlatformRole,
		AuthProvider: u.AuthProvider,
		AuthSubject:  u.AuthSubject,
		Subject:      subj,
		ExpiresAt:    exp,
	}
}

const pairingAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func generatePairingCode() (string, error) {
	var sb strings.Builder
	max := big.NewInt(int64(len(pairingAlphabet)))
	for i := 0; i < 8; i++ {
		if i == 4 {
			sb.WriteByte('-')
		}
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		sb.WriteByte(pairingAlphabet[n.Int64()])
	}
	return sb.String(), nil
}
