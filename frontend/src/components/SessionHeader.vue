<template>
  <header
    class="bg-primary-800 border-b border-primary-700 p-2 md:p-4 shrink-0 relative"
    data-no-gesture
  >
    <div class="max-w-7xl mx-auto flex items-center justify-between">
      <RouterLink
        :to="{
          path: '/',
          query: props.session?.directory?.id ? { dir: props.session.directory.id } : undefined,
        }"
        class="text-primary-100 hover:text-white p-1 hover:bg-primary-700 rounded-lg transition-colors mr-2 flex items-center"
      >
        <svg class="w-6 h-6" viewBox="0 0 24 24">
          <path :d="mdiHome" fill="currentColor" />
        </svg>
      </RouterLink>

      <div class="flex-1 min-w-0 mr-4">
        <div class="text-xs md:text-sm text-primary-400 truncate">
          {{ displayName }}
        </div>
        <div class="text-sm md:text-lg font-semibold truncate">
          {{ session?.currentIndex || 0 }} / {{ session?.currentSize || 0 }}
          <span class="text-green-400 ml-2"
            >保留: {{ session?.stats.totalKept || 0 }} / {{ session?.targetKeep || 0 }}</span
          >
        </div>
      </div>

      <slot name="extra" />

      <button
        class="md:hidden p-2 rounded-lg hover:bg-primary-700 transition-colors"
        @click="openMenu('mobile')"
      >
        <svg class="w-6 h-6" fill="none" stroke="currentColor" viewBox="0 0 24 24">
          <path :d="mdiMenu" fill="currentColor" />
        </svg>
      </button>

      <div class="hidden md:flex items-center gap-4">
        <NotificationCenterButton
          button-class="relative flex items-center gap-2 rounded-lg border border-primary-700 bg-primary-800/80 px-4 py-2 text-sm font-medium text-primary-300 transition-all hover:border-primary-600 hover:bg-primary-700 hover:text-white active:scale-95 cursor-pointer select-none"
        >
          <span class="hidden sm:inline">通知</span>
        </NotificationCenterButton>
        <DeviceManagerButton />
        <button
          :disabled="!session?.canUndo || undoing"
          class="px-4 py-2 bg-primary-700 hover:bg-primary-600 disabled:bg-primary-800 disabled:cursor-not-allowed rounded-lg font-medium transition-colors flex items-center gap-2 whitespace-nowrap"
          @click="$emit('undo')"
        >
          <svg v-if="undoing" class="w-5 h-5 animate-spin" viewBox="0 0 24 24">
            <path :d="mdiLoading" fill="currentColor" />
          </svg>
          <svg v-else class="w-5 h-5" viewBox="0 0 24 24">
            <path :d="mdiUndo" fill="currentColor" />
          </svg>
          <span>撤销</span>
        </button>

        <button
          class="px-4 py-2 bg-primary-700 hover:bg-primary-600 rounded-lg font-medium transition-colors flex items-center gap-2 whitespace-nowrap"
          @click="$emit('showUpdateSessionModal')"
        >
          <svg class="w-5 h-5" viewBox="0 0 24 24">
            <path :d="mdiCogOutline" fill="currentColor" />
          </svg>
          修改会话
        </button>

        <button
          :disabled="!session?.canCommit"
          class="px-4 py-2 bg-secondary-600 hover:bg-secondary-700 disabled:bg-primary-600 disabled:cursor-not-allowed rounded-lg font-medium transition-colors flex items-center gap-2 whitespace-nowrap"
          @click="$emit('showCommitModal')"
        >
          <svg class="w-5 h-5" viewBox="0 0 24 24">
            <path :d="mdiCheck" fill="currentColor" />
          </svg>
          提交
        </button>

        <button
          class="p-2 rounded-lg hover:bg-primary-700 transition-colors"
          aria-label="更多操作"
          @click="openMenu('desktop')"
        >
          <svg class="w-6 h-6" viewBox="0 0 24 24">
            <path :d="mdiDotsVertical" fill="currentColor" />
          </svg>
        </button>
      </div>
    </div>
    <menuDialog.component container-class="p-6 sm:max-w-sm">
      <div class="space-y-3">
        <template v-if="menuMode === 'mobile'">
          <div
            class="p-3 bg-primary-900 rounded-lg border border-primary-700 flex flex-col gap-1 select-text"
          >
            <span class="text-xs text-primary-400 font-medium">当前目录</span>
            <div class="flex items-center gap-2">
              <svg class="w-4 h-4 shrink-0 text-primary-300" viewBox="0 0 24 24">
                <path :d="mdiFolder" fill="currentColor" />
              </svg>
              <span class="text-sm text-primary-100 break-all font-semibold leading-normal">
                {{ displayName }}
              </span>
            </div>
          </div>

          <NotificationCenterButton
            button-class="relative w-full py-3 px-4 bg-primary-700 hover:bg-primary-600 rounded-lg font-medium transition-all flex items-center gap-3 text-primary-200 hover:text-white active:scale-95 cursor-pointer select-none"
            @click="menuDialog.close()"
          >
            <span class="flex-1 text-left">通知中心</span>
          </NotificationCenterButton>
          <DeviceManagerButton variant="menu-item" @click="menuDialog.close()" />
          <button
            :disabled="!session?.canUndo || undoing"
            class="w-full py-3 px-4 bg-primary-700 hover:bg-primary-600 disabled:bg-primary-800 disabled:cursor-not-allowed rounded-lg font-medium transition-colors flex items-center gap-3 whitespace-nowrap"
            @click="
              $emit('undo');
              menuDialog.close();
            "
          >
            <svg v-if="undoing" class="w-5 h-5 animate-spin" viewBox="0 0 24 24">
              <path :d="mdiLoading" fill="currentColor" />
            </svg>
            <svg v-else class="w-5 h-5" viewBox="0 0 24 24">
              <path :d="mdiUndo" fill="currentColor" />
            </svg>
            撤销
          </button>

          <button
            class="w-full py-3 px-4 bg-primary-700 hover:bg-primary-600 rounded-lg font-medium transition-colors flex items-center gap-3 whitespace-nowrap"
            @click="
              $emit('showUpdateSessionModal');
              menuDialog.close();
            "
          >
            <svg class="w-5 h-5" viewBox="0 0 24 24">
              <path :d="mdiCogOutline" fill="currentColor" />
            </svg>
            修改会话
          </button>
        </template>

        <button
          :disabled="reordering"
          class="w-full py-3 px-4 bg-primary-700 hover:bg-primary-600 disabled:bg-primary-800 disabled:cursor-not-allowed rounded-lg font-medium transition-colors flex items-center gap-3 whitespace-nowrap"
          @click="$emit('reorderBySimilarity')"
        >
          <svg v-if="reordering" class="w-5 h-5 animate-spin" viewBox="0 0 24 24">
            <path :d="mdiLoading" fill="currentColor" />
          </svg>
          <svg v-else class="w-5 h-5" viewBox="0 0 24 24">
            <path :d="mdiSortVariant" fill="currentColor" />
          </svg>
          {{ reordering ? "重排中…" : "按相似度重排" }}
        </button>

        <template v-if="menuMode === 'mobile'">
          <button
            :disabled="!session?.canCommit"
            class="w-full py-3 px-4 bg-secondary-600 hover:bg-secondary-700 disabled:bg-primary-600 disabled:cursor-not-allowed rounded-lg font-medium transition-colors flex items-center gap-3 whitespace-nowrap"
            @click="
              $emit('showCommitModal');
              menuDialog.close();
            "
          >
            <svg class="w-5 h-5" viewBox="0 0 24 24">
              <path :d="mdiCheck" fill="currentColor" />
            </svg>
            提交
          </button>
        </template>
      </div>
    </menuDialog.component>
  </header>
