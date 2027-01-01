export type Role = 'owner' | 'admin' | 'viewer';

/** The caller's role in an organization (api-v1 v1.24). Exactly one owner per org. */
export type OrgRole = 'owner' | 'admin' | 'member';

/** `/v1/me` `orgs` and `GET /v1/orgs/{id}`. `slug` is server-side only and never reaches an agent. */
export type Org = {
	id: string;
	name: string;
	slug: string;
	/** The unique name (api-v1 v1.85); null until the owner picks one. */
	handle: string | null;
	role: OrgRole;
	/** The person's own account (api-v1 v1.126): nobody else can be in it. `$lib/org-name` words it. */
	personal?: boolean;
	/** What the account is called (api-v1 v1.131), only from `/v1/me`; `github` says the person signed up with GitHub. */
	account?: { name: string; github: boolean } | null;
	created_at: string;
};

/** `GET /v1/orgs/{id}/members`. */
export type OrgMember = {
	user_id: string;
	/** For owners and admins, and one's own (api-v1 v1.126); null for anyone else. */
	email: string | null;
	name: string;
	/** Their picture (api-v1 v1.123), for the kit's `Avatar`. */
	avatar_url?: string | null;
	role: OrgRole;
	added_at: string;
};

export type User = {
	id: string;
	email: string;
	name: string;
	avatar_url: string | null;
};

/** Who can open a project (api-v1 v1.126): its members, or also everyone in its organization, to view. */
export type Visibility = 'private' | 'org_view';

/** One of Deploybot's built-in services in one project (api-v1 v1.152). `off_at` is null while it is on; `off_by` is a name, or ''. */
export type BuiltInSwitch = { on: boolean; off_at: string | null; off_by: string };
export type BuiltInSwitches = { database_jobs: BuiltInSwitch; file_copy: BuiltInSwitch; web: BuiltInSwitch };

export type Project = {
	id: string;
	name: string;
	slug: string;
	role: Role;
	created_at: string;
	/** The project's organization. Null only from an API before v1.24. */
	org_id: string | null;
	/**
	 * `org`: the caller reaches the project only as an org owner or admin, and `role` is then `admin`. `visibility`: only
	 * because the project is open to its organization; the API's answers are then the short ones of `$lib/viewed-project`.
	 */
	via: 'member' | 'org' | 'visibility';
	/** Whether everyone in the organization can view it (api-v1 v1.126). An older API sends nothing: private. */
	visibility?: Visibility;
	/** The project's org name (api-v1 v1.37 item 4), also when the caller is not in that org. Null from an older API. */
	org_name?: string | null;
	/** Every change needs a passkey (api-v1 v1.103). An older API sends nothing: false. */
	protected?: boolean;
	/** `GET /v1/projects/{id}` only: the approval that lets an AI agent change the project now. */
	unlock?: { until: string; client_name: string } | null;
	/** Which built-in services run for it (api-v1 v1.152). Null from an older API, which has no switches. */
	built_in?: BuiltInSwitches | null;
};

export type Member = {
	user_id: string;
	/** For those who manage people, and one's own (api-v1 v1.126); null for anyone else. */
	email: string | null;
	name: string;
	/** Their picture (api-v1 v1.123), for the kit's `Avatar`. */
	avatar_url?: string | null;
	role: Role;
	created_at: string;
	/** In the project without being in its organization (api-v1 v1.126). */
	outside?: boolean;
	/** For the project's owners only (api-v1 v1.103). */
	has_passkey?: boolean;
	can_change?: boolean;
};

/** Someone who can change a project, for the Protection section (api-v1 v1.103). */
export type Changer = { user_id: string; email: string; name: string; role: Role | OrgRole; org: boolean; has_passkey: boolean };

/** Invite links are viewer or admin. Never owner. */
export type InviteRole = 'admin' | 'viewer';

/** `GET /v1/projects/{id}/invites`. No token and no url. */
export type Invite = {
	id: string;
	role: InviteRole;
	created_by: string;
	created_at: string;
	expires_at: string;
	max_uses: number;
	uses: number;
	revoked_at: string | null;
};

