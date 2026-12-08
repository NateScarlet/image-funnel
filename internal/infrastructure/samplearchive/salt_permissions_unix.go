//go:build !windows

package samplearchive

import "os"

func restrictSaltPermissions(saltPath string) error {
	return os.Chmod(saltPath, 0o600)
}
