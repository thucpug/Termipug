// Terminal colour schemes. Dracula and the ones after it use their
// projects' published palettes.

import { t } from './i18n.svelte';

export interface TermTheme {
  id: string;
  name: string;
  background: string;
  foreground: string;
  cursor: string;
  selection: string;
  /** black, red, green, yellow, blue, magenta, cyan, white */
  normal: readonly string[];
  bright: readonly string[];
}

const c = (s: string) => s.split(' ').map((x) => '#' + x);

export const THEMES: readonly TermTheme[] = [
  {
    id: '', name: 'Termipug', background: '#17181C', foreground: '#E4E3DF', cursor: '#E8B97A', selection: '#4A4E58',
    normal: c('2B2E35 F2A184 A9CF8B E8B97A 8FB4E8 D6A6E0 7CC4D8 E4E3DF'),
    bright: c('7A7F8B F7BBA5 C2E2A8 F3CF9C B1CDF2 E6C2EC A3DCEA F0EFEC'),
  },
  {
    id: 'green-dark', get name() { return t('Xanh lá tối'); }, background: '#151728', foreground: '#5EB268', cursor: '#5EB268', selection: '#2F4A45',
    normal: c('343851 E06C86 5EB268 D9B45F 5C9CE6 BF5C94 4FB8B8 C9D6CC'),
    bright: c('6B7195 F08AA0 7FD08A EBCB7C 82B6F2 D67FB0 78D2D2 F0F5F1'),
  },
  {
    id: 'dracula', name: 'Dracula', background: '#282A36', foreground: '#F8F8F2', cursor: '#F8F8F2', selection: '#44475A',
    normal: c('21222C FF5555 50FA7B F1FA8C BD93F9 FF79C6 8BE9FD F8F8F2'),
    bright: c('6272A4 FF6E6E 69FF94 FFFFA5 D6ACFF FF92DF A4FFFF FFFFFF'),
  },
  {
    id: 'one-dark', name: 'One Dark', background: '#282C34', foreground: '#ABB2BF', cursor: '#528BFF', selection: '#3E4451',
    normal: c('3F4451 E06C75 98C379 E5C07B 61AFEF C678DD 56B6C2 ABB2BF'),
    bright: c('7F848E E06C75 98C379 E5C07B 61AFEF C678DD 56B6C2 FFFFFF'),
  },
  {
    id: 'nord', name: 'Nord', background: '#2E3440', foreground: '#D8DEE9', cursor: '#D8DEE9', selection: '#434C5E',
    normal: c('3B4252 BF616A A3BE8C EBCB8B 81A1C1 B48EAD 88C0D0 E5E9F0'),
    bright: c('4C566A BF616A A3BE8C EBCB8B 81A1C1 B48EAD 8FBCBB ECEFF4'),
  },
  {
    id: 'tokyo-night', name: 'Tokyo Night', background: '#1A1B26', foreground: '#C0CAF5', cursor: '#C0CAF5', selection: '#33467C',
    normal: c('15161E F7768E 9ECE6A E0AF68 7AA2F7 BB9AF7 7DCFFF A9B1D6'),
    bright: c('414868 F7768E 9ECE6A E0AF68 7AA2F7 BB9AF7 7DCFFF C0CAF5'),
  },
  {
    id: 'catppuccin-mocha', name: 'Catppuccin Mocha', background: '#1E1E2E', foreground: '#CDD6F4', cursor: '#F5E0DC', selection: '#585B70',
    normal: c('45475A F38BA8 A6E3A1 F9E2AF 89B4FA F5C2E7 94E2D5 BAC2DE'),
    bright: c('585B70 F38BA8 A6E3A1 F9E2AF 89B4FA F5C2E7 94E2D5 A6ADC8'),
  },
];

/** An unknown id (from a newer version, say) gives our own scheme. */
export function themeOf(id: string | undefined): TermTheme {
  return THEMES.find((t) => t.id === (id ?? '')) ?? THEMES[0];
}