/** Create result shown once. The token is only inside `url`. */
export type CreatedInvite = {
	url: string;
	role: InviteRole;
};

/** `POST /v1/invites/lookup`. */
export type InviteLookup = {
	project_id: string;
	project_name: string;
	role: InviteRole;
	already_member: boolean;
	/** The project's organization, and whether accepting joins it (api-v1 v1.126). */
	org_name: string | null;
	joins_org: boolean;
};

export type HostStatus = 'online' | 'offline' | 'asleep' | 'revoked';

/** A project's access to a host (api-v1 v1.24): `metrics` reads only, `deploy` runs its catalog there. */
export type AccessLevel = 'metrics' | 'deploy';

/** One row of `Host.access` (org admins only). */
export type HostAccessSummary = {
	project_id: string;
	project_name: string;
	level: AccessLevel;
};

/** `GET /v1/hosts/{id}/access`. */
export type HostAccess = HostAccessSummary & {
	granted_by: string | null;
	granted_at: string | null;
};

/**
 * What a host is made of (api-v1 v1.110), as its agent read it. Null fields are ones the host could not tell. The
 * texts come from the host: plain text only.
 */
export type HostSpecs = {
	machine: string | null;
	cpu_model: string | null;
	cpus: number | null;
	cpu_mhz: number | null;
	/** Memory the system can use, the figure the memory percentage is measured against. */
	memory_bytes: number | null;
	os_name: string | null;
	kernel: string | null;
	/** The cloud it runs at (api-v1 v1.132): `other` is a machine at none of them, null one that can't tell. */
	provider: 'aws' | 'gcp' | 'azure' | 'alibaba' | 'other' | null;
	/** The provider's own code, such as `ap-southeast-2`. */
	region: string | null;
	/** The region's place, null when the API does not know the region. `country` is a two-letter code. */
	place: { city: string; country: string } | null;
};

export type Host = {
	id: string;
	/** The host's organization. Null only from an API before v1.24. */
	org_id: string | null;
	name: string;
	node_type: string;
	os: string;
	arch: string;
	always_on: boolean;
	agent_version: string | null;
	status: HostStatus;
	last_seen_at: string | null;
	enrolled_at: string;
	revoked_at: string | null;
	/**
	 * api-v1 v1.40: when an org owner or admin removed the revoked host from the lists, else null. `parseHost`
	 * always sets it (null from an older API); optional so a Host built by hand stays valid.
	 */
	archived_at?: string | null;
	/** The level of the project in whose list the host appears. Null in org-scoped views. */
	access_level: AccessLevel | null;
	/** Every project's access to the host. Org owners and admins only; null for everyone else. */
	access: HostAccessSummary[] | null;
	/** Null when the agent reports no program policy. */
	programs: HostPrograms | null;
	/**
	 * api-v1 v1.34: the newest bot-agent release the API knows (X.Y.Z), null when unset. `parseHost` always sets
	 * both fields; they are optional so a Host built by hand stays valid.
	 */
	latest_agent_version?: string | null;
	/** True only when the host's agent is older than `latest_agent_version`. */
	update_available?: boolean;
	/**
	 * api-v1 v1.48: the host's runner.toml allows upgrades from Deploybot (`agent_upgrade = true`). False when
	 * revoked, never reported, or from an older API.
	 */
	agent_upgrade_allowed?: boolean;
	/** api-v1 v1.48: the host's newest agent upgrade, or null. */
	agent_upgrade?: AgentUpgrade | null;
	/** api-v1 v1.35: the web server's switch and state. Null from an older API. */
	edge?: {
		enabled: boolean;
		status: EdgeStatus;
		/** api-v1 v1.150: the host's agent can show the web server's log. */
		logs?: boolean;
	} | null;
	/** api-v1 v1.110: null until the host runs an agent that sends them, and from an older API. */
	specs?: HostSpecs | null;
	/** api-v1 v1.140: the SSH session that is open on the host; in the organization's list only. */
	ssh_session?: string | null;
};

/** An agent upgrade row state (api-v1 v1.48). `started` and `running` are still open. */
export type AgentUpgradeState = 'started' | 'running' | 'succeeded' | 'rolled_back' | 'failed' | 'unknown';

