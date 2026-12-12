"use client";

import { useAnimationFrame, useInView, useReducedMotion } from "motion/react";
import { Droplets, GraduationCap, Laptop, Snowflake, Sparkles, Zap, type LucideIcon } from "lucide-react";
import { useRef, useState } from "react";

/**
 * Hero: a sphere of orbiting service nodes. A tangerine "request pulse" travels
 * along an orbit to a node, which lights up — a request finding its provider.
 * Positions are written straight to the DOM from one animation frame loop (no
 * React re-render per frame). Reduced motion → a static, fully-composed frame.
 */

const C = 280; // centre of the 560×560 viewBox

interface Orbit {
  rx: number;
  ry: number;
  tilt: number; // degrees
  speed: number; // rad/s
}

const ORBITS: Orbit[] = [
  { rx: 236, ry: 74, tilt: -16, speed: 0.11 },
  { rx: 222, ry: 92, tilt: 26, speed: -0.085 },
  { rx: 196, ry: 58, tilt: -64, speed: 0.13 },
];

interface ServiceNode {
  label: string;
  icon: LucideIcon;
  orbit: number;
  phase: number;
}

const NODES: ServiceNode[] = [
  { label: "AC repair", icon: Snowflake, orbit: 0, phase: 0.6 },
  { label: "Laptop repair", icon: Laptop, orbit: 0, phase: 3.7 },
  { label: "Electrical", icon: Zap, orbit: 1, phase: 1.9 },
  { label: "Home cleaning", icon: Sparkles, orbit: 1, phase: 5.0 },
  { label: "Plumbing", icon: Droplets, orbit: 2, phase: 0.2 },
  { label: "Tutoring", icon: GraduationCap, orbit: 2, phase: 3.3 },
];

function point(o: Orbit, t: number) {
  const th = (o.tilt * Math.PI) / 180;
  const ct = Math.cos(t);
  const st = Math.sin(t);
  return {
    x: C + o.rx * ct * Math.cos(th) - o.ry * st * Math.sin(th),
    y: C + o.rx * ct * Math.sin(th) + o.ry * st * Math.cos(th),
    z: st, // >0 = in front of the sphere
  };
}

const TRAVEL_MS = 1500;
const HOLD_MS = 1500;
const TAIL = 5;

