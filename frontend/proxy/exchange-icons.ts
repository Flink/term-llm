import { el } from './dom';

const SVG_NS = 'http://www.w3.org/2000/svg';

const ICON_PATHS = {
  key: 'M14 12a5 5 0 1 0-2-2L3 19v3h4v-3h3v-3h2z M17 6h.01',
  swap: 'M3 7h17m-4-4 4 4-4 4M21 17H4m4 4-4-4 4-4',
  token: 'M12 2 3 6v6q0 6 9 10 9-4 9-10V6z M8 12l3 3 5-6',
  arrow: 'M2 12h19m-5-5 5 5-5 5',
  chevron: 'm9 6 6 6-6 6',
  server:
    'M4 3h16q1 0 1 1v5q0 1-1 1H4q-1 0-1-1V4q0-1 1-1Zm0 11h16q1 0 1 1v5q0 1-1 1H4q-1 0-1-1v-5q0-1 1-1ZM7 6.5h.01M7 17.5h.01',
  tick: 'M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M7.5 12l3 3 6-6',
  alert:
    'M12 9v4M12 17h.01M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0Z',
  file: 'M5 3h9l5 5v13H5z M14 3v6h5 M9 13h6M9 17h4',
  clock: 'M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0 M12 6v6l4 2',
  plus: 'M5 12h14M12 5v14',
  lock: 'M5 10h14v11H5z M8 10V7a4 4 0 0 1 8 0v3 M12 14v3',
} as const;

export type ExchangeIconName = keyof typeof ICON_PATHS;

export function exchangeIcon(name: ExchangeIconName, size = 18): SVGSVGElement {
  const svg = document.createElementNS(SVG_NS, 'svg');
  const path = document.createElementNS(SVG_NS, 'path');
  const attrs: Record<string, string> = {
    viewBox: '0 0 24 24',
    width: String(size),
    height: String(size),
    fill: 'none',
    stroke: 'currentColor',
    'stroke-width': '1.7',
    'stroke-linecap': 'round',
    'stroke-linejoin': 'round',
    'aria-hidden': 'true',
  };
  for (const [key, value] of Object.entries(attrs)) svg.setAttribute(key, value);
  path.setAttribute('d', ICON_PATHS[name]);
  svg.append(path);
  return svg;
}

export function exchangeGlyph(
  name: ExchangeIconName,
  tone: '' | 'good' | 'bad' = '',
): HTMLDivElement {
  const node = el('div');
  node.className = tone ? `exchange-glyph exchange-glyph-${tone}` : 'exchange-glyph';
  node.append(exchangeIcon(name, 19));
  return node;
}
