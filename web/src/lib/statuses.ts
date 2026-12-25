// Engine statuses → Fret lexicon. Reference: docs/reference/statuses.md.

import { t, type Key } from './i18n/index.svelte.ts';

export type Status =
	| 'queued'
	| 'resolving'
	| 'waiting'
	| 'downloading'
	| 'retrying'
	| 'paused'
	| 'verifying'
	| 'extracting'
	| 'finished'
	| 'offline'
	| 'corrupted'
	| 'duplicate';

/** Stamp colour: concrete, signal yellow, customs (blue), notice (orange), delivered (green), return (red). */
export type Tone = 'dock' | 'transit' | 'customs' | 'notice' | 'ok' | 'ko';

const tones: Record<Status, Tone> = {
	queued: 'dock',
	resolving: 'transit',
	waiting: 'customs',
	downloading: 'transit',
	retrying: 'notice',
	paused: 'dock',
	verifying: 'transit',
	extracting: 'transit',
	finished: 'ok',
	offline: 'ko',
	corrupted: 'ko',
	duplicate: 'dock'
};

export const toneOf = (s: Status): Tone => tones[s];
/** Usual label of a status ("In transit"). */
export const statusLabel = (s: Status): string => t(`status.${s}` as Key);
/** Stamp text ("IN TRANSIT"). */
export const statusStamp = (s: Status): string => t(`stamp.${s}` as Key);

/** Columns of "The dock" screen. */
export type Stage = 'dock' | 'transit' | 'delivered' | 'unpacked' | 'returns';

export const stageIds: Stage[] = ['dock', 'transit', 'delivered', 'unpacked', 'returns'];
export const stageLabel = (s: Stage): string => t(`stage.${s}` as Key);

export function stageOf(f: { status: Status; unpacked?: boolean }): Stage {
	if (f.status === 'finished' && f.unpacked) return 'unpacked';
	switch (f.status) {
		case 'resolving':
		case 'waiting':
		case 'downloading':
		case 'verifying':
		case 'extracting':
			return 'transit';
		case 'finished':
			return 'delivered';
		case 'offline':
		case 'corrupted':
		case 'duplicate':
			return 'returns';
		default:
			return 'dock';
	}
}

/** Is the parcel on its way? */
export function isActive(s: Status): boolean {
	return s === 'resolving' || s === 'waiting' || s === 'downloading' || s === 'verifying';
}

type Carried = { clientId: number; forwarderId: number };

/** Is it in other hands than the dock's: a client, or a forwarder downloading a torrent? */
export const entrusted = (f: Carried): boolean => !!(f.clientId || f.forwarderId);

/** Is it at a dock door? An entrusted parcel travels without one. */
export const atDoor = (f: { status: Status } & Carried): boolean =>
	!entrusted(f) && isActive(f.status);

export const canPause = (s: Status) =>
	s === 'queued' || s === 'retrying' || s === 'waiting' || isActive(s);
export const canResume = (s: Status) =>
	s === 'paused' ||
	s === 'retrying' ||
	s === 'waiting' ||
	s === 'offline' ||
	s === 'corrupted' ||
	s === 'duplicate';

export type Priority = 'express' | 'standard' | 'night';

export const priorityIds: Priority[] = ['standard', 'express', 'night'];
export const priorityLabel = (p: Priority): string => t(`priority.${p}` as Key);
export const priorityHint = (p: Priority): string => t(`priority.${p}.hint` as Key);