</template>

<script setup lang="ts">
import {
  mdiMenu,
  mdiUndo,
  mdiCheck,
  mdiLoading,
  mdiCogOutline,
  mdiHome,
  mdiFolder,
  mdiSortVariant,
  mdiDotsVertical,
} from "@mdi/js";
import { computed, ref, watch } from "vue";
import { useFileSystemContext } from "@/composables/useFileSystemContext";
import { SessionFragment } from "@/graphql/generated";
import useModalDialog from "@/composables/useModalDialog";
import DeviceManagerButton from "./DeviceManagerButton.vue";
import NotificationCenterButton from "./NotificationCenterButton.vue";

const props = defineProps<{
  session: SessionFragment | null | undefined;
  undoing: boolean;
  reordering: boolean;
}>();

const session = computed(() => props.session);
const undoing = computed(() => props.undoing);
const reordering = computed(() => props.reordering);

defineEmits<{
  (e: "undo" | "showUpdateSessionModal" | "showCommitModal" | "reorderBySimilarity"): void;
}>();

const menuDialog = useModalDialog();

// 溢出菜单按入口区分内容：桌面端的常用操作已在外层工具组，菜单只展示未放在外面的功能
const menuMode = ref<"mobile" | "desktop">("mobile");
function openMenu(mode: "mobile" | "desktop") {
  menuMode.value = mode;
  menuDialog.open();
}

// 重排请求进行中保持菜单打开以显示禁用与“重排中”状态，结束后再关闭
watch(
  () => props.reordering,
  (now, before) => {
    if (before && !now) {
      menuDialog.close();
    }
  },
);

// 根目录的显示名由文件系统上下文解析为根绝对路径，非根目录取 basename
const { displayName: directoryDisplayName } = useFileSystemContext();
const displayName = computed(() => directoryDisplayName(session.value?.directory?.relPath));
</script>
