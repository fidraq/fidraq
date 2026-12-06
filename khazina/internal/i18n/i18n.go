package i18n

import (
	"context"
	"embed"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"golang.org/x/text/feature/plural"
	"golang.org/x/text/language"

	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

const countParam = "count"

//go:embed locales/*.toml
var locales embed.FS

var (
	Supported   = []language.Tag{language.English, language.Arabic}
	matcher     = language.NewMatcher(Supported)
	placeholder = regexp.MustCompile(`\{([a-z_]+)\}`)
	formNames   = map[string]plural.Form{
		"zero": plural.Zero, "one": plural.One, "two": plural.Two,
		"few": plural.Few, "many": plural.Many, "other": plural.Other,
	}
	Default = mustLoad()
)

type message struct {
	text  string
	forms map[plural.Form]string
}

type locale struct {
	messages map[reason.Reason]message
	values   map[string]map[string]string
}

type Catalog struct {
	locales map[language.Tag]locale
}

type file struct {
	Values   map[string]map[string]string `toml:"values"`
	Messages map[string]any               `toml:"messages"`
}

func mustLoad() *Catalog {
	c, err := Load()
	if err != nil {
		panic(err)
	}
	return c
}

func Load() (*Catalog, error) {
	c := &Catalog{locales: map[language.Tag]locale{}}
	for _, tag := range Supported {
		raw, err := locales.ReadFile("locales/" + tag.String() + ".toml")
		if err != nil {
			return nil, fmt.Errorf("read %s catalog: %w", tag, err)
		}
		var f file
		if err := toml.Unmarshal(raw, &f); err != nil {
			return nil, fmt.Errorf("parse %s catalog: %w", tag, err)
		}
		l, err := parse(f)
		if err != nil {
			return nil, fmt.Errorf("%s catalog: %w", tag, err)
		}
		c.locales[tag] = l
	}
	return c, nil
}

func parse(f file) (locale, error) {
	l := locale{messages: map[reason.Reason]message{}, values: f.Values}
	for key, v := range f.Messages {
		switch v := v.(type) {
		case string:
			l.messages[reason.Reason(key)] = message{text: v}
		case map[string]any:
			forms := map[plural.Form]string{}
			for name, text := range v {
				form, ok := formNames[name]
				s, isText := text.(string)
				if !ok || !isText {
					return locale{}, fmt.Errorf("%s has an unknown plural form %q", key, name)
				}
				forms[form] = s
			}
			l.messages[reason.Reason(key)] = message{forms: forms}
		default:
			return locale{}, fmt.Errorf("%s is neither a text nor plural forms", key)
		}
	}
	return l, nil
}

func Match(acceptLanguage string) language.Tag {
	tags, _, err := language.ParseAcceptLanguage(acceptLanguage)
	if err != nil || len(tags) == 0 {
		return language.English
	}
	_, index, confidence := matcher.Match(tags...)
	if confidence == language.No {
		return language.English
	}
	return Supported[index]
}

type languageKey struct{}

func WithLanguage(ctx context.Context, tag language.Tag) context.Context {
	return context.WithValue(ctx, languageKey{}, tag)
}

func Language(ctx context.Context) language.Tag {
	if tag, ok := ctx.Value(languageKey{}).(language.Tag); ok {
		return tag
	}
	return language.English
}

func (c *Catalog) Message(tag language.Tag, r reason.Reason, params reason.Params) (string, error) {
	l, ok := c.locales[tag]
	if !ok {
		return "", fmt.Errorf("no %s catalog", tag)
	}
	m, ok := l.messages[r]
	if !ok {
		return "", fmt.Errorf("no %s message for %s", tag, r)
	}
	text := m.text
	if m.forms != nil {
		n, err := strconv.Atoi(params[countParam])
		if err != nil {
			return "", fmt.Errorf("%s message %s needs a whole %s: %w", tag, r, countParam, err)
		}
		text = m.forms[pluralForm(tag, n)]
	}
	return l.fill(text, r, params)
}

func (l locale) fill(text string, r reason.Reason, params reason.Params) (string, error) {
	var missing []string
	out := placeholder.ReplaceAllStringFunc(text, func(match string) string {
		name := match[1 : len(match)-1]
		value, ok := params[name]
		if !ok {
			missing = append(missing, name)
			return match
		}
		if translated, ok := l.values[name][value]; ok {
			return translated
		}
		return value
	})
	if len(missing) > 0 {
		return "", fmt.Errorf("message %s is missing %s", r, strings.Join(missing, ", "))
	}
	return out, nil
}

func pluralForm(tag language.Tag, n int) plural.Form {
	if n < 0 {
		n = -n
	}
	return plural.Cardinal.MatchPlural(tag, n, 0, 0, 0, 0)
}

func (c *Catalog) Placeholders(tag language.Tag, r reason.Reason) map[string]bool {
	names := map[string]bool{}
	m := c.locales[tag].messages[r]
	texts := []string{m.text}
	for _, t := range m.forms {
		texts = append(texts, t)
	}
	for _, t := range texts {
		for _, match := range placeholder.FindAllStringSubmatch(t, -1) {
			names[match[1]] = true
		}
	}
	if m.forms != nil {
		names[countParam] = true
	}
	return names
}

func (c *Catalog) Reasons(tag language.Tag) []reason.Reason {
	var out []reason.Reason
	for r := range c.locales[tag].messages {
		out = append(out, r)
	}
	return out
}

func (c *Catalog) Forms(tag language.Tag, r reason.Reason) map[plural.Form]bool {
	m := c.locales[tag].messages[r]
	if m.forms == nil {
		return nil
	}
	out := map[plural.Form]bool{}
	for f := range m.forms {
		out[f] = true
	}
	return out
}

func (c *Catalog) Values(tag language.Tag) map[string]map[string]string {
	return c.locales[tag].values
}
