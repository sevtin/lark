package utils

import (
	"bytes"
	"errors"
	"go/format"
	"os"
	"path/filepath"
	"strings"
	"text/template"
)

func ParseTemplate(source string) (*template.Template, error) {
	return template.New("output_template").Parse(strings.TrimSpace(source))
}

func RenderGoTemplate(tpl *template.Template, data map[string]any) ([]byte, error) {
	if tpl == nil {
		return nil, errors.New("template is nil")
	}
	var output bytes.Buffer
	if err := tpl.Execute(&output, data); err != nil {
		return nil, err
	}
	return format.Source(output.Bytes())
}

func AppendGoTemplate(tpl *template.Template, data map[string]any, directory, filename string) error {
	if directory == "" || filename == "" {
		return errors.New("directory or filename is empty")
	}
	if tpl == nil {
		return errors.New("template is nil")
	}
	path := filepath.Join(directory, filename)
	original, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var addition bytes.Buffer
	if err := tpl.Execute(&addition, data); err != nil {
		return err
	}
	source := append(append(original, '\n'), addition.Bytes()...)
	formatted, err := format.Source(source)
	if err != nil {
		return err
	}
	return os.WriteFile(path, formatted, FileMode)
}

func CreateGoFile(tpl *template.Template, data map[string]any, directory, filename string) (err error) {
	if directory == "" || filename == "" {
		return errors.New("directory or filename is empty")
	}
	formatted, err := RenderGoTemplate(tpl, data)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(directory, DirectoryMode); err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(directory, filename), os.O_WRONLY|os.O_CREATE|os.O_EXCL, FileMode)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
	}()
	_, err = file.Write(formatted)
	return err
}
