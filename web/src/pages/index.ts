import type { Component } from 'svelte';
import { testPage } from '$lib/receiverTest';
import { match, type Params } from '$lib/router.svelte';
import { glyphs } from '$lib/ui/glyphs';
import type { NavItem } from '$lib/ui/Shell.svelte';
import Announcements from './announcements/Announcements.svelte';
import Home from './home/Home.svelte';
import Inputs from './inputs/Inputs.svelte';
import Album from './library/Album.svelte';
import Albums from './library/Albums.svelte';
import Artist from './library/Artist.svelte';
import Artists from './library/Artists.svelte';
import Folder from './library/Folder.svelte';
import Folders from './library/Folders.svelte';
import Genre from './library/Genre.svelte';
import Genres from './library/Genres.svelte';
import Songs from './library/Songs.svelte';
import Playlist from './playlists/Playlist.svelte';
import Playlists from './playlists/Playlists.svelte';
import Queue from './queue/Queue.svelte';
import FindStations from './radio/FindStations.svelte';
import Stations from './radio/Stations.svelte';
import Tuner from './radio/Tuner.svelte';
import Scenes from './scenes/Scenes.svelte';
import Schedules from './schedules/Schedules.svelte';
import Search from './search/Search.svelte';
import Backup from './settings/Backup.svelte';
import Groups from './settings/Groups.svelte';
import MusicFolders from './settings/MusicFolders.svelte';
import Password from './settings/Password.svelte';
import Receiver from './settings/Receiver.svelte';
import ReceiverTest from './settings/ReceiverTest.svelte';
import Receivers from './settings/Receivers.svelte';
import Settings from './settings/Settings.svelte';
import Tokens from './settings/Tokens.svelte';
import UnreadableSongs from './settings/UnreadableSongs.svelte';

/**
 * A page gets the named parts of its address as the params prop, if it wants them. TypeScript can't
 * say "or no props at all", so this takes any component.
 */
type PageComponent = Component<any>;

export interface Page {
  /** The address, such as /albums/:id. */
  path: string;
  component: PageComponent;
}

/** Every page. */
export const pages: Page[] = [
  { path: '/', component: Home },
  { path: '/library/albums', component: Albums },
  { path: '/library/artists', component: Artists },
  { path: '/library/songs', component: Songs },
  { path: '/library/genres', component: Genres },
  { path: '/library/folders', component: Folders },
  { path: '/albums/:id', component: Album },
  { path: '/artists/:id', component: Artist },
  { path: '/genres/:id', component: Genre },
  { path: '/folders/:id', component: Folder },
  { path: '/radio', component: Stations },
  { path: '/radio/search', component: FindStations },
  { path: '/radio/tuner', component: Tuner },
  { path: '/inputs', component: Inputs },
  { path: '/search', component: Search },
  { path: '/playlists', component: Playlists },
  { path: '/playlists/:id', component: Playlist },
  { path: '/queue', component: Queue },
  { path: '/announcements', component: Announcements },
  { path: '/scenes', component: Scenes },
  { path: '/schedules', component: Schedules },
  { path: '/settings', component: Settings },
  { path: '/settings/receivers', component: Receivers },
  { path: testPage, component: ReceiverTest }, // Before the next one, which would match, too.
  { path: '/settings/receivers/:id', component: Receiver },
  { path: '/settings/groups', component: Groups },
  { path: '/settings/folders', component: MusicFolders },
  { path: '/settings/folders/unreadable', component: UnreadableSongs },
  { path: '/settings/backup', component: Backup },
  { path: '/settings/password', component: Password },
  { path: '/settings/tokens', component: Tokens },
];

/** Addresses that lead to another page. */
export const redirects: Record<string, string> = {
  '/library': '/library/albums',
  '/favorites': '/playlists/favorites',
};

/**
 * The navigation. Favorites is one of the playlists. The queue opens from the player bar, and the search has its
 * field above every page, except on phones. Those have room for five pages. The others are in the menu, each by its
 * name, because a page that holds several would need a name that explains nothing.
 */
export const nav: NavItem[] = [
  { label: 'Home', href: '/' },
  { label: 'Library', href: '/library', also: ['/albums', '/artists', '/genres', '/folders'] },
  { label: 'Playlists', href: '/playlists' },
  { label: 'Radio', href: '/radio' },
  { label: 'Inputs', href: '/inputs', more: true },
  { label: 'Search', href: '/search', phone: true, icon: glyphs.search },
  { label: 'Scenes', href: '/scenes', more: true },
  { label: 'Schedules', href: '/schedules', more: true },
  { label: 'Announcements', href: '/announcements', more: true },
  { label: 'Settings', href: '/settings', more: true },
];

export function findPage(path: string): { page: Page; params: Params } | null {
  for (const page of pages) {
    const params = match(page.path, path);
    if (params) return { page, params };
  }
  return null;
}
