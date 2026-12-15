//go:build go1.24

package middleware

import "os"

func openStaticFile(root, name string) (*os.File, error) {
	return os.OpenInRoot(root, name)
}
