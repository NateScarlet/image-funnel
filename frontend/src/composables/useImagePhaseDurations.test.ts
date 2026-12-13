import { describe, expect, test } from "vitest";
import { ref } from "vue";
import useImagePhaseDurations from "./useImagePhaseDurations";

const SESSION = "session-1";

describe("useImagePhaseDurations", () => {
  test("按图片记录加载与解码耗时，后到的测量覆盖先前的", () => {
    const phases = useImagePhaseDurations(SESSION);

    phases.record({
      stage: "load-succeeded",
      sessionId: SESSION,
      imageId: "img-1",
      durationMs: 120,
    });
    phases.record({
      stage: "decode-succeeded",
      sessionId: SESSION,
      imageId: "img-1",
      durationMs: 80,
    });
    expect(phases.lookup("img-1")).toEqual({ loadMs: 120, preloadMs: 80 });

    phases.record({
      stage: "load-succeeded",
      sessionId: SESSION,
      imageId: "img-1",
      durationMs: 150,
    });
    expect(phases.lookup("img-1")).toEqual({ loadMs: 150, preloadMs: 80 });
  });

  test("只接受带耗时的成功阶段", () => {
    const phases = useImagePhaseDurations(SESSION);

    phases.record({ stage: "load-started", sessionId: SESSION, imageId: "img-1" });
    phases.record({ stage: "load-succeeded", sessionId: SESSION, imageId: "img-1" });
    phases.record({
      stage: "load-failed",
      sessionId: SESSION,
      imageId: "img-1",
      errorClass: "network",
      durationMs: 900,
    });

    expect(phases.lookup("img-1")).toBeUndefined();
  });

  test("会话切换后不继承上一会话的测量，迟到的旧事件也不写入新会话", () => {
    const sessionId = ref("session-a");
    const phases = useImagePhaseDurations(sessionId);

    phases.record({
      stage: "load-succeeded",
      sessionId: "session-a",
      imageId: "img-1",
      durationMs: 120,
    });
    expect(phases.lookup("img-1")).toEqual({ loadMs: 120 });

    sessionId.value = "session-b";
    expect(phases.lookup("img-1")).toBeUndefined();

    phases.record({
      stage: "load-succeeded",
      sessionId: "session-a",
      imageId: "img-1",
      durationMs: 500,
    });
    expect(phases.lookup("img-1")).toBeUndefined();
  });

  test("容量有界：只保留最近记录的图片", () => {
    const phases = useImagePhaseDurations(SESSION);

    for (let i = 0; i < 100; i += 1) {
      phases.record({
        stage: "load-succeeded",
        sessionId: SESSION,
        imageId: `img-${i}`,
        durationMs: i,
      });
    }

    expect(phases.lookup("img-0")).toBeUndefined();
    expect(phases.lookup("img-99")).toEqual({ loadMs: 99 });
  });
});
