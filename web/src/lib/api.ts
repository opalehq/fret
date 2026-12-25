import type { Priority, Status } from './statuses.ts';

// Fret API client (/api/v1). Every error arrives as {"error": {code, message}}.

export class ApiError extends Error {
	constructor(
		readonly status: number,
		readonly code: string,
		message: string
	) {
		super(message);
		this.name = 'ApiError';
	}
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
	let res: Response;
	try {
		res = await fetch(`/api/v1${path}`, {
			method,
			credentials: 'same-origin',
			headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
			body: body === undefined ? undefined : JSON.stringify(body)
		});
	} catch {
		throw new ApiError(0, 'network', 'Fret is not responding.');
	}

	if (res.status === 204) return undefined as T;

	const data = await res.json().catch(() => null);
	if (!res.ok) {
		const err = data?.error;
		throw new ApiError(res.status, err?.code ?? 'unknown', err?.message ?? `Error ${res.status}`);
	}
	return data as T;
}

export const api = {
	get: <T>(path: string) => request<T>('GET', path),
	post: <T>(path: string, body?: unknown) => request<T>('POST', path, body ?? {}),
	put: <T>(path: string, body: unknown) => request<T>('PUT', path, body),
	patch: <T>(path: string, body: unknown) => request<T>('PATCH', path, body),
	delete: <T = void>(path: string) => request<T>('DELETE', path)
};

// ---------- API types ----------

export type AuthMode = 'password' | 'none';

export interface AuthState {
	mode: AuthMode;
	setupRequired: boolean;
	authenticated: boolean;
}

export interface Health {
	status: string;
	version: string;
}

export interface ApiToken {
	id: number;
	name: string;
	prefix: string;
	createdAt: string;
	lastUsedAt: string | null;
}

export interface CreatedToken {
	token: ApiToken;
	secret: string;
}

// ---------- Queue (dock) ----------

export interface ScheduleWindow {
	days: number[]; // 1 = Monday … 7 = Sunday
	start: string; // HH:MM
	end: string; // HH:MM, before start: runs past midnight
	action: 'close' | 'limit' | 'night';
	speedLimit: number;
}

export interface QueueSettings {
	open: boolean;
	slots: number;
	speedLimit: number; // bytes/s, 0 = unlimited
	segments: number;
	schedule: ScheduleWindow[];
	storeAfter: number; // hours before a delivered shipment is stored, 0 = never
	forgetAfter: number; // days before a stored shipment leaves the register, 0 = never
	torrentsBy: 'forwarder' | 'client'; // who carries the torrents when both can
}

export interface EffectiveState {
	open: boolean;
	speedLimit: number;
	night: boolean;
	scheduled: boolean;
}

export interface QueueState {
	settings: QueueSettings;
	effective: EffectiveState;
	active: number;
	speed: number;
}

export interface FileView {
	id: number;
	number: string;
	packageId: number;
	url: string;
	name: string;
	subdir: string; // place in a consignment's folder tree, '' at the shipment root
	size: number;
	received: number;
	speed: number;
	hoster: string;
	debrid: string;
	clientId: number; // client carrying it, 0 for a dock door
	remoteId: string; // its id in that client, '' until the client has it
	forwarderId: number; // account of the forwarder downloading this torrent, 0 otherwise
	choosing: boolean; // held until its files are chosen
	placed: '' | 'link' | 'copy' | 'move' | 'here'; // how a client's files got into the warehouse
	status: Status;
	error: string;
	attempts: number;
	waitUntil: string | null;
	archives: number; // archives inside a client's files
	unpacked: boolean;
	unpackError: string;
	createdAt: string;
	updatedAt: string;
}

export interface PackageView {
	id: number;
	name: string;
	dir: string;
	autoAisle: boolean; // the rules of the aisles choose the folder at departure
	priority: Priority;
	position: number;
	held: boolean;
	source: string;
	createdAt: string;
	storedAt: string | null; // stored in the warehouse, null while on the dock
	files: FileView[];
}

export interface Snapshot {
	state: QueueState;
	packages: PackageView[];
}

export interface SegmentView {
	index: number;
	start: number;
	end: number;
	received: number;
	active: boolean; // a connection is fetching it now
}

export interface EventView {
	status: Status;
	code: string;
	args: Record<string, string>;
	message: string;
	at: string;
}

export interface FileDetail {
	file: FileView;
	package: PackageView;
	segments: SegmentView[];
	history: EventView[];
}

export interface ClientMapping {
	client: string; // folder as the client names it
	local: string; // same folder as Fret sees it
}

export interface ClientView {
	id: number;
	driver: string;
	kind: 'torrent' | 'usenet';
	title: string;
	label: string;
	url: string;
	login: string;
	hasSecret: boolean;
	mappings: ClientMapping[];
	enabled: boolean;
	status: 'unknown' | 'ok' | 'unreachable' | 'refused' | 'unsupported';
	version: string;
	error: string;
	checkedAt: string | null;
	priorities: FilePriority[]; // those a wanted file can have
	editPeers: boolean; // peers can be added and banned
}

export interface DriverView {
	name: string;
	title: string;
	kind: 'torrent' | 'usenet';
}

