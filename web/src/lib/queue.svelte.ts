// Queue state in the browser: loaded once (GET /queue), then kept up to date by the SSE stream.
// On every (re)connection of the stream, the full state is reloaded so nothing is missed.

import {
	api,
	type FileView,
	type PackageView,
	type ProgressEvent,
	type QueueState,
	type Snapshot
} from './api.ts';
import { live } from './live.svelte.ts';
import { entrusted } from './statuses.ts';
import { ApiError } from './api.ts';
import { errorMessage } from './errors.ts';
import { t } from './i18n/index.svelte.ts';

class QueueStore {
	state = $state<QueueState | null>(null);
	packages = $state<PackageView[]>([]);
	loaded = $state(false);
	error = $state('');

	#started = false;
	#stops: (() => void)[] = [];
	// Shipments stored in the warehouse during this session (their parcels no longer belong here).
	#stored = new Set<number>();

	/** Every file, in queue order. */
	files = $derived(this.packages.flatMap((p) => p.files));

	start() {
		if (this.#started) return;
		this.#started = true;
		this.#stops = [
			live.on('hello', () => this.load()),
			live.on('queue.state', (d) => (this.state = d as QueueState)),
			live.on('queue.reordered', () => this.load()),
			live.on('package.updated', (d) => this.#upsertPackage(d as PackageView)),
			live.on('package.removed', (d) => {
				const { id } = d as { id: number };
				this.packages = this.packages.filter((p) => p.id !== id);
			}),
			// A stored shipment leaves the dock; later news of its parcels (unpacking again) is ignored.
			live.on('package.stored', (d) => {
				const { id } = d as { id: number };
				this.#stored.add(id);
				this.packages = this.packages.filter((p) => p.id !== id);
			}),
			live.on('file.updated', (d) => this.#upsertFile(d as FileView)),
			live.on('file.removed', (d) => {
				const { id, packageId } = d as { id: number; packageId: number };
				const p = this.packages.find((p) => p.id === packageId);
				if (p) p.files = p.files.filter((f) => f.id !== id);
			}),
			live.on('progress', (d) => this.#progress(d as ProgressEvent))
		];
		this.load();
	}

	stop() {
		for (const s of this.#stops) s();
		this.#stops = [];
		this.#started = false;
	}

	async load() {
		try {
			const snap = await api.get<Snapshot>('/queue');
			this.state = snap.state;
			this.packages = snap.packages;
			this.error = '';
		} catch (err) {
			this.error = err instanceof ApiError ? errorMessage(err) : t('error.generic');
		} finally {
			this.loaded = true;
		}
	}

	file(id: number): FileView | undefined {
		for (const p of this.packages) {
			const f = p.files.find((f) => f.id === id);
			if (f) return f;
		}
		return undefined;
	}

	#upsertPackage(pkg: PackageView) {
		if (pkg.storedAt) {
			this.#stored.add(pkg.id);
			this.packages = this.packages.filter((p) => p.id !== pkg.id);
			return;
		}
		const i = this.packages.findIndex((p) => p.id === pkg.id);
		if (i >= 0) this.packages[i] = pkg;
		else this.packages.push(pkg);
	}

	#upsertFile(f: FileView) {
		const p = this.packages.find((p) => p.id === f.packageId);
		if (!p && this.#stored.has(f.packageId)) return;
		if (!p) {
			// Package not known yet (race with package.updated): it will arrive with the reload.
			this.load();
			return;
		}
		const i = p.files.findIndex((x) => x.id === f.id);
		if (i >= 0) p.files[i] = f;
		else p.files.push(f);
	}

	#progress(ev: ProgressEvent) {
		if (this.state) this.state.speed = ev.speed;
		const moving = new Map(ev.files.map((x) => [x.id, x]));
		for (const p of this.packages) {
			for (const f of p.files) {
				const x = moving.get(f.id);
				if (x) {
					f.received = x.received;
					f.speed = x.speed;
					if (x.size >= 0) f.size = x.size;
				} else if (f.speed !== 0 && !entrusted(f)) {
					// Clients and forwarders report their parcels only when something changed.
					f.speed = 0;
				}
			}
		}
	}
}

export const queue = new QueueStore();
