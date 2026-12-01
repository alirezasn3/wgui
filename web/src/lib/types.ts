export type Role = 'admin' | 'distributor' | 'user';
export type Status = 'active' | 'disabled' | 'expired' | 'quota';

export interface Peer {
	id: string;
	name: string;
	role: Role;
	ownerId: string;
	ownerName: string;
	groupId: number;
	groupName: string;
	publicKey: string;
	privateKey?: string;
	allowedIps: string;
	/** Overrides which server address this peer's generated config points at. */
	clientEndpoint: string;
	/** Pins the remote address the server sends this peer's traffic to. */
	preferredEndpoint: string;
	/** Bytes; 0 means unlimited. */
	allowedUsage: number;
	/** Unix ms; 0 means never expires. */
	expiresAt: number;
	totalTx: number;
	totalRx: number;
	manuallyDisabled: boolean;
	lastHandshakeAt: number;
	lastEndpoint: string;
	note: string;
	createdAt: number;
	updatedAt: number;

	usage: number;
	status: Status;
	groupAllowedUsage: number;
	groupExpiresAt: number;
	groupUsage: number;
	/** How many other peers this one has been granted sight of. */
	sharedCount: number;
	/** The server that saw this peer most recently, blank when it is this one. */
	seenOn: string;
	seenOnId: string;
	/** When this server last saw the peer; lastHandshakeAt is when any server did. */
	localHandshakeAt: number;
	/** Where its traffic leaves from: '' never chosen, 'default', or a location's key. */
	location: string;

	/** Live values, read from the interface and never stored. */
	txSpeed: number;
	rxSpeed: number;
	online: boolean;
}

export interface Group {
	id: number;
	name: string;
	ownerId: string;
	ownerName: string;
	allowedUsage: number;
	expiresAt: number;
	manuallyDisabled: boolean;
	note: string;
	createdAt: number;
	updatedAt: number;
	peerCount: number;
	totalTx: number;
	totalRx: number;
	usage: number;
	status: Status;
}

/** Another wgui this one knows about, or this one itself. */
/** Someone who owns peers, and how many. */
export interface Owner {
	id: string;
	name: string;
	role: string;
	peers: number;
}

export interface Node {
	id: string;
	/** 'local' for this server, 'node' for one that syncs to it, 'master' for the one it follows. */
	role: 'local' | 'node' | 'master' | string;
	name: string;
	version: string;
	address: string;
	peerCount: number;
	onlinePeers: number;
	txSpeed: number;
	rxSpeed: number;
	recent: UsageWindows;
	firstSeenAt: number;
	lastSeenAt: number;
	online: boolean;
}

/** What a server carried over the recent past, in bytes. */
export interface UsageWindows {
	hour: number;
	day: number;
	week: number;
	month: number;
}

/** One server's view of a peer. */
export interface PeerPresence {
	serverId: string;
	serverName: string;
	role: string;
	isLocal: boolean;
	tx: number;
	rx: number;
	usage: number;
	lastHandshakeAt: number;
	lastEndpoint: string;
	online: boolean;
}

export interface PeerDefaults {
	allowedUsageBytes: number;
	expiryDays: number;
	role: Role;
	dns: string;
	allowedIPs: string;
	mtu: number;
	persistentKeepalive: number;
}

export interface Settings {
	publicAddress: string;
	endpoints: string[];
	defaultEndpoint: string;
	peerDefaults: PeerDefaults;
	groupDefaults: { allowedUsageBytes: number; expiryDays: number };
	qr: { color: string; caption: string; showName: boolean; showAddress: boolean };
	ipinfo: {
		enabled: boolean;
		baseURL: string;
		cacheTTLHours: number;
		apiKey: string;
		apiKeyHeader: string;
	};
	usageFlushSeconds: number;
	telegram: TelegramSettings;
	locations: LocationSettings;
}

/** A location as an admin edits it. Its key is made by the server when it is added. */
export interface LocationDefinition {
	key?: string;
	label: string;
	list: string;
}

export interface LocationSettings {
	defaultLabel: string;
	items: LocationDefinition[];
}

/** Everything the Telegram bot says. Plain text, with {placeholders}. */
export interface TelegramMessages {
	linked: string;
	invalid: string;
	help: string;
	expiry: string;
	usage: string;
	list: string;
	listEmpty: string;
	listMember: string;
	listNameColumn: string;
	listUsedColumn: string;
	location: string;
	locationChanged: string;
	locationNone: string;
	locationGone: string;
}

export interface TelegramSettings {
	/** Warn this many days or fewer before expiry. 0 turns it off. */
	warnDays: number;
	/** Warn when this much or less of the allowance is left. 0 turns it off. */
	warnUsageBytes: number;
	/** Send /list as a Telegram rich message, with a table of each group's members. */
	tables: boolean;
	messages: TelegramMessages;
}

/** What the bot is doing, as the master reports it. */
export interface TelegramStatus {
	configured: boolean;
	username: string;
	running: boolean;
	error?: string;
	/** How many peers are connected to a chat, and how many chats that is. */
	linked: number;
	chats: number;
}

/** A message to everyone connected to the bot, under way or finished. */
export interface BroadcastStatus {
	state: 'idle' | 'sending' | 'done' | 'failed';
	total: number;
	sent: number;
	failed: number;
	/** Chats that had blocked the bot, now disconnected. */
	blocked: number;
	startedAt: number;
	finishedAt: number;
	error?: string;
}

