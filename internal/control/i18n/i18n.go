package i18n

import (
	"embed"
	"encoding/json"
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
	initOnce      sync.Once
	defaultBundle *goi18n.Bundle
	langMatcher   = language.NewMatcher([]language.Tag{
		language.English,
		language.SimplifiedChinese,
	})
)

func bundle() *goi18n.Bundle {
	initOnce.Do(func() {
		b := goi18n.NewBundle(language.English)
		b.RegisterUnmarshalFunc("json", json.Unmarshal)
		if _, err := b.LoadMessageFileFS(localeFS, "locales/en.json"); err != nil {
			panic("i18n: load en.json: " + err.Error())
		}
		if _, err := b.LoadMessageFileFS(localeFS, "locales/zh-CN.json"); err != nil {
			panic("i18n: load zh-CN.json: " + err.Error())
		}
		defaultBundle = b
	})
	return defaultBundle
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
	inner  *goi18n.Localizer
}

// NewLocalizer constructs a Localizer for the given negotiated locale.
func NewLocalizer(locale string) *Localizer {
	b := bundle()
	if locale == LocaleZhCN {
		return &Localizer{
			locale: LocaleZhCN,
			inner:  goi18n.NewLocalizer(b, LocaleZhCN, LocaleEn),
		}
	}
	return &Localizer{
		locale: LocaleEn,
		inner:  goi18n.NewLocalizer(b, LocaleEn),
	}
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
	_, err := l.inner.Localize(&goi18n.LocalizeConfig{MessageID: messageID})
	return err == nil
}

// LocalizeDomainDescription translates a built-in policy domain description or returns fallback.
func (l *Localizer) LocalizeDomainDescription(domain, fallback string) string {
	key := "cap.domain." + domain + ".description"
	if !l.HasMessage(key) {
		return fallback
	}
	return l.T(key, nil, fallback)
}

// LocalizeCapability translates a built-in policy capability's label and description,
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

// Middleware negotiates locale from ?lang= or Accept-Language and stores a Localizer in gin.Context.
func Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		locale := NegotiateLocale(c.Query("lang"), c.GetHeader("Accept-Language"))
		c.Set(ctxLocalizerKey, NewLocalizer(locale))
		c.Next()
	}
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
