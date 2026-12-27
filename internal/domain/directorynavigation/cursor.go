package directorynavigation

import (
	"encoding/base64"
	"encoding/binary"
	"strings"

	"main/internal/shared"
)

const cursorPrefix = "dn1."

// navigationCursorPayload 编码导航标识、创建方向与冻结前缀位置；调用方只把游标当作不透明字符串。
type navigationCursorPayload struct {
	navigationID      uint64
	creationDirection shared.OrderDirection
	position          uint32
}

func encodeCursor(navigationID uint64, creationDirection shared.OrderDirection, position uint32) shared.DirectoryNavigationCursor {
	var directionCode byte
	switch creationDirection {
	case shared.OrderDirectionAsc:
		directionCode = 1
	case shared.OrderDirectionDesc:
		directionCode = 2
	default:
		panic("directorynavigation: encode cursor with invalid creation direction")
	}
	var raw [14]byte
	raw[0] = 1
	raw[1] = directionCode
	binary.BigEndian.PutUint64(raw[2:10], navigationID)
	binary.BigEndian.PutUint32(raw[10:14], position)
	return shared.DirectoryNavigationCursor(cursorPrefix + base64.RawURLEncoding.EncodeToString(raw[:]))
}

func decodeCursor(cursor shared.DirectoryNavigationCursor) (navigationCursorPayload, error) {
	s := string(cursor)
	if !strings.HasPrefix(s, cursorPrefix) {
		return navigationCursorPayload{}, errCursorInvalid()
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(s, cursorPrefix))
	if err != nil || len(raw) != 14 || raw[0] != 1 {
		return navigationCursorPayload{}, errCursorInvalid()
	}
	var direction shared.OrderDirection
	switch raw[1] {
	case 1:
		direction = shared.OrderDirectionAsc
	case 2:
		direction = shared.OrderDirectionDesc
	default:
		return navigationCursorPayload{}, errCursorInvalid()
	}
	return navigationCursorPayload{
		navigationID:      binary.BigEndian.Uint64(raw[2:10]),
		creationDirection: direction,
		position:          binary.BigEndian.Uint32(raw[10:14]),
	}, nil
}

// ValidateCursorDirection 供 GraphQL 适配层在 before 翻转方向之前校验请求原始排序方向与导航创建方向一致。
// 无法解码的游标不在此处报错，由领域 Traverse 统一返回非法游标错误。
func ValidateCursorDirection(cursor shared.DirectoryNavigationCursor, orderBy shared.DirectoryOrderBy) error {
	payload, err := decodeCursor(cursor)
	if err != nil {
		return nil
	}
	if payload.creationDirection != orderBy.Direction {
		return errCursorMismatch()
	}
	return nil
}
