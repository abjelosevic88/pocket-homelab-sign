// The editor's and signing page's own small icons (24×24, stroke).
const P: Record<string, string> = {
  signature: 'M3 17c2.5-.5 4-6 5.5-9.5S11 4 11.5 6.5 9 15 10.5 16.5 14 11 15 10.5s.5 4 2 4.5 2.5-1.5 3.5-2M3 21h18',
  initials: 'M5 18V6l5 12V6M14 6h5M16.5 6v12M3 21h18',
  user: 'M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8ZM4 21c1.5-4 4.5-6 8-6s6.5 2 8 6',
  calendar: 'M4 6h16v14H4zM4 10h16M9 3v4M15 3v4',
  text: 'M5 6h14M12 6v13M9 19h6',
  checkbox: 'M4 4h16v16H4zM8 12l3 3 5-6',
  mail: 'M3 6h18v12H3zM3 7l9 6 9-6',
  building: 'M5 21V4h10v17M15 9h4v12M8 8h1M11 8h1M8 12h1M11 12h1M8 16h1M11 16h1M3 21h18',
  badge: 'M4 7h16v12H4zM9 7V5h6v2M8 12h8M8 15h5',
  x: 'M6 6l12 12M18 6 6 18',
  plus: 'M12 5v14M5 12h14',
  trash: 'M4 7h16M10 11v6M14 11v6M6 7l1 13h10l1-13M9 7V4h6v3',
  copy: 'M8 8h12v12H8zM4 16V4h12',
  back: 'M15 18l-6-6 6-6',
  up: 'M6 15l6-6 6 6',
  down: 'M6 9l6 6 6-6',
  check: 'M5 12.5l4.5 4.5L19 7',
  send: 'M4 12 20 4l-6 16-3-7-7-1Z',
  wand: 'M5 19 15 9M14 4v3M19 9h-3M17.5 5.5l-2 2M9 4.5 10 6M19.5 14 18 13',
  sparkle: 'M9.9 4.6 11 8l3.4 1.1L11 10.2 9.9 13.6 8.8 10.2 5.4 9.1 8.8 8ZM17 3v3M15.5 4.5h3M17.5 14.5v4M15.5 16.5h4',
  lock: 'M6 11h12v10H6zM8 11V7a4 4 0 0 1 8 0v4',
  pen: 'M4 20l1-4L16 5l3 3L8 19l-4 1ZM14 7l3 3',
  undo: 'M9 14 4 9l5-5M4 9h10a6 6 0 0 1 0 12h-3',
  eraser: 'M4 16 14 6l6 6-8 8H8l-4-4ZM12 20h8',
  upload: 'M12 16V4M7 9l5-5 5 5M4 20h16',
  download: 'M12 4v12M7 11l5 5 5-5M4 20h16',
  link: 'M10 14a4 4 0 0 0 5.66 0l3-3a4 4 0 0 0-5.66-5.66l-1 1M14 10a4 4 0 0 0-5.66 0l-3 3a4 4 0 0 0 5.66 5.66l1-1',
  people: 'M9 11a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7ZM2.5 20c1-3.5 3.5-5 6.5-5s5.5 1.5 6.5 5M16 4.5a3.5 3.5 0 0 1 0 6.5M18 15c2 .6 3 2.2 3.5 5',
  boxes: 'M4 4h7v7H4zM13 4h7v7h-7zM4 13h7v7H4zM13 16.5h7M16.5 13v7',
  pages: 'M7 3h8l4 4v14H7zM15 3v4h4M3 7v14h4',
  more: 'M5 12h.01M12 12h.01M19 12h.01',
  dup: 'M9 9h11v11H9zM5 15H4V4h11v1',
  alert: 'M12 9v4M12 17h.01M10.3 3.9 2.4 18a2 2 0 0 0 1.7 3h15.8a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0Z',
  info: 'M12 8h.01M11 12h1v5h1M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18Z',
  shield: 'M12 3 4 6v6c0 5 3.5 8 8 9 4.5-1 8-4 8-9V6l-8-3ZM9 12l2 2 4-4',
  menu: 'M4 7h16M4 12h16M4 17h16',
  eye: 'M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12ZM12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6Z',
  flag: 'M5 21V4M5 4h11l-2 4 2 4H5',
  grip: 'M9 6h.01M15 6h.01M9 12h.01M15 12h.01M9 18h.01M15 18h.01',
}

export function Glyph({ name, size = 16, className = '', strokeWidth = 1.8, title }: { name: string; size?: number; className?: string; strokeWidth?: number; title?: string }) {
  const d = P[name] || P.info!
  return (
    <svg className={`glyph ${className}`} width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={strokeWidth} strokeLinecap="round" strokeLinejoin="round" aria-hidden={title ? undefined : true} role={title ? 'img' : undefined}>
      {title && <title>{title}</title>}
      <path d={d} />
    </svg>
  )
}
