import { useCallback, useEffect, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { fetchAdminMe, loginAdmin, logoutAdmin } from "../api/admin";
import { setUnauthorizedHandler } from "../api/client";
import type { AdminUserIdentity } from "../api/types";
import { AuthContext, type AuthStatus } from "./authContextStore";

export function AuthProvider({ children }: { children: ReactNode }) {
  const queryClient = useQueryClient();
  const [status, setStatus] = useState<AuthStatus>("loading");
  const [user, setUser] = useState<AdminUserIdentity | null>(null);

  const refreshSession = useCallback(async () => {
    try {
      const me = await fetchAdminMe();
      setUser(me);
      setStatus("authenticated");
    } catch {
      setUser(null);
      setStatus("unauthenticated");
    }
  }, []);

  useEffect(() => {
    let active = true;
    fetchAdminMe()
      .then((me) => {
        if (!active) return;
        setUser(me);
        setStatus("authenticated");
      })
      .catch(() => {
        if (!active) return;
        setUser(null);
        setStatus("unauthenticated");
      });
    return () => {
      active = false;
    };
  }, []);

  useEffect(() => {
    if (status !== "authenticated") {
      setUnauthorizedHandler(null);
      return;
    }
    setUnauthorizedHandler(() => {
      setUser(null);
      setStatus("unauthenticated");
      queryClient.clear();
    });
    return () => {
      setUnauthorizedHandler(null);
    };
  }, [status, queryClient]);

  const login = useCallback(async (username: string, password: string) => {
    const res = await loginAdmin(username, password);
    setUser({
      id: res.user.id,
      username: res.user.username,
      expires_at: res.expires_at,
    });
    setStatus("authenticated");
  }, []);

  const logout = useCallback(async () => {
    try {
      await logoutAdmin();
    } finally {
      setUser(null);
      setStatus("unauthenticated");
      queryClient.clear();
    }
  }, [queryClient]);

  return (
    <AuthContext.Provider value={{ status, user, login, logout, refreshSession }}>
      {children}
    </AuthContext.Provider>
  );
}
