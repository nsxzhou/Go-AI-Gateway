import { NavLink, Outlet } from "react-router-dom";

const navItems = [
  { to: "/dashboard", label: "Dashboard" },
  { to: "/tenants", label: "Tenants & Keys" },
  { to: "/routing", label: "Models & Channels" },
  { to: "/ledger", label: "Ledger" },
  { to: "/playground", label: "Playground" },
] as const;

export function ConsoleShell() {
  return (
    <div style={{ minHeight: "100vh", display: "flex", flexDirection: "column" }}>
      <header
        style={{
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          padding: "12px 24px",
          backgroundColor: "#ffffff",
          borderBottom: "1px solid #e2e8f0",
        }}
      >
        <strong style={{ fontSize: "15px", letterSpacing: "-0.01em" }}>
          Go-AI-MCP-Gateway
        </strong>
        <nav aria-label="Primary navigation" style={{ display: "flex", gap: "12px" }}>
          {navItems.map((item) => (
            <NavLink
              key={item.to}
              to={item.to}
              style={({ isActive }) => ({
                padding: "6px 10px",
                borderRadius: "6px",
                fontSize: "14px",
                fontWeight: isActive ? 600 : 500,
                backgroundColor: isActive ? "#0f172a" : "transparent",
                color: isActive ? "#ffffff" : "#475569",
              })}
            >
              {item.label}
            </NavLink>
          ))}
        </nav>
      </header>
      <main style={{ flex: 1, padding: "24px", maxWidth: "1200px", width: "100%", margin: "0 auto" }}>
        <Outlet />
      </main>
    </div>
  );
}
