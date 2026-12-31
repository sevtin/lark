package utils

import (
	"os"

	"gopkg.in/yaml.v3"
)

func ReadYAML(path string, target any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return yaml.Unmarshal(data, target)
}
