package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	goi18n "github.com/nicksnyder/go-i18n/v2/i18n"
	"golang.org/x/text/language"
)

//go:embed locales/*.json
var localeFS embed.FS

const (
	ctxLocalizerKey = "harness.i18n.localizer"

	LocaleEn   = "en"
	LocaleZhCN = "zh-CN"
)

var (
	defaultCatalogOnce sync.Once
	defaultCatalog     *Catalog
	langMatcher        = language.NewMatcher([]language.Tag{
		language.English,
		language.SimplifiedChinese,
	})
)

// Catalog wraps a go-i18n/v2 Bundle with thread-safe dynamic message registration
// so pluggable extensions (such as the DSH extension) can register their own localized
// catalogs without hardcoding extension strings in core i18n.
type Catalog struct {
	mu     sync.RWMutex
	bundle *goi18n.Bundle
}

// NewCatalog creates a fresh Catalog pre-loaded with core English and Simplified Chinese messages.
func NewCatalog() *Catalog {
	b := goi18n.NewBundle(language.English)
	b.RegisterUnmarshalFunc("json", json.Unmarshal)
	if _, err := b.LoadMessageFileFS(localeFS, "locales/en.json"); err != nil {
		panic("i18n: load en.json: " + err.Error())
	}
	if _, err := b.LoadMessageFileFS(localeFS, "locales/zh-CN.json"); err != nil {
		panic("i18n: load zh-CN.json: " + err.Error())
	}
	return &Catalog{bundle: b}
}

// DefaultCatalog returns the process-wide default Catalog.
func DefaultCatalog() *Catalog {
	defaultCatalogOnce.Do(func() {
		defaultCatalog = NewCatalog()
	})
	return defaultCatalog
}

// RegisterJSON parses a flat JSON key-value message catalog for locale ("en" or "zh-CN")
// and merges its entries into the Catalog.
func (cat *Catalog) RegisterJSON(locale string, data []byte) error {
	tag, err := language.Parse(strings.TrimSpace(locale))
	if err != nil {
		return fmt.Errorf("i18n: parse locale %q: %w", locale, err)
	}
	cat.mu.Lock()
	defer cat.mu.Unlock()
	if _, err := cat.bundle.ParseMessageFileBytes(data, tag.String()+".json"); err != nil {
		return fmt.Errorf("i18n: parse message catalog for %q: %w", locale, err)
	}
	return nil
}

// RegisterMessages merges a map of messageID -> template strings for locale into the Catalog.
func (cat *Catalog) RegisterMessages(locale string, msgs map[string]string) error {
	if len(msgs) == 0 {
		return nil
	}
	raw, err := json.Marshal(msgs)
	if err != nil {
		return fmt.Errorf("i18n: marshal messages for %q: %w", locale, err)
	}
	return cat.RegisterJSON(locale, raw)
}

// RegisterLocaleFS loads JSON locale files from an embedded or OS fs.FS into the Catalog.
// Each entry in files maps a canonical locale (e.g. "en", "zh-CN") to its path inside fsys.
func (cat *Catalog) RegisterLocaleFS(fsys fs.FS, files map[string]string) error {
	for locale, path := range files {
		raw, err := fs.ReadFile(fsys, path)
		if err != nil {
			return fmt.Errorf("i18n: read %s: %w", path, err)
		}
		if err := cat.RegisterJSON(locale, raw); err != nil {
			return err
		}
	}
	return nil
}

// NewLocalizer constructs a Localizer backed by this Catalog for the given negotiated locale.
func (cat *Catalog) NewLocalizer(locale string) *Localizer {
	if cat == nil {
		cat = DefaultCatalog()
	}
	cat.mu.RLock()
	defer cat.mu.RUnlock()
	if locale == LocaleZhCN {
		return &Localizer{
			locale: LocaleZhCN,
			cat:    cat,
			inner:  goi18n.NewLocalizer(cat.bundle, LocaleZhCN, LocaleEn),
		}
	}
	return &Localizer{
		locale: LocaleEn,
		cat:    cat,
		inner:  goi18n.NewLocalizer(cat.bundle, LocaleEn),
	}
}

// Middleware negotiates locale from ?lang= or Accept-Language and stores a Localizer
// backed by this Catalog in gin.Context.
func (cat *Catalog) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		locale := NegotiateLocale(c.Query("lang"), c.GetHeader("Accept-Language"))
		c.Set(ctxLocalizerKey, cat.NewLocalizer(locale))
		c.Next()
	}
}

