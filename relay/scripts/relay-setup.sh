#!/bin/bash
# Sets up an SSH relay of your own in Google Cloud (docs/relay.md, "The setup
# script"). Run it in Google's Cloud Shell, with a command from
# https://approve.deploybot.dev/relay-setup and from nowhere else.
#
#   relay-setup.sh make       makes the relay's project, key and server
#   relay-setup.sh start      gives the relay its hosts and starts it
#   relay-setup.sh passkeys   adds or takes away an approval passkey
#
# Each can be run again. The whole script is one function, called in the last
# line, so a half-downloaded one does nothing.
set -euo pipefail

main() {
	VERSION='@SETUP_VERSION@' # the release this file belongs to, whose relay program it installs
	REGION=us-west1 # one of the three regions with a free e2-micro
	ZONE=us-west1-b
	NAME=deploybot-relay
	KEY=relay-ca
	PREFIX=deploybot-relay-
	GUIDE=https://github.com/more-than-code/bot-control-plane/blob/main/docs/relay.md

	[[ "$VERSION" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || stop "this is not the script of a release"
	[ $# = 1 ] || usage
	work=$(mktemp -d)
	terminal=
	trap 'rm -rf "$work"; [ -z "$terminal" ] || stty "$terminal"' EXIT
	# A terminal cuts a line after 4096 characters, and the text from Deploybot
	# can be longer. Without its line mode it does not.
	if [ -t 0 ]; then
		terminal=$(stty -g)
		stty -icanon -echoctl min 1 time 0
	fi
	write_files
	CONTACT=$(gcloud config get-value account 2>/dev/null </dev/null) || true
	[[ "$CONTACT" == *@* ]] || stop "you are not signed in to Google Cloud. Run this in Google's Cloud Shell."
	case "$1" in
	make) make ;;
	start) start ;;
	passkeys) passkeys ;;
	*) usage ;;
	esac
}

usage() { echo "usage: relay-setup.sh make | start | passkeys" >&2; exit 2; }
step() { printf '\n== %s\n' "$*"; }
stop() { echo "Stopped: $*" >&2; exit 1; }
g() { gcloud --project="$PROJECT" --quiet "$@" </dev/null; }
exists() { g "$@" >/dev/null 2>&1; }
tool() { python3 -I "$work/tool.py" "$work" "$@"; }

# drain throws away what was typed or pasted before a question was there.
drain() { while IFS= read -rs -t 0.1 -n 1 _; do :; done; }

# ask reads an answer into ANSWER, without its spaces and line breaks: a
# terminal may break a long line that is copied from it, so what follows a
# line at once belongs to the same answer.
ask() {
	local more
	drain
	printf '\n%s\n> ' "$1"
	IFS= read -r ANSWER || stop "no answer. Nothing more was changed."
	while IFS= read -r -t 0.1 more || [ -n "$more" ]; do ANSWER+=$more; done
	while [[ "$ANSWER" =~ [^$'\177']$'\177' ]]; do ANSWER=${ANSWER/"${BASH_REMATCH[0]}"/}; done # the delete key
	ANSWER=${ANSWER//[[:space:]]/}
}

# confirm goes on only with characters that were made up just now, so that no
# text pasted earlier can answer.
confirm() {
	local code
	code=$(tool code)
	ask "Type  $code  to $1:"
	[ "${ANSWER^^}" = "$code" ] || stop "that was something else. Nothing more was changed."
}

# pick <question> <choice>... sets PICKED to the number of the choice, from 0.
pick() {
	local question=$1 i=0 text
	shift
	text=$question
	for choice; do i=$((i + 1)); text+=$'\n'"  $i  $choice"; done
	while :; do
		ask "$text"
		[[ "$ANSWER" =~ ^[1-9][0-9]?$ ]] && [ "$ANSWER" -le $# ] && break
		echo "Type a number from 1 to $#."
	done
	PICKED=$((ANSWER - 1))
}

# relay_projects sets PROJECTS to the projects that make made.
relay_projects() {
	local all
	all=$(gcloud projects list --quiet --filter="projectId:$PREFIX* AND lifecycleState:ACTIVE" --format="value(projectId)" </dev/null)
	mapfile -t PROJECTS < <(grep -E "^${PREFIX}[a-z]{8}\$" <<<"$all" || true)
}

choose_project() {
	relay_projects
	case ${#PROJECTS[@]} in
	0) stop "there is no relay in this Google account ($CONTACT). Run make first, or change the account." ;;
	1) PROJECT=${PROJECTS[0]} ;;
	*)
		pick "Which relay?" "${PROJECTS[@]}"
		PROJECT=${PROJECTS[$PICKED]}
		;;
	esac
	echo "The relay in the project $PROJECT."
}

