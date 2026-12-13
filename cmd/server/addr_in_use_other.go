//go:build !windows

package main

import (
	"errors"
	"syscall"
)

// isAddrInUse 判断监听失败是否由端口被占用引起。
func isAddrInUse(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE)
}
