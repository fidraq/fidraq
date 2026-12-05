package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/text/feature/plural"
	"golang.org/x/text/language"

	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

func declaredReasons(t *testing.T) map[string]reason.Reason {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "../pkg/reason/reason.go", nil, 0)
	require.NoError(t, err)
	out := map[string]reason.Reason{}
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			v := spec.(*ast.ValueSpec)
			value, err := strconv.Unquote(v.Values[0].(*ast.BasicLit).Value)
			require.NoError(t, err)
			out[v.Names[0].Name] = reason.Reason(value)
		}
	}
	require.NotEmpty(t, out)
	return out
}

func TestEveryReasonHasAMessageInEveryLanguage(t *testing.T) {
	declared := map[reason.Reason]bool{}
	for _, r := range declaredReasons(t) {
		declared[r] = true
	}
	for _, tag := range Supported {
		inCatalog := map[reason.Reason]bool{}
		for _, r := range Default.Reasons(tag) {
			inCatalog[r] = true
			require.True(t, declared[r], "%s catalog has %s, which no code declares", tag, r)
		}
		for r := range declared {
			require.True(t, inCatalog[r], "%s catalog has no message for %s", tag, r)
		}
	}
}

func TestEveryLanguageUsesTheSamePlaceholders(t *testing.T) {
	for _, r := range declaredReasons(t) {
		want := Default.Placeholders(language.English, r)
		for _, tag := range Supported {
			require.Equal(t, want, Default.Placeholders(tag, r), "%s in %s", r, tag)
		}
	}
}

func cldrForms(tag language.Tag) map[plural.Form]bool {
	forms := map[plural.Form]bool{}
	for n := range 1000 {
		forms[pluralForm(tag, n)] = true
	}
	return forms
}

func TestPluralMessagesHaveExactlyTheFormsTheirLanguageNeeds(t *testing.T) {
	require.Len(t, cldrForms(language.Arabic), 6)
	require.Len(t, cldrForms(language.English), 2)
	for _, r := range declaredReasons(t) {
		isPlural := Default.Forms(language.English, r) != nil
		for _, tag := range Supported {
			forms := Default.Forms(tag, r)
			require.Equal(t, isPlural, forms != nil, "%s is plural in one language and not in %s", r, tag)
			if isPlural {
				require.Equal(t, cldrForms(tag), forms, "%s in %s", r, tag)
			}
		}
	}
}

func TestArabicPicksTheRightPluralForm(t *testing.T) {
	cases := map[int]string{
		0:   "يجب ألا يزيد طول name على 0 حرف.",
		1:   "يجب ألا يزيد طول name على حرف واحد.",
		2:   "يجب ألا يزيد طول name على حرفين.",
		3:   "يجب ألا يزيد طول name على 3 أحرف.",
		11:  "يجب ألا يزيد طول name على 11 حرفًا.",
		100: "يجب ألا يزيد طول name على 100 حرف.",
		256: "يجب ألا يزيد طول name على 256 حرفًا.",
	}
	for n, want := range cases {
		got, err := Default.Message(language.Arabic, reason.TextTooLong, reason.Params{"field": "name", "count": strconv.Itoa(n)})
		require.NoError(t, err)
		require.Equal(t, want, got, "count %d", n)
	}
	got, err := Default.Message(language.English, reason.TextTooLong, reason.Params{"field": "name", "count": "1"})
	require.NoError(t, err)
	require.Equal(t, "name must be at most 1 character.", got)
}

func TestValuesAreTranslatedAndUnknownValuesShownAsGiven(t *testing.T) {
	got, err := Default.Message(language.Arabic, reason.NoActiveGateway, reason.Params{"environment": "sandbox"})
	require.NoError(t, err)
	require.Equal(t, "لا توجد بوابة مفعّلة للحساب في بيئة الاختبار.", got)

	got, err = Default.Message(language.Arabic, reason.EnvironmentUnknown, reason.Params{"environment": "staging"})
	require.NoError(t, err)
	require.Contains(t, got, "staging")
}

