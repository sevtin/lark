package utils

import (
	"net/url"
	"strings"
)

func ParseGitHubURL(value string) (fullName, owner, repo string) {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Scheme != "https" || !strings.EqualFold(parsed.Host, "github.com") || parsed.User != nil {
		return "", "", ""
	}
	name := strings.TrimSuffix(strings.TrimPrefix(parsed.Path, "/"), "/")
	name = strings.TrimSuffix(name, ".git")
	owner, repo = SplitRepositoryName(name)
	if owner == "" || repo == "" {
		return "", "", ""
	}
	return owner + "/" + repo, owner, repo
}

func SplitRepositoryName(fullName string) (owner, repo string) {
	owner, repo, ok := strings.Cut(fullName, "/")
	if !ok || !validRepositoryPart(owner) || !validRepositoryPart(repo) {
		return "", ""
	}
	return owner, repo
}

func validRepositoryPart(value string) bool {
	if value == "" || value == "." || value == ".." {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}
