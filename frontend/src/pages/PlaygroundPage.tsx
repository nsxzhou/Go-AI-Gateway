import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import {
  AlertTriangle,
  ArrowUpRight,
  Eye,
  EyeOff,
  Loader2,
  PanelRight,
  RefreshCw,
  Send,
  SlidersHorizontal,
  Square,
  Trash2,
  X,
} from "lucide-react";
import { useNavigate, useSearchParams } from "react-router-dom";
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
import {
  Field,
  SegmentedControl,
  SelectInput,
  SwitchToggle,
  TextareaInput,
  TextInput,
} from "../components/ui/FormFields";
import { SlideOver } from "../components/ui/SlideOver";
import { formatMs, formatNumber } from "../lib/format";
import {
  clearSessionPlaygroundKey,
  loadPlaygroundKeyring,
  loadPlaygroundSessionState,
  loadSessionPlaygroundKey,
  removePlaygroundKey,
  savePlaygroundSessionState,
  saveSessionPlaygroundKey,
  type PlaygroundSessionKey,
} from "../lib/playgroundSession";
import type { RawSSEFrame } from "../lib/sse";
import { useMediaQuery } from "../lib/useMediaQuery";

const MarkdownMessage = lazy(() => import("../components/MarkdownMessage"));

type RunStatus = "idle" | "waiting_first_byte" | "streaming" | "completed" | "aborted" | "error";
type InspectorTab = "params" | "frames";

