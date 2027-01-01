package main

import (
	"fmt"
	"os"
	"path/filepath"
)

type AgentError struct {
	Status  int
	Message string
}

func (e *AgentError) Error() string {
	return e.Message
}

func newError(status int, format string, args ...any) *AgentError {
	return &AgentError{Status: status, Message: fmt.Sprintf(format, args...)}
}

var allowedRoots []string

func setAllowedRoots(raw []string) {
	for _, r := range raw {
		if r == "" {
			continue
		}
		abs, err := filepath.Abs(r)
		if err != nil {
			continue
		}
		if resolved, err := filepath.EvalSymlinks(abs); err == nil {
			abs = resolved
		}
		allowedRoots = append(allowedRoots, abs)
	}
}

// resolvePath mirrors the Python agent's Path(raw).resolve(): absolute,
// symlinks resolved where the path already exists, then checked against
// any configured allowed_roots. A path outside every allowed root is
// rejected with 403 rather than silently clamped, matching the original.
func resolvePath(raw string) (string, error) {
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", newError(400, "invalid path %s", raw)
	}
	abs = filepath.Clean(abs)

	resolved, err := realPath(abs)
	if len(allowedRoots) == 0 {
		if err != nil {
			return abs, nil // unlimited: the file operation reports what's wrong
		}
		return resolved, nil
	}
	if err != nil {
		return "", newError(403, "Path %s can't be checked against the allowed roots.", abs)
	}
	if _, ok := rootOf(resolved); ok {
		return resolved, nil
	}
	return "", newError(403, "Path %s is outside the allowed roots.", resolved)
}

// realPath follows every link in a path, including the folders above a file
// that doesn't exist yet. A link that leads nowhere is an error: comparing the
// text of such a path would say nothing about where a write would land.
func realPath(abs string) (string, error) {
	rest := ""
	for dir := abs; ; {
		resolved, err := filepath.EvalSymlinks(dir)
		if err == nil {
			return filepath.Join(resolved, rest), nil
		}
		if _, lerr := os.Lstat(dir); lerr == nil || !os.IsNotExist(lerr) {
			return "", err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", err
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = parent
	}
}

// rootOf is the allowed root that holds path, by name.
func rootOf(path string) (string, bool) {
	for _, root := range allowedRoots {
		if within(path, root) {
			return root, true
		}
	}
	return "", false
}

func directorySize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	if !info.IsDir() {
		return info.Size()
	}

	var total int64
	filepath.Walk(path, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi == nil {
			return nil
		}
		if !fi.IsDir() {
			total += fi.Size()
		}
		return nil
	})

	return total
}
