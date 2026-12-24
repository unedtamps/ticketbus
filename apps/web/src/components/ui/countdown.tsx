"use client";

import { useSyncExternalStore } from "react";

function formatRemaining(ms: number): string {
  const total = Math.max(0, Math.floor(ms / 1000));
  const days = Math.floor(total / 86400);
  const hours = Math.floor((total % 86400) / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const seconds = total % 60;
  if (days > 0) return `${days}d ${hours}h ${minutes}m`;
  if (hours > 0) return `${hours}h ${minutes}m ${seconds}s`;
  if (minutes > 0) return `${minutes}m ${seconds}s`;
  return `${seconds}s`;
}

// One shared one-second clock for every Countdown on the page. The snapshot is
// a cached value that only changes when the interval fires, which is what
// useSyncExternalStore requires; reading Date.now() during render would not be.
let currentTime = 0;
const listeners = new Set<() => void>();
let ticker: ReturnType<typeof setInterval> | null = null;

function subscribe(listener: () => void) {
  listeners.add(listener);
  if (!ticker) {
    currentTime = Date.now();
    ticker = setInterval(() => {
      currentTime = Date.now();
      listeners.forEach((l) => l());
    }, 1000);
  }
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0 && ticker) {
      clearInterval(ticker);
      ticker = null;
    }
  };
}

function getSnapshot() {
  return currentTime;
}

// The server has no clock to render: 0 means "not ticking yet" and renders a
// placeholder, then hydration starts the shared clock.
function getServerSnapshot() {
  return 0;
}

// Shared ticking clock. Returns 0 until the client clock starts, so callers can
// render a stable server-side fallback first.
export function useNow(): number {
  return useSyncExternalStore(subscribe, getSnapshot, getServerSnapshot);
}

interface CountdownProps {
  to: string;
  expiredLabel?: string;
}

export function Countdown({ to, expiredLabel = "Window closed" }: CountdownProps) {
  const now = useNow();

  if (now === 0) return <span className="tabular-nums">…</span>;

  const remaining = new Date(to).getTime() - now;
  if (remaining <= 0) return <span>{expiredLabel}</span>;
  return <span className="tabular-nums">{formatRemaining(remaining)}</span>;
}
