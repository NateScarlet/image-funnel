package appdir

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDefaultRootUsesImageFunnelDataDir(t *testing.T) {
	dataRoot := t.TempDir()
	t.Setenv("IMAGE_FUNNEL_DATA_DIR", dataRoot)
	assert.Equal(t, dataRoot, DefaultRoot())
}
