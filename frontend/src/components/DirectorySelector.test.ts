import { beforeEach, describe, expect, test, vi } from "vitest";
import { shallowMount } from "@vue/test-utils";
import { ref, toValue, type Ref } from "vue";
import DirectorySelector from "./DirectorySelector.vue";
import DirectoryItem from "./DirectoryItem.vue";
import type { DirectoryFragment, DirectoryOrderBy } from "@/graphql/generated";
import type { LoadedDirectory } from "@/composables/domain/useDirectoryBrowse";
import {
  createDirectoryNavigationStore,
  type DirectoryNavigationStore,
} from "@/utils/directoryNavigation";
import { directoryNavigationStoreKey } from "@/composables/useDirectoryNavigationStore";

const mocks = vi.hoisted(() => ({
  calls: [] as Array<{
    variables: () => unknown;
    options: { loadingCount?: Ref<number> };
  }>,
  directories: undefined as unknown as Ref<LoadedDirectory[]>,
  extraDirectories: undefined as unknown as Ref<LoadedDirectory[]>,
  hasNextPage: undefined as unknown as Ref<boolean>,
  extraHasNextPage: undefined as unknown as Ref<boolean>,
  fetchMore: vi.fn(),
  extraFetchMore: vi.fn(),
}));

vi.mock("@/composables/useDirectories", () => ({
  default: (variables: () => unknown, options: { loadingCount?: Ref<number> }) => {
    const isExtra = mocks.calls.length % 2 === 1;
    mocks.calls.push({ variables, options });
    return {
      currentDirectory: ref(undefined),
      get directories() {
        return isExtra ? mocks.extraDirectories : mocks.directories;
      },
      get hasNextPage() {
        return isExtra ? mocks.extraHasNextPage : mocks.hasNextPage;
      },
      fetchMore: isExtra ? mocks.extraFetchMore : mocks.fetchMore,
    };
  },
}));

vi.mock("@/composables/domain/useDirectoryBrowse", () => ({
  useDirectoryStats: () => ({ getCachedStats: () => undefined }),
}));

vi.mock("@/composables/useDirectorySelectionFilters", async () => {
  const vue = await import("vue");
  return {
    showCompletedDirectories: vue.ref(false),
    minUnratedCount: vue.ref(1),
    showSmallUnrated: vue.ref(false),
  };
});

vi.mock("@/composables/useInfiniteScroll", () => ({ default: vi.fn() }));
vi.mock("idb-keyval", () => ({
  get: vi.fn(async () => undefined),
  set: vi.fn(async () => undefined),
}));

import {
  minUnratedCount,
  showCompletedDirectories,
  showSmallUnrated,
} from "@/composables/useDirectorySelectionFilters";

const SELECTION_ORDER: DirectoryOrderBy = {
  field: "PROGRESSIVE_LATEST_IMAGE_TIME",
  direction: "ASC",
} as DirectoryOrderBy;

function makeDir(id: string): DirectoryFragment {
  return {
    __typename: "Directory",
    id,
    parentId: "parent-id",
    relPath: `p/${id}`,
    root: false,
    lastSession: null,
    state: null,
  };
}

function setDirectories(ids: string[]) {
  mocks.directories = ref(ids.map((id) => ({ dir: makeDir(id), cursor: `cursor-${id}` })));
}

function setExtraDirectories(ids: string[]) {
  mocks.extraDirectories = ref(ids.map((id) => ({ dir: makeDir(id), cursor: `cursor-${id}` })));
}

function queryVariablesAt(index: number) {
  const call = mocks.calls[index];
  if (!call) throw new Error("directory query not created");
  return toValue(call.variables());
}

function mainVariables() {
  return queryVariablesAt(0);
}

function extraVariables() {
  return queryVariablesAt(1);
}

function mountSelector() {
  return shallowMount(DirectorySelector, {
    props: {
      rootPath: "/root",
      modelValue: "parent-id",
    },
    global: {
      provide: { [directoryNavigationStoreKey as symbol]: directoryNavigation },
    },
  });
}

