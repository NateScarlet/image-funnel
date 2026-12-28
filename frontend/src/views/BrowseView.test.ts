import { beforeEach, describe, expect, test, vi } from "vitest";
import { flushPromises, mount } from "@vue/test-utils";
import { createMemoryHistory, createRouter } from "vue-router";
import type { DirectoryFragment, DirectoryOrderBy } from "@/graphql/generated";
import type * as DirectoryNavigationModule from "@/utils/directoryNavigation";
import { ref, toValue } from "vue";
import useNotification from "@/composables/useNotification";

const mocks = vi.hoisted(() => ({
  queryConnection: vi.fn(),
  queryEdge: vi.fn(),
  metadata: {} as Record<string, DirectoryFragment>,
  maxUnratedCount: undefined as unknown as { value: number },
  showLargeUnrated: undefined as unknown as { value: boolean },
  showUncompletedDirectories: undefined as unknown as { value: boolean },
}));

vi.mock("@/utils/directoryNavigation", async (importOriginal) => {
  const actual = await importOriginal<typeof DirectoryNavigationModule>();
  return {
    ...actual,
    queryDirectoryConnection: mocks.queryConnection,
    queryDirectoryEdge: mocks.queryEdge,
  };
});

vi.mock("@/composables/useDirectories", async () => {
  const vue = await import("vue");
  mocks.maxUnratedCount = vue.ref(0);
  mocks.showLargeUnrated = vue.ref(false);
  mocks.showUncompletedDirectories = vue.ref(false);
  return {
    default: (variables: () => { id?: string } | undefined) => ({
      currentDirectory: vue.computed(() => {
        const id = toValue(variables)?.id;
        return id ? mocks.metadata[id] : undefined;
      }),
      directories: vue.ref([]),
      hasNextPage: vue.ref(false),
      fetchMore: vi.fn(),
    }),
    maxUnratedCount: mocks.maxUnratedCount,
    showLargeUnrated: mocks.showLargeUnrated,
    showUncompletedDirectories: mocks.showUncompletedDirectories,
  };
});

const statsMock = {
  useStats: () => ref(undefined),
  getCachedStats: () => undefined,
  refetchStats: vi.fn(async () => []),
  isStatsLoading: () => false,
};
vi.mock("@/composables/domain/useDirectoryBrowse", () => ({
  default: vi.fn(),
  useDirectoryStats: () => statsMock,
}));
vi.mock("@/graphql/utils/useQuery", () => ({ default: vi.fn() }));
vi.mock("@/graphql/utils/useSubscription", () => ({
  default: vi.fn(() => ({ [Symbol.dispose]() {} })),
}));
vi.mock("idb-keyval", () => ({
  get: vi.fn(async () => undefined),
  set: vi.fn(async () => undefined),
}));
vi.mock("@/composables/useHotkeys", () => ({ useHotkeys: vi.fn() }));
vi.mock("@/composables/useDevices.ts", () => ({
  useDevices: () => ({ pairingRequests: ref([]) }),
}));
vi.mock("@/composables/useDirectoryState", () => ({
  useDirectoryState: () => ({ filterRating: ref([]), lastSession: ref(undefined) }),
}));
vi.mock("@/composables/useOpenDir", () => ({ useOpenDir: () => ({ revealInExplorer: vi.fn() }) }));
vi.mock("@/composables/useFileSystemContext", () => ({
  useFileSystemContext: () => ({
    absPath: (rel: string) => `/root/${rel}`,
    rootPath: ref("/root"),
  }),
}));

import BrowseView from "./BrowseView.vue";

const BROWSE_ORDER: DirectoryOrderBy = {
  field: "PROGRESSIVE_LATEST_IMAGE_TIME",
  direction: "DESC",
} as DirectoryOrderBy;

function makeDir(id: string, parentId = "parent-id"): DirectoryFragment {
  return {
    __typename: "Directory",
    id,
    parentId,
    relPath: `p/${id}`,
    root: false,
    lastSession: null,
    state: null,
  };
}

function makeEdge(id: string, cursor: string) {
  return { __typename: "DirectoryEdge" as const, cursor, node: makeDir(id) };
}

function makeConnection(
  edges: ReturnType<typeof makeEdge>[],
  endCursor: string | null,
  hasNextPage: boolean,
) {
  return {
    __typename: "DirectoryConnection" as const,
    edges,
    pageInfo: {
      __typename: "PageInfo" as const,
      hasNextPage,
      hasPreviousPage: false,
      startCursor: null,
      endCursor,
    },
  };
}

function setMetadata(...dirs: DirectoryFragment[]) {
  for (const dir of dirs) mocks.metadata[dir.id] = dir;
}

