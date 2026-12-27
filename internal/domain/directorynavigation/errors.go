package directorynavigation

import "main/internal/apperror"

// 目录导航对调用者暴露的稳定错误码。
const (
	CodeCursorInvalid  = "DIRECTORY_NAVIGATION_CURSOR_INVALID"
	CodeCursorExpired  = "DIRECTORY_NAVIGATION_CURSOR_EXPIRED"
	CodeCursorMismatch = "DIRECTORY_NAVIGATION_CURSOR_MISMATCH"
	CodeOrderInvalid   = "DIRECTORY_NAVIGATION_ORDER_INVALID"
)

func errCursorInvalid() error {
	return apperror.New(CodeCursorInvalid, "directory navigation cursor is invalid", "目录导航游标无效")
}

func errCursorExpired() error {
	return apperror.New(CodeCursorExpired, "directory navigation cursor has expired", "目录导航游标已过期")
}

func errCursorMismatch() error {
	return apperror.New(CodeCursorMismatch, "directory navigation cursor does not belong to this query", "目录导航游标与当前查询不匹配")
}

func errOrderInvalid(message string) error {
	return apperror.New(CodeOrderInvalid, message, "目录排序参数无效")
}
