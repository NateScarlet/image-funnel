import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import Time from "@/utils/Time";
import Duration from "@/utils/Duration";
import { ImageAction } from "@/graphql/generated";
import useMarkImage from "./useMarkImage";

const domainMocks = vi.hoisted(() => ({ markImage: vi.fn() }));
vi.mock("./domain/useSession", () => ({
  default: () => ({ markImage: domainMocks.markImage }),
}));

const notificationMocks = vi.hoisted(() => ({ show: vi.fn(() => 0), remove: vi.fn() }));
vi.mock("@/composables/useNotification", () => ({
  default: () => ({ show: notificationMocks.show, remove: notificationMocks.remove }),
}));

beforeEach(() => {
  domainMocks.markImage.mockClear();
});

afterEach(() => {
  vi.restoreAllMocks();
});

describe("useMarkImage", () => {
  test("无目标图片时直接丢弃，不发送请求", async () => {
    const { mark, marking } = useMarkImage("session-1", undefined);

    await expect(mark(undefined, ImageAction.REJECT)).resolves.toBeUndefined();

    expect(domainMocks.markImage).not.toHaveBeenCalled();
    expect(marking.value).toBe(false);
  });

  test("有目标图片时发送请求并返回归因上下文", async () => {
    const loadedAt = Time.now();
    const { mark, marking } = useMarkImage("session-1", loadedAt);

    const context = await mark("img-1", ImageAction.KEEP);

    expect(domainMocks.markImage).toHaveBeenCalledTimes(1);
    const [imageId, action, duration] = domainMocks.markImage.mock.calls[0];
    expect(imageId).toBe("img-1");
    expect(action).toBe(ImageAction.KEEP);
    expect(duration).toMatch(/^P/);
    expect(context?.imageId).toBe("img-1");
    expect(context?.sessionId).toBe("session-1");
    expect(context?.markRequestMs).toBeGreaterThanOrEqual(0);
    expect(marking.value).toBe(false);
  });

  test("标记上下文按决策与请求两个阶段归因", async () => {
    const t0 = Time.now();
    const imageLoadedAt = t0.add(200);
    const markAt = t0.add(1000);
    const requestDone = t0.add(1150);
    vi.spyOn(Time, "now")
      .mockReturnValueOnce(t0) // composable 创建时初始化上次标记时间
      .mockReturnValueOnce(markAt) // 标记开始
      .mockReturnValueOnce(markAt) // 请求开始
      .mockReturnValueOnce(requestDone); // 请求结束
    const loadedTimeOf = vi.fn(() => imageLoadedAt);

    const { mark } = useMarkImage("session-1", imageLoadedAt, {
      autoRejectTimeoutMs: 300,
      loadedTimeOf,
    });
    const context = await mark("img-1", ImageAction.KEEP);

    expect(context).toMatchObject({
      sessionId: "session-1",
      imageId: "img-1",
      markIntervalMs: 1000,
      autoRejectTimeoutMs: 300,
      decisionMs: 800,
      markRequestMs: 150,
    });
    expect(loadedTimeOf).toHaveBeenCalledWith("img-1");
  });

  test("决策耗时取被标记图片自己的加载记录（手势修正到上一张）", async () => {
    const t0 = Time.now();
    const previousLoadedAt = t0.add(100);
    const markAt = t0.add(700);
    vi.spyOn(Time, "now")
      .mockReturnValueOnce(t0)
      .mockReturnValueOnce(markAt)
      .mockReturnValueOnce(markAt)
      .mockReturnValueOnce(markAt.add(30));
    // 队列当前图已加载，但这次标记的目标是刚被替换的上一张
    const loadedTimeOf = vi.fn((imageId: string) =>
      imageId === "img-previous" ? previousLoadedAt : undefined,
    );

    const { mark } = useMarkImage("session-1", t0.add(650), { loadedTimeOf });
    const context = await mark("img-previous", ImageAction.KEEP);

    expect(context?.decisionMs).toBe(600);
  });

  test("被标记图片没有加载记录时不归因决策耗时", async () => {
    const t0 = Time.now();
    vi.spyOn(Time, "now")
      .mockReturnValueOnce(t0)
      .mockReturnValueOnce(t0.add(50))
      .mockReturnValueOnce(t0.add(50))
      .mockReturnValueOnce(t0.add(60));

    const { mark } = useMarkImage("session-1", undefined, { loadedTimeOf: () => undefined });
    const context = await mark("img-1", ImageAction.KEEP);

    expect(context?.decisionMs).toBeUndefined();
  });

  test("服务端停留时长仍以队列当前图的加载时间为起点", async () => {
    const t0 = Time.now();
    const markAt = t0.add(20000);
    vi.spyOn(Time, "now")
      .mockReturnValueOnce(t0)
      .mockReturnValueOnce(markAt)
      .mockReturnValueOnce(markAt)
      .mockReturnValueOnce(markAt);
    // 队列已推进、下一张尚未加载：loadedAt 为 undefined，
    // 不能拿显示中旧图的加载时间当初点，否则会把看图时间记成服务端停留时长
    const { mark } = useMarkImage("session-1", undefined);

    await mark("img-1", ImageAction.KEEP);

    const duration = Duration.parse(domainMocks.markImage.mock.calls[0][2] as string);
    expect(duration.toMilliseconds()).toBe(0);
  });
});
