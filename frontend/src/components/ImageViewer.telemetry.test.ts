// 查看器显示链路埋点：img 三事件、URL 档位、两阶段预载、会话复用补偿接线。
// capture 出口作为必填 prop 注入，替换为 spy 断言各阶段上报；不依赖 Sentry SDK。

import { describe, expect, test, vi, beforeEach, afterEach } from "vitest";
import { KeepAlive, defineComponent, h, ref } from "vue";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import type { ImageFragment } from "@/graphql/generated";
import type { ViewerEvent } from "@/utils/telemetry";
import Time from "@/utils/Time";

// #region Mock Setup
vi.mock("@/graphql/utils/useQuery", async () => {
  const { shallowRef } = await import("vue");
  return {
    default: vi.fn(() => ({
      data: shallowRef(undefined),
      query: {},
      refresh: vi.fn(),
    })),
  };
});
vi.mock("@/graphql/utils/useSubscription", () => ({
  default: vi.fn(() => ({ [Symbol.dispose]() {} })),
}));
vi.mock("idb-keyval", () => ({
  get: vi.fn(async () => undefined),
  set: vi.fn(async () => undefined),
}));
vi.mock("@/composables/useOpenDir", () => ({
  useOpenDir: () => ({ revealInExplorer: vi.fn() }),
}));

// 默认不执行预载任务；用可控 ctx 手动驱动，验证埋点
const preloadHarness = vi.hoisted(() => ({
  tasks: [] as Array<{
    task: (targets: unknown, ctx: { signal: () => AbortSignal }) => Promise<unknown>;
    args: () => unknown[];
  }>,
}));
vi.mock("@/composables/useAsyncTask", () => ({
  default: vi.fn((options) => {
    if (typeof options === "object" && options?.task) {
      preloadHarness.tasks.push(options);
    }
    return { [Symbol.dispose]() {} };
  }),
}));
// #endregion

import ImageViewer from "./ImageViewer.vue";

function makeImage(id: string): ImageFragment {
  return {
    __typename: "Image",
    id,
    filename: `${id}.jpg`,
    url: `/image/${id}`,
    rawURL: `/image/${id}?raw`,
    url256: `/image/${id}?w=256`,
    url512: `/image/${id}?w=512`,
    url1024: `/image/${id}?w=1024`,
    url2048: `/image/${id}?w=2048`,
    url4096: `/image/${id}?w=4096`,
    modTime: "2026-01-01T00:00:00Z",
    width: 100,
    height: 100,
    size: 1,
    currentRating: 0,
    label: null,
    relPath: `${id}.jpg`,
    note: {
      __typename: "Note",
      id: `note-${id}`,
      relPath: `${id}.xmp`,
      content: "",
      rawContent: "",
      hidden: false,
      modTime: "2026-01-01T00:00:00Z",
    },
  };
}

function mountViewer(opts: {
  imageId?: string;
  sessionId?: string;
  capture: (event: ViewerEvent) => void;
}) {
  const currentImage = ref<ImageFragment | undefined>(makeImage(opts.imageId ?? "img-1"));
  const currentSessionId = ref(opts.sessionId ?? "session-a");
  const capture = opts.capture;

  const Harness = defineComponent({
    setup() {
      return () =>
        h(KeepAlive, null, () =>
          currentImage.value
            ? h(ImageViewer, {
                image: currentImage.value,
                sessionId: currentSessionId.value,
                preloadImages: [],
                capture,
              })
            : undefined,
        );
    },
  });

  const wrapper = mount(Harness);
  return {
    wrapper,
    currentImage,
    currentSessionId,
    viewer: wrapper.findComponent(ImageViewer),
    capture,
  };
}

function eventsOf(capture: ReturnType<typeof vi.fn>, stage: ViewerEvent["stage"]) {
  return capture.mock.calls.map((c) => c[0] as ViewerEvent).filter((e) => e.stage === stage);
}

async function setImgComplete(wrapper: VueWrapper, complete: boolean, event = "load") {
  const img = wrapper.find("img");
  Object.defineProperty(img.element, "complete", { configurable: true, value: complete });
  await img.trigger(event);
}

