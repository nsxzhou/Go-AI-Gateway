import { useState, type FormEvent } from "react";
import { Navigate, useLocation, useNavigate } from "react-router-dom";
import { ShieldCheck } from "lucide-react";
import { ApiClientError } from "../api/client";
import { useAuth } from "../auth/useAuth";
import { Button } from "../components/ui/Button";
import { Field, TextInput } from "../components/ui/FormFields";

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
  const navigate = useNavigate();
  const location = useLocation();
  const [username, setUsername] = useState("admin");
  const [password, setPassword] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  if (status === "authenticated") {
    return <Navigate to={resolveSafeRedirect(location.search)} replace />;
  }

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setErrorMsg(null);

    if (!username.trim() || !password) {
      setErrorMsg("请输入管理员用户名与密码");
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
            ? "用户名或密码错误，请核对后重试"
            : `${err.message} (${err.code})`,
        );
      } else {
        setErrorMsg("无法连接网关控制面接口，请检查后端服务状态");
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="min-h-screen bg-slate-50 flex items-center justify-center p-4">
      <div className="w-full max-w-sm bg-white border border-slate-200 rounded-2xl shadow-sm p-6 sm:p-7">
        <div className="flex items-center gap-3 mb-6">
          <div className="h-10 w-10 rounded-xl bg-slate-900 text-white flex items-center justify-center shrink-0">
            <ShieldCheck className="h-5 w-5" />
          </div>
          <div>
            <h1 className="text-base font-semibold text-slate-900 m-0">
              Go-AI-MCP-Gateway
            </h1>
            <p className="text-xs text-slate-500 m-0 mt-0.5">
              Admin User 控制面登录 (HttpOnly JWT)
            </p>
          </div>
        </div>

        <form onSubmit={(e) => void handleSubmit(e)} className="space-y-4">
          <Field label="管理员用户名" htmlFor="login-username" required>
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
              placeholder="请输入初始化密码"
              disabled={submitting}
            />
          </Field>

          {errorMsg ? (
            <div
              role="alert"
              className="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700"
            >
              {errorMsg}
            </div>
          ) : null}

          <Button
            type="submit"
            variant="primary"
            className="w-full"
            loading={submitting}
          >
            登录控制台
          </Button>
        </form>

        <p className="mt-5 text-[11px] text-slate-400 leading-relaxed m-0">
          初始账户由后端环境变量 <code className="text-slate-600">GATEWAY_ADMIN_USERNAME</code>{" "}
          与 <code className="text-slate-600">GATEWAY_ADMIN_PASSWORD</code> 引导初始化。
        </p>
      </div>
    </div>
  );
}

export default LoginPage;
