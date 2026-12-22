import { describe, test, expect, vi, beforeEach, afterEach } from "vitest";
import { CombinedGraphQLErrors } from "@apollo/client/errors";

// #region 测试数据
// 使用 any 类型绕过 NotificationFragment 的完整类型要求（测试只需必要的字段）
// eslint-disable-next-line @typescript-eslint/no-explicit-any
type AnyNotification = any;
const mockNotification = (overrides: Record<string, unknown> = {}): AnyNotification => ({
  id: "notif-1",
  title: "测试通知",
  body: "",
  priority: "NORMAL",
  status: "ACTIVE",
  notBefore: new Date(0).toISOString(),
  notAfter: "9999-12-31T23:59:59.999Z",
  readAt: null,
  dismissedAt: null,
  detailURL: null,
  ...overrides,
});
// #endregion

// #region Mock 函数
const mockShowToast = vi.hoisted(() => vi.fn(() => 1));
const mockRemoveToast = vi.hoisted(() => vi.fn());
const mockShowError = vi.hoisted(() => vi.fn());
const mockRefreshOn = vi.hoisted(() => vi.fn());
const mockIsPast = vi.hoisted(() => vi.fn(() => false));
const mockIsFuture = vi.hoisted(() => vi.fn(() => false));
const mockCurrentTime = vi.hoisted(() => {
  let val: unknown = {};
  return {
    get value() {
      return val;
    },
    set value(v: unknown) {
      val = v;
    },
  };
});

const mockChannelsData = vi.hoisted(() => {
  let val: unknown = { notificationChannels: { nodes: [] } };
  return {
    get value() {
      return val;
    },
    set value(v: unknown) {
      val = v;
    },
  };
});
const mockUseQuery = vi.hoisted(() =>
  vi.fn(() => ({ data: mockChannelsData, loading: { value: false }, refresh: vi.fn() })),
);
const mockUseSubscription = vi.hoisted(() => vi.fn());
const mockQuery = vi.hoisted(() => vi.fn());
const mockMutate = vi.hoisted(() => vi.fn());
const mockModalDrawer = vi.hoisted(() => ({
  isOpen: { value: false },
  open: vi.fn(),
  close: vi.fn(),
}));
// #endregion

// #region Mock 模块
// 绕过 once() 确保每个测试获得独立的 composable 实例
vi.mock("es-toolkit", () => ({
  once: (fn: (...args: unknown[]) => unknown) => fn,
}));
vi.mock("@/composables/useNotification", () => ({
  default: vi.fn(() => ({
    show: mockShowToast,
    remove: mockRemoveToast,
    showError: mockShowError,
  })),
}));
vi.mock("@/composables/useCurrentTime", () => ({
  default: vi.fn(() => ({
    currentTime: mockCurrentTime,
    refreshOn: mockRefreshOn,
    isPast: mockIsPast,
    isFuture: mockIsFuture,
    refresh: vi.fn(),
  })),
}));
vi.mock("@/composables/useModalDrawer", () => ({
  default: vi.fn((opts: { onDidClose?: () => void }) => {
    (mockModalDrawer as Record<string, unknown>).onDidClose = opts.onDidClose;
    return mockModalDrawer;
  }),
}));
vi.mock("@/graphql/utils/useQuery", () => ({ default: mockUseQuery }));
vi.mock("@/graphql/utils/useSubscription", () => ({ default: mockUseSubscription }));
vi.mock("@/graphql/utils/query", () => ({ default: mockQuery }));
vi.mock("@/graphql/utils/mutate", () => ({ default: mockMutate }));
vi.mock("@/graphql/generated", () => ({
  NotificationChannelsDocument: "NotificationChannelsDocument",
  NotificationChangedDocument: "NotificationChangedDocument",
  NotificationsDocument: "NotificationsDocument",
  UpdateNotificationDocument: "UpdateNotificationDocument",
  NotificationEventType: { SENT: "SENT", UNSENT: "UNSENT", UPDATED: "UPDATED" },
  NotificationPriority: { HIGH: "HIGH", NORMAL: "NORMAL", LOW: "LOW" },
  NotificationStatus: { ACTIVE: "ACTIVE" },
}));
// #endregion

