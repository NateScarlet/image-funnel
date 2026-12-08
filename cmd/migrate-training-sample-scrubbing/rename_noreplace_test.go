package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenameNoReplaceDoesNotOverwriteExistingDestination(t *testing.T) {
	root := t.TempDir()
	oldPath := filepath.Join(root, "old")
	newPath := filepath.Join(root, "new")
	require.NoError(t, os.WriteFile(oldPath, []byte("source"), 0o644))
	require.NoError(t, os.WriteFile(newPath, []byte("existing"), 0o644))

	err := renameNoReplace(oldPath, newPath)
	require.Error(t, err)

	oldContent, readErr := os.ReadFile(oldPath)
	require.NoError(t, readErr)
	assert.Equal(t, []byte("source"), oldContent)
	newContent, readErr := os.ReadFile(newPath)
	require.NoError(t, readErr)
	assert.Equal(t, []byte("existing"), newContent)
}