async function mountBrowse(dirId: string) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: "/", component: { template: "<div/>" } },
      { path: "/browse", name: "browse", component: BrowseView },
      { path: "/session/:id", name: "session", component: { template: "<div/>" } },
    ],
  });
  await router.replace({ path: "/browse", query: { dir: dirId } });
  await router.isReady();
  const wrapper = mount(BrowseView, {
    global: {
      plugins: [router],
      stubs: {
        SubdirectoryGrid: true,
        ImageGrid: true,
        NoteList: true,
        DirectoryBreadcrumb: true,
        RenameDirectoryForm: true,
        DeviceManagerButton: true,
        NotificationCenterButton: true,
        TrashHistoryButton: true,
        DirectoryDisplay: true,
      },
    },
  });
  await flushPromises();
  return { wrapper, router };
}

function titleStartsWith(
  wrapper: Awaited<ReturnType<typeof mountBrowse>>["wrapper"],
  prefix: string,
) {
  return wrapper
    .findAll("a")
    .map((link) => link.attributes("title"))
    .find((title) => title?.startsWith(prefix));
}

function noSibling(
  wrapper: Awaited<ReturnType<typeof mountBrowse>>["wrapper"],
  label: "上一个目录" | "下一个目录",
) {
  return !titleStartsWith(wrapper, label);
}

function connectionCalls() {
  return mocks.queryConnection.mock.calls.map((call) => call[0] as Record<string, unknown>);
}

function edgeCalls() {
  return mocks.queryEdge.mock.calls.map((call) => call[0] as Record<string, unknown>);
}

beforeEach(() => {
  vi.clearAllMocks();
  useNotification().clear();
  mocks.metadata = {};
  mocks.maxUnratedCount.value = 0;
  mocks.showLargeUnrated.value = false;
  mocks.showUncompletedDirectories.value = false;
  vi.spyOn(console, "error").mockImplementation(() => {});
});

