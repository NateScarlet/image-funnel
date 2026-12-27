import { beforeEach, describe, expect, test, vi } from "vitest";
import { shallowMount } from "@vue/test-utils";
import { ref, toValue, type Ref } from "vue";
import DirectorySelector from "./DirectorySelector.vue";
import DirectoryItem from "./DirectoryItem.vue";
import type { DirectoryFragment, DirectoryOrderBy } from "@/graphql/generated";
import type { LoadedDirectory } from "@/composables/domain/useDirectoryBrowse";
import { clearDirectoryNavigationPositions, getDirectoryNavigationPosition } from "@/utils/directoryNavigation";

const mocks = vi.hoisted(() => ({
  directories: undefined as unknown as Ref<LoadedDirectory[]>,
  hasNextPage: undefined as unknown as Ref<boolean>,
  fetchMore: vi.fn(),
  variables: undefined as unknown as () => unknown,
  options: undefined as unknown as { loadingCount?: Ref<number> },
}));

vi.mock("@/composables/useDirectories", () => ({
  default: (variables: () => unknown, options: { loadingCount?: Ref<number> }) => {
    mocks.variables = variables;
    mocks.options = options;
    return {
      currentDirectory: ref(undefined),
      get directories() {
        return mocks.directories;
      },
      get hasNextPage() {
        return mocks.hasNextPage;
      },
      fetchMore: mocks.fetchMore,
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
  mocks.directories = ref(
    ids.map((id) => ({ dir: makeDir(id), cursor: `cursor-${id}` })),
  );
}

function mountSelector() {
  return shallowMount(DirectorySelector, {
    props: {
      rootPath: "/root",
      modelValue: "parent-id",
    },
  });
}

function renderedIds(wrapper: ReturnType<typeof mountSelector>) {
  return wrapper
    .findAllComponents(DirectoryItem)
    .map((item) => (item.props() as { directory: DirectoryFragment }).directory.id)
    .filter((id) => id !== "parent-id");
}

beforeEach(() => {
  vi.clearAllMocks();
  clearDirectoryNavigationPositions();
  showCompletedDirectories.value = false;
  showSmallUnrated.value = false;
  minUnratedCount.value = 1;
  setDirectories([]);
  mocks.hasNextPage = ref(false);
});

describe("DirectorySelector 服务端目录导航查询", () => {
  test("非搜索时显式传 selection 命名筛选与升序渐进排序", () => {
    mountSelector();

    expect(toValue(mocks.variables())).toEqual({
      id: "parent-id",
      filterBy: {
        selection: { showCompleted: false, showSmallUnrated: false, minUnratedCount: 1 },
      },
      orderBy: SELECTION_ORDER,
    });
  });

  test("切换展示开关立即更新服务端筛选条件", () => {
    mountSelector();
    showCompletedDirectories.value = true;
    showSmallUnrated.value = true;
    minUnratedCount.value = 5;

    expect(toValue(mocks.variables())).toMatchObject({
      filterBy: {
        selection: { showCompleted: true, showSmallUnrated: true, minUnratedCount: 5 },
      },
    });
  });

  test("搜索时忽略两个开关，仅传 trim 后的 query 且不传 selection", async () => {
    setDirectories(["d0"]);
    mocks.hasNextPage.value = true;
    showCompletedDirectories.value = true;
    showSmallUnrated.value = true;
    const wrapper = mountSelector();

    await wrapper.find('input[type="search"]').setValue("  report  ");

    expect(toValue(mocks.variables())).toEqual({
      id: "parent-id",
      filterBy: { query: "report" },
      orderBy: SELECTION_ORDER,
    });
  });
});

describe("DirectorySelector 列表渲染与进入上下文", () => {
  test("严格按服务端边顺序渲染，不做本地排序或搜索过滤", () => {
    setDirectories(["p3", "p1", "p2", "p0"]);
    const wrapper = mountSelector();

    expect(renderedIds(wrapper)).toEqual(["p3", "p1", "p2", "p0"]);
  });

  test("选中目录把该边游标与当前导航定义保存到内存，且不写 sessionStorage", () => {
    setDirectories(["p1", "p2"]);
    showCompletedDirectories.value = true;
    const wrapper = mountSelector();
    const item = wrapper
      .findAllComponents(DirectoryItem)
      .find((component) => (component.props() as { directory: DirectoryFragment }).directory.id === "p2");
    if (!item) throw new Error("directory item not rendered");

    item.vm.$emit("update:modelValue", "p2");

    expect(getDirectoryNavigationPosition("p2")).toEqual({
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
