//go:build !go1.24

package middleware

import (
	"os"
	"path/filepath"
)

// Older Go releases have no rooted open. Keep the served tree under the
// application's control so it cannot change between resolution and opening.
func openStaticFile(root, name string) (*os.File, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(root, name))
	if err != nil {
		return nil, err
	}
	relative, err := filepath.Rel(root, resolved)
	if err != nil || !filepath.IsLocal(relative) {
		return nil, os.ErrPermission
	}
	return os.Open(resolved)
}
