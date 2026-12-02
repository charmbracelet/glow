package mermaid

import (
	"regexp"
	"strings"
	"testing"
)

var reANSI = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)

func stripANSI(s string) string {
	return reANSI.ReplaceAllString(s, "")
}

func assertFitsWidth(t *testing.T, rendered string, maxWidth int) {
	t.Helper()
	plain := stripANSI(rendered)
	for i, line := range strings.Split(plain, "\n") {
		w := StringWidth(line)
		if w > maxWidth {
			t.Errorf("line %d exceeds maxWidth %d (got width %d): %q", i+1, maxWidth, w, line)
		}
	}
}

const realFlowchart = `flowchart TD
    subgraph HostLayer["第一层: App 业务接入"]
        DartApp["夸克网盘 App Dart: OcrGalleryController / OcrService"]
        JavaApp["Demo Java/Kotlin: Bitmap 解码 / 模型解压与 CDN 下发 / Handler 生命周期持有"]
        BizJni["Demo 业务薄 JNI: Bitmap 转 BGR_888 + 注册 Sandbox 字节回调与 AppCacheStorage"]
    end

    subgraph FlutterLayer["第二层: Flutter C++ OCR 宿主 (夸克网盘相册)"]
        OcrService["ImageOcrService: 任务调度 / 缓存 / 30s 空闲释放"]
        QmniBackend["QmniBackend: Prepare / Recognize / Detect / Release"]
    end

    subgraph VisionLayer["第三层: 业务流水线中间层 libqmni_core_vision_runtime.so (VisionCore)"]
        VCABI["冻结 COM 边界 (仅 5 个导出符号: CreateComponentFactory 等, C++20 -fno-rtti)"]
        VCHandlers["业务 Handler 层: OcrHandler / DocLayoutHandler / TableHandler / FormulaHandler / SubtitleHandler"]
        VCAux["辅助能力 IID: ConfigFactory / CacheStorageFactory / WarmupFactory / VulkanAotAdvisor"]
        VCDeps["运行时适配层: HostResourceProvider + HostExecutionContext + InferenceSession + OpenCV 4.12 (含静态 libomp)"]
        Loader["动态加载器 qmninn_client_loader.cc: 运行期 dlopen('libQmniNN.so')"]
    end

    subgraph EngineLayer["第四层: 底层推理引擎 libQmniNN.so / iOS QmniNN.framework (QmniNN)"]
        QNABI["冻结引擎边界 (仅 2 个导出符号 + 5 个公共头文件, 无编译期链接耦合)"]
        AndEngine["Android: 内嵌 ORT 1.29 (CPU+XNNPACK+KleidiAI+3s 空闲收缩) / 自研 Vulkan AOT / QNN Native"]
        IOSEngine["iOS: ORT=OFF, 纯原生 CoreML.framework (.mlmodelc ANE 优先 + GPU FP32 分流)"]
    end

    DartApp -- "uc/image_ocr MethodChannel" --> OcrService
    OcrService --> QmniBackend
    QmniBackend -- "Create*Handler / COM Detect / Run" --> VCABI
    JavaApp --> BizJni
    BizJni -- "SetFileContentFunctions / SetCacheStorage / Create*HandlerWithConfig(Auto)" --> VCABI
    VCABI --> VCHandlers
    VCABI --> VCAux
    VCHandlers --> VCDeps
    VCDeps --> Loader
    Loader -- "IQmniInferCoreRuntime::CreateSession / Run" --> QNABI
    QNABI --> AndEngine
    QNABI --> IOSEngine`

const realSequence = `sequenceDiagram
    participant App as Android 业务主进程 (保持传 Auto, 零改动)
    participant WarmProc as 后台独立预热进程 (:gpu_warmup)
    participant VC as VisionCore (WarmupFactory + Hybrid ExecutionContext)
    participant Cache as AppCacheStorage (跨进程缓存目录)
    participant QN as QmniNN (共享激活池 Vulkan AOT + ORT CPU)

    App->>VC: 1. Create*HandlerWithConfig(Auto)
    VC->>Cache: 2. 检查 GetHandlerWarmState & 云端驱动白名单
    alt 首次运行尚未预热 (Cold) 且命中白名单
        VC-->>App: 立即先以 ORT CPU 创建会话返回, 首帧零阻塞!
        App->>WarmProc: 后台异步拉起 :gpu_warmup 进程执行 WarmupHandler
        WarmProc->>Cache: fsync 写入崩溃哨兵 vision/warm/<hash>.pending
        WarmProc->>QN: 借用只读 mmap Blob 流式组装 .vkpkg + vkCreateComputePipelines
        alt 闭源驱动 SIGSEGV / OOM / Fence 超时
            WarmProc--xApp: 子进程静默死亡, 宿主主进程 UI 100% 无感不闪退!
            Note over Cache: 下次检查发现残留 .pending -> 转为 .banned 永久熔断并上报
        else 流水线创建成功
            WarmProc->>VC: 跑 1 帧极小合成图 Canary 推理, 校验无 NaN 且与预期指纹吻合
            alt 驱动静默误编译 (误差超阈值)
                WarmProc->>Cache: 写入 .banned_miscompile 并上报驱动型号
            else 校验通过
                WarmProc->>Cache: 落盘 .vkpc 缓存 + 写 .vcw 暖标记 + 删 .pending (子进程随即退出释放全部内存)
            end
        end
    else 已预热验证通过 (Warm)
        VC->>QN: 3. 主进程自动注入 vkaot.allow_compile=0 秒级纯缓存加载 GPU 会话
    end`