/** One agent upgrade (api-v1 v1.48 item 3). */
export type AgentUpgrade = {
	id: string;
	from: string;
	to: string;
	state: AgentUpgradeState;
	reason: string | null;
	started_by: { id: string; name: string };
	started_at: string;
	finished_at: string | null;
};

/** What the caller may do with one catalog entry. `status` comes with any other action. */
export type CatalogAction = 'run' | 'stop' | 'restart' | 'logs' | 'status' | 'deploy';

export type CatalogGrantAction = 'run' | 'stop' | 'restart' | 'logs' | 'deploy';

export type CatalogRestart = 'on-failure' | 'no';

export type ImageWorkload = 'service' | 'job';

export type ImageRestart = 'no' | 'on-failure' | 'unless-stopped';

/** Deploy and rollback outcomes. They arrive in the 200 body, not as HTTP errors. `in_flight` only in History (api-v1 v1.42). */
export type ImageOutcome =
	| 'in_flight'
	| 'succeeded'
	| 'unchanged'
	| 'failed'
	| 'timeout'
	| 'rolled_back'
	| 'rollback_failed'
	| 'image_unavailable'
	| 'forbidden_spec'
	| 'conflict'
	| 'auto_restarted'
	| 'auto_rolled_back'
	| 'auto_gave_up'
	| 'auto_failed'
	| 'auto_log_limit'
	| 'auto_log_limit_failed'
	| 'refused';

/** Program policy from the agent's hello. Paths and executables stay on the host. */
export type HostPrograms = {
	enabled: boolean;
	run_as: string[];
	allow_shell: boolean;
	policy_hash: string;
	/** True when the agent reported a usable image policy. Missing on older hellos is false. */
	images: boolean;
	/** True when the helper answered container_list at start-up. Missing on older hellos is false. */
	docker: boolean;
	/** True when the agent reported managed files. Missing on older hellos is false. */
	files: boolean;
	/** True when the agent reported container log settings. Missing on older hellos is false. */
	logging: boolean;
	/** True when the agent applies health failure policies (api-v1 v1.15). Missing on older hellos is false. */
	health_policy: boolean;
	/** True when the agent takes env sets and secret env on programs (api-v1 v1.22). Missing on older hellos is false. */
	secrets: boolean;
	/** The host's `projects` allowlist (api-v1 v1.23). Org owners and admins only (v1.24); null when unknown or not shown. */
	projects: string[] | null;
	/** Whether this project's slug is in that allowlist. Null when the agent did not send the list. */
	project_listed: boolean | null;
	/** Shared networks root defined on the host (api-v1 v1.25). Null when the agent did not send them (before 0.2.9). */
	shared_networks: SharedNetwork[] | null;
	/** True when the agent applies env value changes without Force (agent-protocol v1.14). Missing on older hellos is false. */
	env_hash: boolean;
	/** The host's edge policy (api-v1 v1.35, agent-protocol v1.15). Null or absent when the agent did not send it (before 0.2.11). */
	edge?: HostEdgePolicy | null;
	/** The host's private network (api-v1 v1.83, agent-protocol v1.34). Null or absent when the agent did not send it. */
	private_ports?: HostPrivatePorts | null;
};

/** `HostPrograms.private_ports` (api-v1 v1.83): where a private port listens besides 127.0.0.1. */
export type HostPrivatePorts = {
	/** The interface the root named in runner.toml `private_interface`. Empty when private ports are off. */
	interface: string;
	/** That interface's private IPv4 address when the agent connected. Empty when it had none. */
	address: string;
};

/** `HostPrograms.edge` (api-v1 v1.35): `enabled` is the root's runner.toml `edge = true`, not the org admin's switch. */
export type HostEdgePolicy = {
	enabled: boolean;
	/** The pinned edge image the agent ships. Null when not sent. */
	image: string | null;
};

/** Domain verification state (api-v1 v1.35 item 1). */
export type DomainStatus = 'pending' | 'verified' | 'lapsed';

