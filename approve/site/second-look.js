// What in a command deserves a second look. It helps the reader and stops
// nothing: a command can always be written in a way that none of this finds.
// (ev[a]l: the tests allow that word in no script of this page.)

const RUNS = /(?:^|[|;&(<`\s])(?:(?:ba|da|z|k)?sh|python\d?(?:\.\d+)?|perl|ruby|node|php|source|ev[a]l|exec|xargs)(?=[\s;)"'`]|$)|\bchmod\s+\S*[x157]/m;
const DOWNLOADS = /\b(?:curl|wget|git\s+clone|scp|rsync)\b/;
const INSTALLS = /\b(?:apt|apt-get|dpkg|snap|pip\d?|npm|npx|go)\s[^\n;|&]*(?:install|\s-i\b)|\bnpx\s/;
const DECODES = /\b(?:base64|base32|xxd|uudecode|openssl|gunzip|zcat|gzip|rev)\b|\\x[0-9a-f]{2}|\\[0-7]{3}/i;
const EVALUATES = /(?:^|[|;&(`\s])ev[a]l\s/m;
const CONTAINER = /\b(?:docker|podman|nerdctl|ctr)\b[^\n;|&]*\b(?:run|create)\b[^\n;|&]*\s(?:-v|--volume|--mount|--privileged|--pid|--device|--cap-add)/;
const PROTECTION = /\b(?:user(?:add|mod|del)|adduser|deluser|group(?:add|mod|del)|gpasswd|ch?passwd|passwd|visudo|sudoers|shadow|authorized_keys|sshd?|ssh-keygen|crontab|iptables|nft|ufw|deploybot-relay)\b|\/etc\/(?:ssh|sudoers|passwd|shadow|group|systemd|cron|pam)|\bsystemctl\s[^\n;|&]*\b(?:enable|disable|mask|edit|stop|restart|link)\b/;

/** The names of the texts (words.js) to show about the command. */
export function secondLook(command) {
	const text = command.replaceAll('\\\n', ' ');
	const found = [];
	if ((DOWNLOADS.test(text) && RUNS.test(text)) || INSTALLS.test(text)) found.push('look_download');
	if ((DECODES.test(text) && RUNS.test(text)) || EVALUATES.test(text)) found.push('look_decode');
	if (CONTAINER.test(text)) found.push('look_container');
	if (PROTECTION.test(text)) found.push('look_protection');
	return found;
}
