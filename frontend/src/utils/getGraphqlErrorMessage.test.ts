import { expect, test, vi } from "vitest";

const ui = vi.hoisted(() => ({ language: "en" }));

vi.mock("./getUILanguage", () => ({ default: () => ui.language }));

import getGraphqlErrorMessage from "./getGraphqlErrorMessage";

// 钩子侧在 409 时写进 stderr 的友好消息；核心应用只负责原样展示
const FRIENDLY_MESSAGE = "当前没有打开 ComfyUI 标签页，请手动切换到 ComfyUI 窗口后重试";
const HOOK_ERROR_MESSAGE = `hook script failed: exit status 1, stderr: ${FRIENDLY_MESSAGE}`;

test("钩子失败消息原样返回：不搜索堆栈、不按内容分类、不重新格式化", () => {
  const shown = getGraphqlErrorMessage({ message: HOOK_ERROR_MESSAGE });
  expect(shown).toBe(HOOK_ERROR_MESSAGE);
  // 409 时钩子写进 stderr 的是友好文案，用户可见文案因此不含堆栈
  expect(shown).toContain(FRIENDLY_MESSAGE);
  expect(shown).not.toMatch(/Traceback|HTTPError|\.py|File "/);
});

test("即使带有错误码扩展，也不改写钩子返回的 stderr 文案", () => {
  expect(
    getGraphqlErrorMessage({
      message: HOOK_ERROR_MESSAGE,
      extensions: { code: "HOOK_CONFLICT" },
    }),
  ).toBe(HOOK_ERROR_MESSAGE);
});

test("仅按 UI 语言取已有的 locales 文案，不读取钩子错误字段", () => {
  ui.language = "zh";
  expect(
    getGraphqlErrorMessage({
      message: HOOK_ERROR_MESSAGE,
      extensions: { locales: { zh: FRIENDLY_MESSAGE } },
    }),
  ).toBe(FRIENDLY_MESSAGE);
  ui.language = "en";
});