export interface ClientsResponse {
	drivers: DriverView[];
	clients: ClientView[];
}

export interface DownloadsResponse {
	client: ClientView;
	readAt: string | null; // null: never read since Fret started
	downloads: DownloadView[];
}

/** The turn of a file in its download; skip: not downloaded. */
export type FilePriority = 'skip' | 'normal' | 'high' | 'max';
export interface DownloadFile {
	index: number;
	path: string;
	size: number;
	progress: number; // from 0 to 1
	priority: FilePriority;
}
export interface TrackerView {
	url: string; // DHT, PeX or LSD when builtIn
	builtIn: boolean;
	tier: number;
	state: 'off' | 'waiting' | 'working' | 'updating' | 'failing';
	message: string;
	seeds: number; // -1: unknown
	peers: number; // -1: unknown
}
export interface PeerView {
	address: string;
	ip: string; // '' when it cannot be banned
	client: string;
	country: string;
	progress: number; // from 0 to 1
	speed: number;
	upSpeed: number;
	received: number;
	uploaded: number;
}
export interface DownloadView {
	id: string;
	name: string;
	state:
		'metadata' | 'queued' | 'downloading' | 'processing' | 'paused' | 'seeding' | 'done' | 'error';
	error: string;
	size: number; // -1: unknown
	received: number;
	uploaded: number;
	speed: number;
	upSpeed: number;
	ratio: number;
	complete: boolean;
	path: string;
	addedAt: string;
	link: string;
	fileId: number; // its parcel, 0 when it was added without Fret
}

export interface ProgressEvent {
	files: { id: number; received: number; size: number; speed: number }[];
	speed: number;
}

// ---------- Carriers and forwarders ----------

export type AccountStatus = 'unknown' | 'ok' | 'free' | 'expired' | 'invalid' | 'error';

export interface AccountView {
	id: number;
	kind: 'hoster' | 'debrid';
	plugin: string;
	label: string;
	enabled: boolean;
	status: AccountStatus;
	premium: boolean;
	username: string;
	detail: string;
	error: string;
	expiresAt: string | null;
	checkedAt: string | null;
	keyHint: string;
	login?: string;
}

// What an account of a service is made of: an API key, a user name with a password or a premium
// key, or nothing (free mode only).
export type Credentials = 'key' | 'login_password' | 'login_key' | 'none';

export interface CarrierView {
	name: string;
	title: string;
	domains?: string[];
	freeSlots?: number;
	hosts?: number;
	credentials: Credentials;
	folders?: boolean;
	torrents?: boolean; // forwarder: also downloads torrents
	accounts: AccountView[];
}

export interface CarriersResponse {
	debrids: CarrierView[];
	hosters: CarrierView[];
}

export interface CheckResult {
	url: string;
	hoster: string;
	name: string;
	size: number;
	online: 'online' | 'offline' | 'unknown';
	note: string;
}

// ---------- Collection and unpacking ----------

export interface UnpackSettings {
	auto: boolean;
	deleteArchives: boolean;
	passwords: string[];
}

export interface Aisle {
	name: string;
	dir: string;
	extensions: string[];
	carriers: string[]; // carrier identifiers, or domains of direct links
	words: string[];
}

export interface AisleSettings {
	aisles: Aisle[]; // in the order they are tried
}

export type NotificationTarget = 'ntfy' | 'webhook' | 'sok';

export interface NotificationSettings {
	lang: string; // language of the messages
	ntfy: { server: string; topic: string; hasToken: boolean }; // no topic: off
	webhook: { url: string; hasToken: boolean }; // no address: off
	sok: { url: string; hasKey: boolean }; // S.O.K Server; no address: off
}

export interface CollectSettings {
	enabled: boolean;
	confirm: boolean;
	addr: string;
}

// ---------- Warehouse ----------

export interface WarehousePage {
	total: number;
	packages: PackageView[];
}

export interface StockCount {
	shipments?: number;
	parcels: number;
	bytes: number;
}

export interface Stock {
	root: string;
	disk: { free: number; total: number } | null;
	stored: StockCount;
	week: StockCount;
	dirs: { dir: string; shipments: number; bytes: number }[];
}

export type StatsPeriod = '30d' | '1y' | 'all';

export interface StatsBucket {
	start: string; // first day, YYYY-MM-DD, in the server's time zone
	parcels: number;
	bytes: number;
}

export interface DeliveryCount {
	name: string;
	parcels: number;
	bytes: number;
}

export interface Statistics {
	period: StatsPeriod;
	unit: 'day' | 'month' | 'year';
	parcels: number;
	bytes: number;
	first: string | null; // first delivery ever, null when there is none
	buckets: StatsBucket[]; // oldest first, empty ones included
	carriers: DeliveryCount[];
	forwarders: DeliveryCount[]; // name '' = without a forwarder
}

/** A shipment can be stored when every parcel is delivered (or already in the warehouse). */
export const storable = (p: PackageView) =>
	!p.storedAt &&
	p.files.length > 0 &&
	p.files.every((f) => f.status === 'finished' || f.status === 'duplicate');