function renderedIds(wrapper: ReturnType<typeof mountSelector>) {
  return wrapper
    .findAllComponents(DirectoryItem)
    .map((item) => (item.props() as { directory: DirectoryFragment }).directory.id)
    .filter((id) => id !== "parent-id");
}

let directoryNavigation: DirectoryNavigationStore;

beforeEach(() => {
  vi.clearAllMocks();
  mocks.calls.length = 0;
  directoryNavigation = createDirectoryNavigationStore();
  showCompletedDirectories.value = false;
  showSmallUnrated.value = false;
  minUnratedCount.value = 1;
  setDirectories([]);
  setExtraDirectories([]);
  mocks.hasNextPage = ref(false);
  mocks.extraHasNextPage = ref(false);
});

describe("DirectorySelector 服务端目录导航查询", () => {
  test("非搜索时主导航显式传 selection 命名筛选与升序渐进排序，额外查询显式获取含子目录的目录", () => {
    mountSelector();

    expect(mocks.calls).toHaveLength(2);
    expect(mainVariables()).toEqual({
      id: "parent-id",
      filterBy: {
        selection: { showCompleted: false, showSmallUnrated: false, minUnratedCount: 1 },
      },
      orderBy: SELECTION_ORDER,
    });
    expect(extraVariables()).toEqual({
      id: "parent-id",
      filterBy: { hasChild: true },
      orderBy: SELECTION_ORDER,
    });
  });

  test("切换展示开关立即更新主导航筛选条件，额外查询保持不变", () => {
    mountSelector();
    showCompletedDirectories.value = true;
    showSmallUnrated.value = true;
    minUnratedCount.value = 5;

    expect(mainVariables()).toMatchObject({
      filterBy: {
        selection: { showCompleted: true, showSmallUnrated: true, minUnratedCount: 5 },
      },
    });
    expect(extraVariables()).toEqual({
      id: "parent-id",
      filterBy: { hasChild: true },
      orderBy: SELECTION_ORDER,
    });
  });

  test("搜索时主导航忽略两个开关，仅传 trim 后的 query 且不传 selection；额外查询仍固定查询含子目录的目录", async () => {
    setDirectories(["d0"]);
    mocks.hasNextPage.value = true;
    showCompletedDirectories.value = true;
    showSmallUnrated.value = true;
    const wrapper = mountSelector();

    await wrapper.find('input[type="search"]').setValue("  report  ");

    expect(mainVariables()).toEqual({
      id: "parent-id",
      filterBy: { query: "report" },
      orderBy: SELECTION_ORDER,
    });
    expect(extraVariables()).toEqual({
      id: "parent-id",
      filterBy: { hasChild: true },
      orderBy: SELECTION_ORDER,
    });
  });
});

