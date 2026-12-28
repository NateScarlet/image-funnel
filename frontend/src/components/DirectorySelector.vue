<template>
  <div>
    <div class="flex flex-wrap items-center justify-between gap-4 mb-4">
      <label class="block text-sm font-medium text-primary-300"> 选择目录 </label>
      <div class="flex flex-wrap items-center gap-4">
        <!-- 筛选未评级图片目录开关 -->
        <ToggleSwitch v-model="showSmallUnrated">
          <span class="text-sm text-primary-400">
            显示未评级图片 &lt;
            <NumberInput
              v-model="minUnratedCount"
              :min="0"
              :step="1"
              class="w-12 bg-primary-800 text-primary-100 border border-primary-600 rounded px-2 py-0.5 text-xs focus:outline-none focus:border-secondary-500 mx-1"
              @click.stop
            />
            的目录
          </span>
        </ToggleSwitch>
        <!-- 筛选已达标目录开关 -->
        <ToggleSwitch v-model="showCompletedDirectories" label="显示已达标目录" />
      </div>
    </div>
    <div class="bg-primary-700 rounded-lg p-4">
      <div v-if="!currentDirectory?.root" class="mb-4">
        <button
          class="text-secondary-400 hover:text-secondary-300 text-sm flex items-center gap-1"
          @click="goToParent"
        >
          <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
            <path
              stroke-linecap="round"
              stroke-linejoin="round"
              stroke-width="2"
              d="M15 19l-7-7 7-7"
            />
          </svg>
          返回上级
        </button>
      </div>

      <DirectoryItem
        v-if="currentDirectory"
        :key="currentDirectory.id"
        v-model="selectedId"
        class="mb-2"
        :directory="currentDirectory"
      />

      <!-- 当有搜索关键字、可选目录大于5个或还有下一页时显示搜索框，防止输入过程中因结果变少导致搜索框消失 -->
      <div v-if="searchQuery || items.length > 5 || hasNextPage" class="mb-4">
        <input
          v-model="searchQuery"
          name="search"
          autocomplete="off"
          type="search"
          class="w-full bg-primary-800 text-primary-100 border border-primary-600 rounded px-3 py-2 text-sm focus:outline-none focus:border-secondary-500 placeholder-primary-500 transition-colors"
          placeholder="搜索目录…"
        />
      </div>

      <div v-if="items.length > 0" ref="containerRef" class="max-h-[60vh] overflow-y-auto pr-1">
        <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
          <template v-for="item in visibleItems" :key="item.key">
            <DirectoryItem
              :model-value="selectedId"
              :directory="item.dir"
              :filter-rating="item.filterRating"
              :target-keep="item.targetKeep"
              :is-completed="item.isCompleted"
              @update:model-value="selectDirectory(item)"
            />
          </template>
        </div>

        <!-- 加载更多分页控制 -->
        <div
          v-if="hasNextPage"
          class="mt-4 flex justify-center border-t border-primary-600/30 pt-3"
        >
          <button
            :disabled="loading"
            class="px-4 py-1.5 bg-primary-800 hover:bg-primary-600 rounded-lg text-xs text-primary-300 hover:text-white border border-primary-600 transition-colors cursor-pointer flex items-center gap-1.5 disabled:opacity-50 disabled:cursor-not-allowed"
            @click="fetchMore()"
          >
            <!-- 加载中动画 -->
            <svg
              v-if="loading"
              class="w-3.5 h-3.5 animate-spin text-secondary-500"
              fill="none"
              stroke="currentColor"
              viewBox="0 0 24 24"
            >
              <circle
                class="opacity-25"
                cx="12"
                cy="12"
                r="10"
                stroke="currentColor"
                stroke-width="4"
              ></circle>
              <path
                class="opacity-75"
                fill="currentColor"
                d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"
              ></path>
            </svg>
            <span>{{ loading ? "正在加载…" : "加载更多子目录" }}</span>
          </button>
        </div>
      </div>

      <div v-else-if="loading" class="space-y-4">
        <div class="bg-primary-700 rounded-lg p-4">
          <div class="animate-pulse">
            <div class="h-4 bg-primary-600 rounded mb-2 w-3/4"></div>
            <div class="h-3 bg-primary-600 rounded w-1/2"></div>
          </div>
        </div>
        <div class="bg-primary-700 rounded-lg p-4">
          <div class="animate-pulse">
            <div class="h-4 bg-primary-600 rounded mb-2 w-3/4"></div>
            <div class="h-3 bg-primary-600 rounded w-1/2"></div>
          </div>
        </div>
      </div>

      <!-- 服务端已隐藏不符合筛选条件的目录，空结果仅提示无匹配项 -->
      <div
        v-else
        class="py-8 flex flex-col items-center justify-center text-primary-400 gap-2 select-none"
      >
        <svg class="w-8 h-8 text-primary-500" viewBox="0 0 24 24">
          <path :d="mdiFolder" fill="currentColor" />
        </svg>
        <span class="text-sm">{{ searchQuery.trim() ? "未找到匹配的子目录" : "无子目录" }}</span>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch, useTemplateRef } from "vue";
import { mdiFolder } from "@mdi/js";
import DirectoryItem from "./DirectoryItem.vue";
import ToggleSwitch from "./ToggleSwitch.vue";
import NumberInput from "./NumberInput.vue";
import { useDirectoryStats } from "@/composables/domain/useDirectoryBrowse";
import {
  minUnratedCount,
  showCompletedDirectories,
  showSmallUnrated,
} from "@/composables/useDirectorySelectionFilters";
import { evaluateDirectoryCompletion } from "@/utils/directoryCompletion";
import {
  buildSelectionDirectoryFilter,
  selectionDirectoryOrder,
} from "@/utils/directoryNavigation";
import { useDirectoryNavigationStore } from "@/composables/useDirectoryNavigationStore";
import useDirectories from "../composables/useDirectories";
import useInfiniteScroll from "../composables/useInfiniteScroll";
import type { DirectoryFragment } from "@/graphql/generated";

