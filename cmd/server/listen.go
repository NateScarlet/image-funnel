package main

import (
	"fmt"
	"net"
)

// listenPort 监听所有网卡的指定端口。
// 端口被占用通常意味着上一个实例尚未退出，因此翻译成可操作提示而不是裸露的 socket 错误；
// 其他监听失败保留原始错误。
func listenPort(port string) (net.Listener, error) {
	ln, err := net.Listen("tcp", ":"+port)
	if err != nil {
		if isAddrInUse(err) {
			return nil, fmt.Errorf(
				"port %s is already in use: another ImageFunnel instance may already be running; stop it or set IMAGE_FUNNEL_PORT to another port and retry: %w",
				port, err,
			)
		}
		return nil, err
	}
	return ln, nil
}
