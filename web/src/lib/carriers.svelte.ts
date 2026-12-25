// Display names of the carriers ("googledrive" → "Google Drive"), loaded once from the server.
// A parcel's hoster is a plugin identifier, or a domain for direct links (shown as is).
import { api, type AccountView, type CarriersResponse } from '#lib/api.ts';

/** A forwarder account that can be given torrents. */
export interface TorrentForwarder {
	id: number;
	name: string;
}

let titles = $state<Record<string, string>>({});
let hosters = $state<{ name: string; title: string }[]>([]);
let forwarders = $state<TorrentForwarder[]>([]);
let ready = $state<number | null>(null);
let loading: Promise<void> | null = null;

/** Carriers with no free mode Fret can use: an account or a forwarder is needed. */
export const NO_FREE: readonly string[] = ['rapidgator'];

/**
 * How many carriers can deliver now: all of them through an approved forwarder, else those with an
 * approved account or a free mode Fret can use.
 */
export function readyCount(r: CarriersResponse): number {
	const ok = (a: { enabled: boolean; status: string }) => a.enabled && a.status === 'ok';
	if (r.debrids.some((d) => d.accounts.some(ok))) return r.hosters.length;
	return r.hosters.filter((h) => !NO_FREE.includes(h.name) || h.accounts.some(ok)).length;
}

/** Same rule as the server (accounts.usableStatus). */
const usable = (a: AccountView): boolean =>
	a.enabled &&
	(a.status === 'ok' || a.status === 'unknown' || (a.status === 'error' && a.premium)) &&
	!(a.expiresAt && Date.parse(a.expiresAt) < Date.now());

/** The forwarders that can be given torrents, the default one first. */
export const torrentForwarders = (): TorrentForwarder[] => forwarders;

/** Keeps what the header shows in step with a fresh list of the carriers. */
export function noteCarriers(r: CarriersResponse): void {
	const out: Record<string, string> = {};
	for (const c of [...r.hosters, ...r.debrids]) out[c.name] = c.title;
	titles = { ...titles, ...out };
	hosters = r.hosters.map((h) => ({ name: h.name, title: h.title }));
	ready = readyCount(r);
	// The order of the server: the oldest account is the default one.
	forwarders = r.debrids
		.filter((d) => d.torrents)
		.flatMap((d) => d.accounts.filter(usable).map((a) => ({ id: a.id, name: a.label || d.title })))
		.sort((a, b) => a.id - b.id);
}

/** Adds the names of other programs that carry parcels (the clients). */
export function noteTitles(list: { name: string; title: string }[]): void {
	titles = { ...titles, ...Object.fromEntries(list.map((x) => [x.name, x.title])) };
}

/** The carriers ready to deliver (the count of the navigation), null until loaded. */
export function readyCarriers(): number | null {
	return ready;
}

/** Loads the names (once; on failure the identifiers are shown). */
export function loadCarrierTitles(): Promise<void> {
	loading ??= api
		.get<CarriersResponse>('/carriers')
		.then(noteCarriers)
		.catch(() => {
			loading = null;
		});
	return loading;
}

/** Display name of a carrier or forwarder. */
export function carrierTitle(name: string): string {
	return titles[name] ?? name;
}

/** The carriers (hosters), in registration order. */
export function carrierList(): { name: string; title: string }[] {
	return hosters;
}