export function OrbitSphere({ className, tone = "light" }: { className?: string; tone?: "light" | "dark" }) {
  const dark = tone === "dark";
  const lineColor = dark ? "var(--color-paper)" : "var(--color-ink)";
  const reduce = useReducedMotion();
  const svgRef = useRef<SVGSVGElement>(null);
  const inView = useInView(svgRef, { margin: "120px" });
  const nodeRefs = useRef<(SVGGElement | null)[]>([]);
  const pulseRefs = useRef<(SVGCircleElement | null)[]>([]);
  const labelRef = useRef<SVGGElement>(null);
  const [target, setTarget] = useState(1);
  const state = useRef({ t: 0, cycleStart: 0, target: 1 });

  useAnimationFrame((time, delta) => {
    if (reduce || !inView) return;
    const s = state.current;
    s.t += Math.min(delta, 64) / 1000;
    if (!s.cycleStart) s.cycleStart = time;
    let elapsed = time - s.cycleStart;
    if (elapsed > TRAVEL_MS + HOLD_MS) {
      s.cycleStart = time;
      elapsed = 0;
      s.target = (s.target + 2) % NODES.length; // hop across orbits
      setTarget(s.target);
    }

    NODES.forEach((n, i) => {
      const el = nodeRefs.current[i];
      if (!el) return;
      const o = ORBITS[n.orbit];
      const p = point(o, n.phase + s.t * o.speed);
      const scale = 0.82 + 0.18 * ((p.z + 1) / 2);
      el.setAttribute("transform", `translate(${p.x.toFixed(1)} ${p.y.toFixed(1)}) scale(${scale.toFixed(3)})`);
      el.style.opacity = String(0.42 + 0.58 * ((p.z + 1) / 2));
    });

    const tn = NODES[s.target];
    const to = ORBITS[tn.orbit];
    const nodeAngle = tn.phase + s.t * to.speed;
    const progress = Math.min(1, elapsed / TRAVEL_MS);
    const eased = 1 - Math.pow(1 - progress, 3);
    const dir = Math.sign(to.speed) || 1;
    pulseRefs.current.forEach((el, k) => {
      if (!el) return;
      const lag = k * 0.07;
      const a = nodeAngle - dir * (2.2 * (1 - eased) + lag * (1 - eased * 0.6));
      const p = point(to, a);
      el.setAttribute("cx", p.x.toFixed(1));
      el.setAttribute("cy", p.y.toFixed(1));
      el.style.opacity = progress >= 1 ? "0" : String((1 - k / TAIL) * 0.95);
    });

    const nodeEl = nodeRefs.current[s.target];
    if (labelRef.current && nodeEl) {
      const p = point(to, nodeAngle);
      labelRef.current.setAttribute("transform", `translate(${(p.x + 26).toFixed(1)} ${(p.y - 30).toFixed(1)})`);
      labelRef.current.style.opacity = progress >= 1 ? "1" : "0";
    }
  });

  // Static composition (SSR + reduced motion): every node at its phase.
  const staticTarget = reduce ? 1 : target;
  const tStatic = (i: number) => point(ORBITS[NODES[i].orbit], NODES[i].phase);
  const lit = reduce ? staticTarget : target;
  const tp = tStatic(staticTarget);

  return (
    <svg
      ref={svgRef}
      viewBox="0 0 560 560"
      className={className}
      role="img"
      aria-label="Illustration: a sphere of orbiting service categories; a request travels along an orbit to the matching provider."
    >
      <defs>
        <radialGradient id="ss-core" cx="38%" cy="34%" r="70%">
          <stop offset="0%" stopColor="#fbf9f4" />
          <stop offset="60%" stopColor="#eae5da" />
          <stop offset="100%" stopColor="#d9d3c6" />
        </radialGradient>
        <radialGradient id="ss-glow" cx="50%" cy="50%" r="50%">
          <stop offset="0%" stopColor="#ff6b35" stopOpacity="0.55" />
          <stop offset="100%" stopColor="#ff6b35" stopOpacity="0" />
        </radialGradient>
      </defs>

      {/* orbits */}
      {ORBITS.map((o, i) => (
        <ellipse
          key={i}
          cx={C}
          cy={C}
          rx={o.rx}
          ry={o.ry}
          fill="none"
          stroke={i === 1 ? (dark ? "var(--color-jade-bright)" : "var(--color-jade)") : lineColor}
          strokeOpacity={i === 1 ? 0.55 : dark ? 0.28 : 0.22}
          strokeWidth={1}
          strokeDasharray={i === 2 ? "2 5" : undefined}
          transform={`rotate(${o.tilt} ${C} ${C})`}
        />
      ))}

      {/* sphere core with latitude/longitude lines */}
      <g>
        <circle cx={C} cy={C} r={96} fill="url(#ss-core)" stroke="var(--color-ink)" strokeWidth={1.2} />
        {[30, 58, 82].map((ry) => (
          <ellipse key={ry} cx={C} cy={C} rx={96} ry={ry} fill="none" stroke="var(--color-ink)" strokeOpacity={0.12} />
        ))}
        {[34, 70].map((rx) => (
          <ellipse key={rx} cx={C} cy={C} rx={rx} ry={96} fill="none" stroke="var(--color-ink)" strokeOpacity={0.12} />
        ))}
        <text x={C} y={C + 5} textAnchor="middle" className="fill-ink font-mono" style={{ fontSize: 11, letterSpacing: "0.14em" }}>
          SERVICESPHERE
        </text>
      </g>

      {/* request pulse + tail */}
      {Array.from({ length: TAIL }).map((_, k) => (
        <circle
          key={k}
          ref={(el) => {
            pulseRefs.current[k] = el;
          }}
          cx={reduce ? tp.x - 34 : C}
          cy={reduce ? tp.y + 6 : C}
          r={k === 0 ? 6 : 5 - k * 0.7}
          fill="var(--color-tangerine)"
          style={{ opacity: reduce ? (k === 0 ? 1 : 0) : 0 }}
        />
      ))}

      {/* service nodes */}
      {NODES.map((n, i) => {
        const p = tStatic(i);
        const Icon = n.icon;
        const isLit = i === lit;
        return (
          <g
            key={n.label}
            ref={(el) => {
              nodeRefs.current[i] = el;
            }}
            transform={`translate(${p.x.toFixed(1)} ${p.y.toFixed(1)})`}
            style={{ opacity: 0.42 + 0.58 * ((p.z + 1) / 2) }}
          >
            {isLit && <circle r={34} fill="url(#ss-glow)" />}
            {isLit && !reduce && (
              <circle r={22} fill="none" stroke="var(--color-tangerine)" strokeWidth={1.5} style={{ transformBox: "fill-box", transformOrigin: "center", animation: "pulse-ring 1.6s var(--ease-orbit) infinite" }} />
            )}
            <circle
              r={21}
              fill={isLit ? "var(--color-ink)" : dark ? "var(--color-ink-2)" : "var(--color-paper-3)"}
              stroke={isLit ? "var(--color-tangerine)" : lineColor}
              strokeOpacity={isLit ? 1 : dark ? 0.6 : 1}
              strokeWidth={1.3}
            />
            <Icon x={-9} y={-9} width={18} height={18} color={isLit ? "#FF6B35" : dark ? "#F4F1EA" : "#0E1116"} strokeWidth={1.7} aria-hidden />
          </g>
        );
      })}

      {/* matched label */}
      <g
        ref={labelRef}
        transform={`translate(${(tp.x + 26).toFixed(1)} ${(tp.y - 30).toFixed(1)})`}
        style={{ opacity: reduce ? 1 : 0, transition: "opacity 220ms ease" }}
        aria-hidden
      >
        <rect
          x={0}
          y={-14}
          rx={11}
          width={34 + `MATCHED · ${NODES[lit].label}`.length * 6.5}
          height={24}
          fill={dark ? "var(--color-paper)" : "var(--color-ink)"}
        />
        <circle cx={13} cy={-2} r={3.5} fill="var(--color-tangerine)" />
        <text x={23} y={2} className={dark ? "fill-ink font-mono" : "fill-paper font-mono"} style={{ fontSize: 10.5, letterSpacing: "0.04em" }}>
          {`MATCHED · ${NODES[lit].label.toUpperCase()}`}
        </text>
      </g>
    </svg>
  );
}
