// Package localfile resolves image references an agent gives to local paths:
// file:// URLs, ~/ paths and paths relative to the MCP process's working
// directory. It follows Magpie internal/imagemcp/imagemcp.go's reference
// resolution at commit 74563e10410e4e3fe3a90cad4f06fc2f5ea38707.
// Magpie is Copyright (c) 2026 yetone, MIT licensed.
package localfile

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Resolve returns value as an absolute, cleaned local path. It understands
// file:// URLs without a host, expands a leading ~/ and resolves a relative
// path against the current working directory.
func Resolve(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("local path is empty")
	}
	if value == "~" || strings.HasPrefix(value, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("find the home directory: %w", err)
		}
		if value == "~" {
			value = home
		} else {
			value = filepath.Join(home, value[2:])
		}
	}
	if len(value) >= len("file://") && strings.EqualFold(value[:len("file://")], "file://") {
		u, err := url.Parse(value)
		if err != nil || !strings.EqualFold(u.Scheme, "file") {
			return "", fmt.Errorf("invalid file URL %q", value)
		}
		if u.Host != "" || u.User != nil {
			return "", fmt.Errorf("file URL must name a local path without a host")
		}
		path := u.Path
		if runtime.GOOS == "windows" && len(path) >= 3 && path[0] == '/' && path[2] == ':' {
			path = path[1:]
		}
		value = filepath.FromSlash(path)
	}
	if !filepath.IsAbs(value) {
		cwd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("find the working directory: %w", err)
		}
		value = filepath.Join(cwd, value)
	}
	return filepath.Clean(value), nil
}
