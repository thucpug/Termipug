import { DISTRO_PATHS } from './distro-icons';
import { t } from './i18n.svelte';

export interface Distro {
  id: string;
  name: string;
  path: string;
  /** Tile behind the white logo on cards. */
  bg: string;
  /** Logo colour on the dark tab bar. */
  tab: string;
}

// [id from Go, display name, icon slug, tile colour, tab colour]
const TABLE: [string, string, string, string, string][] = [
  ['ubuntu', 'Ubuntu', 'ubuntu', '#D9480F', '#F0764A'],
  ['debian', 'Debian', 'debian', '#B01E4B', '#E0567A'],
  ['almalinux', 'AlmaLinux', 'almalinux', '#14507A', '#5CA3D6'],
  ['rocky', 'Rocky Linux', 'rockylinux', '#0B7F59', '#3FBF8F'],
  ['centos', 'CentOS', 'centos', '#5B3F8C', '#A98BDB'],
  ['rhel', 'Red Hat', 'redhat', '#A3191F', '#EE6A6F'],
  ['fedora', 'Fedora', 'fedora', '#294172', '#7E9FDD'],
  ['opensuse', 'openSUSE', 'opensuse', '#3E7A1E', '#8CCB5E'],
  ['suse', 'SUSE', 'suse', '#1D7550', '#4CC28C'],
  ['arch', 'Arch Linux', 'archlinux', '#11679A', '#4FB0E3'],
  ['alpine', 'Alpine Linux', 'alpinelinux', '#0D597F', '#4FA6CF'],
  ['kali', 'Kali Linux', 'kalilinux', '#2E5A78', '#7FAED0'],
  ['amazon', 'Amazon Linux', 'amazon', '#9A5A00', '#F0A640'],
  ['oracle', 'Oracle Linux', 'oracle', '#A8352A', '#EC7A6C'],
  ['cloudlinux', 'CloudLinux', 'cloudlinux', '#155B8C', '#62A9DC'],
  ['linuxmint', 'Linux Mint', 'linuxmint', '#4A7A1D', '#95CF5C'],
  ['gentoo', 'Gentoo', 'gentoo', '#54487A', '#A79BD3'],
  ['nixos', 'NixOS', 'nixos', '#3C5D9E', '#86A7E6'],
  ['freebsd', 'FreeBSD', 'freebsd', '#9E2420', '#E86560'],
  ['linux', 'Linux', 'linux', '#4A4E58', '#B4B6BD'],
];

const MAP = new Map<string, Distro>(
  TABLE.map(([id, name, slug, bg, tab]) => [id, { id, name, path: DISTRO_PATHS[slug], bg, tab }]),
);

/** Hosts with this OS open with Remote Desktop, all others with SSH. */
export const WINDOWS = 'windows';
export const RDP_PORT = 3389;

export function isRdp(h: { os: string } | undefined): boolean {
  return h?.os === WINDOWS;
}

MAP.set(WINDOWS, {
  id: WINDOWS,
  name: 'Windows',
  path: 'M2.5 2.5h9v9h-9zM12.5 2.5h9v9h-9zM2.5 12.5h9v9h-9zM12.5 12.5h9v9h-9z',
  bg: '#0F5FA8',
  tab: '#5FB0F0',
});

const UNKNOWN: Distro = {
  ...MAP.get('linux')!,
  id: '',
  get name() {
    return t('Linux chưa nhận diện');
  },
};

export function distro(id: string | undefined | null): Distro {
  return (id && MAP.get(id)) || UNKNOWN;
}

/** Choices for the "Logo" select in the host form: SSH hosts only. */
export const DISTRO_CHOICES: { id: string; name: string }[] = TABLE.map(([id, name]) => ({ id, name }));
