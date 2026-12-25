// The torrent and usenet clients Fret drives, loaded once then kept up to date by the SSE stream.

import { api, type ClientsResponse, type ClientView, type DriverView } from './api.ts';
import { noteTitles } from './carriers.svelte.ts';
import { live } from './live.svelte.ts';

class ClientStore {
	drivers = $state<DriverView[]>([]);
	list = $state<ClientView[]>([]);
	loaded = $state(false);

	#stops: (() => void)[] = [];

	/** The clients a new parcel of this kind can be entrusted to, the default one first. */
	able = (kind: ClientView['kind']) => this.list.filter((c) => c.kind === kind && c.enabled);

	start() {
		if (this.#stops.length) return;
		this.#stops = [
			live.on('hello', () => this.load()),
			live.on('client.updated', (d) => this.note(d as ClientView)),
			live.on('client.removed', (d) => {
				const { id } = d as { id: number };
				this.list = this.list.filter((c) => c.id !== id);
			})
		];
		void this.load();
	}

	stop() {
		for (const s of this.#stops) s();
		this.#stops = [];
	}

	async load() {
		try {
			const res = await api.get<ClientsResponse>('/clients');
			this.drivers = res.drivers;
			this.list = res.clients;
			this.loaded = true;
			noteTitles(res.drivers);
		} catch {
			// The dock works without them: the next connection of the stream tries again.
		}
	}

	note(c: ClientView) {
		const i = this.list.findIndex((x) => x.id === c.id);
		if (i >= 0) this.list[i] = c;
		else this.list.push(c);
	}

	get(id: number): ClientView | undefined {
		return this.list.find((c) => c.id === id);
	}
}

export const clients = new ClientStore();

/** Name of a client as the interface shows it: its own, else the one of its program. */
export const clientName = (c: ClientView): string => c.label || c.title;
