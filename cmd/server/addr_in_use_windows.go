//go:build windows

package main

import (
	"errors"

	"golang.org/x/sys/windows"
)

// isAddrInUse 判断监听失败是否由端口被占用引起。
// Windows 的 bind 错误是 WSAEADDRINUSE(10048)，而 syscall.EADDRINUSE 只是 Go
// 为兼容 POSIX 造出的值，两者并不相等，因此直接用 Winsock 的错误码判断。
func isAddrInUse(err error) bool {
	return errors.Is(err, windows.WSAEADDRINUSE)
}