import useNotificationCenter from "./useNotificationCenter";
import useNotification from "@/composables/useNotification";

// 构造 Apollo 形态的 GraphQL 错误：extensions.code 与服务端 apperror 的 code 一致
function graphqlError(code: string, message = "server error"): CombinedGraphQLErrors {
  return new CombinedGraphQLErrors({ errors: [{ message, extensions: { code } }] });
}

// 在伪计时器下等待重试退避：推进足够覆盖全部退避间隔的时间后返回原 Promise
async function withRetryBackoff<T>(promise: Promise<T>): Promise<T> {
  await vi.advanceTimersByTimeAsync(10_000);
  return promise;
}

describe("useNotificationCenter", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockIsPast.mockReturnValue(false);
    mockIsFuture.mockReturnValue(false);
    mockChannelsData.value = { notificationChannels: { nodes: [] } };
    mockQuery.mockResolvedValue({ data: { notificationChannels: { nodes: [] } } });
  });

  // Mock 生命周期覆盖全部 describe：恢复 spy 与 once 实现队列，避免共享 mock 泄漏到后续测试
  afterEach(() => {
    vi.restoreAllMocks();
    vi.useRealTimers();
  });

  // #region spawnToast 时间窗口判断
  describe("spawnToast", () => {
    test("notBefore 在未来时，不显示 toast 但注册到 scheduledNotifications", () => {
      mockIsFuture.mockImplementation(
        ((v: unknown) => v === "2060-01-01") as unknown as () => boolean,
      );
      const { spawnToast, scheduledNotifications } = useNotificationCenter();

      const n = mockNotification({ notBefore: "2060-01-01" });
      spawnToast(n);

      expect(mockShowToast).not.toHaveBeenCalled();
      expect(scheduledNotifications.value.size).toBe(1);
      expect(scheduledNotifications.value.get("notif-1")?.id).toBe("notif-1");
    });

    test("notAfter 已过期时，不显示 toast", () => {
      mockIsPast.mockImplementation(
        ((v: unknown) => v === "2020-01-01") as unknown as () => boolean,
      );
      const { spawnToast } = useNotificationCenter();

      const n = mockNotification({ notAfter: "2020-01-01" });
      spawnToast(n);

      expect(mockShowToast).not.toHaveBeenCalled();
    });

    test("无时间约束时，立即显示 toast", () => {
      const { spawnToast } = useNotificationCenter();

      spawnToast(mockNotification());

      expect(mockShowToast).toHaveBeenCalledTimes(1);
    });

    test("notBefore 已过且 notAfter 未到时，立即显示 toast", () => {
      const { spawnToast } = useNotificationCenter();

      const n = mockNotification({ notBefore: "2020-01-01", notAfter: "2060-01-01" });
      spawnToast(n);

      expect(mockShowToast).toHaveBeenCalledTimes(1);
    });

    test("同一通知不重复显示 toast", () => {
      const { spawnToast } = useNotificationCenter();

      const n = mockNotification();
      spawnToast(n);
      spawnToast(n);

      expect(mockShowToast).toHaveBeenCalledTimes(1);
    });

    test("readAt 已设置的通知不显示 toast", () => {
      const { spawnToast } = useNotificationCenter();

      const n = mockNotification({ readAt: "2025-01-01T00:00:00.000Z" });
      spawnToast(n);

      expect(mockShowToast).not.toHaveBeenCalled();
    });

    test("dismissedAt 已设置的通知不显示 toast", () => {
      const { spawnToast } = useNotificationCenter();

      const n = mockNotification({ dismissedAt: "2025-01-01T00:00:00.000Z" });
      spawnToast(n);

      expect(mockShowToast).not.toHaveBeenCalled();
    });

    test("readAt 和 dismissedAt 都为 null 时正常显示 toast", () => {
      const { spawnToast } = useNotificationCenter();

      const n = mockNotification({ readAt: null, dismissedAt: null });
      spawnToast(n);

      expect(mockShowToast).toHaveBeenCalledTimes(1);
    });

    test("HIGH 优先级通知 toast 不可自动关闭", () => {
      const { spawnToast } = useNotificationCenter();

      const n = mockNotification({ priority: "HIGH" });
      spawnToast(n);

      expect(mockShowToast).toHaveBeenCalledWith(
        "测试通知",
        "info",
        0,
        "",
        undefined,
        expect.objectContaining({ dismiss: expect.any(Function) }),
      );
    });

    test("NORMAL 优先级通知 toast 有自动关闭时长", () => {
      const { spawnToast } = useNotificationCenter();

      const n = mockNotification({ priority: "NORMAL" });
      spawnToast(n);

      expect(mockShowToast).toHaveBeenCalledWith(
        "测试通知",
        "info",
        expect.any(Number),
        "",
        undefined,
        expect.objectContaining({ dismiss: expect.any(Function) }),
      );
      expect(mockShowToast).toHaveBeenCalledTimes(1);
    });

    test("带 body 的通知触发 spawnToast 时将 body 传入 toast 载荷", () => {
      const { spawnToast } = useNotificationCenter();

      const n = mockNotification({ title: "带正文通知", body: "这是通知正文" });
      spawnToast(n);

      expect(mockShowToast).toHaveBeenCalledWith(
        "带正文通知",
        "info",
        expect.any(Number),
        "这是通知正文",
        undefined,
        expect.objectContaining({ dismiss: expect.any(Function) }),
      );
    });

    test("不带 body 的通知触发 spawnToast 时传入空 body", () => {
      const { spawnToast } = useNotificationCenter();

      const n = mockNotification({ title: "无正文通知", body: "" });
      spawnToast(n);

      expect(mockShowToast).toHaveBeenCalledWith(
        "无正文通知",
        "info",
        expect.any(Number),
        "",
        undefined,
        expect.objectContaining({ dismiss: expect.any(Function) }),
      );
    });

    test("带 detailsURL 的通知注入 openDetails 控制器且点击在 window.open 中打开", () => {
      const windowOpenSpy = vi.spyOn(window, "open").mockImplementation(() => null);
      const { spawnToast } = useNotificationCenter();

      const n = mockNotification({
        priority: "HIGH",
        channel: "system",
        detailsURL: "https://example.com/details",
      });
      spawnToast(n);

      // eslint-disable-next-line @typescript-eslint/no-explicit-any
      const controller = (mockShowToast.mock.calls[0] as any[])[5];
      expect(controller.openDetails).toBeInstanceOf(Function);

      controller.openDetails();

      expect(windowOpenSpy).toHaveBeenCalledWith("https://example.com/details", "_blank");

      windowOpenSpy.mockRestore();
    });

    test("不带 detailsURL 的通知不注入 openDetails 控制器", () => {
      const { spawnToast } = useNotificationCenter();

      spawnToast(mockNotification());

      // eslint-disable-next-line @typescript-eslint/no-explicit-any
      const controller = (mockShowToast.mock.calls[0] as any[])[5];
      expect(controller.openDetails).toBeUndefined();
    });
  });
  // #endregion

  // #region hideToast
  describe("hideToast", () => {
    test("调用 removeToast 并清理 toastIdMap", () => {
      const { spawnToast, hideToast } = useNotificationCenter();

      const n = mockNotification();
      spawnToast(n);

      const toastId = mockShowToast.mock.results[0].value;
      hideToast(n.id);

      expect(mockRemoveToast).toHaveBeenCalledWith(toastId);
    });

    test("hideToast 对不存在的通知不报错", () => {
      const { hideToast } = useNotificationCenter();

      expect(() => hideToast("nonexistent")).not.toThrow();
      expect(mockRemoveToast).not.toHaveBeenCalled();
    });
  });
  // #endregion

  // #region dismissToast
  describe("dismissToast", () => {
    test("持久化 dismissedAt 并清理调度列表与 toastIdMap", () => {
      const { spawnToast, dismissToast, scheduledNotifications } = useNotificationCenter();

      const n = mockNotification();
      spawnToast(n);
      expect(scheduledNotifications.value.has("notif-1")).toBe(true);

      dismissToast("notif-1");

      expect(mockMutate).toHaveBeenCalledWith(
        expect.anything(),
        expect.objectContaining({
          variables: {
            input: expect.objectContaining({ id: "notif-1", dismissedAt: expect.any(String) }),
          },
        }),
      );
      expect(scheduledNotifications.value.has("notif-1")).toBe(false);
    });

    test("dismissToast 对不存在的通知不报错", () => {
      const { dismissToast } = useNotificationCenter();

      expect(() => dismissToast("nonexistent")).not.toThrow();
    });
  });
  // #endregion

  // #region scheduledNotifications 管理
  describe("scheduledNotifications", () => {
    test("有 time 约束的通知加入调度列表", () => {
      mockIsFuture.mockImplementation(
        ((v: unknown) => v === "2060-01-01") as unknown as () => boolean,
      );
      const { spawnToast, scheduledNotifications } = useNotificationCenter();

      spawnToast(mockNotification({ notBefore: "2060-01-01" }));
      spawnToast(mockNotification({ id: "notif-2", notAfter: "2060-01-01" }));

      expect(scheduledNotifications.value.size).toBe(2);
    });

    test("更新已存在的通知", () => {
      mockIsFuture.mockImplementation(
        ((v: unknown) => v === "2060-01-01") as unknown as () => boolean,
      );
      const { spawnToast, scheduledNotifications } = useNotificationCenter();

      const n = mockNotification({ notBefore: "2060-01-01" });
      spawnToast(n);

      // 更新同一通知
      const updated = mockNotification({ notBefore: "2060-01-01", notAfter: "2070-01-01" });
      spawnToast(updated);

      expect(scheduledNotifications.value.size).toBe(1);
      expect(scheduledNotifications.value.get("notif-1")?.notAfter).toBe("2070-01-01");
    });
  });
  // #endregion

  // #region 通知撤回
  describe("通知撤回", () => {
    test("UNSENT 时服务端设置 notAfter 为当前时间，spawnToast 自然不显示", () => {
      mockIsPast.mockImplementation(
        ((v: unknown) => v === "2020-01-01") as unknown as () => boolean,
      );
      const { scheduledNotifications } = useNotificationCenter();

      const subscriptionCallback = mockUseSubscription.mock.calls[0]?.[1]?.onNext;
      // UNSENT 后服务端设置 notAfter 为当前时间（已过期）
      const n = mockNotification({ notAfter: "2020-01-01" });

      subscriptionCallback({
        data: { notificationChanged: { event: "UNSENT", notification: n } },
      });

      // notAfter 已过期，不显示 toast
      expect(mockShowToast).not.toHaveBeenCalled();
      // 有 time 约束（notAfter），加入调度列表供 watch 管理生命周期
      expect(scheduledNotifications.value.size).toBe(1);
    });
  });
  // #endregion

  // #region 频道选择与自动已读
  describe("selectChannel 与自动标记已读", () => {
    test("选择频道时，向服务端查询并自动标记该频道未读通知为已读", async () => {
      const { selectChannel, selectedChannel } = useNotificationCenter();

      const mockUnreadNotif = mockNotification({
        id: "notif-unread",
        channel: "hooks",
        readAt: null,
      });
      mockQuery.mockResolvedValueOnce({
        data: {
          notifications: {
            edges: [{ node: mockUnreadNotif }],
          },
        },
      });

      await selectChannel("hooks");

      expect(selectedChannel.value).toBe("hooks");
      expect(mockMutate).toHaveBeenCalledWith(
        expect.anything(),
        expect.objectContaining({
          variables: { input: expect.objectContaining({ id: "notif-unread" }) },
        }),
      );
    });
  });
  // #endregion

  // #region 全部标记已读
  describe("markAllNotificationsAsRead", () => {
    test("查询全部未读通知并逐个标记已读", async () => {
      const { markAllNotificationsAsRead } = useNotificationCenter();

      const unread1 = mockNotification({ id: "notif-1", readAt: null });
      const unread2 = mockNotification({ id: "notif-2", readAt: null });
      mockQuery.mockResolvedValueOnce({
        data: {
          notifications: {
            edges: [{ node: unread1 }, { node: unread2 }],
            pageInfo: { hasNextPage: false, endCursor: null },
          },
        },
      });

      await markAllNotificationsAsRead();

      expect(mockMutate).toHaveBeenCalledTimes(2);
      expect(mockMutate).toHaveBeenCalledWith(
        expect.anything(),
        expect.objectContaining({
          variables: { input: expect.objectContaining({ id: "notif-1" }) },
        }),
      );
      expect(mockMutate).toHaveBeenCalledWith(
        expect.anything(),
        expect.objectContaining({
          variables: { input: expect.objectContaining({ id: "notif-2" }) },
        }),
      );
    });

    test("分页拉取所有未读通知后再统一标记", async () => {
      const { markAllNotificationsAsRead } = useNotificationCenter();

      const unread1 = mockNotification({ id: "notif-1", readAt: null });
      const unread2 = mockNotification({ id: "notif-2", readAt: null });
      mockQuery
        .mockResolvedValueOnce({
          data: {
            notifications: {
              edges: [{ node: unread1 }],
              pageInfo: { hasNextPage: true, endCursor: "cursor-1" },
            },
          },
        })
        .mockResolvedValueOnce({
          data: {
            notifications: {
              edges: [{ node: unread2 }],
              pageInfo: { hasNextPage: false, endCursor: null },
            },
          },
        });

      await markAllNotificationsAsRead();

      // 第二页携带 after 游标继续翻页
      expect(mockQuery).toHaveBeenCalledWith(
        expect.anything(),
        expect.objectContaining({
          variables: expect.objectContaining({ after: "cursor-1" }),
        }),
      );

      expect(mockMutate).toHaveBeenCalledTimes(2);
      expect(mockMutate).toHaveBeenCalledWith(
        expect.anything(),
        expect.objectContaining({
          variables: { input: expect.objectContaining({ id: "notif-2" }) },
        }),
      );
    });

    test("没有未读通知时不发起变更", async () => {
      const { markAllNotificationsAsRead } = useNotificationCenter();

      mockQuery.mockResolvedValueOnce({
        data: {
          notifications: {
            edges: [],
            pageInfo: { hasNextPage: false, endCursor: null },
          },
        },
      });

      await markAllNotificationsAsRead();

      expect(mockMutate).not.toHaveBeenCalled();
    });
  });
  // #endregion

  // #region hideNonUrgentToasts
  describe("hideNonUrgentToasts", () => {
    // 每个 toast 拿到独立 id，便于区分后端通知 toast 与本地 toast
    let nextToastId: number;
    beforeEach(() => {
      nextToastId = 1;
      mockShowToast.mockImplementation(() => nextToastId++);
    });

    test("NORMAL / LOW 通知 toast 被本地关闭并移出调度列表", () => {
      const { spawnToast, hideNonUrgentToasts, scheduledNotifications } = useNotificationCenter();

      spawnToast(mockNotification({ id: "notif-normal", priority: "NORMAL" }));
      spawnToast(mockNotification({ id: "notif-low", priority: "LOW" }));
      hideNonUrgentToasts();

      expect(mockRemoveToast).toHaveBeenCalledTimes(2);
      expect(mockRemoveToast).toHaveBeenCalledWith(1);
      expect(mockRemoveToast).toHaveBeenCalledWith(2);
      expect(scheduledNotifications.value.has("notif-normal")).toBe(false);
      expect(scheduledNotifications.value.has("notif-low")).toBe(false);
    });

    test("HIGH 通知 toast 保持显示", () => {
      const { spawnToast, hideNonUrgentToasts, scheduledNotifications } = useNotificationCenter();

      spawnToast(mockNotification({ id: "notif-high", priority: "HIGH" }));
      hideNonUrgentToasts();

      expect(mockRemoveToast).not.toHaveBeenCalled();
      expect(scheduledNotifications.value.has("notif-high")).toBe(true);
    });

    test("不调用服务端状态更新，未读状态保持不变", () => {
      const { spawnToast, hideNonUrgentToasts } = useNotificationCenter();

      spawnToast(mockNotification({ id: "notif-normal", priority: "NORMAL", readAt: null }));
      hideNonUrgentToasts();

      expect(mockMutate).not.toHaveBeenCalled();
    });

    test("本地 toast 不受影响", () => {
      // 先弹出的本地提示（useNotification 产生）与后端通知 toast 共用全局 toast 队列
      const localToastId = useNotification().show("本地提示", "success", 0);
      const { spawnToast, hideNonUrgentToasts } = useNotificationCenter();

      spawnToast(mockNotification({ id: "notif-normal", priority: "NORMAL" }));
      hideNonUrgentToasts();

      expect(mockRemoveToast).toHaveBeenCalledTimes(1);
      expect(mockRemoveToast).toHaveBeenCalledWith(2);
      expect(mockRemoveToast).not.toHaveBeenCalledWith(localToastId);
    });

    test("notBefore 在未来的通知不被取消，到达时间后仍按时弹出", () => {
      mockIsFuture.mockImplementation(
        ((v: unknown) => v === "2060-01-01") as unknown as () => boolean,
      );
      const { spawnToast, hideNonUrgentToasts, scheduledNotifications } = useNotificationCenter();

      spawnToast(mockNotification({ id: "notif-future", notBefore: "2060-01-01" }));
      hideNonUrgentToasts();

      expect(mockRemoveToast).not.toHaveBeenCalled();
      expect(scheduledNotifications.value.has("notif-future")).toBe(true);

      // 时间到达：后续事件重新投递同一通知时正常弹出（未被本地关闭污染）
      mockIsFuture.mockReturnValue(false);
      spawnToast(mockNotification({ id: "notif-future", notBefore: "2060-01-01" }));

      expect(mockShowToast).toHaveBeenCalledTimes(1);
    });
  });
  // #endregion

  // #region 标记已读/关闭失败处理
  describe("标记已读/关闭失败处理", () => {
    test("markAsRead 对版本冲突退避重试成功，不打扰用户", async () => {
      vi.useFakeTimers();
      const { markAsRead } = useNotificationCenter();
      mockMutate
        .mockRejectedValueOnce(graphqlError("VERSION_CONFLICT"))
        .mockResolvedValueOnce(undefined);

      await expect(withRetryBackoff(markAsRead("notif-1"))).resolves.toBe(true);

      expect(mockMutate).toHaveBeenCalledTimes(2);
      expect(mockMutate).toHaveBeenCalledWith(
        expect.anything(),
        expect.objectContaining({
          context: expect.objectContaining({ suppressError: true, transport: "ws" }),
        }),
      );
      expect(mockShowError).not.toHaveBeenCalled();
    });

    test("markAsRead 对网络错误退避重试", async () => {
      vi.useFakeTimers();
      const { markAsRead } = useNotificationCenter();
      mockMutate.mockRejectedValueOnce(new Error("network down")).mockResolvedValueOnce(undefined);

      await expect(withRetryBackoff(markAsRead("notif-1"))).resolves.toBe(true);

      expect(mockMutate).toHaveBeenCalledTimes(2);
      expect(mockShowError).not.toHaveBeenCalled();
    });

    test("markAsRead 对永久错误立即失败，不重试", async () => {
      const consoleError = vi.spyOn(console, "error").mockImplementation(() => {});
      const { markAsRead } = useNotificationCenter();
      mockMutate.mockRejectedValueOnce(graphqlError("NOT_FOUND", "notification not found"));

      await expect(markAsRead("notif-1")).resolves.toBe(false);

      expect(mockMutate).toHaveBeenCalledTimes(1);
      expect(mockShowError).toHaveBeenCalledWith("更新通知状态失败，请稍后重试");
      expect(consoleError).toHaveBeenCalled();
    });

    test("markAsRead 对已中止的请求不重试", async () => {
      const consoleError = vi.spyOn(console, "error").mockImplementation(() => {});
      const { markAsRead } = useNotificationCenter();
      mockMutate.mockRejectedValueOnce(
        new DOMException("The operation was aborted.", "AbortError"),
      );

      await expect(markAsRead("notif-1")).resolves.toBe(false);

      expect(mockMutate).toHaveBeenCalledTimes(1);
      expect(consoleError).toHaveBeenCalled();
    });

    test("markAsRead 重试耗尽后显示本地化提示，不产生未处理拒绝", async () => {
      vi.useFakeTimers();
      const consoleError = vi.spyOn(console, "error").mockImplementation(() => {});
      const { markAsRead } = useNotificationCenter();
      mockMutate
        .mockRejectedValueOnce(graphqlError("VERSION_CONFLICT"))
        .mockRejectedValueOnce(graphqlError("VERSION_CONFLICT"))
        .mockRejectedValueOnce(graphqlError("VERSION_CONFLICT"));

      await expect(withRetryBackoff(markAsRead("notif-1"))).resolves.toBe(false);

      expect(mockMutate).toHaveBeenCalledTimes(3);
      expect(mockShowError).toHaveBeenCalledTimes(1);
      expect(mockShowError).toHaveBeenCalledWith("更新通知状态失败，请稍后重试");
      expect(consoleError).toHaveBeenCalled();
    });

    test("markAllNotificationsAsRead 在单条标记失败时重试并继续完成", async () => {
      vi.useFakeTimers();
      const { markAllNotificationsAsRead } = useNotificationCenter();
      mockQuery.mockResolvedValueOnce({
        data: {
          notifications: {
            edges: [
              { node: mockNotification({ id: "notif-1", readAt: null }) },
              { node: mockNotification({ id: "notif-2", readAt: null }) },
            ],
            pageInfo: { hasNextPage: false, endCursor: null },
          },
        },
      });
      mockMutate.mockRejectedValueOnce(graphqlError("VERSION_CONFLICT"));

      await expect(withRetryBackoff(markAllNotificationsAsRead())).resolves.toBeUndefined();
      // notif-1 失败后重试成功，notif-2 一次成功
      expect(mockMutate).toHaveBeenCalledTimes(3);
      expect(mockShowError).not.toHaveBeenCalled();
    });

    test("markAsDismissed 失败时显示本地化提示且不产生未处理拒绝", async () => {
      vi.useFakeTimers();
      const consoleError = vi.spyOn(console, "error").mockImplementation(() => {});
      const { markAsDismissed } = useNotificationCenter();
      mockMutate
        .mockRejectedValueOnce(graphqlError("VERSION_CONFLICT"))
        .mockRejectedValueOnce(graphqlError("VERSION_CONFLICT"))
        .mockRejectedValueOnce(graphqlError("VERSION_CONFLICT"));

      await expect(withRetryBackoff(markAsDismissed("notif-1"))).resolves.toBe(false);

      expect(mockMutate).toHaveBeenCalledTimes(3);
      expect(mockShowError).toHaveBeenCalledWith("更新通知状态失败，请稍后重试");
      expect(consoleError).toHaveBeenCalled();
    });
  });
  // #endregion
});
