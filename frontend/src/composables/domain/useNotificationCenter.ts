import { ref, computed, watch } from "vue";
import { once } from "es-toolkit";
import { CombinedGraphQLErrors, ServerError } from "@apollo/client/errors";
import useQuery from "@/graphql/utils/useQuery";
import useSubscription from "@/graphql/utils/useSubscription";
import query from "@/graphql/utils/query";
import mutate from "@/graphql/utils/mutate";
import type { OperationContext } from "@/graphql/client";
import useModalDrawer from "@/composables/useModalDrawer";
import useModalDialog from "@/composables/useModalDialog";
import useNotification from "@/composables/useNotification";
import type { NotificationController } from "@/composables/useNotification";
import useCurrentTime from "@/composables/useCurrentTime";
import isAbortError from "@/utils/isAbortError";
import {
  NotificationChannelsDocument,
  NotificationChangedDocument,
  NotificationsDocument,
  UpdateNotificationDocument,
  NotificationPriority,
  type NotificationFragment,
} from "@/graphql/generated";

type Notification = NotificationFragment;

// 根据文本长度计算合理的展示时长（标题 + 正文）
function toastDuration(title: string, body: string): number {
  const len = title.length + body.length;
  if (len < 20) return 3000;
  if (len < 50) return 5000;
  return 7000;
}

// 幂等状态更新的最大尝试次数。重试是原样重发同一输入，不重新读取状态：
// 收敛依赖服务端的定向更新（状态时间取最大值、updated_at 只进不退），而不是客户端读到最新版本。
const STATE_UPDATE_MAX_ATTEMPTS = 3;

// 重试退避基数：第 n 次失败后等待 base * 2^(n-1)，避免瞬时故障时连续请求。
const STATE_UPDATE_RETRY_BASE_DELAY_MS = 200;

function stateUpdateRetryDelay(attempt: number): Promise<void> {
  const ms = STATE_UPDATE_RETRY_BASE_DELAY_MS * 2 ** (attempt - 1);
  return new Promise((resolve) => setTimeout(resolve, ms));
}

// 状态更新只重试瞬时错误：版本冲突、超时与网络抖动重试后可以收敛；
// 校验、鉴权、未找到等永久错误重试只会重复失败，直接失败并提示。
function isRetryableStateUpdateError(error: unknown): boolean {
  if (CombinedGraphQLErrors.is(error)) {
    return error.errors.some(({ extensions }) => {
      const code = extensions?.code;
      return code === "VERSION_CONFLICT" || code === "TIMEOUT";
    });
  }
  if (isAbortError(error)) return false;
  if (ServerError.is(error)) {
    // 4xx 是请求本身的问题（鉴权、参数），5xx 与 408/429 才是服务端暂时不可用
    return error.statusCode >= 500 || error.statusCode === 408 || error.statusCode === 429;
  }
  // 其余非 GraphQL 错误（WS 断开、网络中断等）视为瞬时错误
  return true;
}

// 更新通知状态（已读/关闭）。这些操作是幂等的：瞬时错误退避重试，永久错误立即失败。
// 通过 WS transport 发送时由调用方 Promise.all 并发触发；始终抑制全局技术错误提示，
// 失败后用本地化文案通过全局通知组件告知用户，且不让失败变成未处理的 Promise rejection。
// 返回最终是否成功，调用方可据此决定是否继续刷新。
async function updateNotificationState(
  input: { id: string; readAt?: string; dismissedAt?: string },
  context: OperationContext = {},
): Promise<boolean> {
  for (let attempt = 1; ; attempt++) {
    try {
      await mutate(UpdateNotificationDocument, {
        variables: { input },
        // suppressError 最后展开：调用方 context 不能覆盖它，否则会重新打开全局技术 toast 造成重复提示
        context: { ...context, suppressError: true },
      });
      return true;
    } catch (error) {
      if (attempt < STATE_UPDATE_MAX_ATTEMPTS && isRetryableStateUpdateError(error)) {
        await stateUpdateRetryDelay(attempt);
        continue;
      }
      console.error("更新通知状态失败", { input, error });
      useNotification().showError("更新通知状态失败，请稍后重试");
      return false;
    }
  }
}

