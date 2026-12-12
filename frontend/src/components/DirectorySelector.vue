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
            的目录（{{ smallUnratedCount }}）
          </span>
        </ToggleSwitch>
        <!-- 筛选已达标目录开关 -->
        <template v-if="completedCount">
          <ToggleSwitch
            v-model="showCompletedDirectories"
            :label="`显示已达标目录（${completedCount}）`"
          />
        </template>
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
      <div v-if="searchQuery || searchableItems.length > 5 || hasNextPage" class="mb-4">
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
          <template v-for="item in visibleFilteredItems" :key="item.key">
            <DirectoryItem
              :model-value="selectedId"
              :directory="item.dir"
              :filter-rating="item.filterRating"
              :target-keep="item.targetKeep"
              :is-completed="item.isCompleted"
              :filtered-out="item.filteredOut"
              @update:model-value="selectDirectory(item)"
            />
          </template>
        </div>

        <!-- 全部条目被客户端筛选隐藏时的提示（搜索模式下筛选不生效，不提示） -->
        <div
          v-if="searchQuery.trim() === '' && displayedFilteredItems.length === 0 && !loading"
          class="py-8 flex flex-col items-center justify-center text-primary-400 gap-2 select-none"
        >
          <svg class="w-8 h-8 text-primary-500" viewBox="0 0 24 24">
            <path :d="mdiEyeOff" fill="currentColor" />
          </svg>
          <span class="text-sm">{{ hiddenDirectoryCount }} 个子目录被当前筛选隐藏</span>
          <div class="flex flex-wrap justify-center gap-2">
            <button
              v-if="completedHiddenCount > 0"
              class="px-3 h-8 bg-primary-800 hover:bg-primary-600 border border-primary-600 rounded-lg text-xs text-primary-300 hover:text-white transition-colors cursor-pointer flex items-center select-none"
              @click="showCompletedDirectories = true"
            >
              显示已达标目录（{{ completedHiddenCount }}）
            </button>
            <button
              v-if="smallUnratedHiddenCount > 0"
              class="px-3 h-8 bg-primary-800 hover:bg-primary-600 border border-primary-600 rounded-lg text-xs text-primary-300 hover:text-white transition-colors cursor-pointer flex items-center select-none"
              @click="showSmallUnrated = true"
            >
              显示未评级图片较少的目录（{{ smallUnratedHiddenCount }}）
            </button>
          </div>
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
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch, useTemplateRef } from "vue";
import { mdiEyeOff } from "@mdi/js";
import DirectoryItem from "./DirectoryItem.vue";
import ToggleSwitch from "./ToggleSwitch.vue";
import NumberInput from "./NumberInput.vue";
import { useDirectoryStats } from "@/composables/domain/useDirectoryBrowse";
import {
  minUnratedCount,
  showCompletedDirectories,
  showSmallUnrated,
} from "@/composables/useDirectorySelectionFilters";
import { sortDirectoryOrder } from "@/utils/directoryOrder";
import { setDirectoryCursor } from "@/composables/useDirectoryCursor";
import ExactSearchMatcher from "../utils/ExactSearchMatcher";
import useDirectories from "../composables/useDirectories";
import useInfiniteScroll from "../composables/useInfiniteScroll";
import { evaluateDirectorySelectionVisibility } from "@/utils/directorySelection";
import type { DirectoryFragment } from "@/graphql/generated";

defineProps<{
  rootPath: string;
}>();

const selectedId = defineModel<string>();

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

// 使用 useDirectories，自治地实现内部数据拉取与 Relay 分页，在 variables 中传递 searchQuery 以在后端进行搜索过滤
const { currentDirectory, directories, hasNextPage, fetchMore } = useDirectories(
  () => ({
    id: selectedId.value || "",
    filterBy: {
      query: searchQuery.value || undefined,
    },
  }),
  {
    loadingCount: backgroundLoadingCount,
  },
);

const loading = computed(() => backgroundLoadingCount.value > 0);

function toItem(dir: DirectoryFragment) {
  const stats = getCachedStats(dir.id);
  const visibility = evaluateDirectorySelectionVisibility(dir, stats, {
    showCompleted: showCompletedDirectories.value,
    showSmallUnrated: showSmallUnrated.value,
    minUnratedCount: minUnratedCount.value,
  });
  const { completion } = visibility;

  return {
    id: dir.id,
    key: dir.id,
    dir,
    stats,
    isCompleted: completion.isCompleted,
    filterRating: completion.filterRating,
    targetKeep: completion.targetKeep,
    keepCount: completion.keepCount,
    unratedCount: visibility.unratedCount,
    isSmallUnrated: visibility.isSmallUnrated,
    isForcedShown: visibility.isForcedShown,
    passesFilter: visibility.passesFilter,
  };
}