/**
 * Relative to the domain, like a DNS zone file (api-v1 v1.52): `@` is the domain itself, `*` is one label below it, a
 * name such as `app` or `api.dev` is exactly that name below it, and `*.dev` is one label below `dev.<domain>`.
 */
export type DomainPattern = string;

export type DomainAssignment = {
	project_id: string;
	project_name: string;
	pattern: DomainPattern;
};

/** `GET /v1/orgs/{id}/domains` item. Org owners and admins, console session only. */
export type OrgDomain = {
	id: string;
	name: string;
	status: DomainStatus;
	/** `_deploybot.<name>`. */
	txt_name: string;
	/** `deploybot-verify=<token>`. */
	txt_value: string;
	verified_at: string | null;
	last_check_at: string | null;
	assignments: DomainAssignment[];
};

export type EdgeStatus = 'off' | 'pending' | 'applied' | 'error';

/** `GET /v1/hosts/{id}/edge` (api-v1 v1.35 item 2). Owners and admins of the host's org. */
/** `GET /v1/hosts/{id}/alert-settings` (api-v1 v1.49 item 3). A null threshold uses the default. */
export type HostAlertSettings = {
	alerts_enabled: boolean;
	mem_min_available_percent: number | null;
	disk_max_used_percent: number | null;
	cpu_max_busy_percent: number | null;
};

/**
 * One mount of `GET /v1/hosts/{id}/disks` (api-v1 v1.49 item 4). Since v1.59 item 1 it carries its newest
 * sample's sizes (bytes) and time; null when the API did not send them.
 */
export type HostDisk = {
	path: string;
	fstype: string;
	total?: number | null;
	used?: number | null;
	used_percent?: number | null;
	at?: string | null;
};

export type HostEdge = {
	/** The host's hello reports `edge.enabled` (its root allowed the edge in runner.toml). */
	available: boolean;
	enabled: boolean;
	status: EdgeStatus;
	detail: string | null;
	config_hash: string | null;
	applied_at: string | null;
	routes: number;
};

export type RouteState = 'live' | 'pending' | 'error';

/** One route of a catalog entry (api-v1 v1.35 item 3). */
export type EdgeRoute = {
	hostname: string;
	path_prefix: string;
	port: number;
	client_ip_from: 'cloudflare' | null;
	no_store_paths: string[];
	host_id: string | null;
	state: RouteState;
};

/**
 * One shared network (api-v1 v1.25 item 2). `projects` (member slugs) is sent to org owners and admins only;
 * everyone else gets just the networks open to the project in view, without it.
 */
export type SharedNetwork = {
	name: string;
	subnet: string;
	projects?: string[];
};

export type ProgramSpec = {
	dir: string;
	exec: string;
	args: string[];
	shell: boolean;
	run_as: string;
	env: Record<string, string>;
	/** Env set names in resolve order (api-v1 v1.22). Empty on an older API. */
	env_sets: string[];
	/** KEY → `<set>.<KEY>` references; never a value (api-v1 v1.22). Empty on an older API. */
	secret_env: Record<string, string>;
	port: number | null;
	restart: CatalogRestart;
};

export type ImagePort = {
	host: number;
	container: number;
	public: boolean;
	/** Also published on the host's private address (api-v1 v1.83). Present only when true. */
	private?: boolean;
};

export type ImageVolume = {
	name: string;
	target: string;
	read_only: boolean;
};

/** A project file mounted read-only at `target`. Content stays on the API. */
export type ImageFileMount = {
	file: string;
	target: string;
};

/** Docker CMD healthcheck. `test` is the command and its arguments without CMD; Deploybot adds it. Null means the image default. Jobs never have one. */
export type ImageHealthcheck = {
	test: string[];
	interval_sec: number;
	timeout_sec: number;
	retries: number;
	start_period_sec: number;
};

/** json-file log cap. Null on the spec means Deploybot's agent default (10 MB × 3). */
export type ImageLogging = {
	max_size_mb: number;
	max_files: number;
};

export type HealthDeployFailure = 'rollback' | 'stop' | 'keep';
export type HealthUnhealthyAction = 'none' | 'restart' | 'rollback';

