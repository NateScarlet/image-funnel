<template>
  <div
    :class="[
      'p-4 rounded-lg cursor-pointer transition-all border-2 bg-primary-600',
      selected
        ? 'border-secondary-500 shadow-lg shadow-secondary-500/30'
        : 'border-primary-500 hover:border-primary-400 hover:bg-primary-550',
    ]"
    @click="select"
  >
    <DirectoryDisplay :directory="{ id: directory.id }" :filter-rating="filterRating">
      <template #badge>
        <div
          v-if="isTargetMet"
          class="flex-none px-2 py-0.5 text-xs bg-emerald-600/80 text-emerald-100 rounded flex items-center gap-1"
        >
          <svg class="w-3 h-3" fill="currentColor" viewBox="0 0 20 20">
            <path
              fill-rule="evenodd"
              d="M10 18a8 8 0 100-16 8 8 0 000 16zm3.707-9.293a1 1 0 00-1.414-1.414L9 10.586 7.707 9.293a1 1 0 00-1.414 1.414l2 2a1 1 0 001.414 0l4-4z"
              clip-rule="evenodd"
            />
          </svg>
          已达标
        </div>

      </template>
      <template #title>
        <span class="flex-1 break-all">
          <!-- 根目录没有 basename 可取，只能显示根绝对路径；非根目录在选中态下显示完整根相对路径，
               以便复制到剪贴板时无需再拼接。这两点是有意区别于「文件系统上下文」显示名的渲染需求。 -->
          {{
            directory.root
              ? rootPath
              : selected
                ? directory.relPath
                : directory.relPath.split(/[\\/]/).pop()
          }}
        </span>
      </template>
    </DirectoryDisplay>
  </div>
</template>

<script setup lang="ts">
import { computed } from "vue";
import DirectoryDisplay from "./DirectoryDisplay.vue";
import { useFileSystemContext } from "@/composables/useFileSystemContext";
import type { DirectoryFragment } from "../graphql/generated";
import { useDirectoryStats } from "@/composables/domain/useDirectoryBrowse";
import { evaluateDirectoryCompletion } from "@/utils/directoryCompletion";

const props = withDefaults(
  defineProps<{
    directory: DirectoryFragment;
    filterRating?: readonly number[];
    targetKeep?: number;
    isCompleted?: boolean;
  }>(),
  {
    filterRating: () => [],
    targetKeep: 0,
    isCompleted: undefined,
  },
);

const { getCachedStats } = useDirectoryStats();

const selectedId = defineModel<string>();

const { rootPath } = useFileSystemContext();

const stats = computed(() => getCachedStats(props.directory.id));

const selected = computed(() => selectedId.value === props.directory.id);

// 判定目录是否已达标，优先取明确传入的 isCompleted
const isTargetMet = computed(() => {
  if (props.isCompleted !== undefined) {
    return props.isCompleted;
  }
  return evaluateDirectoryCompletion(props.directory, stats.value).isCompleted;
});

function select() {
  selectedId.value = props.directory.id;
}
</script>
