import { useLayoutEffect, useRef } from 'react';
import markSvg from '../../public/brand/logo.svg?raw';
import './SplashOverlay.css';

const SEEN = 'cm-splash-seen';
const stores = ['sessionStorage', 'localStorage'] as const;
const TAU = Math.PI * 2;
const FADE_MS = 250;

export function shouldShowSplash() {
  return !stores.some(key => {
    try {
      return window[key].getItem(SEEN) !== null;
    } catch {
      return false;
    }
  });
}

function svgElement<K extends keyof SVGElementTagNameMap>(
  tag: K, attrs: Record<string, string | number> = {},
) {
  const element = document.createElementNS('http://www.w3.org/2000/svg', tag);
  for (const [key, value] of Object.entries(attrs)) element.setAttribute(key, String(value));
  return element;
}

const ease = (t: number) => (1 - Math.cos(Math.PI * Math.max(0, Math.min(1, t)))) / 2;

function prepareAnimation(svg: SVGSVGElement, title: HTMLElement, dots: HTMLElement[]) {
  const mark = svg.querySelector<SVGGElement>('#mark')!;
  const defs = svg.querySelector('defs')!;
  const sphere = svg.querySelector<SVGCircleElement>('#sphere')!;
  const island = svg.querySelector<SVGPathElement>('#island')!;
  const tide = svg.querySelector<SVGPathElement>('#tide')!;
  const glow = svg.querySelector<SVGCircleElement>('#core-glow')!;
  const back = svg.querySelector<SVGPathElement>('#orbit-back')!;
  const front = svg.querySelector<SVGPathElement>('#orbit-front')!;
  const gap = svg.querySelector<SVGPathElement>('#orbit-gap')!;
  const rx = Number(mark.dataset.orbitRx);
  const ry = Number(mark.dataset.orbitRy);
  const offset = Number(mark.dataset.orbitOffset);
  const rotation = Number(mark.dataset.orbitRotation);
  const c = Math.cos(rotation * Math.PI / 180);
  const s = Math.sin(rotation * Math.PI / 180);

  function point(t: number) {
    const u = rx * Math.cos(t);
    const v = ry * Math.sin(t) + offset;
    return [c * u - s * v, s * u + c * v];
  }

  const arc = (t: number) => ` A${rx} ${ry} ${rotation} 0 1 ${point(t).join(' ')}`;
  const half = (t: number) => `M${point(t).join(' ')}${arc(t + TAU / 4)}${arc(t + TAU / 2)}`;

  // 在长轴两端切换前后层，此处节点和彗尾都在球面轮廓外。
  back.setAttribute('d', half(Math.PI));
  front.setAttribute('d', half(0));
  gap.setAttribute('d', half(0));
  back.setAttribute('stroke-width', '8');
  front.setAttribute('stroke-width', '8');
  const clip = svgElement('clipPath', { id: 'globe-edge' });
  clip.append(svgElement('circle', { r: sphere.r.baseVal.value + 5 }));
  defs.append(clip);
  gap.setAttribute('clip-path', 'url(#globe-edge)');
  const far = svgElement('g', { id: 'relays-back' });
  const near = svgElement('g', { id: 'relays-front' });
  mark.insertBefore(far, sphere);
  mark.append(near);

  const paths = [back, front, gap, sphere].map(path => {
    const length = path.getTotalLength();
    path.style.strokeDasharray = String(length);
    return { path, length };
  });

  const relays = Array.from(svg.querySelectorAll<SVGGElement>('.relay'), (node, i) => {
    const x = Number(node.dataset.x);
    const y = Number(node.dataset.y);
    const origin = Math.atan2((c * y - s * x - offset) / ry, (c * x + s * y) / rx);
    const id = `comet-${i}`;
    const gradient = svgElement('linearGradient', { id, gradientUnits: 'userSpaceOnUse' });
    for (const [at, color, opacity] of [
      [0, '#83bcff', 0], [0.26, '#93d5ff', 0.34], [0.55, '#ccedff', 0.88],
      [0.82, '#f1fbff', 1], [1, '#ffffff', 1],
    ]) {
      gradient.append(svgElement('stop', { offset: at, 'stop-color': color, 'stop-opacity': opacity }));
    }
    defs.append(gradient);
    const tail = svgElement('path', {
      class: 'tail', fill: 'none', stroke: `url(#${id})`, 'stroke-linecap': 'butt',
    });
    const group = svgElement('g');
    group.append(tail, node);

    return (phase: number, reveal: number) => {
      const t = origin + phase;
      const z = Math.sin(t);
      const layer = z >= 0 ? near : far;
      if (group.parentNode !== layer) layer.append(group);
      const [px, py] = point(t);
      const size = (0.9 + 0.2 * z) * (0.55 + 0.45 * reveal);
      // 原稿的圆心是绝对坐标，缩放后将锚点平移到当前椭圆位置。
      node.setAttribute('transform', `matrix(${size} 0 0 ${size} ${px - x * size} ${py - y * size})`);
      group.style.opacity = String(reveal * (0.87 + 0.13 * z));
      const [tx, ty] = point(t - 0.66);
      gradient.setAttribute('x1', String(tx));
      gradient.setAttribute('y1', String(ty));
      gradient.setAttribute('x2', String(px));
      gradient.setAttribute('y2', String(py));
      tail.setAttribute('d', `M${tx} ${ty}${arc(t)}`);
      tail.setAttribute('stroke-width', String(7.4 * size));
      tail.style.opacity = String(reveal);
    };
  });

  let opening = true;
  return (ms: number) => {
    if (opening) {
      const draw = ease((ms + 115) / 1160);
      for (const { path, length } of paths) {
        path.style.strokeDashoffset = String((path === back ? 1 : -1) * length * (1 - draw));
      }
      sphere.style.fillOpacity = String(0.2 + 0.8 * ease(ms / 940));
      island.style.opacity = String(ease((ms - 525) / 670));
      tide.style.opacity = String(ease((ms - 660) / 605));
      title.style.opacity = String(0.52 + 0.48 * ease((ms - 250) / 870));
      if (ms >= 1265) {
        for (const { path } of paths) {
          path.style.strokeDasharray = '';
          path.style.strokeDashoffset = '';
        }
        opening = false;
      }
    }
    const phase = TAU * (Math.max(0, ms - 1060) % 6000) / 6000;
    const reveal = ease((ms - 860) / 510);
    for (const move of relays) move(phase, reveal);
    const breath = (1 - Math.cos(TAU * ms / 4000)) / 2;
    glow.style.opacity = String(ease((ms - 455) / 700) * (0.5 + 0.5 * breath));
    dots.forEach((dot, i) => {
      const pulse = Math.sin(TAU * ms / 1500 - i * TAU / 3);
      dot.style.transform = `translateY(${-3.6 * pulse}px)`;
      dot.style.opacity = String(0.64 + 0.36 * pulse);
    });
  };
}

