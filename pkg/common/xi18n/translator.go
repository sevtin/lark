package xi18n

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"text/template"

	"github.com/spf13/cast"
	"gopkg.in/yaml.v3"
)

// Translator 结构体用于存储和管理翻译
type Translator struct {
	mu           sync.RWMutex
	translations map[string]map[string]translation
	defaultLang  string // 默认语言
}

// translation 同时保存原文和已解析模板。
// 没有模板动作的翻译可以直接返回原文，避免每次调用都执行 template。
type translation struct {
	text     string
	template *template.Template
	dynamic  bool
}

// New 创建一个 Translator。
func New() *Translator {
	return &Translator{
		translations: make(map[string]map[string]translation),
		defaultLang:  normalizeLang(LANG_EN),
	}
}

// Template 返回 key 对应的已解析模板。
func (t *Translator) Template(lang string, key any) *template.Template {
	keyString, err := cast.ToStringE(key)
	if err != nil {
		return nil
	}
	value, ok := t.find(lang, keyString)
	if !ok {
		return nil
	}
	// Clone 隔离模板命名空间，但仍共享语法树，需要一并复制。
	tp, _ := value.template.Clone()
	for _, associated := range tp.Templates() {
		associated.Tree = associated.Tree.Copy()
	}
	return tp
}

func (t *Translator) find(lang, key string) (translation, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	for _, candidate := range []string{normalizeLang(lang), t.defaultLang} {
		for candidate != "" {
			if value, ok := t.translations[candidate][key]; ok {
				return value, true
			}
			separator := strings.LastIndexByte(candidate, '-')
			if separator < 0 {
				break
			}
			candidate = candidate[:separator]
		}
	}
	return translation{}, false
}

func normalizeLang(lang string) string {
	return strings.ToLower(strings.TrimSpace(strings.ReplaceAll(lang, "_", "-")))
}

// LoadDir 加载目录中的 YAML 翻译，全部解析成功后一次性合并到现有翻译表。
func (t *Translator) LoadDir(dir string) error {
	if dir == "" {
		return fmt.Errorf("translation directory is empty")
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("error reading directory %q: %w", dir, err)
	}

	loaded := make(map[string]map[string]translation)
	for _, file := range files {
		ext := filepath.Ext(file.Name())
		if file.IsDir() || (ext != ".yaml" && ext != ".yml") {
			continue
		}
		lang := normalizeLang(strings.TrimSuffix(file.Name(), ext))
		if lang == "" {
			return fmt.Errorf("empty language in translation file %s", file.Name())
		}
		entries, err := loadFile(filepath.Join(dir, file.Name()))
		if err != nil {
			return fmt.Errorf("error loading translation file %s: %w", file.Name(), err)
		}
		if loaded[lang] == nil {
			loaded[lang] = make(map[string]translation)
		}
		for key, value := range entries {
			loaded[lang][key] = value
		}
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if t.translations == nil {
		t.translations = make(map[string]map[string]translation)
	}
	for lang, entries := range loaded {
		if t.translations[lang] == nil {
			t.translations[lang] = make(map[string]translation)
		}
		for key, value := range entries {
			t.translations[lang][key] = value
		}
	}
	return nil
}

// loadFile 读取并解析单个翻译文件，不修改翻译表。
func loadFile(filePath string) (map[string]translation, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}
	var raw map[any]string
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&raw); err != nil && err != io.EOF {
		return nil, err
	}
	// 每个文件只接受一张翻译表，避免静默丢弃后续 YAML 文档。
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("multiple YAML documents are not supported")
	}
	entries := make(map[string]translation, len(raw))
	for key, text := range raw {
		keyString, err := cast.ToStringE(key)
		if err != nil {
			return nil, fmt.Errorf("invalid translation key %#v: %w", key, err)
		}
		if _, exists := entries[keyString]; exists {
			return nil, fmt.Errorf("duplicate translation key %q", keyString)
		}
		tp, err := template.New("translation").Option("missingkey=error").Parse(text)
		if err != nil {
			return nil, fmt.Errorf("invalid translation template for key %q: %w", keyString, err)
		}
		entries[keyString] = translation{
			text: text, template: tp, dynamic: strings.Contains(text, "{{"),
		}
	}
	return entries, nil
}
