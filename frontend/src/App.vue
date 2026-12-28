<template>
  <router-view />
  <Teleport :to="rendererEl">
    <NotificationList />
    <NotificationCenter />

    <hotkeyHelpDialog.component container-class="sm:max-w-lg md:max-w-4xl p-6">
      <HotkeyHelp @close="hotkeyHelpDialog.close" />
    </hotkeyHelpDialog.component>

    <openDirHelpDialog.component container-class="sm:max-w-md p-6">
      <OpenDirHelp @close="openDirHelpDialog.close" />
    </openDirHelpDialog.component>
  </Teleport>
  <DeviceManager />
</template>

<script setup lang="ts">
import { watch } from "vue";
import NotificationList from "./components/NotificationList.vue";
import NotificationCenter from "./components/NotificationCenter.vue";
import HotkeyHelp from "./components/HotkeyHelp.vue";
import OpenDirHelp from "./components/OpenDirHelp.vue";
import useFullscreenRendererElement from "./composables/useFullscreenRendererElement";
import { useOpenDir } from "./composables/useOpenDir";
import { useHotkeys } from "./composables/useHotkeys";
import useModalDialog from "./composables/useModalDialog";
import DeviceManager from "./components/DeviceManager.vue";
import { provideDirectoryNavigationStore } from "./composables/useDirectoryNavigationStore";

provideDirectoryNavigationStore();

const rendererEl = useFullscreenRendererElement();
const { showOpenDirHelp } = useOpenDir();

const hotkeyHelpDialog = useModalDialog();
const openDirHelpDialog = useModalDialog({
  onDidClose() {
    showOpenDirHelp.value = false;
  },
});

watch(showOpenDirHelp, (val) => {
  if (val) {
    openDirHelpDialog.open();
  } else {
    openDirHelpDialog.close();
  }
});

useHotkeys(
  [
    {
      keys: ["?", "shift+?"],
      handler: () => {
        if (hotkeyHelpDialog.visible.value) {
          hotkeyHelpDialog.close();
        } else {
          hotkeyHelpDialog.open();
        }
      },
    },
  ],
  {
    description: "显示/隐藏快捷键帮助",
    category: "全局",
    global: true,
  },
);
</script>