/** Health failure policy as stored (api-v1 v1.15). Every key is optional; an absent key is its default. Services only. */
export type ImageHealthPolicy = {
	on_deploy_failure?: HealthDeployFailure;
	on_unhealthy?: HealthUnhealthyAction;
	unhealthy_after_sec?: number;
	max_actions_per_hour?: number;
};

export type ImageSpec = {
	kind: ImageWorkload;
	image: string;
	command: string[] | null;
	entrypoint: string[] | null;
	ports: ImagePort[];
	env: Record<string, string>;
	env_sets: string[];
	secret_env: Record<string, string>;
	volumes: ImageVolume[];
	files: ImageFileMount[];
	restart: ImageRestart;
	user: string;
	healthy_after_sec: number;
	memory_mb: number | null;
	timeout_sec: number;
	healthcheck: ImageHealthcheck | null;
	logging: ImageLogging | null;
	/** Null means all defaults (roll back on a failed deploy, no action when unhealthy later). */
	health_policy: ImageHealthPolicy | null;
	/** Shared networks the container also joins (api-v1 v1.25). Present only when set: 1–4 names. */
	networks?: string[];
	/** The container shares the host's network (api-v1 v1.50 item 1). Present only when set; set over MCP or the API. */
	network?: 'host';
};

type CatalogEntryBase = {
	id: string;
	project_id: string;
	name: string;
	spec_hash: string;
	command_display: string;
	created_by: string;
	created_at: string;
	updated_at: string;
	my_actions: CatalogAction[];
	/**
	 * Newest console or MCP deploy (image) or allowed run (program), RFC3339 (api-v1 v1.21).
	 * Null: never. Absent: unknown, from an older API or a malformed value.
	 */
	last_deployed_at?: string | null;
};

export type ProgramEntry = CatalogEntryBase & {
	kind: 'program';
	spec: ProgramSpec;
};

export type ImageEntry = CatalogEntryBase & {
	kind: 'image';
	spec: ImageSpec;
};

export type CatalogEntry = ProgramEntry | ImageEntry;

export type ImageDeploy = {
	id: string;
	entry_id: string;
	host_id: string;
	digest: string | null;
	spec_hash: string;
	outcome: ImageOutcome;
	exit_code: number | null;
	started_at: string;
	finished_at: string | null;
	/** Null only for automatic actions (`via` agent). */
	by: string | null;
	/** `assistant`: the person confirmed a change that the console's assistant prepared (api-v1 v1.124). */
	via: 'console' | 'mcp' | 'agent' | 'assistant';
	/** The running row's latest end (api-v1 v1.42); null on every finished row and from older APIs. */
	ends_by: string | null;
	/** Why it did not succeed (api-v1 v1.47); null on a success, a running row and from older APIs. */
	reason: string | null;
};

export type ImageState = 'running' | 'exited' | 'created' | 'paused' | 'restarting' | 'dead' | 'missing' | 'unknown';

export type ImageStatus = {
	container: string | null;
	/** `unknown` when a deploy or rollback timed out and the API has no container state. */
	state: ImageState;
	exit_code: number | null;
	restart_count: number;
	started_at: string | null;
	finished_at: string | null;
	digest: string | null;
	ports: number[];
};

export type ImageLogs = {
	container: string | null;
	lines: string[];
	truncated: boolean;
};

/**
 * `value` is null for a secret. The console also drops a secret value before it reaches the browser; the one
 * exception is a generated value, shown once through the reveal dialog's own request and never in page data.
 * `preview` is the short secret preview, or null for a plain key and when the API sent none.
 */
export type EnvSetKey = {
	key: string;
	is_secret: boolean;
	value: string | null;
	preview: string | null;
	/** A generated value that can still be shown once (api-v1 v1.27). Missing on an older API is false. */
	reveal_pending: boolean;
	/** A placeholder with no value yet (api-v1 v1.27). Missing on an older API is false. */
	needs_value: boolean;
	/** The value is one Deploybot generated, so it can be regenerated (api-v1 v1.56). Missing on an older API is false. */
	generated?: boolean;
	/** This session may show the saved value (api-v1 v1.81: owner or admin, after a passkey check). Missing is false. */
	can_reveal?: boolean;
};

