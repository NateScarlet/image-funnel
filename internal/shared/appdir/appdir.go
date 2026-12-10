// Package appdir 解析应用数据目录，供服务端与离线命令共享。
package appdir

import (
	"os"
	"path/filepath"
)

const (
	environmentVariable = "IMAGE_FUNNEL_DATA_DIR"
	directoryName       = "io.github.natescarlet.image-funnel"
)

// Root 返回应用数据目录：IMAGE_FUNNEL_DATA_DIR，否则用户配置目录下的应用目录。
func Root() (string, error) {
	if dataDir := os.Getenv(environmentVariable); dataDir != "" {
		return dataDir, nil
	}
	userConfigDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return RootFromUserConfigDir(userConfigDir), nil
}

// RootFromUserConfigDir 把用户配置目录转换为应用数据目录。
func RootFromUserConfigDir(userConfigDir string) string {
	return filepath.Join(userConfigDir, directoryName)
}

// DefaultRoot 返回命令行工具的默认数据目录；解析失败时退化为相对路径的应用目录名。
func DefaultRoot() string {
	root, err := Root()
	if err != nil {
		return RootFromUserConfigDir(".")
	}
	return root
}
