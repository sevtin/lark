package xi18n

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"text/template"

	"github.com/spf13/cast"
)

var translator = New()

func init() {
	for _, dir := range defaultDirs() {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			continue
		}
		if err := translator.LoadDir(dir); err != nil {
			fmt.Printf("Error loading translations from %s: %v\n", dir, err)
		}
		return
	}
}

// LoadDir 加载全局翻译表。生产环境建议显式调用此函数。
func LoadDir(dir string) error {
	return translator.LoadDir(dir)
}

func defaultDirs() []string {
	dirs := []string{"./i18n"}
	if _, sourceFile, _, ok := runtime.Caller(0); ok {
		dirs = append(dirs, filepath.Clean(filepath.Join(filepath.Dir(sourceFile), "..", "..", "..", "i18n")))
	}
	return dirs
}

func SetDefault(lang string) {
	lang = normalizeLang(lang)
	if lang == "" {
		return
	}
	translator.mu.Lock()
	defer translator.mu.Unlock()
	translator.defaultLang = lang
}

// Translate 翻译 key。data 使用可变参数以兼容旧的两参数调用方式。
func Translate(lang string, key any, data ...map[string]any) string {
	value, err := TranslateErr(lang, key, data...)
	if err != nil {
		fallback, _ := cast.ToStringE(key)
		return fallback
	}
	return value
}

// TranslateErr 翻译 key，并返回 key 转换或模板执行错误。
func TranslateErr(lang string, key any, data ...map[string]any) (string, error) {
	keyString, err := cast.ToStringE(key)
	if err != nil {
		return "", fmt.Errorf("invalid translation key: %w", err)
	}
	value, ok := translator.find(lang, keyString)
	if !ok {
		return keyString, nil
	}
	if !value.dynamic {
		return value.text, nil
	}
	var values map[string]any
	if len(data) > 0 {
		values = data[0]
	}
	return execute(value.template, values)
}

func execute(tp *template.Template, data map[string]any) (string, error) {
	var buf bytes.Buffer
	if err := tp.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}
