import { useEffect, useState } from "react";
import { Activity, AlertCircle } from "lucide-react";

interface HealthResponse {
  status: string;
  version: string;
  uptime_seconds: number;
  database: string;
}

interface ApiHealthBadgeProps {
  variant?: "default" | "hybrid";
}

export default function ApiHealthBadge({ variant = "hybrid" }: ApiHealthBadgeProps) {
  const [health, setHealth] = useState<HealthResponse | null>(null);
  const [error, setError] = useState(false);

  useEffect(() => {
    let active = true;
    fetch("/api/v1/health")
      .then((res) => {
        if (!res.ok) throw new Error("not ok");
        return res.json() as Promise<HealthResponse>;
      })
      .then((data) => {
        if (active) setHealth(data);
      })
      .catch(() => {
        if (active) setError(true);
      });
    return () => {
      active = false;
    };
  }, []);

  const baseClasses: Record<NonNullable<ApiHealthBadgeProps["variant"]>, string> = {
    hybrid:
      "hybrid-health-badge inline-flex items-center gap-2 rounded-full px-3 py-1 font-mono-tech text-xs font-medium",
    default:
      "hybrid-health-badge inline-flex items-center gap-2 rounded-full px-3 py-1 font-mono-tech text-xs font-medium",
  };

  if (error) {
    return (
      <a href="/api/docs" className={baseClasses[variant]} title="View public API documentation">
        <AlertCircle className="h-3.5 w-3.5 text-amber-500" />
        <span>API offline (static preview)</span>
      </a>
    );
  }

  return (
    <a href="/api/docs" className={baseClasses[variant]} title="Open public API documentation (/api/docs)">
      <span className="relative flex h-2 w-2">
        <span
          className={`absolute inline-flex h-full w-full rounded-full opacity-75 ${
            health ? "animate-ping bg-emerald-400" : "bg-zinc-400"
          }`}
        />
        <span
          className={`relative inline-flex h-2 w-2 rounded-full ${
            health ? "bg-emerald-500" : "bg-zinc-400"
          }`}
        />
      </span>
      <Activity className="hidden h-3 w-3 opacity-70 sm:inline" />
      <span>
        {health
          ? `API ${health.status} · v${health.version} · ${Math.round(health.uptime_seconds)}s`
          : "Checking /api/v1/health…"}
      </span>
    </a>
  );
}