/** 从被 mock 收集的任务中找出查看器预载任务 */
function findPreloadTask() {
  const task = preloadHarness.tasks.find((t) => {
    const first = t.args()[0];
    return (
      Array.isArray(first) &&
      first.length > 0 &&
      typeof first[0] === "object" &&
      first[0] !== null &&
      "url" in (first[0] as Record<string, unknown>)
    );
  });
  if (!task) throw new Error("preload task not captured");
  return task;
}

async function runPreload(signal: AbortSignal) {
  const task = findPreloadTask();
  await task.task(task.args()[0], { signal: () => signal });
}
// #endregion

beforeEach(() => {
  preloadHarness.tasks.length = 0;
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("ImageViewer img 三事件埋点", () => {
  test("loadstart 上报 load-started", async () => {
    const capture = vi.fn();
    const { wrapper } = mountViewer({ capture });
    await flushPromises();

    await wrapper.find("img").trigger("loadstart");

    expect(eventsOf(capture, "load-started")).toHaveLength(1);
    expect(eventsOf(capture, "load-started")[0]).toMatchObject({
      imageId: "img-1",
      sessionId: "session-a",
    });
    wrapper.unmount();
  });

  test("load 成功上报 load-succeeded 且仍上报 image-loaded", async () => {
    const capture = vi.fn();
    const { wrapper, viewer } = mountViewer({ capture });
    await flushPromises();

    await setImgComplete(wrapper, true);

    expect(eventsOf(capture, "load-succeeded")).toHaveLength(1);
    expect(viewer.emitted("image-loaded")).toHaveLength(1);
    wrapper.unmount();
  });

  test("error 上报 load-failed，不当作 load-succeeded", async () => {
    const capture = vi.fn();
    const { wrapper } = mountViewer({ capture });
    await flushPromises();

    await setImgComplete(wrapper, true, "error");

    expect(eventsOf(capture, "load-failed")).toHaveLength(1);
    expect(eventsOf(capture, "load-failed")[0]).toMatchObject({ errorClass: "network" });
    expect(eventsOf(capture, "load-succeeded")).toHaveLength(0);
    wrapper.unmount();
  });

  test("不透明 ID 不带文件名或路径原文", async () => {
    const capture = vi.fn();
    const { wrapper } = mountViewer({ capture });
    await flushPromises();

    await setImgComplete(wrapper, true);

    const events = capture.mock.calls.map((c) => c[0] as ViewerEvent);
    const succeeded = events.find((e) => e.stage === "load-succeeded");
    expect(succeeded?.imageId).toBe("img-1");
    const emitted = JSON.stringify(events);
    expect(emitted).not.toContain("img-1.jpg");
    expect(emitted).not.toContain(".jpg");
    wrapper.unmount();
  });
});

describe("ImageViewer 会话复用补偿埋点", () => {
  test("会话变化且同一图片仍未完成加载 → session-reused-without-load", async () => {
    const capture = vi.fn();
    const { wrapper, currentSessionId } = mountViewer({ capture });
    await flushPromises();

    Object.defineProperty(wrapper.find("img").element, "complete", {
      configurable: true,
      value: false,
    });
    currentSessionId.value = "session-b";
    await flushPromises();

    expect(eventsOf(capture, "session-reused-without-load")).toHaveLength(1);
    expect(eventsOf(capture, "session-reused-without-load")[0]).toMatchObject({
      sessionId: "session-b",
      imageId: "img-1",
    });
    wrapper.unmount();
  });

  test("会话变化但图片已完成加载 → 不上报 session-reused-without-load", async () => {
    const capture = vi.fn();
    const { wrapper, currentSessionId } = mountViewer({ capture });
    await flushPromises();

    Object.defineProperty(wrapper.find("img").element, "complete", {
      configurable: true,
      value: true,
    });
    currentSessionId.value = "session-b";
    await flushPromises();

    expect(eventsOf(capture, "session-reused-without-load")).toHaveLength(0);
    wrapper.unmount();
  });

  test("会话复用且图片已加载：补发的 load-succeeded 不沿用上一会话的耗时", async () => {
    const capture = vi.fn();
    const { wrapper, currentSessionId } = mountViewer({ capture });
    await flushPromises();

    await setImgComplete(wrapper, true);
    expect(eventsOf(capture, "load-succeeded")).toHaveLength(1);

    // 上一会话的加载起点已经过去很久；同一图片被复用时没有新的加载过程可计量
    vi.spyOn(Time, "now").mockReturnValue(Time.now().add(60_000));
    currentSessionId.value = "session-b";
    await flushPromises();

    const succeeded = eventsOf(capture, "load-succeeded");
    expect(succeeded).toHaveLength(2);
    expect(succeeded[1]?.durationMs).toBeLessThan(1000);
    wrapper.unmount();
    vi.restoreAllMocks();
  });

  test("会话变化且图片不同 → 不上报 session-reused-without-load", async () => {
    const capture = vi.fn();
    const { wrapper, currentImage, currentSessionId } = mountViewer({ capture });
    await flushPromises();

    Object.defineProperty(wrapper.find("img").element, "complete", {
      configurable: true,
      value: false,
    });
    currentSessionId.value = "session-b";
    currentImage.value = makeImage("img-2");
    await flushPromises();

    expect(eventsOf(capture, "session-reused-without-load")).toHaveLength(0);
    wrapper.unmount();
  });
});

describe("ImageViewer 两阶段预载埋点", () => {
  test("HEAD 非中止失败 → head-preload-failed(isAborted=false)", async () => {
    const capture = vi.fn();
    const { wrapper } = mountViewer({ capture });
    await flushPromises();

    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new Error("offline")));
    await runPreload(new AbortController().signal);

    const failed = eventsOf(capture, "head-preload-failed");
    expect(failed).toHaveLength(1);
    expect(failed[0]).toMatchObject({ isAborted: false, errorClass: "network" });
    expect(eventsOf(capture, "decode-failed")).toHaveLength(0);
    wrapper.unmount();
  });

  test("HEAD 因目标分辨率变化被中止 → head-preload-failed(isAborted=true)，不算失败", async () => {
    const capture = vi.fn();
    const { wrapper } = mountViewer({ capture });
    await flushPromises();

    const controller = new AbortController();
    vi.stubGlobal(
      "fetch",
      vi.fn(() => {
        controller.abort();
        return Promise.reject(new DOMException("Aborted", "AbortError"));
      }),
    );
    await runPreload(controller.signal);

    const aborted = eventsOf(capture, "head-preload-failed");
    expect(aborted).toHaveLength(1);
    expect(aborted[0]).toMatchObject({ isAborted: true });
    wrapper.unmount();
  });

  test("HEAD 成功后 decode 失败 → decode-failed", async () => {
    const capture = vi.fn();
    const { wrapper } = mountViewer({ capture });
    await flushPromises();

    vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: true }));
    vi.stubGlobal(
      "Image",
      class {
        src = "";
        decode() {
          return Promise.reject(new Error("decode failed"));
        }
      },
    );
    await runPreload(new AbortController().signal);

    expect(eventsOf(capture, "head-preload-failed")).toHaveLength(0);
    const failed = eventsOf(capture, "decode-failed");
    expect(failed).toHaveLength(1);
    expect(failed[0]).toMatchObject({ errorClass: "decode" });
    wrapper.unmount();
  });

  test("HEAD 成功与 decode 成功只上报成功阶段", async () => {
    const capture = vi.fn();
    const { wrapper } = mountViewer({ capture });
    await flushPromises();

    vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: true }));
    vi.stubGlobal(
      "Image",
      class {
        src = "";
        decode() {
          return Promise.resolve();
        }
      },
    );
    await runPreload(new AbortController().signal);

    expect(eventsOf(capture, "head-preload-succeeded")).toHaveLength(1);
    expect(eventsOf(capture, "decode-succeeded")).toHaveLength(1);
    expect(eventsOf(capture, "head-preload-failed")).toHaveLength(0);
    expect(eventsOf(capture, "decode-failed")).toHaveLength(0);
    wrapper.unmount();
  });
});

describe("ImageViewer URL 档位切换", () => {
  test("src 变化上报 url-tier-changed", async () => {
    const capture = vi.fn();
    const { wrapper, currentImage } = mountViewer({ capture });
    await flushPromises();

    // 同图但档位 URL 变化：src 重新计算，触发档位切换埋点
    currentImage.value = {
      ...makeImage("img-1"),
      url256: `/image/img-1?w=256&v=2`,
    };
    await flushPromises();

    expect(eventsOf(capture, "url-tier-changed").length).toBeGreaterThan(0);
    wrapper.unmount();
  });
});