func TestRenderRealFlowchart(t *testing.T) {
	for _, w := range []int{80, 100, 120} {
		out := Render(realFlowchart, Options{MaxWidth: w, Style: "tokyo-night"})
		if out == "" {
			t.Fatalf("empty output at width %d", w)
		}
		assertFitsWidth(t, out, w)
		plain := stripANSI(out)
		for _, must := range []string{
			"第一层", "第二层", "第三层", "第四层",
			"OcrService", "QmniBackend", "VisionCore", "CoreML",
			"MethodChannel", "CreateSession",
		} {
			if !strings.Contains(plain, must) {
				t.Errorf("width %d missing expected text %q\n%s", w, must, plain)
			}
		}
		if w == 120 {
			t.Logf("\n=== REAL FLOWCHART (w=%d) ===\n%s", w, plain)
		}
	}
}

func TestRenderRealSequence(t *testing.T) {
	for _, w := range []int{80, 100, 120} {
		out := Render(realSequence, Options{MaxWidth: w, Style: "tokyo-night"})
		if out == "" {
			t.Fatalf("empty output at width %d", w)
		}
		assertFitsWidth(t, out, w)
		plain := stripANSI(out)
		for _, must := range []string{
			"[alt]", "[else]", "Note",
			"WarmupHandler", "Canary", "vkaot.allow_compile=0",
		} {
			if !strings.Contains(plain, must) {
				t.Errorf("width %d missing expected text %q\n%s", w, must, plain)
			}
		}
		if w == 120 {
			t.Logf("\n=== REAL SEQUENCE (w=%d) ===\n%s", w, plain)
		}
	}
}

func TestRenderFlowchartLRAndExtraDiagrams(t *testing.T) {
	cases := []struct {
		name string
		src  string
		must []string
	}{
		{
			name: "flowchart_LR",
			src:  "flowchart LR\n  A[Client] -->|HTTP| B(API Gateway)\n  B --> C[(Database)]\n  B -.-> D{Cache}",
			must: []string{"Client", "API Gateway", "Database", "Cache", "▶"},
		},
		{
			name: "stateDiagram",
			src:  "stateDiagram-v2\n  [*] --> Idle\n  Idle --> Running : start\n  Running --> [*] : done",
			must: []string{"Start", "Idle", "Running", "End"},
		},
		{
			name: "classDiagram",
			src:  "classDiagram\n  class Animal {\n    +String name\n    +eat()\n  }\n  class Dog {\n    +bark()\n  }\n  Animal <|-- Dog : inherits",
			must: []string{"Animal", "Dog", "+eat()", "+bark()"},
		},
		{
			name: "erDiagram",
			src:  "erDiagram\n  USER ||--o{ ORDER : places\n  USER {\n    int id PK\n    string name\n  }",
			must: []string{"USER", "ORDER", "places"},
		},
		{
			name: "pie",
			src:  "pie title Memory Usage\n  \"Weights\" : 45\n  \"Activations\" : 35\n  \"Runtime\" : 20",
			must: []string{"Memory Usage", "Weights", "45.0%", "Activations"},
		},
		{
			name: "gantt",
			src:  "gantt\n  title Release Plan\n  section Phase 1\n  Design : a1, 2026-01-01, 10d\n  Implement : a2, after a1, 20d",
			must: []string{"Release Plan", "Phase 1", "Design", "Implement"},
		},
		{
			name: "mindmap",
			src:  "mindmap\n  root((Glow))\n    Mermaid\n      Flowchart\n      Sequence\n    Images\n      HalfBlock\n      Sixel",
			must: []string{"Glow", "Mermaid", "Flowchart", "Images", "Sixel"},
		},
		{
			name: "gitGraph",
			src:  "gitGraph\n  commit id: \"init\"\n  branch feat\n  commit id: \"mermaid\"\n  checkout main\n  merge feat",
			must: []string{"init", "mermaid", "merge feat"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := Render(tc.src, Options{MaxWidth: 80, Style: "tokyo-night"})
			assertFitsWidth(t, out, 80)
			plain := stripANSI(out)
			for _, m := range tc.must {
				if !strings.Contains(plain, m) {
					t.Errorf("%s missing %q in:\n%s", tc.name, m, plain)
				}
			}
			t.Logf("\n=== %s ===\n%s", tc.name, plain)
		})
	}
}
