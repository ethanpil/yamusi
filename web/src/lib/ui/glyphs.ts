/** Line drawings for controls, as SVG paths in a 24 by 24 box. Draw them with Icon. */
export const glyphs = {
  album: 'M12 3.5a8.5 8.5 0 1 0 0 17 8.5 8.5 0 0 0 0-17M12 9.5a2.5 2.5 0 1 0 0 5 2.5 2.5 0 0 0 0-5',
  announcement: 'M4 10v4h3l9 5V5l-9 5zM8 14.5V20h3v-4M19 9.5a4 4 0 0 1 0 5',
  artist: 'M12 4a4 4 0 1 0 0 8 4 4 0 0 0 0-8M4 20.5c.5-4 3.5-6 8-6s7.5 2 8 6',
  back: 'M15 5l-7 7 7 7',
  check: 'M5 12.5l5 5L20 6.5',
  close: 'M6 6l12 12M18 6L6 18',
  down: 'M5 9l7 7 7-7',
  grip: 'M5 9h14M5 15h14',
  folder: 'M3 6a2 2 0 0 1 2-2h4l2 3h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z',
  forward: 'M9 5l7 7-7 7',
  heart: 'M12 20C5 15 3 12 3 8.5a4.5 4.5 0 0 1 9-1 4.5 4.5 0 0 1 9 1c0 3.5-2 6.5-9 11.5z',
  inputs: 'M8 3v5M16 3v5M5 8h14v3a7 7 0 0 1-14 0zM12 18v3',
  listen: 'M4 15v-2a8 8 0 0 1 16 0v2M4 14h3v6.5H5.5a1.5 1.5 0 0 1-1.5-1.5zM20 14h-3v6.5h1.5a1.5 1.5 0 0 0 1.5-1.5z',
  microphone: 'M12 3a3 3 0 0 0-3 3v5a3 3 0 0 0 6 0V6a3 3 0 0 0-3-3M6 11a6 6 0 0 0 12 0M12 17v4',
  more: 'M12 4.5a.5.5 0 1 0 0 1 .5.5 0 0 0 0-1M12 11.5a.5.5 0 1 0 0 1 .5.5 0 0 0 0-1M12 18.5a.5.5 0 1 0 0 1 .5.5 0 0 0 0-1',
  genre: 'M4 4h8l8.5 8.5-8 8L4 12zM8 8v.1',
  mute: 'M4 9.5v5h4l5 4v-13l-5 4zM17 9.5l5 5M22 9.5l-5 5',
  plus: 'M12 5v14M5 12h14',
  power: 'M12 3v9M7 6.5a8 8 0 1 0 10 0',
  queue: 'M4 6h16M4 12h10M4 18h10M18 11v7M18 11l3 1.5',
  repeat: 'M4 11V9a3 3 0 0 1 3-3h12M16 3l3 3-3 3M20 13v2a3 3 0 0 1-3 3H5M8 21l-3-3 3-3',
  repeatOne:
    'M4 11V9a3 3 0 0 1 3-3h12M16 3l3 3-3 3M20 13v2a3 3 0 0 1-3 3H5M8 21l-3-3 3-3M11 10.5l1.5-1v5',
  radio: 'M3 9h18v11H3zM7 9l10-6M15.5 12.5a2 2 0 1 0 0 4 2 2 0 0 0 0-4M6.5 13h4M6.5 16h4',
  scene: 'M4 5h7v7H4zM15 5h5v4h-5zM15 13h5v6h-5zM4 16h7v3H4z',
  search: 'M11 4a7 7 0 1 0 0 14 7 7 0 0 0 0-14M16 16l5 5',
  shuffle: 'M3 6h3c5 0 7 12 12 12h3M3 18h3c2 0 3.5-2 4.7-4.3M13.5 9c1.2-1.800 2.600-3 4.5-3h3M18 3l3 3-3 3M18 15l3 3-3 3',
  song: 'M9 18V5l11-2v13M9 18a3 2.5 0 1 1-6 0 3 2.5 0 0 1 6 0M20 16a3 2.5 0 1 1-6 0 3 2.5 0 0 1 6 0',
  sleep: 'M12 4a8.5 8.5 0 1 0 0 17 8.5 8.5 0 0 0 0-17M12 8v5l3 2M9 1.5h6',
  sound: 'M6 4v5M6 13v7M12 4v10M12 18v2M18 4v2M18 10v10M3.5 11h5M9.5 16h5M15.5 8h5',
  volume: 'M4 9.5v5h4l5 4v-13l-5 4zM17 8.5c2 2 2 5 0 7',
  warning: 'M12 3.5L2.5 20h19zM12 10v4.5M12 17.2v.1',
} as const;

/** Filled shapes for playback, for Icon with solid. */
export const solids = {
  next: 'M5 5l10 7-10 7zM17 5h2.5v14H17z',
  pause: 'M6 4h4v16H6zM14 4h4v16h-4z',
  play: 'M7 4l13 8-13 8z',
  previous: 'M19 5L9 12l10 7zM4.5 5H7v14H4.5z',
  stop: 'M6 6h12v12H6z',
} as const;