describe("DirectorySelector 列表渲染与进入上下文", () => {
  test("加载结束且筛选后没有目录时显示无子目录提示", () => {
    const wrapper = mountSelector();

    expect(wrapper.text()).toContain("无子目录");
    expect(wrapper.text()).not.toContain("未找到匹配的子目录");
  });

  test("搜索无匹配子目录时显示对应空状态提示", async () => {
    setDirectories(["d0", "d1", "d2", "d3", "d4", "d5"]);
    const wrapper = mountSelector();
    await wrapper.find('input[type="search"]').setValue("missing");
    mocks.directories.value = [];
    await wrapper.vm.$nextTick();

    expect(wrapper.text()).toContain("未找到匹配的子目录");
    expect(wrapper.text()).not.toContain("无子目录");
  });

  test("严格按服务端边顺序渲染，不做本地排序或搜索过滤", () => {
    setDirectories(["p3", "p1", "p2", "p0"]);
    const wrapper = mountSelector();

    expect(renderedIds(wrapper)).toEqual(["p3", "p1", "p2", "p0"]);
  });

  test("额外查询中主查询未包含的目录去重后按服务端顺序追加在主导航末尾", () => {
    setDirectories(["p1", "p2"]);
    setExtraDirectories(["p4", "p2", "p3"]);
    const wrapper = mountSelector();

    expect(renderedIds(wrapper)).toEqual(["p1", "p2", "p4", "p3"]);
  });

  test("选中目录把该边游标与当前导航定义保存到内存，且不写 sessionStorage", () => {
    setDirectories(["p1", "p2"]);
    showCompletedDirectories.value = true;
    const wrapper = mountSelector();
    const item = wrapper
      .findAllComponents(DirectoryItem)
      .find(
        (component) =>
          (component.props() as { directory: DirectoryFragment }).directory.id === "p2",
      );
    if (!item) throw new Error("directory item not rendered");

    item.vm.$emit("update:modelValue", "p2");

    expect(directoryNavigation.get("p2")).toEqual({
      cursor: "cursor-p2",
      definition: {
        parentId: "parent-id",
        filterBy: {
          selection: { showCompleted: true, showSmallUnrated: false, minUnratedCount: 1 },
        },
        orderBy: SELECTION_ORDER,
      },
    });
    expect(wrapper.emitted("update:modelValue")?.at(-1)).toEqual(["p2"]);
    expect(sessionStorage.length).toBe(0);
  });

  test("隐藏后的空列表不再显示「全部隐藏」提示与隐藏计数，开关仍可用", async () => {
    showCompletedDirectories.value = true;
    const wrapper = mountSelector();
    showCompletedDirectories.value = false;
    await wrapper.vm.$nextTick();

    expect(wrapper.text()).not.toContain("被当前筛选隐藏");
    expect(wrapper.text()).not.toContain("显示已达标目录（");
    expect(wrapper.findAllComponents({ name: "ToggleSwitch" })).toHaveLength(2);
  });

  test("选中额外展示项只进入目录，不把额外查询的游标写入主导航位置", () => {
    setDirectories(["p1"]);
    setExtraDirectories(["extra-child"]);
    const wrapper = mountSelector();
    const item = wrapper
      .findAllComponents(DirectoryItem)
      .find(
        (component) =>
          (component.props() as { directory: DirectoryFragment }).directory.id === "extra-child",
      );
    if (!item) throw new Error("extra directory item not rendered");

    item.vm.$emit("update:modelValue", "extra-child");

    expect(directoryNavigation.get("extra-child")).toBeUndefined();
    expect(wrapper.emitted("update:modelValue")?.at(-1)).toEqual(["extra-child"]);
  });

  test("加载更多按需推进有下一页的主查询与额外查询", async () => {
    setDirectories(["p1"]);
    setExtraDirectories(["extra-child"]);
    mocks.hasNextPage.value = true;
    mocks.extraHasNextPage.value = true;
    const wrapper = mountSelector();
    const button = wrapper
      .findAll("button")
      .find((candidate) => candidate.text().includes("加载更多子目录"));
    if (!button) throw new Error("load more button not rendered");

    await button.trigger("click");

    expect(mocks.fetchMore).toHaveBeenCalledTimes(1);
    expect(mocks.extraFetchMore).toHaveBeenCalledTimes(1);
  });
});

describe("DirectorySelector 搜索框显示", () => {
  function searchInputExists() {
    return mountSelector().find('input[type="search"]').exists();
  }

  test("条目很少但存在下一页时显示搜索框", () => {
    setDirectories(["d0", "d1"]);
    mocks.hasNextPage.value = true;
    expect(searchInputExists()).toBe(true);
  });

  test("条目超过 5 个但没有下一页时显示搜索框", () => {
    setDirectories(["d0", "d1", "d2", "d3", "d4", "d5"]);
    expect(searchInputExists()).toBe(true);
  });

  test("无搜索词、条目不超过 5 个且没有下一页时不显示搜索框", () => {
    setDirectories(["d0", "d1"]);
    expect(searchInputExists()).toBe(false);
  });
});