defineProps<{
  rootPath: string;
}>();

const selectedId = defineModel<string>();
const directoryNavigation = useDirectoryNavigationStore();

const searchState = ref({ query: "", directoryId: "" });

const searchQuery = computed({
  get: () =>
    searchState.value.directoryId === (selectedId.value ?? "") ? searchState.value.query : "",
  set: (val: string) => {
    searchState.value = {
      query: val,
      directoryId: selectedId.value ?? "",
    };
  },
});

// 从缓存中获取统计信息
const { getCachedStats } = useDirectoryStats();

const backgroundLoadingCount = ref(0);

/** 列表筛选：搜索时忽略展示开关；非搜索时由服务端 selection 命名条件统一判定可见性 */
const selectionFilter = computed(() =>
  buildSelectionDirectoryFilter({
    query: searchQuery.value,
    showCompleted: showCompletedDirectories.value,
    showSmallUnrated: showSmallUnrated.value,
    minUnratedCount: minUnratedCount.value,
  }),
);

/** 主导航定义：点击主导航条目时随该边游标一起保存到内存导航上下文 */
const navigationDefinition = computed(() => ({
  parentId: selectedId.value || "",
  filterBy: selectionFilter.value,
  orderBy: selectionDirectoryOrder,
}));

const {
  currentDirectory,
  directories: navigationDirectories,
  hasNextPage: hasNextNavigationPage,
  fetchMore: fetchNavigationMore,
} = useDirectories(
  () => ({
    id: selectedId.value || "",
    filterBy: selectionFilter.value,
    orderBy: selectionDirectoryOrder,
  }),
  {
    loadingCount: backgroundLoadingCount,
  },
);

/** 额外展示查询：含子目录的目录即使不满足筛选条件也保留，但只用于展示，不写入导航位置上下文。 */
const {
  directories: extraDirectories,
  hasNextPage: hasExtraNextPage,
  fetchMore: fetchExtraMore,
} = useDirectories(
  () => ({
    id: selectedId.value || "",
    filterBy: { hasChild: true },
    orderBy: selectionDirectoryOrder,
  }),
  {
    loadingCount: backgroundLoadingCount,
  },
);

const loading = computed(() => backgroundLoadingCount.value > 0);

function toItem(dir: DirectoryFragment) {
  // 仅用于展示完成角标、默认筛选项与目标保留数，不参与列表可见性或排序决策
  const stats = getCachedStats(dir.id);
  const completion = evaluateDirectoryCompletion(dir, stats);

  return {
    id: dir.id,
    key: dir.id,
    dir,
    isCompleted: completion.isCompleted,
    filterRating: completion.filterRating,
    targetKeep: completion.targetKeep,
  };
}

type DirectoryListItem =
  | (ReturnType<typeof toItem> & { navigable: true; cursor: string })
  | (ReturnType<typeof toItem> & { navigable: false });

/** 主导航结果严格按服务端返回的边顺序排列，每条边携带自己的不透明游标 */
const navigationItems = computed<DirectoryListItem[]>(() =>
  navigationDirectories.value.map(({ dir, cursor }) => ({
    ...toItem(dir),
    cursor,
    navigable: true,
  })),
);

/** 额外展示结果按相同服务端顺序追加在主查询之后，与主查询重复的目录只保留主查询中的那一份 */
const extraItems = computed<DirectoryListItem[]>(() => {
  const navigationIds = new Set(navigationDirectories.value.map(({ dir }) => dir.id));
  return extraDirectories.value
    .filter(({ dir }) => !navigationIds.has(dir.id))
    .map(({ dir }) => ({
      ...toItem(dir),
      navigable: false,
    }));
});

const items = computed<DirectoryListItem[]>(() => [...navigationItems.value, ...extraItems.value]);

const hasNextPage = computed(() => hasNextNavigationPage.value || hasExtraNextPage.value);

/** 加载更多时按需推进有下一页的查询，额外展示查询的游标不参与主导航位置 */
async function fetchMore(): Promise<void> {
  await Promise.all([
    hasNextNavigationPage.value ? fetchNavigationMore() : undefined,
    hasExtraNextPage.value ? fetchExtraMore() : undefined,
  ]);
}

/**
 * 选中子目录；只有主导航条目才记录进入位置。必须先记录再切换 selectedId：
 * 切换后搜索词会按目录隔离重置，无法再取到本列表的导航定义。
 */
function selectDirectory(item: DirectoryListItem) {
  if (item.navigable) {
    directoryNavigation.remember(item.dir.id, {
      cursor: item.cursor,
      definition: navigationDefinition.value,
    });
  }
  selectedId.value = item.dir.id;
}

const renderLimit = ref(40);

const visibleItems = computed(() => {
  return items.value.slice(0, renderLimit.value);
});

watch(
  () => currentDirectory.value?.id,
  () => {
    renderLimit.value = 40;
  },
);

const containerRef = useTemplateRef<HTMLElement>("containerRef");

useInfiniteScroll(containerRef, async () => {
  if (renderLimit.value < items.value.length) {
    renderLimit.value += 40;
  }
  if (hasNextPage.value && !loading.value) {
    await fetchMore();
  }
});

function goToParent() {
  if (!currentDirectory.value || !currentDirectory.value.parentId) {
    selectedId.value = "";
    return;
  }
  selectedId.value = currentDirectory.value.parentId;
}
</script>