describe("BrowseView 服务端同级目录导航", () => {
  test("首屏无游标新导航显式传 orderBy/filter，沿 endCursor 分页定位当前目录", async () => {
    setMetadata(makeDir("dir-3"), makeDir("dir-2"), makeDir("dir-4"));
    mocks.queryConnection.mockImplementation(async (variables: { after?: string }) => {
      if (!variables.after) {
        return makeConnection([makeEdge("dir-1", "c1"), makeEdge("dir-2", "c2")], "end-1", true);
      }
      if (variables.after === "end-1") {
        return makeConnection([makeEdge("dir-3", "c3"), makeEdge("dir-4", "c4")], "end-2", false);
      }
      throw new Error("unexpected navigation page");
    });
    mocks.queryEdge.mockImplementation(async (variables: Record<string, unknown>) => {
      if (variables.before === "c3") return makeEdge("dir-2", "c2");
      if (variables.after === "c3") return makeEdge("dir-4", "c4");
      return undefined;
    });

    const { wrapper } = await mountBrowse("dir-3");

    const calls = connectionCalls();
    expect(calls).toHaveLength(2);
    expect(calls[0]).toEqual({
      id: "parent-id",
      filterBy: { browse: { showUncompleted: false, showLargeUnrated: false, maxUnratedCount: 0 } },
      orderBy: BROWSE_ORDER,
      first: 100,
    });
    expect(calls[0]).not.toHaveProperty("after");
    expect(calls[0]).not.toHaveProperty("before");
    expect(calls[1]).toMatchObject({
      id: "parent-id",
      filterBy: calls[0]?.filterBy,
      orderBy: BROWSE_ORDER,
      after: "end-1",
      first: 100,
    });

    const neighbors = edgeCalls();
    expect(neighbors).toContainEqual({
      id: "parent-id",
      filterBy: calls[0]?.filterBy,
      orderBy: BROWSE_ORDER,
      before: "c3",
      last: 1,
    });
    expect(neighbors).toContainEqual({
      id: "parent-id",
      filterBy: calls[0]?.filterBy,
      orderBy: BROWSE_ORDER,
      after: "c3",
      first: 1,
    });
    for (const variables of neighbors) {
      expect(variables).not.toHaveProperty("sortKey");
    }
    expect(titleStartsWith(wrapper, "上一个目录")).toContain("dir-2");
    expect(titleStartsWith(wrapper, "下一个目录")).toContain("dir-4");
  });

  test("同一导航内切换同胞沿用导航与返回的边 cursor，前进后可回退且不重开导航", async () => {
    setMetadata(makeDir("dir-3"), makeDir("dir-2"), makeDir("dir-4"), makeDir("dir-5"));
    mocks.queryConnection.mockResolvedValue(
      makeConnection(
        [makeEdge("dir-2", "c2"), makeEdge("dir-3", "c3"), makeEdge("dir-4", "c4")],
        "end",
        false,
      ),
    );
    mocks.queryEdge.mockImplementation(async (variables: Record<string, unknown>) => {
      const around: Record<string, { before?: [string, string]; after?: [string, string] }> = {
        c3: { before: ["dir-2", "c2"], after: ["dir-4", "c4"] },
        c4: { before: ["dir-3", "c3"], after: ["dir-5", "c5"] },
      };
      const item = around[variables.before as string] ?? around[variables.after as string];
      const side = variables.before ? item?.before : item?.after;
      return side ? makeEdge(side[0], side[1]) : undefined;
    });

    const { wrapper, router } = await mountBrowse("dir-3");
    expect(connectionCalls()).toHaveLength(1);
    expect(titleStartsWith(wrapper, "下一个目录")).toContain("dir-4");

    await router.push({ path: "/browse", query: { dir: "dir-4" } });
    await flushPromises();

    // 同一导航：不发起新的无游标查询，直接沿用已返回的 dir-4 边 cursor
    expect(connectionCalls()).toHaveLength(1);
    expect(edgeCalls()).toContainEqual(expect.objectContaining({ before: "c4", last: 1 }));
    expect(edgeCalls()).toContainEqual(expect.objectContaining({ after: "c4", first: 1 }));
    expect(titleStartsWith(wrapper, "上一个目录")).toContain("dir-3");
    expect(titleStartsWith(wrapper, "下一个目录")).toContain("dir-5");

    // 回退到冻结历史中的 dir-3：仍用同一导航游标，不本地补算也不重新创建导航
    await router.push({ path: "/browse", query: { dir: "dir-3" } });
    await flushPromises();
    expect(connectionCalls()).toHaveLength(1);
    expect(titleStartsWith(wrapper, "上一个目录")).toContain("dir-2");
    expect(titleStartsWith(wrapper, "下一个目录")).toContain("dir-4");
  });

  test("旧导航不插入新增目录；刷新重新查询新导航后才出现并可导航", async () => {
    setMetadata(makeDir("dir-2"), makeDir("dir-3"), makeDir("dir-4"));
    mocks.queryConnection.mockResolvedValue(
      makeConnection([makeEdge("dir-2", "c2"), makeEdge("dir-3", "c3")], "end", false),
    );
    mocks.queryEdge.mockImplementation(async (variables: Record<string, unknown>) => {
      if (variables.before === "c3") return makeEdge("dir-2", "c2");
      if (variables.before === "c4") return makeEdge("dir-3", "c3");
      if (variables.before === "cnew") return makeEdge("dir-4", "c4");
      if (variables.after === "c3") return makeEdge("dir-4", "c4");
      if (variables.after === "c4") return makeEdge("dir-new", "cnew");
      return undefined;
    });

    const { wrapper, router } = await mountBrowse("dir-3");
    expect(titleStartsWith(wrapper, "下一个目录")).toContain("dir-4");

    // 同组件实例内切到此前导航未包含的新目录：旧导航已耗尽，不把它插入旧顺序
    setMetadata(makeDir("dir-new"));
    await router.push({ path: "/browse", query: { dir: "dir-new" } });
    await flushPromises();
    expect(connectionCalls()).toHaveLength(1);
    expect(noSibling(wrapper, "上一个目录")).toBe(true);
    expect(noSibling(wrapper, "下一个目录")).toBe(true);
    expect(wrapper.text()).not.toContain("dir-new");

    // 刷新（新组件实例、无旧导航内存）：无游标新导航包含新增目录并可正常前后移动
    mocks.queryConnection.mockReset();
    mocks.queryConnection.mockResolvedValue(
      makeConnection(
        [
          makeEdge("dir-2", "c2"),
          makeEdge("dir-3", "c3"),
          makeEdge("dir-4", "c4"),
          makeEdge("dir-new", "cnew"),
        ],
        "end-new",
        false,
      ),
    );
    wrapper.unmount();
    const refreshed = await mountBrowse("dir-new");
    expect(connectionCalls()).toHaveLength(1);
    expect(connectionCalls()[0]).not.toHaveProperty("after");
    expect(titleStartsWith(refreshed.wrapper, "上一个目录")).toContain("dir-4");
    expect(edgeCalls()).toContainEqual(expect.objectContaining({ before: "cnew", last: 1 }));
  });

  test("相邻项查询本地失败时清理失效状态并向用户提示错误", async () => {
    setMetadata(makeDir("dir-3"));
    mocks.queryConnection.mockResolvedValue(
      makeConnection([makeEdge("dir-3", "c3")], "end", false),
    );
    mocks.queryEdge.mockRejectedValue(new Error("目录导航相邻项查询失败"));

    const { wrapper } = await mountBrowse("dir-3");

    expect(noSibling(wrapper, "上一个目录")).toBe(true);
    expect(noSibling(wrapper, "下一个目录")).toBe(true);
    expect(useNotification().notifications.value).toContainEqual(
      expect.objectContaining({ type: "error", message: "目录导航相邻项查询失败" }),
    );
    expect(mocks.queryEdge).toHaveBeenCalled();
  });
});
