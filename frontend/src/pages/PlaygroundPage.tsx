import { lazy, Suspense, useMemo, useRef, useState, type FormEvent } from "react";
import {
  AlertTriangle,
  ArrowUpRight,
  Code2,
  Eye,
  EyeOff,
  Loader2,
  RefreshCw,
  Send,
  Square,
  Trash2,
} from "lucide-react";
import { useNavigate } from "react-router-dom";
import {
  buildPlaygroundPayload,
  fetchVirtualKeyModels,
  isAbortError,
  PlaygroundApiError,
  runPlaygroundInference,
} from "../api/playground";
import type {
  OpenAIModelItem,
  PlaygroundChatTurn,
  PlaygroundEndpoint,
  PlaygroundUsage,
} from "../api/types";
import { Badge } from "../components/ui/Badge";
import { Button } from "../components/ui/Button";
import { CopyButton } from "../components/ui/Feedback";
import { Field, SelectInput, SwitchToggle, TextareaInput, TextInput } from "../components/ui/FormFields";
import { formatMs, formatNumber } from "../lib/format";
import {
  clearSessionPlaygroundKey,
  loadSessionPlaygroundKey,
  saveSessionPlaygroundKey,
} from "../lib/playgroundSession";
import type { RawSSEFrame } from "../lib/sse";

const MarkdownMessage = lazy(() => import("../components/MarkdownMessage"));

type RunStatus = "idle" | "waiting_first_byte" | "streaming" | "completed" | "aborted" | "error";