# ask_passkeys reads the entries of the approval page into passkeys.json.
ask_passkeys() {
	local question="Paste the passkey's entry from https://approve.deploybot.dev/relay-setup"
	while :; do
		ask "$question"
		if [ -z "$ANSWER" ]; then
			if tool have-passkey; then return; else continue; fi
		fi
		tool add-passkey "$ANSWER" || continue
		question="Paste the entry of another passkey, or press Enter to go on"
	done
}

make() {
	step "Your Google Cloud"
	relay_projects
	PROJECT=
	if [ ${#PROJECTS[@]} -gt 0 ]; then
		pick "This account has a relay already. Go on with it, or make another one?" "${PROJECTS[@]/#/Go on with }" "Make another one"
		PROJECT=${PROJECTS[$PICKED]:-}
	fi
	if [ -z "$PROJECT" ] || [ "$(gcloud billing projects describe "$PROJECT" --quiet --format="value(billingEnabled)" </dev/null)" != True ]; then
		choose_billing
	fi
	# Before anything is made, so that nothing waits for it half way.
	if [ -z "$PROJECT" ] || ! exists compute instances describe "$NAME" --zone="$ZONE"; then ask_passkeys; fi

	if [ -z "$PROJECT" ]; then
		step "A project of its own"
		PROJECT=$PREFIX$(tool letters)
		gcloud projects create "$PROJECT" --quiet --name="Deploybot relay" </dev/null
	fi
	echo "Project: $PROJECT"
	company
	if [ -n "${BILLING:-}" ]; then
		gcloud billing projects link "$PROJECT" --quiet --billing-account="$BILLING" --format=none </dev/null ||
			stop "Google did not link the billing account; its reason is above. Run make again once that is solved."
	fi

	step "Services, this takes a minute"
	g services enable cloudkms.googleapis.com compute.googleapis.com iam.googleapis.com logging.googleapis.com monitoring.googleapis.com

	step "A line in the log for each use of the key; no role for Google's default account"
	addresses
	for _ in 1 2 3 4 5 6; do exists iam service-accounts describe "$DEFAULT" && break; sleep 10; done
	g projects get-iam-policy "$PROJECT" --format=json >"$work/policy.json"
	tool policy "$DEFAULT"
	g projects set-iam-policy "$PROJECT" "$work/policy.json" --format=none
	if exists iam service-accounts describe "$DEFAULT"; then g iam service-accounts disable "$DEFAULT"; fi

	step "Signing key (it can't leave Google)"
	exists kms keyrings describe "$NAME" --location="$REGION" || g kms keyrings create "$NAME" --location="$REGION"
	exists kms keys describe "$KEY" --keyring="$NAME" --location="$REGION" ||
		g kms keys create "$KEY" --keyring="$NAME" --location="$REGION" --purpose=asymmetric-signing --default-algorithm=ec-sign-ed25519 --protection-level=software

	step "The relay's identity: it may sign with this key, read its public half and write log lines"
	exists iam service-accounts describe "$ACCOUNT" || g iam service-accounts create "$NAME" --display-name="Deploybot relay"
	for _ in 1 2 3 4 5 6; do exists iam service-accounts describe "$ACCOUNT" && break; sleep 5; done
	for role in roles/cloudkms.signer roles/cloudkms.publicKeyViewer; do
		g kms keys add-iam-policy-binding "$KEY" --keyring="$NAME" --location="$REGION" --member="serviceAccount:$ACCOUNT" --role="$role" --format=none
	done
	g projects add-iam-policy-binding "$PROJECT" --member="serviceAccount:$ACCOUNT" --role=roles/logging.logWriter --condition=None --format=none

	step "Emails to $CONTACT: a signature, and a change of who may do what"
	channel=$(g beta monitoring channels list --filter="displayName=\"$NAME owner\"" --format="value(name)")
	[ -n "$channel" ] || channel=$(g beta monitoring channels create --type=email --display-name="$NAME owner" --channel-labels="email_address=$CONTACT" --format="value(name)")
	# ":" also finds a longer name: Google is changing the format of these lines.
	alert "$NAME signed a login" 'protoPayload.serviceName="cloudkms.googleapis.com" AND protoPayload.methodName:"AsymmetricSign"' \
		"The SSH relay's key signed something. If you approved no SSH session just now, stop the server and disable the key: $GUIDE, 'Stop it at once'."
	alert "$NAME access changed" 'protoPayload.methodName:"SetIamPolicy"' \
		"Somebody changed who may do what in the relay's Google project, or what it logs. If it was not you, stop the server and disable the key: $GUIDE, 'Stop it at once'."

	step "Network: nothing may come in"
	# Some companies' projects start without this network.
	exists compute networks describe default || g compute networks create default --subnet-mode=auto
	for rule in default-allow-icmp default-allow-internal default-allow-rdp default-allow-ssh; do
		if exists compute firewall-rules describe "$rule"; then g compute firewall-rules delete "$rule"; fi
	done
	g compute project-info add-metadata --metadata=block-project-ssh-keys=TRUE,serial-port-enable=FALSE

	step "Fixed address"
	exists compute addresses describe "$NAME" --region="$REGION" || g compute addresses create "$NAME" --region="$REGION"
	ADDRESS=$(g compute addresses describe "$NAME" --region="$REGION" --format="value(address)")

	step "Server"
	exists compute instances describe "$NAME" --zone="$ZONE" ||
		g compute instances create "$NAME" --zone="$ZONE" --machine-type=e2-micro \
			--image-family=debian-13 --image-project=debian-cloud --boot-disk-size=10GB --boot-disk-type=pd-standard \
			--address="$ADDRESS" --service-account="$ACCOUNT" --scopes=cloud-platform \
			--shielded-secure-boot --shielded-vtpm --shielded-integrity-monitoring \
			--metadata=block-project-ssh-keys=TRUE,serial-port-enable=FALSE \
			--metadata-from-file=deploybot-passkeys="$work/passkeys.json"

	read_back

	step "One test signature, for the email"
	echo "deploybot-relay setup test" >"$work/test.txt"
	g kms asymmetric-sign --key="$KEY" --keyring="$NAME" --location="$REGION" --version=1 --input-file="$work/test.txt" --signature-file="$work/test.sig"
	echo "Within some minutes Google must send an email to $CONTACT: \"$NAME signed a login\"."
	echo "If none comes, do not use the relay."

	step "Done. Copy the line below into the setup page, https://approve.deploybot.dev/relay-setup"
	tool relay-line "$PROJECT" "$ACCOUNT" "$ADDRESS" "$CAVERSION"
}

choose_billing() {
	local all names=() ids=() id name
	all=$(gcloud billing accounts list --quiet --filter="open=true" --format="value(name.basename(),displayName)" </dev/null)
	while IFS=$'\t' read -r id name; do
		[ -n "$id" ] || continue
		ids+=("$id")
		names+=("$name ($id)")
	done <<<"$all"
	case ${#ids[@]} in
	0) stop "this Google account has no open billing account. Make one at https://console.cloud.google.com/billing/create and run make again. Nothing was made that costs money." ;;
	1) PICKED=0 ;;
	*) pick "Which billing account pays for it?" "${names[@]}" ;;
	esac
	BILLING=${ids[$PICKED]}
	echo "Paid by: ${names[$PICKED]}"
}

