import type { Component } from 'svelte';
import Bell from '@lucide/svelte/icons/bell';
import Bot from '@lucide/svelte/icons/bot';
import Box from '@lucide/svelte/icons/box';
import Building from '@lucide/svelte/icons/building-2';
import CircleDot from '@lucide/svelte/icons/circle-dot';
import CircleUser from '@lucide/svelte/icons/circle-user';
import Database from '@lucide/svelte/icons/database';
import FileText from '@lucide/svelte/icons/file-text';
import Folder from '@lucide/svelte/icons/folder';
import Globe from '@lucide/svelte/icons/globe';
import KeyRound from '@lucide/svelte/icons/key-round';
import LogIn from '@lucide/svelte/icons/log-in';
import MessageSquare from '@lucide/svelte/icons/message-square';
import Package from '@lucide/svelte/icons/package';
import Rocket from '@lucide/svelte/icons/rocket';
import Server from '@lucide/svelte/icons/server';
import Undo from '@lucide/svelte/icons/undo-2';
import Users from '@lucide/svelte/icons/users';
import type { Kind } from './user-activity';

/** What a kind of action is about: one icon for everything done to the same sort of thing. */
const ICONS: Record<Kind, Component> = {
	deploy: Rocket,
	rollback: Undo,
	service_added: Box,
	service_changed: Box,
	service_removed: Box,
	service_run: Box,
	project_made: Folder,
	project_changed: Folder,
	project_deleted: Folder,
	org_made: Building,
	org_changed: Building,
	people_changed: Users,
	host_approved: Server,
	host_token_made: Server,
	host_changed: Server,
	host_removed: Server,
	secret_saved: KeyRound,
	file_saved: FileText,
	domain_changed: Globe,
	registry_changed: Package,
	database_changed: Database,
	request_made: Bell,
	request_answered: Bell,
	request_withdrawn: Bell,
	agent_connected: Bot,
	agent_refused: Bot,
	signed_in: LogIn,
	account_changed: CircleUser,
	report_sent: MessageSquare,
	other: CircleDot
};

export const kindIcon = (kind: Kind): Component => ICONS[kind];