func TestEveryLanguageTranslatesTheSameValues(t *testing.T) {
	want := Default.Values(language.English)
	for _, tag := range Supported {
		got := Default.Values(tag)
		require.Len(t, got, len(want), tag.String())
		for key, values := range want {
			require.Len(t, got[key], len(values), "%s %s", tag, key)
			for value := range values {
				require.NotEmpty(t, got[key][value], "%s has no %s %q", tag, key, value)
			}
		}
	}
}

func TestAMissingParameterIsAnErrorNotABrokenSentence(t *testing.T) {
	_, err := Default.Message(language.English, reason.CurrencyNotAccepted, nil)
	require.ErrorContains(t, err, "currency")
	_, err = Default.Message(language.Arabic, reason.TextTooLong, reason.Params{"field": "name"})
	require.ErrorContains(t, err, "count")
	_, err = Default.Message(language.English, reason.Reason("NO_SUCH_REASON"), nil)
	require.Error(t, err)
}

func TestTheBestSupportedLanguageIsChosen(t *testing.T) {
	cases := map[string]language.Tag{
		"":                         language.English,
		"ar":                       language.Arabic,
		"ar-SA,ar;q=0.9,en;q=0.8":  language.Arabic,
		"en-GB,en;q=0.9":           language.English,
		"fr-FR,fr;q=0.9":           language.English,
		"fr;q=0.9,ar;q=0.8":        language.Arabic,
		"not a language header!!!": language.English,
	}
	for header, want := range cases {
		require.Equal(t, want, Match(header), header)
	}
}

type use struct {
	at     string
	params map[string]bool
}

func reasonUses(t *testing.T, names map[string]reason.Reason) map[reason.Reason][]use {
	t.Helper()
	uses := map[reason.Reason][]use{}
	fset := token.NewFileSet()
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.Contains(path, "/pkg/reason/") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				if sel, ok := n.(*ast.SelectorExpr); ok && isReasonPackage(sel) {
					if r, ok := names[sel.Sel.Name]; ok && uses[r] == nil {
						uses[r] = []use{}
					}
				}
				return true
			}
			for i, arg := range call.Args {
				sel, ok := arg.(*ast.SelectorExpr)
				if !ok || !isReasonPackage(sel) {
					continue
				}
				r, ok := names[sel.Sel.Name]
				if !ok {
					continue
				}
				params, literal := paramsAfter(call.Args, i)
				if literal {
					uses[r] = append(uses[r], use{at: fset.Position(call.Pos()).String(), params: params})
				}
			}
			return true
		})
		return nil
	})
	require.NoError(t, err)
	return uses
}

func isReasonPackage(sel *ast.SelectorExpr) bool {
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == "reason"
}

func paramsAfter(args []ast.Expr, i int) (map[string]bool, bool) {
	if i == len(args)-1 {
		return map[string]bool{}, true
	}
	lit, ok := args[i+1].(*ast.CompositeLit)
	if !ok {
		return nil, false
	}
	typ, ok := lit.Type.(*ast.SelectorExpr)
	if !ok || !isReasonPackage(typ) || typ.Sel.Name != "Params" {
		return nil, false
	}
	params := map[string]bool{}
	for _, elt := range lit.Elts {
		key, ok := elt.(*ast.KeyValueExpr).Key.(*ast.BasicLit)
		if !ok {
			return nil, false
		}
		name, err := strconv.Unquote(key.Value)
		if err != nil {
			return nil, false
		}
		params[name] = true
	}
	return params, true
}

func TestEveryReasonIsUsedAndGivenTheParametersItsMessageNeeds(t *testing.T) {
	names := declaredReasons(t)
	uses := reasonUses(t, names)
	checked := 0
	for name, r := range names {
		found, ok := uses[r]
		require.True(t, ok, "reason.%s is declared but no code uses it", name)
		want := Default.Placeholders(language.English, r)
		for _, u := range found {
			require.Equal(t, want, u.params, "%s gives reason.%s the wrong parameters", u.at, name)
			checked++
		}
	}
	require.Greater(t, checked, 40, "the scan should see most call sites")
}
