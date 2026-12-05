import { useRef, useState, type FormEvent } from "react";
import { Navigate, useLocation, useNavigate } from "react-router-dom";
import { Moon, Sun } from "lucide-react";
import { ApiClientError } from "../api/client";
import { useAuth } from "../auth/useAuth";
import { Button } from "../components/ui/Button";
import { Field, TextInput } from "../components/ui/FormFields";
import { useTheme } from "../theme/useTheme";

function resolveSafeRedirect(search: string): string {
  const params = new URLSearchParams(search);
  const target = params.get("redirect");
  if (!target || !target.startsWith("/") || target.startsWith("//") || target.startsWith("/login")) {
    return "/dashboard";
  }
  return target;
}

export function LoginPage() {
  const { status, login } = useAuth();
  const { theme, toggleTheme } = useTheme();
  const navigate = useNavigate();
  const location = useLocation();
  const cardRef = useRef<HTMLDivElement | null>(null);
  const [username, setUsername] = useState("admin");
  const [password, setPassword] = useState("");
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
    <div className="min-h-screen gw-login-backdrop text-[var(--text-primary)] flex items-center justify-center p-4 relative">
      <button
        type="button"
        onClick={toggleTheme}
        aria-label={theme === "light" ? "切换深色模式" : "切换浅色模式"}
        className="absolute top-4 right-4 h-9 w-9 rounded-[var(--radius-sm)] gw-control-surface flex items-center justify-center text-[var(--text-secondary)] hover:text-[var(--text-primary)] transition-[background-color,box-shadow,transform,color] duration-150 active:scale-[0.95] cursor-pointer focus-visible:outline-none focus-visible:ring-3 focus-visible:ring-[var(--accent-brand-ring)]"
      >
        {theme === "light" ? <Moon className="h-4 w-4" /> : <Sun className="h-4 w-4" />}
      </button>

      <div
        ref={cardRef}
        className="gw-stagger-in w-full max-w-sm gw-panel-elevated rounded-[var(--radius-lg)] p-6 sm:p-7"
      >
        <div className="flex items-center gap-3.5 mb-6">
          <div className="h-10 w-10 rounded-[var(--radius-sm)] bg-[var(--accent-ink)] text-[var(--accent-ink-contrast)] shadow-[0_2px_6px_rgba(0,0,0,0.22),inset_0_1px_0_rgba(255,255,255,0.2)] flex items-center justify-center font-mono text-sm font-extrabold tracking-tight shrink-0">
            GW
          </div>
          <div>
            <h1 className="text-base font-bold tracking-tight text-[var(--text-primary)] m-0">
              AI Gateway
            </h1>
            <p className="text-xs text-[var(--text-muted)] m-0 mt-0.5">网关控制台登录</p>
          </div>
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
            <TextInput
              id="login-password"
              type="password"
              autoComplete="current-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              placeholder="请输入密码"
              disabled={submitting}
            />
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
            className="w-full mt-1"
            loading={submitting}
          >
            登录控制台
          </Button>
        </form>
      </div>
    </div>
  );
}

export default LoginPage;
