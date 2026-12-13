package main

import (
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// occupyPort 占用一个临时端口并返回端口号，测试结束时释放。
// 与 listenPort 一样监听所有网卡，才能复现真实运行时的绑定冲突。
func occupyPort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", ":0")
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, ln.Close())
	})
	_, port, err := net.SplitHostPort(ln.Addr().String())
	require.NoError(t, err)
	return port
}

func TestListenPort_AddressInUseExplainsRunningInstance(t *testing.T) {
	port := occupyPort(t)

	ln, err := listenPort(port)

	require.Error(t, err)
	assert.Nil(t, ln)
	msg := err.Error()
	assert.Contains(t, msg, port, "提示必须包含被占用的端口号")
	assert.Contains(t, msg, "IMAGE_FUNNEL_PORT", "提示必须说明如何改用其他端口")
	assert.Contains(t, msg, "already in use", "提示必须说明端口已被占用")
	assert.Contains(t, msg, "instance", "提示必须说明可能已有实例在运行")
}

func TestListenPort_OtherErrorsKeepOriginalCause(t *testing.T) {
	ln, err := listenPort("not-a-port")

	require.Error(t, err)
	assert.Nil(t, ln)
	assert.Contains(t, err.Error(), "not-a-port", "非端口占用错误必须保留原始原因")
	assert.NotContains(t, err.Error(), "IMAGE_FUNNEL_PORT", "非端口占用错误不应被统一提示吞掉")
}

func TestListenPort_FreePortSucceeds(t *testing.T) {
	ln, err := listenPort("0")
	require.NoError(t, err)
	require.NotNil(t, ln)
	defer func() {
		require.NoError(t, ln.Close())
	}()

	_, port, err := net.SplitHostPort(ln.Addr().String())
	require.NoError(t, err)
	assert.NotEmpty(t, port)
}