/** A place a customer's traffic can leave from. */
export interface LocationOption {
	key: string;
	label: string;
	/** The router's address list; only an admin is told. */
	list?: string;
}

/** What can be chosen, as everyone sees it. */
export interface LocationsView {
	defaultKey: string;
	defaultLabel: string;
	locations: LocationOption[];
}

/** How this server's connection to its router is doing. The token is never in it. */
export interface RouterStatus {
	configured: boolean;
	url: string;
	insecure: boolean;
	healthy: boolean;
	lastOkAt: number;
	error?: string;
	/** Peers that have chosen a location. */
	peers: number;
}

/** Whether a peer can be connected to the bot, and whether it is. */
export interface PeerTelegram {
	available: boolean;
	linked: boolean;
}

/** The link a customer opens to connect their chat to a peer. */
export interface TelegramLink {
	link: string;
	expiresAt: number;
}

export interface Session {
	peerId: string;
	name: string;
	role: Role;
	canWrite: boolean;
	/** False on a node for anything its master decides. */
	isAdmin: boolean;
	/** True when this server takes its peers from a master. */
	isNode: boolean;
	masterUrl: string;
	endpoints: string[];
	sortFields: string[];
	serverPublicKey: string;
	version: string;
	peerDefaults: PeerDefaults;
	qr: { color: string; caption: string; showName: boolean; showAddress: boolean };
}

export interface StatusCounts {
	total: number;
	active: number;
	disabled: number;
	expired: number;
	quota: number;
	/** Connected to this server. */
	online: number;
	/** Connected to any server in the fleet. */
	onlineAnywhere: number;
}

/**
 * What was carried over a window, in equal buckets: tx[i] and rx[i] cover the
 * step starting at start + i * step (milliseconds). Every bucket is present.
 * tx is what went to the peers, rx what came from them.
 */
export interface TrafficSeries {
	start: number;
	step: number;
	tx: number[];
	rx: number[];
}

/** How many peers chose a location, and how many of them are connected. */
export interface LocationCount {
	key: string;
	label: string;
	peers: number;
	/** Connected to any server in the fleet. */
	online: number;
}

export interface ServerStatus {
	interface: string;
	listenPort: number;
	publicKey: string;
	peers: StatusCounts;
	live: { txSpeed: number; rxSpeed: number; online: number };
	usage: number;
	groups: number;
	recent: UsageWindows;
	/** Absent when there are no locations to choose between. */
	locations?: LocationCount[];
}

export interface IPInfo {
	ip: string;
	asn: number;
	asName: string;
	org: string;
	country: string;
	countryCode: string;
	cidr: string;
	fetchedAt: number;
	cached: boolean;
}

export interface Page<T> {
	total: number;
	page: number;
	pageSize: number;
	items: T[];
}

export type PeerBulkAction =
	| 'enable'
	| 'disable'
	| 'resetUsage'
	| 'setUsage'
	| 'setExpiry'
	| 'setGroup'
	| 'setRole'
	| 'delete';

/** A published release newer than the one running. */
export interface UpdateRelease {
	version: string;
	name: string;
	/** The release's changelog, in Markdown. */
	notes: string;
	url: string;
	publishedAt: string;
}

/** An update being installed. */
export interface UpdateJob {
	state: 'idle' | 'downloading' | 'verifying' | 'installing' | 'restarting' | 'failed';
	version?: string;
	done: number;
	total: number;
	error?: string;
}

/** What this server knows about newer releases of itself. */
export interface UpdateStatus {
	current: string;
	/** The newest published release, '' until a check has succeeded. */
	latest: string;
	available: boolean;
	/** Every release newer than this one, newest first. */
	releases: UpdateRelease[];
	checkedAt: number;
	checkError?: string;
	/** Why this server cannot install an update itself, when it cannot. */
	unsupported?: string;
	job: UpdateJob;
}

/** Kernel settings the panel can read and change on the server it runs on. */
export interface SystemStatus {
	supported: boolean; // false off Linux
	writable: boolean; // false when wgui is not running as root

	ipForwardingV4: boolean;
	ipForwardingV6: boolean;

	congestionControl: string;
	availableAlgos: string[];
	defaultQdisc: string;
	bbrAvailable: boolean;
	bbrEnabled: boolean;
}

/** One read-only command's output, as an operator would see it on the server. */
export interface RuleSet {
	name: string;
	command: string;
	output: string;
	error: string;
	available: boolean;
	truncated: boolean;
}

export interface ScriptRun {
	id: number;
	scriptId: number;
	startedAt: number;
	endedAt: number;
	exitCode: number;
	output: string;
	error: string;
	/** What set it off: "manual" or "monitor". */
	source: string;
	actor: string;
}

export interface Script {
	id: number;
	name: string;
	description: string;
	body: string;
	timeoutSec: number;
	createdAt: number;
	updatedAt: number;
	lastRun?: ScriptRun;
	running: boolean;
}

export interface Monitor {
	id: number;
	name: string;
	/** A host or address for ICMP, or host:port for a TCP connection check. */
	target: string;
	intervalSec: number;
	timeoutSec: number;
	failuresBefore: number;
	scriptId: number;
	scriptName: string;
	rearmOnRecovery: boolean;
	enabled: boolean;
	consecutiveFailures: number;
	lastCheckedAt: number;
	lastOkAt: number;
	lastRttMs: number;
	lastError: string;
	firedAt: number;
	createdAt: number;
	updatedAt: number;
}
