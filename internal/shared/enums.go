package shared

import (
	"main/internal/enum"
)

type ImageActionMeta struct{}

var imageAction = enum.New[ImageActionMeta]()
var (
	ImageActionKeep   = imageAction.Define("KEEP")
	ImageActionShelve = imageAction.Define("SHELVE")
	ImageActionReject = imageAction.Define("REJECT")
)

type ImageAction = enum.Enum[ImageActionMeta]

type FileActionMeta struct{}

var fileAction = enum.New[FileActionMeta]()
var (
	FileActionCreate = fileAction.Define("CREATE")
	FileActionWrite  = fileAction.Define("WRITE")
	FileActionRemove = fileAction.Define("REMOVE")
	FileActionRename = fileAction.Define("RENAME")
)

type FileAction = enum.Enum[FileActionMeta]

type PairingRequestStatusMeta struct{}

var pairingRequestStatus = enum.New[PairingRequestStatusMeta]()
var (
	PairingRequestStatusPending  = pairingRequestStatus.Define("PENDING")
	PairingRequestStatusApproved = pairingRequestStatus.Define("APPROVED")
	PairingRequestStatusRejected = pairingRequestStatus.Define("REJECTED")
)

type PairingRequestStatus = enum.Enum[PairingRequestStatusMeta]

// #region Sentry Enums

type SentryModeMeta struct{}

var sentryMode = enum.New[SentryModeMeta]()
var (
	SentryModeOff      = sentryMode.Define("OFF")
	SentryModeSelf     = sentryMode.Define("SELF")
	SentryModeExternal = sentryMode.Define("EXTERNAL")
)

type SentryMode = enum.Enum[SentryModeMeta]

// #endregion

// #region Notification Enums

type NotificationPriorityMeta struct{}

var notificationPriority = enum.New[NotificationPriorityMeta]()
var (
	NotificationPriorityHigh   = notificationPriority.Define("HIGH")
	NotificationPriorityNormal = notificationPriority.Define("NORMAL")
	NotificationPriorityLow    = notificationPriority.Define("LOW")
)

type NotificationPriority = enum.Enum[NotificationPriorityMeta]

type NotificationStatusMeta struct{}

var notificationStatus = enum.New[NotificationStatusMeta]()
var (
	NotificationStatusActive    = notificationStatus.Define("ACTIVE")
	NotificationStatusDismissed = notificationStatus.Define("DISMISSED")
)

type NotificationStatus = enum.Enum[NotificationStatusMeta]

type NotificationEventTypeMeta struct{}

var notificationEventType = enum.New[NotificationEventTypeMeta]()
var (
	NotificationEventTypeSent    = notificationEventType.Define("SENT")
	NotificationEventTypeUpdated = notificationEventType.Define("UPDATED")
	NotificationEventTypeUnsent  = notificationEventType.Define("UNSENT")
)

type NotificationEventType = enum.Enum[NotificationEventTypeMeta]

// #endregion

// #region Directory Navigation Enums

type DirectoryOrderFieldMeta struct{}

var directoryOrderField = enum.New[DirectoryOrderFieldMeta]()

var (
	DirectoryOrderFieldNatural                    = directoryOrderField.Define("NATURAL")
	DirectoryOrderFieldProgressiveLatestImageTime = directoryOrderField.Define("PROGRESSIVE_LATEST_IMAGE_TIME")
)

type DirectoryOrderField = enum.Enum[DirectoryOrderFieldMeta]

type OrderDirectionMeta struct {
	descending bool
}

// Descending 表示该方向是否按排序键从大到小排列。
func (m OrderDirectionMeta) Descending() bool {
	return m.descending
}

var orderDirection = enum.New[OrderDirectionMeta]()

var (
	OrderDirectionAsc  = orderDirection.Define("ASC", OrderDirectionMeta{})
	OrderDirectionDesc = orderDirection.Define("DESC", OrderDirectionMeta{descending: true})
)

type OrderDirection = enum.Enum[OrderDirectionMeta]

// ReverseOrderDirection 返回沿同一排序轴的反向；未知方向原样返回，交由调用方校验。
func ReverseOrderDirection(d OrderDirection) OrderDirection {
	if d == OrderDirectionAsc {
		return OrderDirectionDesc
	}
	if d == OrderDirectionDesc {
		return OrderDirectionAsc
	}
	return d
}

// #endregion