/**
 * 列表顺序 = 页按服务端分页顺序拼接、页内 oldest-first。
 * 排序键以页锚点开头，因此一次全局排序即得到该顺序；自动切换使用同一顺序。
 * 所在页尚未加载的目录没有位置，不显示。
 */
const items = computed(() =>
  sortDirectoryOrder(
    directories.value.map(({ dir, pageAfter, pageAnchor, serverCursor }) => ({
      ...toItem(dir),
      pageAfter,
      pageAnchor,
      serverCursor,
    })),
    "oldest-first",
  ),
);

/**
 * 选中子目录并记录进入位置。必须先记录再切换 selectedId：
 * 切换后搜索词会按目录隔离重置，无法再取到本列表的搜索词。
 */
function selectDirectory(item: (typeof items.value)[number]) {
  rememberEntry(item);
  selectedId.value = item.id;
}

/**
 * 记录进入位置：直接使用列表渲染该目录所用的排序键，与页锚点、当前搜索词一起写入游标。
 * 会话页只读取，不重新计算、不覆写。
 */
function rememberEntry(item: (typeof items.value)[number]) {
  setDirectoryCursor(item.id, {
    after: item.pageAfter,
    sortKey: item.sortKey,
    query: searchQuery.value.trim() || null,
  });
}

/** 判定目录是否应该根据当前筛选设置显示 */
const isVisible = (item: (typeof items.value)[number]) => item.passesFilter;

const searchableItems = computed(() => {
  return items.value.filter(isVisible);
});

const filteredItems = computed(() => {
  const matcher = new ExactSearchMatcher(searchQuery.value);
  return items.value.filter((item) => {
    const name = item.dir.relPath.split(/[\\/]/).pop() ?? "";
    return matcher.match(name);
  });
});

const displayedFilteredItems = computed(() => {
  // 判断当前是否处于有效搜索状态下
  const isSearching = searchQuery.value.trim() !== "";
  return filteredItems.value
    .map((item) => ({
      ...item,
      // 计算每一项是否不满足当前的全局过滤筛选条件，或是不匹配本身过滤仅因为有子目录而显示
      filteredOut: !isVisible(item) || item.isForcedShown,
    }))
    .filter((item) => {
      // 搜索时忽略筛选条件（即显示所有匹配搜索的项目）
      if (isSearching) {
        return true;
      }
      // 非搜索时，隐藏真正需要隐藏的项目（!isVisible 成立且非有子目录强制显示项）
      return isVisible(item) || item.isForcedShown;
    });
});

const renderLimit = ref(40);

const visibleFilteredItems = computed(() => {
  return displayedFilteredItems.value.slice(0, renderLimit.value);
});

watch(
  () => currentDirectory.value?.id,
  () => {
    renderLimit.value = 40;
  },
);

const containerRef = useTemplateRef<HTMLElement>("containerRef");

useInfiniteScroll(containerRef, async () => {
  if (renderLimit.value < displayedFilteredItems.value.length) {
    renderLimit.value += 40;
  }
  if (hasNextPage.value && !loading.value) {
    await fetchMore();
  }
});

const completedCount = computed(() => {
  return items.value.filter((item) => item.isCompleted).length;
});

const smallUnratedCount = computed(() => {
  return items.value.filter((item) => item.isSmallUnrated).length;
});

// #region 客户端筛选隐藏计数
// 每个条目相对当前两个筛选开关的真实隐藏判定，供总数与分维度计数共同消费；
// 含有子目录的条目会被强制显示，不计入隐藏
const hiddenStates = computed(() => {
  return items.value.map((item) => {
    const isShownByChildren = item.stats !== undefined && item.stats.subdirectoryCount > 0;
    return {
      key: item.key,
      isCompletedHidden: !isShownByChildren && !showCompletedDirectories.value && item.isCompleted,
      isSmallUnratedHidden: !isShownByChildren && !showSmallUnrated.value && item.isSmallUnrated,
    };
  });
});

// 因「显示已达标目录」开关关闭而真正被隐藏的目录数
const completedHiddenCount = computed(
  () => hiddenStates.value.filter((s) => s.isCompletedHidden).length,
);

// 因「显示未评级图片较少的目录」开关关闭而真正被隐藏的目录数
const smallUnratedHiddenCount = computed(
  () => hiddenStates.value.filter((s) => s.isSmallUnratedHidden).length,
);

// 被客户端筛选隐藏的子目录总数（去重并集，与列表实际隐藏数量一致）
const hiddenDirectoryCount = computed(
  () => hiddenStates.value.filter((s) => s.isCompletedHidden || s.isSmallUnratedHidden).length,
);
// #endregion

function goToParent() {
  if (!currentDirectory.value || !currentDirectory.value.parentId) {
    selectedId.value = "";
    return;
  }
  selectedId.value = currentDirectory.value.parentId;
}
</script>
