package xi18n

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"text/template/parse"
)

func translationDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestLoadDirAtomic(t *testing.T) {
	tr := New()
	if err := tr.LoadDir(translationDir(t, map[string]string{"en.yaml": "hello: old\nkept: retained"})); err != nil {
		t.Fatal(err)
	}
	for name, invalid := range map[string]string{
		"template":  "hello: '{{'",
		"yaml":      "hello: [",
		"duplicate": "1: first\n\"1\": second",
	} {
		t.Run(name, func(t *testing.T) {
			dir := translationDir(t, map[string]string{
				"en.yaml": "hello: new\nadded: partial",
				"zh.yaml": invalid,
			})
			if err := tr.LoadDir(dir); err == nil {
				t.Fatal("expected invalid file to fail")
			}
			if got, ok := tr.find("en", "hello"); !ok || got.text != "old" {
				t.Fatalf("failed load changed existing translation: %+v", got)
			}
			if _, ok := tr.find("en", "added"); ok {
				t.Fatal("failed load published partial translations")
			}
		})
	}
	if err := tr.LoadDir(translationDir(t, map[string]string{"en.yml": "hello: new"})); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"hello": "new", "kept": "retained"} {
		if got, ok := tr.find("en", key); !ok || got.text != want {
			t.Fatalf("%s = %+v, want %q", key, got, want)
		}
	}
}

func TestLanguageFallback(t *testing.T) {
	tr := New()
	if err := tr.LoadDir(translationDir(t, map[string]string{
		"zh-Hant.yaml": "script: traditional",
		"zh.yaml":      "base: Chinese",
		"en.yaml":      "default: English",
		"en-US.yaml":   "regional: American",
	})); err != nil {
		t.Fatal(err)
	}
	tr.defaultLang = "en-us"
	for _, tc := range []struct{ lang, key, want string }{
		{" ZH_hant_TW ", "script", "traditional"},
		{"zh-Hant-TW", "base", "Chinese"},
		{"fr", "regional", "American"},
		{"fr", "default", "English"},
		{"", "default", "English"},
	} {
		if got, ok := tr.find(tc.lang, tc.key); !ok || got.text != tc.want {
			t.Errorf("find(%q, %q) = %+v, want %q", tc.lang, tc.key, got, tc.want)
		}
	}
	if _, ok := tr.find("en", "missing"); ok {
		t.Fatal("unexpected translation for missing key")
	}
}

func TestTemplateIsolation(t *testing.T) {
	tr := New()
	if err := tr.LoadDir(translationDir(t, map[string]string{"en.yaml": "hello: 'Hello {{.Name}}'"})); err != nil {
		t.Fatal(err)
	}
	tp := tr.Template("en", "hello")
	if _, err := tp.Parse("modified"); err != nil {
		t.Fatal(err)
	}
	value, _ := tr.find("en", "hello")
	got, err := execute(value.template, map[string]any{"Name": "Alice"})
	if err != nil || got != "Hello Alice" {
		t.Fatalf("internal template changed: %q, %v", got, err)
	}
	// Executing the internal template must not prevent subsequent cloning.
	if tp := tr.Template("en", "hello"); tp == nil {
		t.Fatal("template unavailable after execution")
	}
}

func TestTranslate(t *testing.T) {
	previous := translator
	translator = New()
	t.Cleanup(func() { translator = previous })
	if err := LoadDir(translationDir(t, map[string]string{
		"en.yaml":    "plain: English\nhello: 'Hello {{.Name}}'\n1989: year",
		"zh-CN.yaml": "plain: Chinese",
	})); err != nil {
		t.Fatal(err)
	}
	SetDefault(" ZH_cn ")
	if got := Translate("fr", "plain"); got != "Chinese" {
		t.Fatalf("default translation = %q", got)
	}
	if got := Translate("en", "hello", map[string]any{"Name": "Alice"}); got != "Hello Alice" {
		t.Fatalf("dynamic translation = %q", got)
	}
	if _, err := TranslateErr("en", "hello"); err == nil {
		t.Fatal("expected missing template data error")
	}
	for _, tc := range []struct {
		key  any
		want string
	}{
		{"hello", "hello"}, {1989, "year"}, {404, "404"},
	} {
		if got := Translate("en", tc.key); got != tc.want {
			t.Errorf("Translate(%v) = %q, want %q", tc.key, got, tc.want)
		}
	}
}

func TestLoadDirSkipsDirectories(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested.yaml"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := New().LoadDir(dir); err != nil {
		t.Fatal(err)
	}
	if err := New().LoadDir(""); err == nil {
		t.Fatal("expected empty directory error")
	}
}

func TestConcurrentLoadAndLookup(t *testing.T) {
	tr := New()
	dir := translationDir(t, map[string]string{"en.yaml": "hello: 'Hello {{.Name}}'"})
	if err := tr.LoadDir(dir); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Go(func() {
			for j := 0; j < 30; j++ {
				if err := tr.LoadDir(dir); err != nil {
					t.Error(err)
					return
				}
				tp := tr.Template("en", "hello")
				got, err := execute(tp, map[string]any{"Name": fmt.Sprint(j)})
				if err != nil || got != "Hello "+fmt.Sprint(j) {
					t.Errorf("concurrent translation = %q, %v", got, err)
				}
			}
		})
	}
	wg.Wait()
}

func TestTemplateTreeIsolation(t *testing.T) {
	tr := New()
	if err := tr.LoadDir(translationDir(t, map[string]string{
		"en.yaml": `hello: 'Hello {{template "name" .}}{{define "name"}}Alice{{end}}'`,
	})); err != nil {
		t.Fatal(err)
	}
	tp := tr.Template("en", "hello")
	// Clone alone shares parse trees, which are exported and mutable.
	tp.Tree.Root.Nodes[0].(*parse.TextNode).Text[0] = 'X'
	tp.Lookup("name").Tree.Root.Nodes[0].(*parse.TextNode).Text[0] = 'X'
	value, _ := tr.find("en", "hello")
	got, err := execute(value.template, nil)
	if err != nil || got != "Hello Alice" {
		t.Fatalf("mutating cloned trees changed internal template: %q, %v", got, err)
	}
}

func TestTranslateErrInvalidKey(t *testing.T) {
	if _, err := TranslateErr("en", struct{}{}); err == nil {
		t.Fatal("unsupported key must return an error")
	}
}

func TestLoadDirRejectsMultipleDocuments(t *testing.T) {
	tr := New()
	dir := translationDir(t, map[string]string{
		"en.yaml": "first: one\n---\nsecond: two\n",
	})
	if err := tr.LoadDir(dir); err == nil {
		t.Fatal("multiple YAML documents must not be silently truncated")
	}
	if _, ok := tr.find("en", "first"); ok {
		t.Fatal("invalid file published translations")
	}
}