export function PlaygroundPage() {
  const navigate = useNavigate();

  const [virtualKey, setVirtualKey] = useState<string>(() => loadSessionPlaygroundKey());
  const [showKey, setShowKey] = useState(false);
  const [authorizedModels, setAuthorizedModels] = useState<OpenAIModelItem[]>([]);
  const [loadingModels, setLoadingModels] = useState(false);
  const [modelsError, setModelsError] = useState<string | null>(null);

  const [endpoint, setEndpoint] = useState<PlaygroundEndpoint>("/v1/chat/completions");
  const [model, setModel] = useState("gpt-4o-mini");
  const [stream, setStream] = useState(true);
  const [maxTokens, setMaxTokens] = useState("1024");
  const [temperature, setTemperature] = useState("0.7");
  const [instructions, setInstructions] = useState("");
  const [statelessTest, setStatelessTest] = useState<
    "none" | "previous_response_id" | "store_true"
  >("none");
  const [showPayloadPreview, setShowPayloadPreview] = useState(false);

  const [history, setHistory] = useState<PlaygroundChatTurn[]>([]);
  const [prompt, setPrompt] = useState("");
  const [streamingText, setStreamingText] = useState("");
  const [runStatus, setRunStatus] = useState<RunStatus>("idle");
  const [httpError, setHttpError] = useState<{
    status: number;
    code: string;
    type: string;
    message: string;
    retryAfter: string | null;
    hint: string;
  } | null>(null);
  const [inBandError, setInBandError] = useState<{
    errorType: string;
    errorCode: string;
    message: string;
  } | null>(null);

  // Telemetry state
  const [requestId, setRequestId] = useState<string | null>(null);
  const [ttftMs, setTtftMs] = useState<number | null>(null);
  const [durationMs, setDurationMs] = useState<number | null>(null);
  const [eventCount, setEventCount] = useState(0);
  const [usage, setUsage] = useState<PlaygroundUsage | null>(null);
  const [frames, setFrames] = useState<RawSSEFrame[]>([]);
  const [showRawFrames, setShowRawFrames] = useState(true);

  const abortRef = useRef<AbortController | null>(null);

  const parsedMaxTokens = useMemo(() => {
    const n = Number(maxTokens);
    return Number.isInteger(n) && n > 0 ? n : null;
  }, [maxTokens]);

  const parsedTemp = useMemo(() => {
    if (temperature.trim() === "") return null;
    const n = Number(temperature);
    return Number.isFinite(n) ? n : null;
  }, [temperature]);

  const previewPayload = useMemo(
    () =>
      buildPlaygroundPayload({
        endpoint,
        model: model.trim() || "gpt-4o-mini",
        stream,
        instructions,
        history,
        userInput: prompt || "你好，请用一句话介绍网关无状态架构。",
        maxOutputTokens: parsedMaxTokens,
        temperature: parsedTemp,
        injectStatelessTest: endpoint === "/v1/responses" ? statelessTest : "none",
      }),
    [endpoint, model, stream, instructions, history, prompt, parsedMaxTokens, parsedTemp, statelessTest],
  );

  const handleVirtualKeyChange = (val: string) => {
    setVirtualKey(val);
    if (val.trim()) {
      saveSessionPlaygroundKey(val.trim());
    } else {
      clearSessionPlaygroundKey();
    }
  };

  const handleLoadModels = async () => {
    if (!virtualKey.trim()) {
      setModelsError("请先填写 Virtual Key");
      return;
    }
    setLoadingModels(true);
    setModelsError(null);
    try {
      const items = await fetchVirtualKeyModels(virtualKey);
      setAuthorizedModels(items);
      if (items.length > 0 && !items.some((m) => m.id === model)) {
        setModel(items[0].id);
      }
    } catch (err) {
      if (err instanceof PlaygroundApiError) {
        setModelsError(
          err.status === 401
            ? `Virtual Key 校验失败 (401 ${err.errorCode})，不会影响当前管理员登录状态`
            : `${err.message} (${err.status} ${err.errorCode})`,
        );
      } else {
        setModelsError("请求 /v1/models 失败");
      }
    } finally {
      setLoadingModels(false);
    }
  };

  const handleStop = () => {
    abortRef.current?.abort();
  };

  const handleSend = async (e?: FormEvent) => {
    e?.preventDefault();
    if (runStatus === "waiting_first_byte" || runStatus === "streaming") return;

    const trimmedKey = virtualKey.trim();
    const trimmedModel = model.trim();
    const trimmedPrompt = prompt.trim();
    if (!trimmedKey || !trimmedModel || !trimmedPrompt) {
      return;
    }

    const payload = buildPlaygroundPayload({
      endpoint,
      model: trimmedModel,
      stream,
      instructions,
      history,
      userInput: trimmedPrompt,
      maxOutputTokens: parsedMaxTokens,
      temperature: parsedTemp,
      injectStatelessTest: endpoint === "/v1/responses" ? statelessTest : "none",
    });

    const prevHistory = history;
    const userTurn: PlaygroundChatTurn = {
      id: `u_${Date.now()}`,
      role: "user",
      content: trimmedPrompt,
    };
    const nextHistory = [...prevHistory, userTurn];
    setHistory(nextHistory);
    setPrompt("");
    setStreamingText("");
    setHttpError(null);
    setInBandError(null);
    setRequestId(null);
    setTtftMs(null);
    setDurationMs(null);
    setEventCount(0);
    setUsage(null);
    setFrames([]);
    setRunStatus("waiting_first_byte");

    const controller = new AbortController();
    abortRef.current = controller;

    try {
      const result = await runPlaygroundInference({
        endpoint,
        virtualKey: trimmedKey,
        payload,
        stream,
        signal: controller.signal,
        onResponseMeta: ({ requestId: reqId }) => {
          setRequestId(reqId);
          if (stream) {
            setRunStatus("waiting_first_byte");
          }
        },
        onFirstToken: (ms) => {
          setTtftMs(ms);
          setRunStatus("streaming");
        },
        onTextDelta: (delta) => {
          setStreamingText((prev) => prev + delta);
        },
        onFullText: (text) => {
          setStreamingText(text);
        },
        onFrame: (frame) => {
          setEventCount((c) => c + 1);
          setFrames((prev) => [...prev.slice(-199), frame]);
        },
        onUsage: (u) => {
          setUsage(u);
        },
        onInBandError: (err) => {
          setInBandError(err);
        },
      });

      setRequestId(result.requestId);
      setDurationMs(result.durationMs);
      setTtftMs(result.ttftMs);
      setUsage(result.usage);

      if (result.text) {
        setHistory((prev) => [
          ...prev,
          { id: `a_${Date.now()}`, role: "assistant", content: result.text },
        ]);
        setStreamingText("");
      }

      if (result.aborted) {
        if (!result.text) {
          setHistory(prevHistory);
          setPrompt(trimmedPrompt);
        }
        setRunStatus("aborted");
      } else if (result.inBandError) {
        setRunStatus("error");
      } else {
        setRunStatus("completed");
      }
    } catch (err) {
      setHistory(prevHistory);
      setPrompt(trimmedPrompt);
      if (isAbortError(err, controller.signal)) {
        setRunStatus("aborted");
        return;
      }
      setRunStatus("error");
      if (err instanceof PlaygroundApiError) {
        let hint = "请查看请求参数或网关日志";
        if (err.status === 401) {
          hint = "Virtual Key 无效、禁用、过期或已被吊销（不影响管理员会话）";
        } else if (err.status === 403) {
          hint = "该 Virtual Key 的 allowed_models 白名单未包含所选逻辑 Model";
        } else if (err.status === 400) {
          hint =
            err.errorCode === "stateful_responses_unsupported"
              ? "网关强制无状态运行，已拦截 previous_response_id / store: true"
              : "请求体不符合网关无状态约束或超过单次请求 Token 上限";
        } else if (err.status === 429) {
          hint = `触发租户配额或 RPM/TPM 限流${err.retryAfter ? `，建议 ${err.retryAfter}s 后重试` : ""}`;
        } else if (err.status === 502) {
          hint = "上游 Channel 凭证 (401/403) 或上游响应异常，请前往 /routing 检查 Channel 配置";
        } else if (err.status === 503) {
          hint = "所选 Model 暂无健康可用的 Channel（可能已全部触发熔断 Open）";
        }
        setRequestId(err.requestId);
        setHttpError({
          status: err.status,
          code: err.errorCode,
          type: err.errorType,
          message: err.message,
          retryAfter: err.retryAfter,
          hint,
        });
      } else {
        setHttpError({
          status: 0,
          code: "network_error",
          type: "client_error",
          message: err instanceof Error ? err.message : "网络请求异常",
          retryAfter: null,
          hint: "请确认本地 Go 网关 (:8080) 与 Vite 代理 (:5173) 正常运行",
        });
      }
    } finally {
      abortRef.current = null;
    }
  };

  const isBusy = runStatus === "waiting_first_byte" || runStatus === "streaming";

  return (
    <div className="grid grid-cols-1 xl:grid-cols-[320px_1fr_340px] gap-4 items-start">
      {/* Left: Request & Auth Controls */}
      <section className="rounded-xl bg-white border border-slate-200 p-4 space-y-4">
        <div className="space-y-2">
          <div className="flex items-center justify-between">
            <span className="text-xs font-semibold text-slate-900">数据面鉴权 (Virtual Key)</span>
            {virtualKey ? (
              <button
                type="button"
                onClick={() => handleVirtualKeyChange("")}
                className="text-[11px] text-slate-400 hover:text-slate-700 cursor-pointer"
              >
                清除
              </button>
            ) : null}
          </div>
          <div className="relative">
            <TextInput
              aria-label="Virtual Key"
              type={showKey ? "text" : "password"}
              className="pr-9 font-mono text-xs"
              value={virtualKey}
              onChange={(e) => handleVirtualKeyChange(e.target.value)}
              placeholder="gw-vk-..."
            />
            <button
              type="button"
              aria-label={showKey ? "隐藏 Virtual Key" : "显示 Virtual Key"}
              onClick={() => setShowKey((s) => !s)}
              className="absolute right-2.5 top-2 text-slate-400 hover:text-slate-700 cursor-pointer"
            >
              {showKey ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
            </button>
          </div>
          <Button
            variant="secondary"
            size="sm"
            className="w-full"
            loading={loadingModels}
            icon={<RefreshCw className="h-3.5 w-3.5" />}
            onClick={() => void handleLoadModels()}
          >
            校验并拉取可用 Model (GET /v1/models)
          </Button>
          {modelsError ? (
            <p className="text-xs text-red-600 m-0">{modelsError}</p>
          ) : authorizedModels.length > 0 ? (
            <p className="text-[11px] text-emerald-700 m-0">
              已加载 {authorizedModels.length} 个授权逻辑 Model
            </p>
          ) : null}
        </div>

        <div className="pt-3 border-t border-slate-100 space-y-3">
          <Field label="请求协议入口">
            <div className="grid grid-cols-2 gap-1.5 bg-slate-100 p-1 rounded-lg">
              <button
                type="button"
                onClick={() => setEndpoint("/v1/chat/completions")}
                className={`py-1.5 px-2 text-xs font-medium rounded-md transition-colors cursor-pointer ${
                  endpoint === "/v1/chat/completions"
                    ? "bg-white text-slate-900 shadow-xs"
                    : "text-slate-600 hover:text-slate-900"
                }`}
              >
                Chat Completions
              </button>
              <button
                type="button"
                onClick={() => setEndpoint("/v1/responses")}
                className={`py-1.5 px-2 text-xs font-medium rounded-md transition-colors cursor-pointer ${
                  endpoint === "/v1/responses"
                    ? "bg-white text-slate-900 shadow-xs"
                    : "text-slate-600 hover:text-slate-900"
                }`}
              >
                Responses API
              </button>
            </div>
          </Field>

          <Field label="逻辑 Model" htmlFor="pg-model">
            {authorizedModels.length > 0 ? (
              <SelectInput
                id="pg-model"
                value={model}
                onChange={(e) => setModel(e.target.value)}
                className="font-mono text-xs"
              >
                {authorizedModels.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.id}
                  </option>
                ))}
              </SelectInput>
            ) : (
              <TextInput
                id="pg-model"
                value={model}
                onChange={(e) => setModel(e.target.value)}
                className="font-mono text-xs"
                placeholder="gpt-4o-mini"
              />
            )}
          </Field>

          <SwitchToggle
            id="pg-stream"
            checked={stream}
            onCheckedChange={setStream}
            label="启用 SSE 流式响应 (stream)"
            description="基于原生 fetch + ReadableStream 逐帧解码"
          />

          <div className="grid grid-cols-2 gap-2.5">
            <Field
              label={endpoint === "/v1/responses" ? "max_output_tokens" : "max_tokens"}
              htmlFor="pg-max-tokens"
            >
              <TextInput
                id="pg-max-tokens"
                type="number"
                min={1}
                value={maxTokens}
                onChange={(e) => setMaxTokens(e.target.value)}
                placeholder="留空按 4096 预留"
              />
            </Field>
            <Field label="temperature" htmlFor="pg-temp">
              <TextInput
                id="pg-temp"
                type="number"
                step="0.1"
                min={0}
                max={2}
                value={temperature}
                onChange={(e) => setTemperature(e.target.value)}
              />
            </Field>
          </div>

          <Field label="System / Instructions" htmlFor="pg-instructions">
            <TextareaInput
              id="pg-instructions"
              rows={2}
              value={instructions}
              onChange={(e) => setInstructions(e.target.value)}
              placeholder="可选系统指令..."
              className="text-xs"
            />
          </Field>

          {endpoint === "/v1/responses" ? (
            <div className="rounded-lg border border-blue-200 bg-blue-50/70 p-3 space-y-2">
              <div className="text-[11px] text-blue-900 leading-relaxed">
                当前网关运行于<strong>无状态模式</strong>，不支持{" "}
                <code>previous_response_id</code> 或 <code>store: true</code>；多轮历史将由前端拼装为完整{" "}
                <code>input[]</code>。
              </div>
              <Field label="无状态拒收自检（演示 400）" htmlFor="pg-stateless-test">
                <SelectInput
                  id="pg-stateless-test"
                  className="h-8 text-xs"
                  value={statelessTest}
                  onChange={(e) =>
                    setStatelessTest(
                      e.target.value as "none" | "previous_response_id" | "store_true",
                    )
                  }
                >
                  <option value="none">正常无状态请求</option>
                  <option value="previous_response_id">注入 previous_response_id</option>
                  <option value="store_true">注入 store: true</option>
                </SelectInput>
              </Field>
            </div>
          ) : null}

          <button
            type="button"
            onClick={() => setShowPayloadPreview((s) => !s)}
            className="inline-flex items-center gap-1.5 text-xs text-slate-500 hover:text-slate-900 cursor-pointer"
          >
            <Code2 className="h-3.5 w-3.5" />
            {showPayloadPreview ? "收起请求 JSON 预览" : "展开请求 JSON 预览"}
          </button>

          {showPayloadPreview ? (
            <pre className="rounded-lg bg-slate-900 text-slate-100 p-3 text-[11px] overflow-x-auto max-h-52 m-0">
              {JSON.stringify(previewPayload, null, 2)}
            </pre>
          ) : null}
        </div>
      </section>

      {/* Center: Conversation & Streaming Viewport */}
      <section className="rounded-xl bg-white border border-slate-200 flex flex-col min-h-[620px]">
        <div className="px-4 py-3 border-b border-slate-200 flex items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <span className="text-sm font-semibold text-slate-900">双协议流式对话</span>
            <Badge tone="neutral" className="font-mono">
              POST {endpoint}
            </Badge>
          </div>
          <Button
            variant="ghost"
            size="sm"
            disabled={isBusy || (history.length === 0 && !streamingText)}
            icon={<Trash2 className="h-3.5 w-3.5" />}
            onClick={() => {
              setHistory([]);
              setStreamingText("");
              setHttpError(null);
              setInBandError(null);
            }}
          >
            清空对话
          </Button>
        </div>

        <div className="flex-1 p-4 space-y-4 overflow-y-auto max-h-[520px]">
          {history.length === 0 && !streamingText && !httpError && !inBandError ? (
            <div className="h-full flex flex-col items-center justify-center text-center py-16 text-slate-400">
              <p className="text-sm font-medium text-slate-600 m-0">
                准备就绪，输入 Prompt 发起 {endpoint} 推理
              </p>
              <p className="text-xs text-slate-400 mt-1.5 max-w-md m-0">
                流式生成中可随时点击“停止生成”测试 AbortController 断连与租约释放；完成后可一键前往 Ledger 核对 Token 与耗时。
              </p>
            </div>
          ) : null}

          {history.map((turn) => (
            <div
              key={turn.id}
              className={`flex ${turn.role === "user" ? "justify-end" : "justify-start"}`}
            >
              <div
                className={`max-w-[85%] rounded-xl px-4 py-3 text-sm ${
                  turn.role === "user"
                    ? "bg-slate-900 text-white whitespace-pre-wrap"
                    : "bg-slate-50 border border-slate-200 text-slate-900"
                }`}
              >
                {turn.role === "user" ? (
                  turn.content
                ) : (
                  <Suspense fallback={<div className="whitespace-pre-wrap">{turn.content}</div>}>
                    <MarkdownMessage content={turn.content} />
                  </Suspense>
                )}
              </div>
            </div>
          ))}

          {streamingText ? (
            <div className="flex justify-start">
              <div className="max-w-[85%] rounded-xl px-4 py-3 bg-slate-50 border border-blue-200 text-slate-900">
                <Suspense fallback={<div className="whitespace-pre-wrap">{streamingText}</div>}>
                  <MarkdownMessage content={streamingText} />
                </Suspense>
                <span className="inline-block w-1.5 h-4 bg-blue-600 animate-pulse align-middle ml-1" />
              </div>
            </div>
          ) : runStatus === "waiting_first_byte" ? (
            <div className="flex items-center gap-2 text-xs text-slate-500 px-1">
              <Loader2 className="h-3.5 w-3.5 animate-spin text-blue-600" />
              <span>已发出请求，正在等待网关准入与上游首字节响应...</span>
            </div>
          ) : null}

          {httpError ? (
            <div
              role="alert"
              className="rounded-xl border border-red-200 bg-red-50 p-4 text-xs text-red-900 space-y-1.5"
            >
              <div className="flex items-center gap-2 font-semibold">
                <AlertTriangle className="h-4 w-4 text-red-600" />
                <span>
                  HTTP {httpError.status} · {httpError.code} ({httpError.type})
                </span>
              </div>
              <div className="text-red-800">{httpError.message}</div>
              <div className="text-red-700/90">排查提示：{httpError.hint}</div>
            </div>
          ) : null}

          {inBandError ? (
            <div
              role="alert"
              className="rounded-xl border border-amber-300 bg-amber-50 p-4 text-xs text-amber-950 space-y-1"
            >
              <div className="flex items-center gap-2 font-semibold">
                <AlertTriangle className="h-4 w-4 text-amber-600" />
                <span>
                  首字节后带内错误帧 ({inBandError.errorCode} / {inBandError.errorType})
                </span>
              </div>
              <div>{inBandError.message}</div>
            </div>
          ) : null}
        </div>

        <form
          onSubmit={(e) => void handleSend(e)}
          className="p-4 border-t border-slate-200 bg-slate-50/50 space-y-2.5"
        >
          <TextareaInput
            aria-label="Prompt 输入框"
            rows={3}
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
            onKeyDown={(e) => {
              if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
                e.preventDefault();
                void handleSend();
              }
            }}
            placeholder="输入测试消息... (Ctrl/Cmd + Enter 发送)"
            disabled={isBusy}
          />
          <div className="flex items-center justify-between gap-2">
            <span className="text-[11px] text-slate-400">
              多轮历史共 {history.length} 条 · 由前端无状态组装
            </span>
            <div className="flex items-center gap-2">
              {isBusy ? (
                <Button
                  variant="danger"
                  size="sm"
                  icon={<Square className="h-3.5 w-3.5" />}
                  onClick={handleStop}
                >
                  停止生成 (Abort)
                </Button>
              ) : (
                <Button
                  type="submit"
                  variant="primary"
                  size="sm"
                  disabled={!virtualKey.trim() || !model.trim() || !prompt.trim()}
                  icon={<Send className="h-3.5 w-3.5" />}
                >
                  发送请求
                </Button>
              )}
            </div>
          </div>
        </form>
      </section>

      {/* Right: Live Telemetry & Raw SSE Frame Inspector */}
      <section className="rounded-xl bg-white border border-slate-200 p-4 space-y-4">
        <div className="flex items-center justify-between">
          <h2 className="text-sm font-semibold text-slate-900 m-0">实时遥测面板</h2>
          <Badge
            tone={
              runStatus === "completed"
                ? "success"
                : runStatus === "error"
                  ? "danger"
                  : runStatus === "aborted"
                    ? "warning"
                    : runStatus === "streaming" || runStatus === "waiting_first_byte"
                      ? "info"
                      : "neutral"
            }
          >
            {runStatus === "idle"
              ? "空闲"
              : runStatus === "waiting_first_byte"
                ? "等待首字节"
                : runStatus === "streaming"
                  ? "流式输出中"
                  : runStatus === "completed"
                    ? "已完成"
                    : runStatus === "aborted"
                      ? "已中止"
                      : "错误"}
          </Badge>
        </div>

        <div className="grid grid-cols-2 gap-2.5 text-xs">
          <div className="rounded-lg bg-slate-50 p-2.5">
            <div className="text-slate-400">TTFT (首字延迟)</div>
            <div className="mt-1 text-base font-semibold text-slate-900 tabular-nums">
              {ttftMs !== null ? formatMs(ttftMs) : "—"}
            </div>
          </div>
          <div className="rounded-lg bg-slate-50 p-2.5">
            <div className="text-slate-400">端到端总耗时</div>
            <div className="mt-1 text-base font-semibold text-slate-900 tabular-nums">
              {durationMs !== null ? formatMs(durationMs) : "—"}
            </div>
          </div>
          <div className="rounded-lg bg-slate-50 p-2.5">
            <div className="text-slate-400">收到 SSE 帧数</div>
            <div className="mt-1 text-base font-semibold text-slate-900 tabular-nums">
              {formatNumber(eventCount)}
            </div>
          </div>
          <div className="rounded-lg bg-slate-50 p-2.5">
            <div className="text-slate-400">Total Tokens</div>
            <div className="mt-1 text-base font-semibold text-slate-900 tabular-nums">
              {usage ? formatNumber(usage.total_tokens) : "—"}
            </div>
          </div>
        </div>

        {usage ? (
          <div className="rounded-lg border border-slate-200 px-3 py-2 text-xs text-slate-600 flex items-center justify-between tabular-nums">
            <span>Input: {formatNumber(usage.input_tokens)}</span>
            <span>Output: {formatNumber(usage.output_tokens)}</span>
          </div>
        ) : runStatus === "completed" || (runStatus === "aborted" && requestId !== null) ? (
          <div className="rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-[11px] text-amber-800">
            本次流响应未附带 usage，网关后端已自动启用启发式估算并记账，请前往 Ledger 核对{" "}
            <code>usage_estimated</code>。
          </div>
        ) : null}

        <div className="space-y-2 pt-2 border-t border-slate-100">
          <div className="text-xs font-medium text-slate-700">X-Request-Id</div>
          <div className="flex items-center justify-between gap-2 rounded-lg bg-slate-50 border border-slate-200 px-2.5 py-1.5">
            <code className="text-[11px] text-slate-700 truncate">
              {requestId ?? "尚未产生请求"}
            </code>
            {requestId ? <CopyButton value={requestId} /> : null}
          </div>
          {requestId ? (
            <Button
              variant="secondary"
              size="sm"
              className="w-full"
              icon={<ArrowUpRight className="h-3.5 w-3.5" />}
              onClick={() =>
                navigate(
                  `/ledger?model=${encodeURIComponent(model.trim())}&highlight=${encodeURIComponent(requestId)}`,
                )
              }
            >
              在 Ledger 中查看本次请求
            </Button>
          ) : null}
        </div>

        <div className="space-y-2 pt-2 border-t border-slate-100">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium text-slate-700">
              SSE 原始帧检查器 ({frames.length})
            </span>
            <button
              type="button"
              onClick={() => setShowRawFrames((s) => !s)}
              className="text-[11px] text-slate-500 hover:text-slate-900 cursor-pointer"
            >
              {showRawFrames ? "收起" : "展开"}
            </button>
          </div>
          {showRawFrames ? (
            <div className="rounded-lg bg-slate-900 text-slate-200 p-2.5 max-h-60 overflow-y-auto space-y-1.5 font-mono text-[11px]">
              {frames.length === 0 ? (
                <div className="text-slate-500">等待 SSE 事件流...</div>
              ) : (
                frames.map((f, idx) => (
                  <div key={idx} className="border-b border-slate-800 pb-1 last:border-b-0">
                    {f.event ? <div className="text-emerald-400">event: {f.event}</div> : null}
                    <div className="text-slate-300 break-all">data: {f.data}</div>
                  </div>
                ))
              )}
            </div>
          ) : null}
        </div>
      </section>
    </div>
  );
}

export default PlaygroundPage;