export function SplashOverlay({ onFinish }: { onFinish: () => void }) {
  const overlay = useRef<HTMLDivElement>(null);
  const logo = useRef<HTMLDivElement>(null);
  const title = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    // 刷新发生在过场中途也算访问过。两种存储分别处理，避免一个受限影响另一个。
    for (const key of stores) {
      try {
        window[key].setItem(SEEN, '1');
      } catch {
        // 禁用存储的浏览器仍可进入应用。
      }
    }

    const root = overlay.current!;
    const host = logo.current!;
    const reduced = window.matchMedia('(prefers-reduced-motion: reduce)');
    const start = performance.now();
    let frame = 0;
    let fadeTimer: number;
    let finishTimer: number;

    function play() {
      cancelAnimationFrame(frame);
      clearTimeout(fadeTimer);
      clearTimeout(finishTimer);
      // 仅使用构建时导入的本地品牌资产，动态 SVG 子树由此 effect 独占。
      host.innerHTML = markSvg;
      if (!reduced.matches) {
        const dots = Array.from(root.querySelectorAll<HTMLElement>('.cm-splash-wave i'));
        const draw = prepareAnimation(host.querySelector('svg')!, title.current!, dots);
        const tick = (now: number) => {
          draw(Math.max(0, now - start));
          frame = requestAnimationFrame(tick);
        };
        tick(performance.now());
      }
      const remaining = Math.max(0, (reduced.matches ? 1000 : 2700) - (performance.now() - start));
      fadeTimer = window.setTimeout(() => {
        root.style.opacity = '0';
        finishTimer = window.setTimeout(onFinish, FADE_MS);
      }, remaining);
    }

    play();
    reduced.addEventListener('change', play);
    return () => {
      reduced.removeEventListener('change', play);
      cancelAnimationFrame(frame);
      clearTimeout(fadeTimer);
      clearTimeout(finishTimer);
    };
  }, [onFinish]);

  return (
    <div ref={overlay} role="img" aria-label="连屿 IsleMesh" className="cm-splash"
      style={{ transition: `opacity ${FADE_MS}ms ease-out` }}>
      <div ref={logo} aria-hidden="true" />
      <div ref={title} className="cm-splash-name" aria-hidden="true">
        连屿 <span lang="en">IsleMesh</span>
      </div>
      <div className="cm-splash-wave" aria-hidden="true"><i /><i /><i /></div>
    </div>
  );
}