// NegotiateLocale picks a supported locale ("en" or "zh-CN") from an explicit
// ?lang= query parameter or an HTTP Accept-Language header, defaulting to "en".
func NegotiateLocale(langParam, acceptLanguage string) string {
	candidates := make([]language.Tag, 0, 4)
	if raw := strings.TrimSpace(langParam); raw != "" {
		if tag, err := language.Parse(raw); err == nil {
			candidates = append(candidates, tag)
		}
	}
	if al := strings.TrimSpace(acceptLanguage); al != "" {
		if tags, _, err := language.ParseAcceptLanguage(al); err == nil {
			candidates = append(candidates, tags...)
		}
	}
	if len(candidates) == 0 {
		return LocaleEn
	}

	_, idx, conf := langMatcher.Match(candidates...)
	if conf == language.No {
		return LocaleEn
	}
	if idx == 1 {
		return LocaleZhCN
	}
	return LocaleEn
}

// Localizer wraps go-i18n/v2 Localizer with the negotiated locale tag.
type Localizer struct {
	locale string
	cat    *Catalog
	inner  *goi18n.Localizer
}

// NewLocalizer constructs a Localizer from DefaultCatalog for the given negotiated locale.
func NewLocalizer(locale string) *Localizer {
	return DefaultCatalog().NewLocalizer(locale)
}

// Locale returns the negotiated canonical locale ("en" or "zh-CN").
func (l *Localizer) Locale() string {
	if l == nil {
		return LocaleEn
	}
	return l.locale
}

// T translates messageID with optional templateData, falling back to fallback (or English).
func (l *Localizer) T(messageID string, templateData map[string]any, fallback string) string {
	if l == nil {
		l = NewLocalizer(LocaleEn)
	}
	cfg := &goi18n.LocalizeConfig{
		MessageID:    messageID,
		TemplateData: templateData,
	}
	if fallback != "" {
		cfg.DefaultMessage = &goi18n.Message{
			ID:    messageID,
			Other: fallback,
		}
	}
	if l.cat != nil {
		l.cat.mu.RLock()
		defer l.cat.mu.RUnlock()
	}
	msg, err := l.inner.Localize(cfg)
	if err != nil || msg == "" {
		if fallback != "" {
			return fallback
		}
		return messageID
	}
	return msg
}

// HasMessage reports whether messageID exists in the catalog.
func (l *Localizer) HasMessage(messageID string) bool {
	if l == nil {
		l = NewLocalizer(LocaleEn)
	}
	if l.cat != nil {
		l.cat.mu.RLock()
		defer l.cat.mu.RUnlock()
	}
	_, err := l.inner.Localize(&goi18n.LocalizeConfig{MessageID: messageID})
	return err == nil
}

// LocalizeDomainDescription translates a registered policy domain description or returns fallback.
func (l *Localizer) LocalizeDomainDescription(domain, fallback string) string {
	key := "cap.domain." + domain + ".description"
	if !l.HasMessage(key) {
		return fallback
	}
	return l.T(key, nil, fallback)
}

// LocalizeCapability translates a registered policy capability's label and description,
// falling back cleanly for custom dynamically registered capabilities.
func (l *Localizer) LocalizeCapability(domain, action, fallbackLabel, fallbackDesc string) (label, desc string) {
	labelKey := "cap." + domain + "." + action + ".label"
	descKey := "cap." + domain + "." + action + ".description"

	label = fallbackLabel
	if label == "" {
		label = action
	}
	if l.HasMessage(labelKey) {
		label = l.T(labelKey, nil, label)
	}

	desc = fallbackDesc
	if l.HasMessage(descKey) {
		desc = l.T(descKey, nil, desc)
	}
	return label, desc
}

// Middleware negotiates locale from ?lang= or Accept-Language using DefaultCatalog.
func Middleware() gin.HandlerFunc {
	return DefaultCatalog().Middleware()
}

// FromContext retrieves the request-scoped Localizer (defaulting to English).
func FromContext(c *gin.Context) *Localizer {
	if c != nil {
		if v, ok := c.Get(ctxLocalizerKey); ok {
			if loc, ok := v.(*Localizer); ok && loc != nil {
				return loc
			}
		}
	}
	return NewLocalizer(LocaleEn)
}
