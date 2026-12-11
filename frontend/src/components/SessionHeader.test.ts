// #region 导入与 Mock
import { describe, expect, test, vi } from "vitest";
import { mount } from "@vue/test-utils";
import { ref } from "vue";
import SessionHeader from "./SessionHeader.vue";
import type { SessionFragment } from "@/graphql/generated";

vi.mock("@/composables/useFileSystemContext", () => ({
  useFileSystemContext: () => ({ displayName: () => "测试目录" }),
}));

// 溢出菜单的弹层与用例关注点无关：直接渲染内容，便于断言菜单项
vi.mock("@/composables/useModalDialog", () => ({
  default: () => ({
    component: { template: '<div class="menu"><slot /></div>' },
    open: vi.fn(),
    close: vi.fn(),
    visible: ref(true),
    scopeId: "test",
  }),
}));
// #endregion

function makeSession(): SessionFragment {
  return {
    __typename: "Session",
    id: "session-1",
    targetKeep: 3,
    createdAt: "2026-01-01T00:00:00.000Z",
    updatedAt: "2026-01-01T00:00:00.000Z",
    canCommit: true,
    canUndo: true,
    currentIndex: 0,
    currentSize: 1,
    currentRound: 0,
    currentRoundActions: [],
    directory: {
      __typename: "Directory",
      id: "dir-1",
      parentId: null,
      relPath: "dir-1",
      root: false,
      lastSession: null,
      state: null,
    },
    filter: {
      __typename: "ImageFilters",
      id: null,
      directoryId: null,
      rating: null,
      label: null,
      query: null,
    },
    stats: {
      __typename: "SessionStats",
      totalCount: 1,
      totalKept: 0,
      totalShelved: 0,
      totalRejected: 0,
      currentRoundRemaining: 1,
      isCompleted: false,
    },
    currentImage: null,
    nextImages: [],
  };
}

function mountHeader(reordering: boolean) {
  return mount(SessionHeader, {
    props: { session: makeSession(), undoing: false, reordering },
    global: {
      stubs: {
        RouterLink: true,
        DeviceManagerButton: true,
        NotificationCenterButton: true,
      },
    },
  });
}

function reorderButton(wrapper: ReturnType<typeof mountHeader>) {
  const button = wrapper.findAll("button").find((b) => b.text().includes("按相似度重排"));
  if (!button) {
    throw new Error("未找到按相似度重排菜单项");
  }
  return button;
}

describe("SessionHeader 相似度重排入口", () => {
  test("点击菜单项发出 reorderBySimilarity 事件", async () => {
    const wrapper = mountHeader(false);

    await reorderButton(wrapper).trigger("click");

    expect(wrapper.emitted("reorderBySimilarity")).toHaveLength(1);
  });

  test("桌面端溢出菜单只展示未放在外面的功能", async () => {
    const wrapper = mountHeader(false);
    const menu = () => wrapper.get(".menu");

    expect(menu().text()).toContain("修改会话");

    const trigger = wrapper
      .findAll("button")
      .find((b) => b.attributes("aria-label") === "更多操作");
    if (!trigger) {
      throw new Error("未找到桌面端溢出菜单入口");
    }
    await trigger.trigger("click");

    expect(menu().text()).toContain("按相似度重排");
    expect(menu().text()).not.toContain("修改会话");
    expect(menu().text()).not.toContain("撤销");
  });

  test("请求进行中禁用菜单项并显示进行中状态", () => {
    const wrapper = mountHeader(true);
    const button = wrapper.findAll("button").find((b) => b.text().includes("重排中"));

    expect(button).toBeDefined();
    expect(button?.attributes("disabled")).toBeDefined();
  });
});
