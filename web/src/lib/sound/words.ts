import type { SoundControl } from '../api/types';

export type SoundValue = boolean | number | string;

/** The value of a slider in words, such as "+3" or, for the balance, "2 left". */
export function spoken({ id, min }: Pick<SoundControl, 'id' | 'min'>, value: number): string {
  if (id === 'balance') {
    if (!value) return 'Center';
    return `${Math.abs(value)} ${value < 0 ? 'left' : 'right'}`;
  }
  return min < 0 && value > 0 ? `+${value}` : String(value).replace('-', '−');
}
