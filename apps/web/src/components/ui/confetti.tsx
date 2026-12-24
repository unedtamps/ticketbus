"use client";

import { useEffect, useRef, useState } from "react";

const COLORS = ["#2450D9", "#FFD43B", "#2E9E5B", "#7C3AED", "#C2410C", "#60A5FA"];

interface Particle {
  x: number;
  y: number;
  vx: number;
  vy: number;
  w: number;
  h: number;
  color: string;
  rotation: number;
  spin: number;
  tilt: number;
  tiltSpeed: number;
  shape: "rect" | "circle";
  life: number;
  maxLife: number;
}

function makeBurst(originX: number, originY: number, count: number, spreadRad: number, baseAngle: number): Particle[] {
  const out: Particle[] = [];
  for (let i = 0; i < count; i++) {
    const angle = baseAngle + (Math.random() - 0.5) * spreadRad;
    const speed = 7 + Math.random() * 9;
    out.push({
      x: originX,
      y: originY,
      vx: Math.cos(angle) * speed,
      vy: Math.sin(angle) * speed,
      w: 6 + Math.random() * 6,
      h: 4 + Math.random() * 5,
      color: COLORS[Math.floor(Math.random() * COLORS.length)]!,
      rotation: Math.random() * Math.PI * 2,
      spin: (Math.random() - 0.5) * 0.25,
      tilt: Math.random() * Math.PI * 2,
      tiltSpeed: 0.08 + Math.random() * 0.14,
      shape: Math.random() < 0.22 ? "circle" : "rect",
      life: 0,
      maxLife: 130 + Math.floor(Math.random() * 55),
    });
  }
  return out;
}

/**
 * One-shot celebratory confetti canvas overlay. Fires on mount, respects
 * prefers-reduced-motion, and unmounts once every particle has settled.
 */
export function ConfettiBurst() {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const [done, setDone] = useState(false);

  useEffect(() => {
    if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) {
      return;
    }

    const canvas = canvasRef.current;
    if (!canvas) return;
    const ctx = canvas.getContext("2d");
    if (!ctx) return;

    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    let width = window.innerWidth;
    let height = window.innerHeight;

    const resize = () => {
      width = window.innerWidth;
      height = window.innerHeight;
      canvas.width = Math.floor(width * dpr);
      canvas.height = Math.floor(height * dpr);
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    };
    resize();
    window.addEventListener("resize", resize);

    // Center celebratory pop + two softer angled side bursts.
    const particles: Particle[] = [
      ...makeBurst(width * 0.5, height * 0.32, 48, Math.PI * 0.9, -Math.PI / 2),
      ...makeBurst(width * 0.22, height * 0.42, 24, Math.PI * 0.5, -Math.PI * 0.35),
      ...makeBurst(width * 0.78, height * 0.42, 24, Math.PI * 0.5, -Math.PI * 0.65),
    ];

    let rafId = 0;
    let cancelled = false;

    const tick = () => {
      if (cancelled) return;
      ctx.clearRect(0, 0, width, height);

      let alive = 0;
      for (const p of particles) {
        p.life += 1;
        if (p.life >= p.maxLife || p.y > height + 40) continue;
        alive += 1;

        p.vy += 0.22; // gravity
        p.vx *= 0.988; // air drag
        p.vy *= 0.992;
        p.tilt += p.tiltSpeed;
        p.rotation += p.spin;
        p.x += p.vx + Math.sin(p.tilt) * 0.6;
        p.y += p.vy;

        const fadeStart = p.maxLife * 0.68;
        const alpha =
          p.life > fadeStart
            ? Math.max(0, 1 - (p.life - fadeStart) / (p.maxLife - fadeStart))
            : 1;

        ctx.save();
        ctx.globalAlpha = alpha;
        ctx.translate(p.x, p.y);
        ctx.rotate(p.rotation);
        ctx.fillStyle = p.color;

        if (p.shape === "circle") {
          ctx.beginPath();
          ctx.arc(0, 0, p.w * 0.38, 0, Math.PI * 2);
          ctx.fill();
        } else {
          // Cosine scale mimics paper fluttering in 3D without extra transforms.
          const scaleY = Math.cos(p.tilt);
          ctx.fillRect(-p.w / 2, (-p.h / 2) * scaleY, p.w, p.h * scaleY);
        }
        ctx.restore();
      }

      if (alive > 0) {
        rafId = window.requestAnimationFrame(tick);
      } else {
        setDone(true);
      }
    };

    rafId = window.requestAnimationFrame(tick);

    return () => {
      cancelled = true;
      window.cancelAnimationFrame(rafId);
      window.removeEventListener("resize", resize);
    };
  }, []);

  if (done) return null;

  return (
    <canvas
      ref={canvasRef}
      aria-hidden="true"
      className="pointer-events-none fixed inset-0 z-50"
    />
  );
}
