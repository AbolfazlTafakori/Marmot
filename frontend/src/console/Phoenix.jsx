import { useEffect, useRef, useState } from 'react';
import { Globe2, Maximize2, Minimize2, Minus, Plus, LocateFixed, Network } from 'lucide-react';
import { usePanel, Icon, Dot, Box, Empty } from './kit';
import land from './land.json';

export function Sky() {
  useEffect(() => {
    const sky = document.querySelector('#sky'),
      net = document.querySelector('#cyberCanvas'),
      s = sky.getContext('2d'),
      n = net.getContext('2d'),
      reduced = matchMedia('(prefers-reduced-motion: reduce)');
    let id,
      w,
      h,
      last = 0;
    const pts = Array.from({ length: 165 }, (_, i) => [
      Math.random(),
      Math.random(),
      Math.random() * 1.25,
      i % 4,
    ]);
    function resize() {
      w = sky.width = net.width = innerWidth;
      h = sky.height = net.height = innerHeight;
      start();
    }
    function draw(ms) {
      if (!reduced.matches && !document.hidden) id = requestAnimationFrame(draw);
      if (ms - last < 45 && last) return;
      last = ms;
      const z = ms / 16000;
      s.clearRect(0, 0, w, h);
      n.clearRect(0, 0, w, h);
      for (const [x, y, c] of [
        [0.72, 0.05, '110,47,146'],
        [0.13, 0.53, '10,72,151'],
        [0.93, 0.77, '158,20,64'],
      ]) {
        const a = x * w + Math.sin(z + y * 12) * 100,
          b = y * h + Math.cos(z + x * 12) * 90,
          l = s.createRadialGradient(a, b, 0, a, b, w * 0.48);
        l.addColorStop(0, 'rgba(' + c + ',.24)');
        l.addColorStop(1, 'rgba(' + c + ',0)');
        s.fillStyle = l;
        s.fillRect(0, 0, w, h);
      }
      const pos = pts.map(([x, y, r, k], i) => {
        const a = w * x + Math.sin(z * 1.7 + i) * 16,
          b = h * y + Math.cos(i + z) * 25;
        s.beginPath();
        s.fillStyle = k ? '#88b8ff88' : '#fb527caa';
        s.arc(a, b, r, 0, Math.PI * 2);
        s.fill();
        return [a, b];
      });
      const count = Math.min(70, Math.floor(w / 18));
      for (let i = 0; i < count; i++)
        for (let j = i + 1; j < count; j++) {
          const [x, y] = pos[i],
            [u, v] = pos[j];
          if (Math.hypot(x - u, y - v) < 150) {
            n.beginPath();
            n.moveTo(x, y);
            n.lineTo(u, v);
            n.strokeStyle = '#6997ff25';
            n.stroke();
          }
        }
    }
    function start() {
      cancelAnimationFrame(id);
      last = 0;
      if (!document.hidden) draw(performance.now());
    }
    resize();
    window.addEventListener('resize', resize);
    document.addEventListener('visibilitychange', start);
    reduced.addEventListener('change', start);
    return () => {
      cancelAnimationFrame(id);
      window.removeEventListener('resize', resize);
      document.removeEventListener('visibilitychange', start);
      reduced.removeEventListener('change', start);
    };
  }, []);
  return (
    <div className="back" aria-hidden="true">
      <canvas id="sky" aria-hidden="true" />
      <canvas id="cyberCanvas" aria-hidden="true" />
      <div />
    </div>
  );
}
export const cities = {
  SFO: [-122, 38],
  LAX: [-118, 34],
  NYC: [-74, 41],
  IAD: [-77, 39],
  YUL: [-73, 46],
  GRU: [-46, -23],
  LHR: [-0.1, 51],
  LON: [0, 51],
  FRA: [9, 50],
  AMS: [5, 52],
  HEL: [25, 60],
  PAR: [2, 49],
  STO: [18, 59],
  MAD: [-4, 40],
  WAW: [21, 52],
  IST: [29, 41],
  MOW: [38, 56],
  THR: [51, 36],
  DXB: [55, 25],
  BOM: [73, 19],
  SIN: [104, 1],
  HKG: [114, 22],
  TYO: [140, 36],
  NRT: [140, 36],
  SYD: [151, -34],
  JNB: [28, -26],
  CPT: [18, -34],
  CAI: [31, 30],
  ICN: [127, 37],
  DEL: [77, 29],
};
export function Colony() {
  const { nodes, online, t, open, tunnels } = usePanel(),
    [zoom, setZoom] = useState(1),
    [full, expand] = useState(false),
    [center, pan] = useState([390, 159]),
    drag = useRef(null);
  const mapped = nodes
    .map((r, i) => {
      const key = (r.region || r.id).split(/[_-]/)[0].toUpperCase(),
        geo = cities[key] || r.geo;
      if (!geo) return null;
      return { ...r, label: key, x: 385 + geo[0] * 2.2, y: 189 - geo[1] * 2.13 };
    })
    .filter(Boolean);
  const links = tunnels
    .filter((a) => a.enabled)
    .flatMap((a) =>
      a.members.map((m) => [
        mapped.find((n) => n.id === (a.entry || nodes[0]?.id)),
        mapped.find((n) => n.id === m.peerId),
        a,
      ]),
    )
    .filter(([a, b]) => a && b && a !== b);
  useEffect(() => {
    const key = (e) => {
      if (e.key === 'Escape') expand(false);
    };
    window.addEventListener('keydown', key);
    return () => window.removeEventListener('keydown', key);
  }, []);
  function zoomBy(v) {
    setZoom(Math.min(4, Math.max(1, zoom + v)));
    if (zoom + v <= 1) pan([390, 159]);
  }
  return (
    <Box
      title={t('Colony map', 'نقشهٔ شبکه')}
      icon={Globe2}
      cls={'colony ' + (full ? 'expanded' : '')}
      tools={
        <>
          <Dot tone={online ? 'cyan' : 'amber'}>
            {online ? t('Live', 'زنده') : t('Reconnecting', 'اتصال مجدد')}
          </Dot>
          <Icon
            i={full ? Minimize2 : Maximize2}
            label={t('Expand map', 'بزرگ‌نمایی نقشه')}
            onClick={() => expand(!full)}
          />
        </>
      }
    >
      <div className="atlas" dir="ltr">
        <svg
          className="map"
          role="group"
          aria-label="Colony map"
          viewBox={[center[0] - 390 / zoom, center[1] - 159 / zoom, 780 / zoom, 318 / zoom].join(' ')}
          onPointerDown={(e) => {
            if (zoom > 1) {
              drag.current = [e.clientX, e.clientY, ...center];
              e.currentTarget.setPointerCapture(e.pointerId);
            }
          }}
          onPointerMove={(e) => {
            if (!drag.current) return;
            const [x, y, c, d] = drag.current,
              k = 780 / e.currentTarget.clientWidth / zoom;
            pan([
              Math.max(0, Math.min(780, c + (x - e.clientX) * k)),
              Math.max(0, Math.min(318, d + (y - e.clientY) * k)),
            ]);
          }}
          onPointerUp={() => (drag.current = null)}
          onPointerCancel={() => (drag.current = null)}
          style={{ touchAction: zoom > 1 ? 'none' : 'pan-y' }}
        >
          <defs>
            <pattern id="land" width="4.3" height="4.3" patternUnits="userSpaceOnUse">
              <circle cx="2.15" cy="2.15" r="1.37" fill="var(--land)" />
            </pattern>
            <filter id="shine" x="-80%" y="-80%" width="260%" height="260%">
              <feGaussianBlur stdDeviation="3.3" />
            </filter>
          </defs>
          <path d={land} fill="url(#land)" fillRule="evenodd" />
          {links.map(([a, b, row], i) => {
            const d = `M${a.x},${a.y} Q${(a.x + b.x) / 2 + (a.y - b.y) * 0.24},${Math.max(-5, Math.min(a.y, b.y) - Math.abs(a.x - b.x) * 0.22 - 16)} ${b.x},${b.y}`;
            return (
              <g
                className={a.off || b.off ? 'red' : row.state === 'degraded' ? 'amber' : 'cyan'}
                key={row.id + i}
              >
                <path
                  d={d}
                  fill="none"
                  stroke="currentColor"
                  opacity=".56"
                  strokeWidth="3"
                  filter="url(#shine)"
                />
                <path
                  className="trace"
                  pathLength="1"
                  d={d}
                  fill="none"
                  stroke="currentColor"
                  strokeDasharray={b.off ? '4 5' : undefined}
                  strokeWidth="1.35"
                  opacity=".85"
                />
                {!a.off && !b.off && (
                  <circle className="bead" r="2.1" fill="white">
                    <animateMotion
                      path={d}
                      dur={3 + (i % 4) + 's'}
                      begin={-i * 1.6 + 's'}
                      repeatCount="indefinite"
                    />
                  </circle>
                )}
              </g>
            );
          })}
          {mapped.map(({ x, y, id, role, off, label }, i) => {
            const above = ['FRA', 'NYC', 'TYO', 'HEL', 'THR', 'SFO'].includes(label);
            return (
              <g
                key={id}
                role="button"
                aria-label={id}
                tabIndex={0}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') open('node', id);
                }}
                onClick={() => open('node', id)}
                transform={`translate(${x} ${y})`}
                className={
                  'pin ' + (off ? 'red' : role === 'entry' ? 'cyan' : role === 'relay' ? 'purple' : 'green')
                }
              >
                <title>{id}</title>
                <circle r="16" opacity=".16" fill="currentColor" />
                <circle className="ring" r="10" stroke="currentColor" strokeWidth="1" fill="none" />
                <circle r="5.1" fill="currentColor" stroke="white" strokeWidth="1.2" />
                <text y={above ? -18 : 27} textAnchor="middle">
                  {label}
                </text>
              </g>
            );
          })}
        </svg>
        {!mapped.length && (
          <div className="mapempty">
            <Empty
              title={t('Assign a region to place your nodes', 'ناحیهٔ سرور را انتخاب کنید')}
              on={() => (nodes[0] ? open('node', nodes[0].id) : open('add'))}
              action={t('Set region', 'انتخاب ناحیه')}
            />
          </div>
        )}
        <div className="maptools">
          <Icon i={Plus} label="Zoom in" disabled={zoom >= 4} onClick={() => zoomBy(0.5)} />
          <Icon i={Minus} label="Zoom out" disabled={zoom <= 1} onClick={() => zoomBy(-0.5)} />
          <Icon i={LocateFixed} label="Reset zoom" onClick={() => zoomBy(-5)} />
        </div>
      </div>
      <div className="legend">
        {[
          ['cyan', 'Entry', 'ورودی'],
          ['purple', 'Relay', 'میانی'],
          ['green', 'Exit', 'خروجی'],
          ['red', 'Offline', 'آفلاین'],
        ].map(([tone, en, fa]) => (
          <Dot key={en} tone={tone}>
            {t(en, fa)}
          </Dot>
        ))}
        <span className="muted">
          <Network /> {t(links.length, links.length.toLocaleString('fa-IR'))} {t('links', 'پیوند')}
        </span>
      </div>
    </Box>
  );
}