export type EnvSet = {
	name: string;
	keys: EnvSetKey[];
	updated_at: string;
	updated_by: string;
	/** Entries naming the set (api-v1 v1.33 item 4), sorted. Absent when the API did not send it (older than v1.33). */
	used_by?: string[];
};

/** A registry row. The token is never part of this object. */
export type Registry = {
	host: string;
	username: string;
	updated_at: string;
	updated_by: string;
	/** api-v1 v1.29: `github` for a Connect GitHub login. An older API sends neither field: manual, null. */
	source: 'manual' | 'github';
	/** Who connected GitHub, or null (a manual row, or that user is gone). */
	connected_by: { id: string; name: string } | null;
	/** api-v1 v1.45: GitHub granted delete:packages on the last connect. False for a manual row and older APIs. */
	delete_packages: boolean;
};

/**
 * A project file, without its content.
 * `sha256` is the hex digest of a plain file, and null for a secret file.
 */
export type ProjectFile = {
	name: string;
	is_secret: boolean;
	size: number;
	sha256: string | null;
	updated_at: string;
	updated_by: string;
};

/** A plain file, including content. Secret files are never this object. */
export type ProjectFileContent = {
	name: string;
	content: string;
	size: number;
	sha256: string;
	updated_at: string;
	updated_by: string;
};

/** D25 plan returned instead of a result when the API asks the caller to confirm. */
export type PendingConfirmation = {
	confirmation_id: string;
	plan: string;
	expires_at: string;
};

/** `role:admin`, `role:viewer`, or `user:<uuid>`. The owner is never a subject. */
export type CatalogGrant = {
	subject: string;
	actions: CatalogGrantAction[];
};

export type CatalogPreview = {
	exec: string;
	args: string[];
	env: Record<string, string>;
	command_display: string;
};

export type ProgramStatus = {
	unit: string;
	active_state: string;
	sub_state: string;
	main_pid: number | null;
	started_at: string | null;
	ports: number[];
};

export type ProgramLogs = {
	unit: string;
	lines: string[];
	truncated: boolean;
};

export type HealthStatus = 'up' | 'down' | 'unknown';

export type Health = {
	status: HealthStatus;
	last_checked_at: string | null;
	/** Null when Docker reported the result, or when no check has run. */
	latency_ms: number | null;
	/** `docker` is the engine health, `check` is a Deploybot check, null when no row exists. */
	source: 'docker' | 'check' | null;
};

/** One row of `GET /v1/services/{id}/health`. Docker rows leave the check fields null. */
export type HealthHistoryPoint = {
	t: string;
	check_id: string | null;
	protocol: 'http' | 'tcp' | 'docker';
	port: number | null;
	result: 'success' | 'status_mismatch' | 'timeout' | 'connection_refused' | 'error' | 'unhealthy';
	http_status: number | null;
	latency_ms: number | null;
};

export type HealthCheck = {
	id: string;
	protocol: 'http' | 'tcp';
	port: number;
	path: string | null;
	enabled: boolean;
	/** Present when the detail payload sent them. Absent on older rows; the editor defaults them. */
	interval_sec?: number;
	expect_status_min?: number;
	expect_status_max?: number;
};

export type ServiceSummary = {
	id: string;
	name: string;
	source: 'discovered' | 'declared' | 'owned';
	kind: 'container' | 'systemd' | 'process';
	ports: number[];
	health: Health | null;
	/** From the service payload already returned by the list. Missing becomes null. */
	last_seen_at: string | null;
	/** Set when the host's latest services report omitted this row. Null when the row was in that report. */
	gone_at: string | null;
	/** Person-set name. Missing or blank becomes null. */
	display_name: string | null;
	/** Account that owns the listening socket. Missing becomes null. */
	owner_user: string | null;
	/** Service's project. Missing becomes null; a bad id fails the row. */
	project_id: string | null;
	/** Host that runs the service. Missing becomes null; a bad id fails the row. */
	host_id: string | null;
	/** Catalog entry name when this service was started from the catalog. Otherwise null. */
	catalog_entry: string | null;
	/** Docker container name. Null when the host did not report one. */
	container_name: string | null;
	/** Image digest for an owned container. Null for other rows. */
	image_digest: string | null;
};

