import type { IconName } from './api/types';

/**
 * The built-in icons for groups and receivers, as SVG paths for Icon. The server knows the same
 * names, in internal/model/icons.go. People see them, too.
 */
export const icons: Record<IconName, string> = {
  Living:
    'M5 11V8a3 3 0 0 1 3-3h8a3 3 0 0 1 3 3v3M3 12a2 2 0 0 1 4 0v3h10v-3a2 2 0 0 1 4 0v6H3zM6 18v2M18 18v2',
  Kitchen: 'M5 10h14v7a3 3 0 0 1-3 3H8a3 3 0 0 1-3-3zM2 11h3M19 11h3M9 3v3M12 3v3M15 3v3',
  Dining: 'M7 3v18M4 3v4a3 3 0 0 0 6 0V3M17 3c-3 2-3 8 0 10M17 3v18',
  Master:
    'M3 19v-6a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v6M3 16h18M5 11V7a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2v4M7 11V9h4v2M13 11V9h4v2',
  Bedroom:
    'M3 19V7M3 15h18v4M21 15v-2a3 3 0 0 0-3-3h-8v5M6.5 9.5a1.5 1.5 0 1 0 0 3 1.5 1.5 0 0 0 0-3',
  Baby: 'M10.5 3h3v3h-3zM8 6h8v3H8zM8 9v10a2 2 0 0 0 2 2h4a2 2 0 0 0 2-2V9M12.5 13H16M12.5 16H16',
  Kids:
    'M12 7.5a6.5 6.5 0 1 0 0 13 6.5 6.5 0 0 0 0-13M7 9.5a2.5 2.5 0 1 1 2.5-3.5M17 9.5a2.5 2.5 0 1 0-2.5-3.5M9.5 13v.5M14.5 13v.5M10.5 16.5a2 2 0 0 0 3 0',
  Boys: 'M6 11a6 6 0 0 1 12 0M3 11h18M7 11v3a5 5 0 0 0 10 0v-3M10 14v.5M14 14v.5',
  Girls:
    'M12 6a6 6 0 1 0 0 12 6 6 0 0 0 0-12M6.5 9c-3-1-4.5 2-3.5 6M17.5 9c3-1 4.5 2 3.5 6M6.5 10c4 1 7-.5 8.5-3.3M10 13v.5M14 13v.5M10.5 15.5a2 2 0 0 0 3 0',
  Bath: 'M3 12h18v2a5 5 0 0 1-5 5H8a5 5 0 0 1-5-5zM6 12V6a2 2 0 0 1 4 0M7 19l-1 2M17 19l1 2',
  Laundry: 'M5 3h14v18H5zM5 7h14M12 10a4 4 0 1 0 0 8 4 4 0 0 0 0-8M8 5v.1',
  Hallway: 'M6 21V3h12v18M3 21h18M14.5 12v.5',
  Basement: 'M3 4h5v5h5v5h5v6h3',
  Garage: 'M4 16v-4l2-5h12l2 5v4zM4 12h16M6 16v3M18 16v3M7.5 14v.1M16.5 14v.1',
  Gym: 'M7 7v10M4 9v6M17 7v10M20 9v6M7 12h10',
  'TV room': 'M3 5h18v12H3zM8 21h8M12 17v4',
  Games:
    'M7 7h10a4 4 0 0 1 4 4l.5 5a2 2 0 0 1-4 1l-1.5-3H8l-1.5 3a2 2 0 0 1-4-1L3 11a4 4 0 0 1 4-4M8 9v3M6.5 10.5h3M15 10.5v.1M17.5 10.5v.1',
  Party: 'M12 3a5 6 0 1 0 0 12 5 6 0 0 0 0-12M12 15l-1.5 2h3zM12 17c2.5 2-2.5 3 0 5',
  Patio: 'M3 11a9 7 0 0 1 18 0zM12 4v17M8 21h8',
  Backyard: 'M12 3a5 5 0 0 0-4.5 7A4 4 0 0 0 9 17h6a4 4 0 0 0 1.5-7A5 5 0 0 0 12 3M12 11v10M8 21h8',
  Frontyard:
    'M4 20V8l2-3 2 3v12zM10 20V8l2-3 2 3v12zM16 20V8l2-3 2 3v12zM2 13h2M8 13h2M14 13h2M20 13h2',
  Office: 'M3 9h18M5 9v11M19 9v11M13 9v6h6M8 9V5h5v4',
  Meeting:
    'M8 11a3 3 0 1 0 0-6 3 3 0 0 0 0 6M16 11a3 3 0 1 0 0-6M2 19c0-4 3-5 6-5s6 1 6 5M17 14c3 0 5 1.5 5 5',
  Break: 'M5 8h12v6a5 5 0 0 1-5 5h-2a5 5 0 0 1-5-5zM17 9h2a2 2 0 0 1 0 5h-2M9 3v2M13 3v2',
  Receiver: 'M3 7h18v10H3zM6 17v2M18 17v2M7 12h4M16 10a2 2 0 1 0 0 4 2 2 0 0 0 0-4',
};

/** The icon of Everywhere. Nothing else can have it. */
export const home = 'M3 11l9-7 9 7M5 10v10h14V10M9 20v-6h6v6';

/** The icon with this name, or that of a receiver if a newer server knows more. */
export function iconPath(name: string): string {
  return name === 'Home' ? home : (icons[name as IconName] ?? icons.Receiver);
}