# company says who else can reach the relay when the project is a company's.
company() {
	local all id type
	all=$(gcloud projects get-ancestors "$PROJECT" --quiet --format="value(id,type)" </dev/null)
	: >"$work/above.txt"
	while IFS=$'\t' read -r id type; do
		case "$type" in
		project) continue ;;
		organization) gcloud organizations get-iam-policy "$id" --quiet --format=json >"$work/above.json" 2>/dev/null </dev/null || : >"$work/above.json" ;;
		folder) gcloud resource-manager folders get-iam-policy "$id" --quiet --format=json >"$work/above.json" 2>/dev/null </dev/null || : >"$work/above.json" ;;
		*) : >"$work/above.json" ;;
		esac
		tool above "$type $id" >>"$work/above.txt"
	done <<<"$all"
	[ -s "$work/above.txt" ] || return 0
	step "This project belongs to a company's Google organization"
	echo "Its administrators can give themselves every right here. They can then log in"
	echo "to your hosts through this relay, without your passkey."
	cat "$work/above.txt"
	echo "A Google account that belongs to no company avoids this. If you stop here, delete"
	echo "the empty project: https://console.cloud.google.com/iam-admin/settings?project=$PROJECT"
	confirm "accept that and go on"
}

addresses() {
	NUMBER=$(g projects describe "$PROJECT" --format="value(projectNumber)")
	DEFAULT="$NUMBER-compute@developer.gserviceaccount.com"
	ACCOUNT="$NAME@$PROJECT.iam.gserviceaccount.com"
	CAVERSION="projects/$PROJECT/locations/$REGION/keyRings/$NAME/cryptoKeys/$KEY/cryptoKeyVersions/1"
}

# alert <name> <log filter> <text>: an email for a line in the log. Google sends
# at most one per 5 minutes and 20 a day; the log has every line.
alert() {
	[ -z "$(g monitoring policies list --filter="displayName=\"$1\"" --format="value(name)")" ] || return 0
	tool alert "$@" "$channel" >"$work/alert.json"
	g monitoring policies create --policy-from-file="$work/alert.json" --format=none
}

