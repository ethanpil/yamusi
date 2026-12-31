// Opens the forms for schedules, scenes, groups, and receivers from anywhere. App shows them, so that a menu, the zone
// list, and the pages all use the same ones. The zone list goes away when a tablet turns, and its forms must not.
import { api, call } from './api/client';
import type { PlayItem, Scene, SceneDraft, Schedule } from './api/types';
import type { Entry } from './house.svelte';
import { toasts } from './toasts.svelte';

/** Something that a schedule or a scene can start. */
export interface Content {
  item?: PlayItem;
  /** Instead of the item. Only schedules have it. */
  sceneId?: string;
  /** The input of a receiver preset. Only known right after someone picked it. */
  input?: string;
  title: string;
  /** It was deleted. */
  missing?: boolean;
}

export interface ScheduleForm {
  /** What the form starts with. */
  from?: Schedule;
  /** The ID of the schedule to change. Without it, the form makes a new one. */
  id?: string;
  /** What a new one plays. */
  content?: Content;
}

export interface SceneForm {
  /** The scene to change. */
  scene?: Scene;
  /** What a new one starts with. */
  draft?: SceneDraft;
}

export interface EntryForm {
  /** The group or receiver to change. */
  entry?: Entry;
  /** The zones that a new group starts with. */
  zoneIds?: string[];
}

class Automation {
  /** The open forms, or null. */
  schedule = $state.raw<ScheduleForm | null>(null);
  scene = $state.raw<SceneForm | null>(null);
  entry = $state.raw<EntryForm | null>(null);
  #capturing = false;

  addSchedule(content?: Content): void {
    this.schedule = { content };
  }

  editSchedule(from: Schedule): void {
    this.schedule = { from, id: from.id };
  }

  /** A new schedule that starts as a copy. It's saved after people changed it, because two that are alike would overlap. */
  copySchedule(from: Schedule): void {
    this.schedule = { from };
  }

  addScene(): void {
    this.scene = {};
  }

  editScene(scene: Scene): void {
    this.scene = { scene };
  }

  /** Makes a scene of what these zones do now. */
  async captureScene(zoneIds: string[]): Promise<void> {
    if (this.#capturing) return;
    this.#capturing = true;
    try {
      const draft = await call(api.POST('/api/v1/scenes/capture', { body: { zoneIds } }));
      this.scene = { draft };
    } catch (error) {
      toasts.error(error);
    } finally {
      this.#capturing = false;
    }
  }
}

export const automation = new Automation();
