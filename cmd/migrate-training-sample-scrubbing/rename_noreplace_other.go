//go:build !linux && !windows && !darwin

package main

import (
	"errors"
	"os"
)

func renameNoReplace(oldPath, newPath string) error {
	if err := os.Link(oldPath, newPath); err != nil {
		return err
	}
	if err := os.Remove(oldPath); err != nil {
		removeLinkErr := os.Remove(newPath)
		return errors.Join(err, removeLinkErr)
	}
	return nil
}