# read_back stops unless the project holds exactly what make makes.
read_back() {
	step "Reading everything back"
	addresses
	for _ in 1 2 3 4 5 6; do
		exists kms keys versions get-public-key 1 --key="$KEY" --keyring="$NAME" --location="$REGION" --output-file="$work/ca.pem" && break
		sleep 5
	done
	{
		ADDRESS=$(g compute addresses describe "$NAME" --region="$REGION" --format="value(address)") &&
			g iam service-accounts list --format=json >"$work/accounts.json" &&
			g iam service-accounts keys list --iam-account="$ACCOUNT" --managed-by=user --format=json >"$work/account-keys.json" &&
			g projects get-iam-policy "$PROJECT" --format=json >"$work/policy.json" &&
			g kms keyrings get-iam-policy "$NAME" --location="$REGION" --format=json >"$work/ring.json" &&
			g kms keys get-iam-policy "$KEY" --keyring="$NAME" --location="$REGION" --format=json >"$work/key.json" &&
			g kms keys versions list --key="$KEY" --keyring="$NAME" --location="$REGION" --format=json >"$work/versions.json" &&
			g monitoring policies list --format=json >"$work/alerts.json" &&
			g compute firewall-rules list --format=json >"$work/rules.json" &&
			g compute project-info describe --format=json >"$work/project.json" &&
			g compute instances list --format=json >"$work/servers.json"
	} || stop "make has not finished in the project $PROJECT. Run make again."
	tool check "$CONTACT" "$NUMBER" "$ACCOUNT" "$ADDRESS" "$NAME"
}

start() {
	choose_project
	read_back
	while :; do
		ask "Paste the text from Deploybot"
		tool setup-text "$ANSWER" && break
	done
	while IFS=$'\t' read -r -u 3 id name; do
		while :; do
			ask "Paste the last line from $name"
			tool host-line "$id" "$ANSWER" && break
		done
	done 3<"$work/unproven.txt"
	put
}

passkeys() {
	choose_project
	read_back
	step "The approval passkeys"
	tool list-passkeys
	ask "Paste a new passkey's entry to add it, or type the number of one to take away"
	tool change-passkeys "$ANSWER"
	if tool has-file; then
		put
		return
	fi
	confirm "save this"
	put_metadata deploybot-passkeys="$work/passkeys.json"
	echo "Saved. The relay has not been started yet."
}

put_metadata() {
	local IFS=,
	g compute instances add-metadata "$NAME" --zone="$ZONE" --metadata-from-file="$*"
}

# put writes the start script and the passkeys to the server, after the
# person's yes, and waits until the relay has checked its new file.
put() {
	tool changes "$VERSION"
	if tool older "$VERSION"; then
		echo
		echo "The relay runs a newer program than $VERSION, the one of this script."
		confirm "go back to the older program"
	fi
	confirm "start the relay with this"
	tool build "$ADDRESS" "$CAVERSION"

	step "Putting the start script on the server, and reading it back"
	put_metadata startup-script="$work/start.sh" deploybot-passkeys="$work/passkeys.json"
	g compute instances describe "$NAME" --zone="$ZONE" --format=json >"$work/server.json"
	tool check-put
	serial() { g compute instances get-serial-port-output "$NAME" --zone="$ZONE" 2>/dev/null | tr -d '\r'; }
	# Lines that stood in the server's log before do not count below.
	serial >"$work/before.txt" || true
	echo >>"$work/before.txt"

	step "Restarting the server, this takes a minute or two"
	g compute instances stop "$NAME" --zone="$ZONE"
	g compute instances start "$NAME" --zone="$ZONE"

	step "Waiting for the relay's own check, up to six minutes"
	expected=$(tool file-print)
	for _ in $(seq 36); do
		sleep 10
		serial >"$work/all.txt" || continue
		grep -avxFf "$work/before.txt" "$work/all.txt" >"$work/log.txt" || continue
		if grep -aqF -- "$expected" "$work/log.txt"; then
			step "The relay started with exactly this file. Go back to Deploybot, which shows when it is connected."
			return
		fi
	done
	grep -aF startup-script "$work/log.txt" | tail -n 25 | LC_ALL=C tr -cd '\n\40-\176' || true
	stop "the relay did not say that it took the file. The last lines of its server are above, if there are any. Run start again; if it stops again, ask."
}

write_files() {
	cat >"$work/server-start.sh" <<'END_OF_SERVER_START'
@SERVER_START@
END_OF_SERVER_START
	cat >"$work/tool.py" <<'END_OF_TOOL'
@TOOL@
END_OF_TOOL
}

main "$@"