// 返回是否成功。批量调用方（Promise.all）不区分逐条结果，统一在之后刷新频道；
// 需要据此决定是否刷新的调用方（如 markAsDismissed）消费该结果。
function markAsRead(id: string): Promise<boolean> {
  return updateNotificationState({ id, readAt: new Date().toISOString() }, { transport: "ws" });
}

const init = once(() => {
  const selectedChannel = ref<string | null>(null);

  const { show: showToast, remove: removeToast } = useNotification();
  const shownToastIds = new Set<string>();
  // 追踪 notificationId -> toastId 映射，用于时间到达时关闭 toast
  const toastIdMap = new Map<string, number>();

  // 统一由 useModalDrawer 控制抽屉面板显隐，消除双向同步 watch 反设计
  const drawer = useModalDrawer({
    onDidClose() {
      selectedChannel.value = null;
    },
  });

  // 通知正文弹窗：展示 Hook 执行的 stderr 详情
  const bodyDialogTitle = ref("");
  const bodyDialogBody = ref("");
  const bodyDialog = useModalDialog();

  const { currentTime, refreshOn, isPast, isFuture } = useCurrentTime();

  // 需要时间感知的 Toast 通知（有 notBefore 或 notAfter 约束），Map 支持 O(1) 查找
  const scheduledNotifications = ref<Map<string, Notification>>(new Map());

  const { data: channelsData, refresh: refreshChannels } = useQuery(NotificationChannelsDocument, {
    fetchPolicy: "cache-and-network",
  });

  const { data: notificationsData, refresh: refreshNotifications } = useQuery(
    NotificationsDocument,
    {
      variables: computed(() => {
        if (!selectedChannel.value) return undefined;
        return { filterBy: { channel: [selectedChannel.value] } };
      }),
      fetchPolicy: "network-only",
    },
  );

  const channels = computed(() => {
    return channelsData.value?.notificationChannels?.nodes ?? [];
  });

  const channelNotifications = computed(
    () => notificationsData.value?.notifications?.edges?.map((e) => e.node) ?? [],
  );

  // 使用 render 模式：根据响应式 currentTime 筛选可见通知
  const visibleNotifications = computed(() => {
    return channelNotifications.value.filter((n) => {
      if (isFuture(n.notBefore)) return false;
      if (isPast(n.notAfter)) return false;
      return true;
    });
  });

  // refreshOn 监听所有通知的 notBefore/notAfter，在时间到达时自动刷新 currentTime
  refreshOn(() => {
    const cn = channelNotifications.value;
    const sn = scheduledNotifications.value.values();
    return {
      *[Symbol.iterator]() {
        for (const n of cn) {
          yield n.notBefore;
          yield n.notAfter;
        }
        for (const n of sn) {
          yield n.notBefore;
          yield n.notAfter;
        }
      },
    };
  });

  // 监听 currentTime 变化，重新评估 Toast 显示/隐藏
  watch(
    () => currentTime.value,
    () => {
      for (const n of scheduledNotifications.value.values()) {
        if (isFuture(n.notBefore) || isPast(n.notAfter)) {
          hideToast(n.id);
        } else {
          showToastImmediate(n);
        }
      }
    },
  );

  const unreadCount = computed(() => {
    return channels.value.reduce((sum, ch) => sum + ch.unreadCount, 0);
  });

  const selectedChannelUnreadCount = computed(() => {
    return channels.value.find((ch) => ch.channel === selectedChannel.value)?.unreadCount ?? 0;
  });

  // 立即显示 Toast
  function showToastImmediate(n: Notification) {
    if (shownToastIds.has(n.id)) return;
    shownToastIds.add(n.id);
    const duration = toastDuration(n.title, n.body);
    const controller = buildController(n);
    const toastId = showToast(
      n.title,
      "info",
      n.priority === NotificationPriority.HIGH ? 0 : duration,
      n.body,
      undefined,
      controller,
    );
    toastIdMap.set(n.id, toastId);
  }

  // 为 toast 注入抽象行为：UI 只负责渲染并触发 controller，不感知通知 ID、URL 等后端数据
  function buildController(n: Notification): NotificationController {
    const detailsURL = n.detailsURL;
    return {
      dismiss: () => dismissToast(n.id),
      openDetails: detailsURL ? () => window.open(detailsURL, "_blank") : undefined,
    };
  }

  // 隐藏 Toast（notAfter 到达时调用）
  function hideToast(id: string) {
    const toastId = toastIdMap.get(id);
    if (toastId !== undefined) {
      removeToast(toastId);
      toastIdMap.delete(id);
    }
    shownToastIds.delete(id);
  }

  // 投递 Toast；所有通知都有时间约束（notBefore/notAfter 为 NonNull），支持时间感知
  function spawnToast(n: Notification) {
    // 已读或已关闭的通知不显示 toast，避免 markAllAsRead 等操作触发 NotificationChanged
    // 订阅回调时重新弹出已处理的 toast
    if (n.readAt) return;
    if (n.dismissedAt) return;

    // 加入调度列表，以便 watch 响应时间变化（notBefore 到达时显示，notAfter 到达时消失）
    const existing = scheduledNotifications.value.get(n.id);
    if (existing) {
      Object.assign(existing, n);
    } else {
      scheduledNotifications.value.set(n.id, n);
    }

    // 计算期望状态：应该在时间窗口内显示
    if (isFuture(n.notBefore)) return;
    if (isPast(n.notAfter)) {
      // notAfter 已过期（例如 UNSENT 事件），隐藏已有 Toast
      if (shownToastIds.has(n.id)) {
        hideToast(n.id);
      }
      return;
    }

    // 幂等同步 UI：已经是期望状态则什么都不做
    if (shownToastIds.has(n.id)) return;

    showToastImmediate(n);
  }

  // 监听实时通知变更订阅，随时刷新会话列表，并呈现对应的 Toast
  useSubscription(NotificationChangedDocument, {
    onNext(res) {
      void refreshChannels();
      void refreshNotifications();

      const eventPayload = res.data?.notificationChanged;
      if (!eventPayload) return;

      const { notification } = eventPayload;
      if (!notification) return;

      // 统一处理：时间感知的渲染层自动处理所有状态变化
      // UNSENT 时服务端设置 notAfter 为当前时间，时间过滤自然隐藏
      spawnToast(notification);
    },
  });

  // 应用加载时弹每个频道最新一条未读通知（不依赖 useQuery）
  void loadAndToastInitialUnreads();
  // 恢复调度列表：页面刷新后内存状态清空，重新从服务端加载 notBefore 在未来的通知
  void restoreScheduledNotifications();

  async function loadAndToastInitialUnreads() {
    const { data: chData } = await query(NotificationChannelsDocument, {
      fetchPolicy: "network-only",
    });
    const chs = chData?.notificationChannels?.nodes ?? [];
    for (const ch of chs) {
      // unreadCount > 0 已确认有未读，latestNotification 是最新一条
      // status/readAt 由服务端派生，不在客户端重新实现
      if (ch.latestNotification && ch.unreadCount > 0) {
        const latestNotif = ch.latestNotification;
        if (latestNotif.priority !== NotificationPriority.LOW) {
          spawnToast(latestNotif);
        }
      }
    }
  }

  // 恢复调度列表：查询所有 notBefore 在未来的通知，加入调度列表以便时间到达时自动显示
  // 页面刷新后 scheduledNotifications 内存状态清空，此函数负责重建
  async function restoreScheduledNotifications() {
    const { data } = await query(NotificationsDocument, {
      // pendingAt: now 让服务端直接筛选 notBefore > now 的通知，无需客户端二次过滤
      variables: { filterBy: { pendingAt: new Date().toISOString() } },
      fetchPolicy: "network-only",
    });
    const notifs = data?.notifications?.edges?.map((e) => e.node) ?? [];
    for (const n of notifs) {
      // 服务端已过滤，所有结果都是 notBefore 在未来的，直接加入调度列表
      if (!scheduledNotifications.value.has(n.id)) {
        scheduledNotifications.value.set(n.id, n);
      }
    }
  }

  // #region 自动标记已读
  const markingReadIds = new Set<string>();

  // 监听选中频道及频道通知，有未读通知时自动批量标记已读
  watch(
    [selectedChannel, channelNotifications],
    async ([channel, notifs]) => {
      if (!channel || !notifs || notifs.length === 0) return;
      const unreads = notifs.filter((n) => !n.readAt && !markingReadIds.has(n.id));
      if (unreads.length === 0) return;

      for (const n of unreads) {
        markingReadIds.add(n.id);
      }
      try {
        await Promise.all(unreads.map((n) => markAsRead(n.id)));
        await refreshChannels();
      } finally {
        for (const n of unreads) {
          markingReadIds.delete(n.id);
        }
      }
    },
    { immediate: true },
  );

  async function selectChannel(channel: string) {
    selectedChannel.value = channel;
    await markAllAsRead(channel);
  }

  async function markAllAsRead(channel: string) {
    const currentUnreads = channelNotifications.value.filter((n) => !n.readAt);
    if (currentUnreads.length > 0) {
      await Promise.all(currentUnreads.map((n) => markAsRead(n.id)));
    }
    const { data } = await query(NotificationsDocument, {
      variables: { filterBy: { channel: [channel], read: false } },
      fetchPolicy: "network-only",
    });
    const unreads = data?.notifications?.edges?.map((e) => e.node) ?? [];
    const unreadsToMark = unreads.filter(
      (n) => !n.readAt && !currentUnreads.some((cu) => cu.id === n.id),
    );
    if (unreadsToMark.length > 0) {
      await Promise.all(unreadsToMark.map((n) => markAsRead(n.id)));
    }
    await refreshChannels();
  }

  // 标记所有频道的全部未读通知为已读（分页拉取，避免超过单页上限导致遗漏）
  async function markAllNotificationsAsRead() {
    const unreadIds: string[] = [];
    let after: string | undefined;
    do {
      const { data } = await query(NotificationsDocument, {
        variables: {
          filterBy: { read: false },
          first: 100,
          ...(after ? { after } : {}),
        },
        fetchPolicy: "network-only",
      });
      const conn = data?.notifications;
      const edges = conn?.edges ?? [];
      for (const e of edges) {
        unreadIds.push(e.node.id);
      }
      after = conn?.pageInfo?.hasNextPage ? (conn.pageInfo.endCursor ?? undefined) : undefined;
    } while (after);

    if (unreadIds.length > 0) {
      await Promise.all(unreadIds.map((id) => markAsRead(id)));
    }
    await refreshChannels();
    await refreshNotifications();
  }
  // #endregion

  async function markAsDismissed(id: string): Promise<boolean> {
    const ok = await updateNotificationState({ id, dismissedAt: new Date().toISOString() });
    // 失败时服务端状态未变，跳过刷新；本地化提示已告知用户，后续订阅/刷新会恢复 UI
    if (!ok) return false;
    await refreshNotifications();
    return true;
  }

  // 用户主动关闭 toast：持久化服务端关闭状态并清理内存调度，刷新页面后不再弹出
  function dismissToast(id: string) {
    scheduledNotifications.value.delete(id);
    shownToastIds.delete(id);
    toastIdMap.delete(id);
    void markAsDismissed(id);
  }

  // 标记图片时收起当前显示中的 NORMAL/LOW 后端通知 Toast，避免遮挡筛选操作控件。
  // 只清理 toast 展示与调度跟踪，不写 readAt/dismissedAt：未读数与通知中心内容保持不变，
  // 也不影响 useNotification 产生的本地 toast。HIGH 保持显示；
  // 尚未显示（notBefore 在未来）的调度通知不处理，仍按时弹出。
  function hideNonUrgentToasts() {
    for (const n of scheduledNotifications.value.values()) {
      if (n.priority === NotificationPriority.HIGH) continue;
      // shownToastIds 记录已弹出的通知；未弹出的调度项留给时间到达时正常显示
      if (!shownToastIds.has(n.id)) continue;
      hideToast(n.id);
      scheduledNotifications.value.delete(n.id);
    }
  }

  return {
    channels,
    unreadCount,
    selectedChannel,
    channelNotifications: visibleNotifications,
    selectedChannelUnreadCount,
    drawer,
    bodyDialog,
    bodyDialogTitle,
    bodyDialogBody,
    selectChannel,
    markAsRead,
    markAllAsRead,
    markAllNotificationsAsRead,
    markAsDismissed,
    refreshChannels,
    currentTime,
    // 导出供测试使用
    spawnToast,
    hideToast,
    dismissToast,
    hideNonUrgentToasts,
    scheduledNotifications,
  };
});

export default function useNotificationCenter() {
  return init();
}