export type ServiceRow = ServiceSummary & {
	checks: HealthCheck[];
	checksMessage: string | null;
};

/** One row of `GET /v1/projects/{id}/services`. */
export type ProjectService = ServiceSummary & {
	host_id: string;
	host_name: string;
	host_status: HostStatus;
	project_name: string;
};

/** What Docker runs for a catalog container: its catalog healthcheck, the image's own, or null when unknown. */
export type DockerCheckView =
	| { test: string[]; intervalSec: number; timeoutSec: number; retries: number }
	| 'image-default'
	| null;

/**
 * One catalog copy's state on its host (console only). Containers come from catalog status; programs from
 * the report (a stopped unit drops out of it, so the row is gone).
 */
export type ServiceRuntime = {
	state: 'running' | 'restarting' | 'paused' | 'stopped' | 'missing' | 'unknown';
	restarts: number | null;
	/** What catalog status said about the container, for the status badge tooltip. Absent for programs. */
	container?: { state: ImageState; exitCode: number | null; digest: string | null; ports: number[]; startedAt?: string | null };
};

/** A project services row plus its health checks (api-v1 v1.18 `include=health_checks`) and why they are missing. */
export type ProjectServiceRow = ProjectService & {
	checks: HealthCheck[];
	checksMessage: string | null;
	/** Set only for an admin, on a row of this project with Docker health and a catalog entry. */
	dockerCheck?: DockerCheckView;
	/** Set on a row of this project's catalog entry the caller has a grant on. */
	runtime?: ServiceRuntime;
};

export type SnapshotView = {
	sampled_at: string | null;
	cpu_percent: number | null;
	mem: {
		total: number | null;
		used: number | null;
		available: number | null;
		used_percent: number | null;
	} | null;
	disks: Array<{ path: string; total: number | null; used: number | null; used_percent: number | null }>;
	load: [number | null, number | null, number | null] | null;
	temp_celsius: number | null;
	uptime_sec: number | null;
	top: Array<{
		pid: number;
		process_name: string;
		user: string;
		cpu_usage: number | null;
		memory_rss: number | null;
		cmdline: string | null;
	}>;
};

export type ProbeView = {
	service: string | null;
	protocol: string | null;
	port: number | null;
	path: string | null;
	result: string | null;
	http_status: number | null;
	latency_ms: number | null;
	checked_at: string | null;
};

export type DeviceView = {
	user_code: string;
	client_name: string;
	expires_at: string;
	status: 'pending' | 'approved' | 'denied' | 'expired';
};

/** A host's enrol request (api-v1 v1.70). Host facts are present only while it is pending. */
export type EnrollRequestView = {
	user_code: string;
	status: 'pending' | 'approved' | 'denied' | 'expired' | 'consumed';
	expires_at: string;
	hostname: string | null;
	os: string | null;
	arch: string | null;
	agent_version: string | null;
	remote_addr: string | null;
	created_at: string | null;
	/** Set on a decided request only for an owner or admin of the org it went to. */
	org_id: string | null;
	host_id: string | null;
};

/** One row of `GET /v1/hosts/{id}/processes`. */
export type ProcessItem = {
	pid: number;
	process_name: string;
	user: string;
	cmdline: string | null;
	service_id: string | null;
	cpu_usage: number | null;
	memory_rss: number | null;
	memory_usage: number | null;
	num_threads: number | null;
	started_at: string | null;
};

export type ProcessSample = {
	sampled_at: string | null;
	items: ProcessItem[];
	/** Rows dropped because pid was missing or a field had the wrong type. */
	skipped: number;
};

/** `GET /v1/oauth/requests/{id}` (oauth-v1 §3.1). */
export type OauthRequest = {
	id: string;
	client: {
		id: string;
		name: string;
		verified: boolean;
	};
	redirect_host: string;
	resource: string;
	remembered: boolean;
	projects_count: number;
	expires_at: string;
};