export function PlaygroundPage() {
  const navigate = useNavigate();
  const [searchParams] = useSearchParams();
  const isDesktopXl = useMediaQuery("(min-width: 1280px)");

  const initialSessionState = useMemo(() => loadPlaygroundSessionState(), []);
  const paramEndpoint = searchParams.get("endpoint");
  const paramModel = searchParams.get("model");
  const resolvedInitialEndpoint: PlaygroundEndpoint =
    paramEndpoint === "/v1/responses" || paramEndpoint === "/v1/chat/completions"
      ? paramEndpoint
      : initialSessionState.endpoint ?? "/v1/chat/completions";
  const resolvedInitialModel =
    paramModel?.trim() || initialSessionState.model || "gpt-4o-mini";

  const [keyring, setKeyring] = useState<PlaygroundSessionKey[]>(() => loadPlaygroundKeyring());
  const [virtualKey, setVirtualKey] = useState<string>(() => loadSessionPlaygroundKey());
  const [showKey, setShowKey] = useState(false);
  const [authorizedModels, setAuthorizedModels] = useState<OpenAIModelItem[]>([]);
  const [loadingModels, setLoadingModels] = useState(false);
  const [modelsError, setModelsError] = useState<string | null>(null);

  const [endpoint, setEndpoint] = useState<PlaygroundEndpoint>(resolvedInitialEndpoint);
  const [model, setModel] = useState(resolvedInitialModel);
  const [stream, setStream] = useState(initialSessionState.stream ?? true);
  const [maxTokens, setMaxTokens] = useState(initialSessionState.maxTokens ?? "1024");
  const [temperature, setTemperature] = useState(initialSessionState.temperature ?? "0.7");
  const [instructions, setInstructions] = useState(initialSessionState.instructions ?? "");
  const [inspectorOpen, setInspectorOpen] = useState(false);
  const [inspectorTab, setInspectorTab] = useState<InspectorTab>("params");

  const [history, setHistory] = useState<PlaygroundChatTurn[]>(
    () => initialSessionState.history ?? [],
  );
  const [prompt, setPrompt] = useState("");
  const [streamingText, setStreamingText] = useState("");
  const [runStatus, setRunStatus] = useState<RunStatus>("idle");
  const [httpError, setHttpError] = useState<{
    status: number;
    code: string;
    type: string;
    message: string;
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
        userInput: prompt,
        maxOutputTokens: parsedMaxTokens,
        temperature: parsedTemp,
      }),
    [endpoint, model, stream, instructions, history, prompt, parsedMaxTokens, parsedTemp],
  );

  const loadModelsForKey = useCallback(async (key: string, signal?: AbortSignal) => {
    const trimmed = key.trim();
    if (!trimmed) {
      setAuthorizedModels([]);
      setModelsError(null);
      return;
    }
    setLoadingModels(true);
    setModelsError(null);
    try {
      const items = await fetchVirtualKeyModels(trimmed, signal);
      if (signal?.aborted) return;
      setAuthorizedModels(items);
      if (items.length > 0) {
        setModel((prev) => (items.some((m) => m.id === prev) ? prev : items[0].id));
      }
    } catch (err) {
      if (signal?.aborted || isAbortError(err, signal)) return;
      if (err instanceof PlaygroundApiError) {
        setModelsError(
          err.status === 401
            ? `密钥无效 (${err.errorCode})`
            : `${err.message} (${err.status})`,
        );
      } else {
        setModelsError("模型列表拉取失败");
      }
    } finally {
      if (!signal?.aborted) {
        setLoadingModels(false);
      }
    }
  }, []);

  // Persist playground parameters & history cleanly in sessionStorage only
  useEffect(() => {
    savePlaygroundSessionState({
      endpoint,
      model,
      stream,
      maxTokens,
      temperature,
      instructions,
      history,
    });
  }, [endpoint, model, stream, maxTokens, temperature, instructions, history]);

  // Keep keyring synced across tab focus changes
  useEffect(() => {
    const syncKeyring = () => setKeyring(loadPlaygroundKeyring());
    window.addEventListener("focus", syncKeyring);
    return () => window.removeEventListener("focus", syncKeyring);
  }, []);

  // Debounced auto-fetch /v1/models when a plausible Virtual Key is entered
  useEffect(() => {
    const trimmed = virtualKey.trim();
    if (trimmed.length < 8) {
      return;
    }
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      void loadModelsForKey(trimmed, controller.signal);
    }, 400);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [virtualKey, loadModelsForKey]);

  const handleVirtualKeyChange = (val: string) => {
    setVirtualKey(val);
    if (val.trim().length < 8) {
      setAuthorizedModels([]);
      setModelsError(null);
    }
    if (val.trim()) {
      saveSessionPlaygroundKey(val.trim());
    } else {
      clearSessionPlaygroundKey();
    }
  };

  const handleRemoveSavedKey = () => {
    if (!keyring.some((k) => k.secretKey === virtualKey)) return;
    const next = removePlaygroundKey(virtualKey);
    setKeyring(next);
    handleVirtualKeyChange(next[0]?.secretKey ?? "");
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
    });

    const prevHistory = history;
    const userTurn: PlaygroundChatTurn = {
      id: `u_${Date.now()}`,
      role: "user",
      content: trimmedPrompt,
    };
    setHistory([...prevHistory, userTurn]);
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
        let hint = "请核对请求参数或上游配置";
        if (err.status === 401) {
          hint = "访问密钥无效、已停用、已过期或已吊销";
        } else if (err.status === 403) {
          hint = "该密钥的可用模型未包含当前所选模型";
        } else if (err.status === 400) {
          hint = "请求参数不合法或超过单次最大 Token";
        } else if (err.status === 429) {
          hint = `触发配额或速率上限${err.retryAfter ? `，建议 ${err.retryAfter}s 后重试` : ""}`;
        } else if (err.status === 502) {
          hint = "上游渠道认证或响应异常，请前往渠道管理检查";
        } else if (err.status === 503) {
          hint = "当前模型暂无可用健康渠道";
        }
        setRequestId(err.requestId);
        setHttpError({
          status: err.status,
          code: err.errorCode,
          type: err.errorType,
          message: err.message,
          hint,
        });
      } else {
        setHttpError({
          status: 0,
          code: "network_error",
          type: "client_error",
          message: err instanceof Error ? err.message : "网络请求异常",
          hint: "请确认本地服务连接正常",
        });
      }
    } finally {
      abortRef.current = null;
    }
  };

  const isBusy = runStatus === "waiting_first_byte" || runStatus === "streaming";
  const hasTelemetry =
    requestId !== null || ttftMs !== null || durationMs !== null || usage !== null;

  const inspectorBody =
    inspectorTab === "params" ? (
      <div className="space-y-4">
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
              placeholder="4096"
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
            rows={3}
            value={instructions}
            onChange={(e) => setInstructions(e.target.value)}
            placeholder="可选系统提示词..."
          />
        </Field>

        <div className="space-y-1.5">
          <div className="flex items-center gap-1.5 text-xs font-medium text-[var(--text-secondary)]">
            <PanelRight className="h-3.5 w-3.5" />
            <span>请求体预览</span>
          </div>
          <pre className="rounded-[var(--radius-sm)] bg-[var(--bg-code-block)] text-[var(--code-text)] p-3 text-xs overflow-x-auto max-h-56 m-0">
            {JSON.stringify(previewPayload, null, 2)}
          </pre>
        </div>
      </div>
    ) : (
      <div className="rounded-[var(--radius-sm)] bg-[var(--bg-code-block)] text-[var(--code-text)] p-3 min-h-[260px] max-h-[520px] overflow-y-auto space-y-2 font-mono text-xs">
        {frames.length === 0 ? (
          <div className="text-[var(--code-muted)]">暂无流式报文记录</div>
        ) : (
          frames.map((f, idx) => (
            <div key={idx} className="border-b border-white/10 pb-1.5 last:border-b-0">
              {f.event ? <div className="text-[var(--status-ok)]">event: {f.event}</div> : null}
              <div className="text-[var(--code-text)] opacity-85 break-all">data: {f.data}</div>
            </div>
          ))
        )}
      </div>
    );

  return (
    <div className="gw-stagger-in gw-surface rounded-[var(--radius-md)] overflow-hidden flex flex-col">
      {/* Top Compact Workbench Toolbar */}
      <section className="px-3.5 py-2.5 border-b border-[var(--border-hairline)] bg-[var(--bg-surface-sub)] flex flex-wrap items-center justify-between gap-2.5">
        <div className="flex flex-wrap items-center gap-2.5 flex-1 min-w-0 w-full sm:w-auto">
          {/* Session keyring picker + Virtual Key input */}
          <div className="flex items-center gap-1.5 w-full sm:w-auto sm:min-w-[230px] sm:flex-1 sm:max-w-sm">
            {keyring.length > 0 ? (
              <>
                <SelectInput
                  aria-label="选择访问密钥"
                  className="w-32 sm:w-36 text-xs shrink-0"
                  value={keyring.some((k) => k.secretKey === virtualKey) ? virtualKey : "__custom__"}
                  onChange={(e) => {
                    if (e.target.value !== "__custom__") {
                      handleVirtualKeyChange(e.target.value);
                    }
                  }}
                >
                  {keyring.map((k) => (
                    <option key={k.secretKey} value={k.secretKey}>
                      {k.label} ({k.keyPrefix})
                    </option>
                  ))}
                  <option value="__custom__">手动输入...</option>
                </SelectInput>
                {keyring.some((k) => k.secretKey === virtualKey) ? (
                  <Button
                    variant="secondary"
                    size="md"
                    aria-label="从会话钥匙串移除当前密钥"
                    title="从会话钥匙串移除"
                    onClick={handleRemoveSavedKey}
                    icon={<Trash2 className="h-3.5 w-3.5" />}
                    className="w-[34px] !px-0 shrink-0 text-[var(--text-muted)] hover:text-[var(--status-err)]"
                  />
                ) : null}
              </>
            ) : null}

            <div className="relative flex-1 min-w-[130px]">
              <TextInput
                aria-label="Virtual Key"
                type={showKey ? "text" : "password"}
                className="pr-8 font-mono text-xs"
                value={virtualKey}
                onChange={(e) => handleVirtualKeyChange(e.target.value)}
                placeholder="输入 gw-vk-..."
              />
              <button
                type="button"
                aria-label={showKey ? "隐藏访问密钥" : "显示访问密钥"}
                onClick={() => setShowKey((s) => !s)}
                className="absolute right-2 top-1/2 -translate-y-1/2 text-[var(--text-muted)] hover:text-[var(--text-primary)] transition-colors cursor-pointer"
              >
                {showKey ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
              </button>
            </div>
          </div>

          <SegmentedControl
            ariaLabel="请求协议"
            value={endpoint}
            onChange={setEndpoint}
            className="max-w-full"
            options={[
              { value: "/v1/chat/completions", label: "Chat Completions" },
              { value: "/v1/responses", label: "Responses" },
            ]}
          />

          {/* Model picker */}
          <div className="flex items-center gap-1.5 w-full sm:w-auto">
            {authorizedModels.length > 0 ? (
              <SelectInput
                id="pg-model"
                aria-label="对外模型"
                value={model}
                onChange={(e) => setModel(e.target.value)}
                className="flex-1 sm:w-44 font-mono text-xs"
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
                aria-label="对外模型"
                value={model}
                onChange={(e) => setModel(e.target.value)}
                className="flex-1 sm:w-44 font-mono text-xs"
                placeholder="输入模型名或先填密钥"
              />
            )}
            <Button
              variant="secondary"
              size="md"
              aria-label="刷新可用模型"
              disabled={loadingModels || !virtualKey.trim()}
              onClick={() => void loadModelsForKey(virtualKey)}
              icon={<RefreshCw className={`h-3.5 w-3.5 ${loadingModels ? "animate-spin" : ""}`} />}
              className="w-[34px] !px-0 shrink-0"
            />
          </div>

          {modelsError ? (
            <span className="text-xs text-[var(--status-err)]">{modelsError}</span>
          ) : null}
        </div>

        <div className="flex items-center justify-between sm:justify-end gap-2.5 w-full sm:w-auto shrink-0">
          <div className="flex items-center gap-2 px-3 h-[34px] rounded-[var(--radius-sm)] bg-[var(--bg-surface)] shadow-[var(--shadow-control)]">
            <SwitchToggle
              id="pg-stream"
              size="sm"
              checked={stream}
              onCheckedChange={setStream}
              label="流式输出"
            />
          </div>

          <Button
            variant={inspectorOpen ? "primary" : "secondary"}
            size="md"
            icon={<SlidersHorizontal className="h-3.5 w-3.5" />}
            onClick={() => setInspectorOpen((o) => !o)}
          >
            参数与报文{frames.length > 0 ? ` (${frames.length})` : ""}
          </Button>
        </div>
      </section>

      {/* Main Full-Width Conversation + Collapsible Inspector */}
      <div
        className={`grid grid-cols-1 items-stretch ${
          inspectorOpen && isDesktopXl ? "xl:grid-cols-[1fr_340px] xl:divide-x divide-[var(--border-hairline)]" : ""
        }`}
      >
        <section className="flex flex-col min-h-[420px] sm:min-h-[calc(100vh-180px)] bg-[var(--bg-surface)]">
          {/* Sub-header */}
          <div className="h-[52px] px-4 border-b border-[var(--border-hairline)] flex items-center justify-between gap-2 shrink-0">
            <div className="flex items-center gap-2">
              <Badge tone="neutral" className="font-mono">
                POST {endpoint}
              </Badge>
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
                dot={runStatus === "streaming" || runStatus === "waiting_first_byte"}
              >
                {runStatus === "idle"
                  ? "就绪"
                  : runStatus === "waiting_first_byte"
                    ? "等待首字"
                    : runStatus === "streaming"
                      ? "输出中"
                      : runStatus === "completed"
                        ? "已完成"
                        : runStatus === "aborted"
                          ? "已中止"
                          : "异常"}
              </Badge>
            </div>

            <Button
              variant="ghost"
              size="sm"
              disabled={isBusy || (history.length === 0 && !streamingText && !httpError)}
              icon={<Trash2 className="h-3.5 w-3.5" />}
              onClick={() => {
                setHistory([]);
                setStreamingText("");
                setHttpError(null);
                setInBandError(null);
                setRequestId(null);
                setTtftMs(null);
                setDurationMs(null);
                setUsage(null);
                setFrames([]);
                setEventCount(0);
                setRunStatus("idle");
              }}
            >
              清空
            </Button>
          </div>

          {/* Messages Viewport */}
          <div className="flex-1 p-5 space-y-4 overflow-y-auto max-h-[calc(100vh-340px)]">
            {history.length === 0 && !streamingText && !httpError && !inBandError ? (
              <div className="h-full flex items-center justify-center py-20 px-4 text-center text-xs leading-relaxed text-[var(--text-muted)]">
                填写访问密钥并输入消息，即可验证模型路由、流式输出与 Token 用量
              </div>
            ) : null}

            {history.map((turn) => (
              <div
                key={turn.id}
                className={`gw-notice-in flex ${turn.role === "user" ? "justify-end" : "justify-start"}`}
              >
                <div
                  className={`max-w-[85%] rounded-[var(--radius-md)] px-4 py-3 text-sm ${
                    turn.role === "user"
                      ? "bg-[var(--accent-brand)] text-[var(--accent-brand-ink)] shadow-[var(--shadow-primary-btn)] whitespace-pre-wrap"
                      : "bg-[var(--bg-surface-sub)] ring-1 ring-inset ring-[var(--border-hairline)] text-[var(--text-primary)]"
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
              <div className="gw-notice-in flex justify-start">
                <div className="max-w-[85%] rounded-[var(--radius-md)] px-4 py-3 bg-[var(--bg-surface-sub)] ring-1 ring-inset ring-[var(--accent-brand)]/45 shadow-[0_0_0_3px_var(--accent-brand-ring)] text-[var(--text-primary)]">
                  <Suspense fallback={<div className="whitespace-pre-wrap">{streamingText}</div>}>
                    <MarkdownMessage content={streamingText} />
                  </Suspense>
                  <span className="inline-block w-1.5 h-4 bg-[var(--accent-brand)] rounded-xs animate-pulse align-middle ml-1" />
                </div>
              </div>
            ) : runStatus === "waiting_first_byte" ? (
              <div className="gw-notice-in flex items-center gap-2 text-xs text-[var(--text-secondary)]">
                <Loader2 className="h-3.5 w-3.5 animate-spin text-[var(--accent-brand)]" />
                <span>等待模型响应...</span>
              </div>
            ) : null}

            {httpError ? (
              <div
                role="alert"
                className="gw-notice-in rounded-[var(--radius-md)] border border-[var(--status-err-border)] bg-[var(--status-err-bg)] p-4 text-xs text-[var(--status-err)] space-y-1"
              >
                <div className="flex items-center gap-2 font-semibold">
                  <AlertTriangle className="h-4 w-4 shrink-0" />
                  <span>
                    HTTP {httpError.status} · {httpError.code} ({httpError.type})
                  </span>
                </div>
                <div>{httpError.message}</div>
                <div className="opacity-85">{httpError.hint}</div>
              </div>
            ) : null}

            {inBandError ? (
              <div
                role="alert"
                className="gw-notice-in rounded-[var(--radius-md)] border border-[var(--status-warn-border)] bg-[var(--status-warn-bg)] p-4 text-xs text-[var(--status-warn)] space-y-1"
              >
                <div className="flex items-center gap-2 font-semibold">
                  <AlertTriangle className="h-4 w-4 shrink-0" />
                  <span>
                    流式报错 ({inBandError.errorCode} / {inBandError.errorType})
                  </span>
                </div>
                <div>{inBandError.message}</div>
              </div>
            ) : null}
          </div>

          {/* Inline Compact Telemetry Pill Strip */}
          {hasTelemetry ? (
            <div className="gw-notice-in px-4 py-2 border-t border-[var(--border-hairline)] bg-[var(--bg-surface-sub)] flex flex-wrap items-center justify-between gap-2 text-xs">
              <div className="flex flex-wrap items-center gap-4 font-mono tabular-nums text-[var(--text-secondary)]">
                <span>首字 {ttftMs !== null ? formatMs(ttftMs) : "—"}</span>
                <span>总耗时 {durationMs !== null ? formatMs(durationMs) : "—"}</span>
                <span>报文 {formatNumber(eventCount)} 条</span>
                {usage ? (
                  <span>
                    Tokens {formatNumber(usage.total_tokens)} ({formatNumber(usage.input_tokens)}/
                    {formatNumber(usage.output_tokens)})
                  </span>
                ) : null}
              </div>

              {requestId ? (
                <div className="flex items-center gap-2">
                  <code className="text-xs font-mono text-[var(--text-muted)]">
                    {requestId.slice(0, 14)}
                  </code>
                  <CopyButton value={requestId} label="复制 ID" />
                  <Button
                    variant="secondary"
                    size="sm"
                    icon={<ArrowUpRight className="h-3.5 w-3.5" />}
                    onClick={() =>
                      navigate(
                        `/ledger?model=${encodeURIComponent(model.trim())}&highlight=${encodeURIComponent(requestId)}`,
                      )
                    }
                  >
                    查看日志
                  </Button>
                </div>
              ) : null}
            </div>
          ) : null}

          {/* Composer */}
          <form
            onSubmit={(e) => void handleSend(e)}
            className="p-3.5 border-t border-[var(--border-hairline)] bg-[var(--bg-surface)] rounded-b-[var(--radius-md)] space-y-2.5"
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
              placeholder="输入测试消息... (Cmd/Ctrl + Enter 发送)"
              disabled={isBusy}
            />
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs text-[var(--text-muted)] tabular-nums">
                上下文 {history.length} 条消息
              </span>
              <div className="flex items-center gap-2">
                {isBusy ? (
                  <Button
                    variant="danger"
                    size="sm"
                    icon={<Square className="h-3.5 w-3.5" />}
                    onClick={handleStop}
                  >
                    停止生成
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

        {/* Collapsible Right Inspector (side panel on xl+, SlideOver on <xl) */}
        {inspectorOpen && isDesktopXl ? (
          <aside className="gw-notice-in bg-[var(--bg-surface-sub)] flex flex-col max-h-[calc(100vh-180px)]">
            <div className="h-[52px] px-3.5 border-b border-[var(--border-hairline)] flex items-center justify-between gap-2 shrink-0">
              <SegmentedControl
                ariaLabel="检查器页签"
                value={inspectorTab}
                onChange={setInspectorTab}
                options={[
                  { value: "params", label: "请求参数" },
                  { value: "frames", label: "流式报文", count: frames.length },
                ]}
              />
              <button
                type="button"
                aria-label="收起参数与报文面板"
                onClick={() => setInspectorOpen(false)}
                className="p-1.5 rounded-[var(--radius-xs)] text-[var(--text-muted)] hover:text-[var(--text-primary)] hover:bg-[var(--bg-muted)] transition-colors cursor-pointer"
              >
                <X className="h-4 w-4" />
              </button>
            </div>
            <div className="p-4 overflow-y-auto flex-1">{inspectorBody}</div>
          </aside>
        ) : null}
      </div>

      {!isDesktopXl ? (
        <SlideOver
          open={inspectorOpen}
          onOpenChange={setInspectorOpen}
          title="参数与报文检查器"
        >
          <div className="space-y-4">
            <SegmentedControl
              ariaLabel="检查器页签"
              value={inspectorTab}
              onChange={setInspectorTab}
              options={[
                { value: "params", label: "请求参数" },
                { value: "frames", label: "流式报文", count: frames.length },
              ]}
            />
            {inspectorBody}
          </div>
        </SlideOver>
      ) : null}
    </div>
  );
}

export default PlaygroundPage;
