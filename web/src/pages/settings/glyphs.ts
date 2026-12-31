/** Line drawings for the settings, as SVG paths in a 24 by 24 box. Draw them with Icon. */
export const drawings = {
  backup: 'M4 4h16v5H4zM5.5 9v11h13V9M10 13h4',
  folder: 'M3 6a2 2 0 0 1 2-2h4l2 3h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z',
  forward: 'M9 5l7 7-7 7',
  groups: 'M4 4h7v7H4zM13 4h7v7h-7zM4 13h7v7H4zM13 13h7v7h-7z',
  key: 'M8 11a4 4 0 1 0 0 8 4 4 0 0 0 0-8M11 12l8-8M16 7l3 3M14 9l2 2',
  phone: 'M7 3h10v18H7zM11 18h2',
  lock: 'M6 11h12v9H6zM8.5 11V8a3.5 3.5 0 0 1 7 0v3',
  skipped: 'M12 3.5a8.5 8.5 0 1 0 0 17 8.5 8.5 0 0 0 0-17M8 12h8',
  up: 'M12 19V6M6 12l6-6 6 6',
} as const;