/** One active row of `GET /v1/me/grants` (oauth-v1 §11). */
export type Grant = {
	id: string;
	client_name: string;
	redirect_host: string;
	created_at: string;
	last_used_at: string | null;
	kind: 'oauth' | 'device';
};

/** `GET /v1/me/notifications` item (api-v1 v1.37 item 1; `problem` since v1.41). Computed by the API on each call. */
/**
 * `passkey_*` are api-v1 v1.81: a passkey added or removed (7 days), and a pending removal of all of them (pinned).
 * `report_pictures_*` are api-v1 v1.136, for the server's owner, while it lasts.
 * `relay_left` is api-v1 v1.156: someone who no longer owns the organization still has its SSH relay (pinned).
 * `password_reset` is api-v1 v1.84 (7 days). `sign_in_method_*` are api-v1 v1.97: a way to sign in added or removed (7 days).
 */
export type NotificationKind = 'release' | 'host_update' | 'problem' | 'passkey_added' | 'passkey_removed' | 'passkey_removal_pending' | 'password_reset' | 'sign_in_method_added' | 'sign_in_method_removed' | 'server_setting_saved' | 'server_setting_cleared' | 'server_limits_saved' | 'report_pictures_failing' | 'report_pictures_full' | 'relay_left' | ProtectionNoticeKind | OwnershipNoticeKind;

/** Protected projects (api-v1 v1.103), 7 days; for the project's owners. */
export type ProtectionNoticeKind = 'project_protected' | 'project_unprotected' | 'project_unprotected_host' | 'project_unlocked' | 'member_passkey_added' | 'member_passkey_removal';
/** A project that changed hands because its owner left the organization (api-v1 v1.126). */
export type OwnershipNoticeKind = 'project_received' | 'project_passed';

/** A problem's level (api-v1 v1.41 item 1). */
export type ProblemLevel = 'needs_action' | 'heads_up';

/** A problem's kind (api-v1 v1.41 item 1; `host_file` since v1.44 item 8; `agent_upgrade` since v1.48 item 6; `host_resource` since v1.49 item 1; `metrics_retention` since v1.58; `backup_stale`, `backup_failed` and `backup_storage` since v1.91). */
export type ProblemKind = 'host_offline' | 'registry_login' | 'deploy' | 'host_file' | 'agent_upgrade' | 'host_resource' | 'metrics_retention' | 'log_limit' | 'backup_stale' | 'backup_failed' | 'backup_storage';

export type Notification = {
	key: string;
	kind: NotificationKind;
	title: string;
	detail: string;
	/** A console path, for example `/whats-new#v0.2.40` or `/hosts/<id>`. */
	href: string;
	/** For a problem: when it opened while open, when it resolved after. */
	at: string;
	read: boolean;
	/** Problem items only (api-v1 v1.41 item 3). */
	level?: ProblemLevel;
	/** Problem items only: `open` or `resolved`. A resolved problem is always read. */
	state?: 'open' | 'resolved';
	/**
	 * Release items only (api-v1 v1.57): true when `at` is only the CHANGELOG date at 00:00 UTC, false when it is when
	 * the server first served the release. The parser makes a missing or non-boolean value true.
	 */
	date_only?: boolean;
	/** Items about saved limits only (api-v1 v1.142): each value before and after. */
	changes?: { name: string; from: string; to: string }[];
	/** Sign-in method items only (api-v1 v1.97): the provider, and the address or login of the account there. */
	provider?: string;
	label?: string;
	/** Protected project items only (api-v1 v1.103). */
	project?: string;
	person?: string;
	until?: string;
};

/** `GET /v1/orgs/{id}/problems` and `GET /v1/projects/{id}/problems` item (api-v1 v1.41 item 1). */
export type Problem = {
	id: string;
	kind: ProblemKind;
	level: ProblemLevel;
	title: string;
	detail: string;
	href: string;
	opened_at: string;
	updated_at: string;
	resolved_at: string | null;
	host_id: string | null;
	project_id: string | null;
	entry_id: string | null;
};

export type NotificationList = { items: Notification[]; unread: number };
