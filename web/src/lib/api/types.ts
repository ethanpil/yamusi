/** Short names for the types in the API. */
import type { components } from './schema';

type Schemas = components['schemas'];

export type Album = Schemas['Album'];
export type AlbumDetail = Schemas['AlbumDetail'];
export type Announcement = Schemas['Announcement'];
export type AnnounceOutcome = Schemas['AnnounceOutcome'];
export type Artist = Schemas['Artist'];
export type ArtistDetail = Schemas['ArtistDetail'];
export type BackupCopy = Schemas['BackupCopy'];
export type FoundStation = Schemas['FoundStation'];
export type Folder = Schemas['Folder'];
export type FoundFolder = Schemas['FoundFolder'];
export type FolderDetail = Schemas['FolderDetail'];
export type Genre = Schemas['Genre'];
export type Group = Schemas['Group'];
/** The built-in icons of groups and receivers. Their names are also what people see. */
export type IconName = Schemas['GroupInput']['icon'];
export type Input = Schemas['Input'];
export type Letter = Schemas['Letter'];
export type Notice = Schemas['Notice'];
export type NowPlaying = Schemas['NowPlaying'];
export type Outcome = Schemas['Outcome'];
export type PlayItem = Schemas['PlayItem'];
export type PlayMode = Schemas['PlayInput']['mode'];
export type Playlist = Schemas['Playlist'];
export type PlaylistImport = Schemas['PlaylistImport'];
export type QueueInfo = Schemas['QueueInfo'];
export type QueueItem = Schemas['QueueItem'];
export type Receiver = Schemas['Receiver'];
export type ReceiverTest = Schemas['ReceiverTest'];
export type RestoreResult = Schemas['RestoreResult'];
export type Resumable = Schemas['Resumable'];
export type ScanProgress = Schemas['ScanProgress'];
export type Scene = Schemas['Scene'];
export type SceneDraft = Schemas['SceneDraft'];
export type SceneInput = Schemas['SceneInput'];
export type SceneZone = Schemas['SceneZone'];
export type Schedule = Schemas['Schedule'];
export type SchedulePlan = Schemas['SchedulePlan'];
export type SearchResult = Schemas['SearchResult'];
export type FoundInput = Schemas['FoundInput'];
export type Settings = Schemas['Settings'];
/** A music folder. */
export type Source = Schemas['Source'];
export type SoundControl = Schemas['SoundControl'];
export type State = Schemas['State'];
export type Station = Schemas['Station'];
export type Stream = Schemas['Stream'];
export type TestResult = Schemas['TestResult'];
/** What every page needs to know about a receiver test. */
export type TestState = Schemas['TestState'];
export type Track = Schemas['Track'];
export type TunerState = Schemas['TunerState'];
/** A file in a music folder that yamusi couldn't read. */
export type UnreadableSong = Schemas['UnreadableSong'];
export type Weekday = NonNullable<SchedulePlan['weekdays']>[number];
export type Zone = Schemas['Zone'];
export type ZonePatch = Schemas['ZonePatch'];

/** One page of a list, as every list route returns it. */
export interface PageOf<T> {
  items: T[];
  total: number;
}
