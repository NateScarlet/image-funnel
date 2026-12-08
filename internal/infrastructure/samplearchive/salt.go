package samplearchive

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// LoadOrCreateSalt 确保归档的稳定随机盐存在且可读，返回用于伪名化的盐。
func LoadOrCreateSalt(archiveRoot string) (string, error) {
	return loadOrCreateSalt(SaltPath(archiveRoot))
}

func loadOrCreateSalt(saltPath string) (string, error) {
	salt, err := os.ReadFile(saltPath)
	if err == nil {
		return useSalt(saltPath, salt)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("read sample archive salt %s: %w", saltPath, err)
	}

	if err := os.MkdirAll(filepath.Dir(saltPath), 0o755); err != nil {
		return "", fmt.Errorf("create sample archive salt %s: %w", saltPath, err)
	}

	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", fmt.Errorf("generate sample archive salt %s: %w", saltPath, err)
	}
	newSalt := hex.EncodeToString(random[:])

	file, err := os.OpenFile(saltPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			salt, readErr := os.ReadFile(saltPath)
			if readErr != nil {
				return "", fmt.Errorf("read sample archive salt %s: %w", saltPath, readErr)
			}
			return useSalt(saltPath, salt)
		}
		return "", fmt.Errorf("create sample archive salt %s: %w", saltPath, err)
	}

	_, writeErr := file.WriteString(newSalt)
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return "", fmt.Errorf("write sample archive salt %s: %w", saltPath, cleanupCreatedSalt(saltPath, err))
	}
	if err := restrictSaltPermissions(saltPath); err != nil {
		return "", fmt.Errorf("set sample archive salt permissions %s: %w", saltPath, cleanupCreatedSalt(saltPath, err))
	}
	return newSalt, nil
}

func useSalt(saltPath string, salt []byte) (string, error) {
	saltContent := string(salt)
	if len(saltContent) == 0 {
		return "", fmt.Errorf("read sample archive salt %s: empty salt", saltPath)
	}
	if _, err := hex.DecodeString(saltContent); err != nil {
		return "", fmt.Errorf("read sample archive salt %s: invalid hex: %w", saltPath, err)
	}
	if err := restrictSaltPermissions(saltPath); err != nil {
		return "", fmt.Errorf("set sample archive salt permissions %s: %w", saltPath, err)
	}
	return saltContent, nil
}

func cleanupCreatedSalt(saltPath string, err error) error {
	removeErr := os.Remove(saltPath)
	return errors.Join(err, removeErr)
}
