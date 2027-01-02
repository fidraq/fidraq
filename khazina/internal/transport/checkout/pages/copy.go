package pages

import (
	"embed"
	"fmt"
	"regexp"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"golang.org/x/text/language"

	"github.com/fidraq/fidraq/khazina/internal/i18n"
)

//go:embed locales/*.toml
var locales embed.FS

var placeholder = regexp.MustCompile(`\{([a-z_]+)\}`)

type Lookup func(lang language.Tag, key string, found bool)

type Copy struct {
	Lang   language.Tag
	texts  map[string]string
	lookup Lookup
}

type Catalog map[language.Tag]Copy

func LoadCatalog(lookup Lookup) (Catalog, error) {
	out := Catalog{}
	for _, tag := range i18n.Supported {
		raw, err := locales.ReadFile("locales/" + tag.String() + ".toml")
		if err != nil {
			return nil, fmt.Errorf("read the %s checkout copy: %w", tag, err)
		}
		texts := map[string]string{}
		if err := toml.Unmarshal(raw, &texts); err != nil {
			return nil, fmt.Errorf("parse the %s checkout copy: %w", tag, err)
		}
		out[tag] = Copy{Lang: tag, texts: texts, lookup: lookup}
	}
	return out, nil
}

func (c Catalog) For(tag language.Tag) Copy {
	if found, ok := c[tag]; ok {
		return found
	}
	return c[language.English]
}

func (c Copy) T(key string) string {
	text, ok := c.texts[key]
	if c.lookup != nil {
		c.lookup(c.Lang, key, ok)
	}
	if !ok {
		return key
	}
	return text
}

const (
	firstStrongIsolate    = "\u2068"
	popDirectionalIsolate = "\u2069"
)

func (c Copy) F(key string, params map[string]string) string {
	return placeholder.ReplaceAllStringFunc(c.T(key), func(m string) string {
		if v, ok := params[strings.Trim(m, "{}")]; ok {
			return firstStrongIsolate + v + popDirectionalIsolate
		}
		return m
	})
}

func (c Copy) Has(key string) bool {
	_, ok := c.texts[key]
	return ok
}

func (c Copy) Keys() []string {
	keys := make([]string, 0, len(c.texts))
	for k := range c.texts {
		keys = append(keys, k)
	}
	return keys
}

func (c Copy) Placeholders(key string) []string {
	var names []string
	for _, m := range placeholder.FindAllStringSubmatch(c.texts[key], -1) {
		names = append(names, m[1])
	}
	return names
}

func (c Copy) Arabic() bool {
	return c.Lang == language.Arabic
}

func (c Copy) Dir() string {
	if c.Lang == language.Arabic {
		return "rtl"
	}
	return "ltr"
}

var (
	ElementTexts = Words{
		Keys:     []string{"card_request_failed", "card_request_timeout", "card_unavailable", "challenge_close", "challenge_title", "ended_body", "error_generic", "error_offline", "in_progress_body", "invalid_card_number", "invalid_expiry_date", "invalid_security_code", "bad_email", "bad_phone", "need_email", "need_name", "need_phone"},
		Prefixes: []string{"failure_"},
	}
	HostedTexts = Words{
		Keys: []string{"error_generic", "error_offline", "paid_title", "paying", "canceling"},
	}
)

type Words struct {
	Keys     []string
	Prefixes []string
}

func (c Copy) Texts(w Words) map[string]string {
	out := map[string]string{}
	for _, key := range w.Keys {
		out[key] = c.T(key)
	}
	for key, text := range c.texts {
		for _, prefix := range w.Prefixes {
			if strings.HasPrefix(key, prefix) {
				out[key] = text
			}
		}
	}
	return out
}

func (c Copy) Other() language.Tag {
	if c.Lang == language.Arabic {
		return language.English
	}
	return language.Arabic
}

func otherHreflang(c Copy) string {
	return c.Other().String()
}
