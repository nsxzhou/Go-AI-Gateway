import { useRef, useState, type FormEvent } from "react";
import { Navigate, useLocation, useNavigate } from "react-router-dom";
import { Eye, EyeOff, Moon, ShieldCheck, Sun } from "lucide-react";
import { ApiClientError } from "../api/client";
import { useAuth } from "../auth/useAuth";
import { Button } from "../components/ui/Button";
import { Field, TextInput } from "../components/ui/FormFields";
import { GatewayMark } from "../components/ui/GatewayMark";
import { useTheme } from "../theme/useTheme";

function resolveSafeRedirect(search: string): string {
  const params = new URLSearchParams(search);
  const target = params.get("redirect");
  if (!target || !target.startsWith("/") || target.startsWith("//") || target.startsWith("/login")) {
    return "/dashboard";
  }
  return target;
}

const gatewayCapabilities = [
  {
    title: "双协议无状态中继",
    detail: "/v1/chat/completions · /v1/responses",
  },
  {
    title: "主备权重路由与熔断",
    detail: "按线路配置协议模式与异常自动降级",
  },
  {
    title: "纯 Token 配额审计",
    detail: "多租户配额准入、TPM / RPM 限流与实时账本",
  },
] as const;

export function LoginPage() {
  const { status, login } = useAuth();
  const { theme, toggleTheme } = useTheme();
  const navigate = useNavigate();
  const location = useLocation();
  const cardRef = useRef<HTMLDivElement | null>(null);
  const [username, setUsername] = useState("admin");
  const [password, setPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  if (status === "authenticated") {
    return <Navigate to={resolveSafeRedirect(location.search)} replace />;
  }

  const triggerShake = () => {
    const el = cardRef.current;
    if (!el) return;
    el.classList.remove("gw-shake");
    void el.offsetWidth;
    el.classList.add("gw-shake");
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setErrorMsg(null);

    if (!username.trim() || !password) {
      setErrorMsg("请输入用户名与密码");
      triggerShake();
      return;
    }

    setSubmitting(true);
    try {
      await login(username.trim(), password);
      navigate(resolveSafeRedirect(location.search), { replace: true });
    } catch (err) {
      if (err instanceof ApiClientError) {
        setErrorMsg(
          err.status === 401
            ? "用户名或密码错误"
            : `${err.message} (${err.code})`,
        );
      } else {
        setErrorMsg("无法连接控制面服务，请检查服务状态");
      }
      triggerShake();
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="min-h-screen gw-login-backdrop text-[var(--text-primary)] flex items-center justify-center p-4 sm:p-6 relative">
      <Button
        variant="secondary"
        size="md"
        onClick={toggleTheme}
        aria-label={theme === "light" ? "切换深色模式" : "切换浅色模式"}
        icon={theme === "light" ? <Moon className="h-4 w-4" /> : <Sun className="h-4 w-4" />}
        className="absolute top-4 right-4 w-[34px] !px-0"
      />

      <div
        ref={cardRef}
        className="gw-stagger-in w-full max-w-[780px] gw-panel-elevated rounded-[var(--radius-lg)] overflow-hidden grid grid-cols-1 md:grid-cols-[320px_1fr]"
      >
        {/* Left Architectural Brand & Protocol Identity */}
        <div className="bg-[var(--panel-dark-bg)] text-[var(--panel-dark-text)] px-6 py-6 md:p-8 flex flex-col justify-between gap-6 border-b md:border-b-0 md:border-r border-white/10">
          <div className="space-y-5">
            <div className="flex items-center gap-3">
              <GatewayMark
                className="h-9 w-9 !bg-none !bg-white !text-[#111114] !shadow-[0_2px_8px_rgba(0,0,0,0.3)]"
                iconClassName="h-[18px] w-[18px]"
              />
              <div>
                <div className="text-sm font-semibold tracking-tight text-white">
                  Go-AI-Gateway
                </div>
                <div className="text-xs text-[var(--code-muted)] font-mono">CONTROL PLANE</div>
              </div>
            </div>

            <div className="space-y-1.5">
              <h2 className="text-lg font-semibold tracking-tight text-white m-0">
                网关控制台
              </h2>
              <p className="text-xs text-[var(--panel-dark-subtext)] leading-relaxed m-0">
                集中管理上游渠道、双协议模型路由、多租户 Token 配额与调用审计日志。
              </p>
            </div>

            <div className="hidden md:block pt-2 space-y-3 border-t border-white/10">
              {gatewayCapabilities.map((item) => (
                <div key={item.title} className="space-y-0.5">
                  <div className="text-xs font-medium text-[var(--code-text)]">{item.title}</div>
                  <div className="text-[11.5px] font-mono text-[var(--code-muted)]">{item.detail}</div>
                </div>
              ))}
            </div>
          </div>

          <div className="hidden md:flex items-center gap-2 pt-4 border-t border-white/10 text-[11.5px] text-[var(--code-muted)]">
            <ShieldCheck className="h-3.5 w-3.5 text-[#34d399] shrink-0" />
            <span>仅限管理员凭据登录</span>
          </div>
        </div>

        {/* Right Login Form */}
        <div className="bg-[var(--bg-surface)] px-6 py-7 sm:p-9 flex flex-col justify-center">
          <div className="mb-6">
            <h1 className="text-lg font-semibold tracking-tight text-[var(--text-primary)] m-0">
              管理员登录
            </h1>
          </div>

          <form onSubmit={(e) => void handleSubmit(e)} className="space-y-4">
            <Field label="用户名" htmlFor="login-username" required>
              <TextInput
                id="login-username"
                autoComplete="username"
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                placeholder="admin"
                disabled={submitting}
              />
            </Field>

            <Field label="密码" htmlFor="login-password" required>
              <div className="relative">
                <TextInput
                  id="login-password"
                  type={showPassword ? "text" : "password"}
                  autoComplete="current-password"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  placeholder="请输入密码"
                  disabled={submitting}
                  className="pr-9"
                />
                <button
                  type="button"
                  onClick={() => setShowPassword((prev) => !prev)}
                  aria-label={showPassword ? "隐藏密码" : "显示密码"}
                  className="absolute right-2.5 top-1/2 -translate-y-1/2 p-1 rounded-[var(--radius-xs)] text-[var(--text-muted)] hover:text-[var(--text-primary)] hover:bg-[var(--bg-well)] transition-colors cursor-pointer"
                >
                  {showPassword ? (
                    <EyeOff className="h-3.5 w-3.5" />
                  ) : (
                    <Eye className="h-3.5 w-3.5" />
                  )}
                </button>
              </div>
            </Field>

            {errorMsg ? (
              <div
                role="alert"
                className="gw-notice-in rounded-[var(--radius-sm)] border border-[var(--status-err-border)] bg-[var(--status-err-bg)] px-3 py-2 text-xs text-[var(--status-err)]"
              >
                {errorMsg}
              </div>
            ) : null}

            <Button
              type="submit"
              variant="primary"
              size="md"
              className="w-full mt-1"
              loading={submitting}
            >
              登录控制台
            </Button>
          </form>
        </div>
      </div>
    </div>
  );
}

export default LoginPage;
