package testutil

// FakeLaunchctl stands in for macOS's launchctl, so that no test starts a real
// agent. It notes its arguments in $WORK/launchctl.log, and takes only the two
// forms that internal/daemon/launchd uses, for an agent of the label in its
// file.
//
// bootstrap gui/<uid> <file> runs the agent's program in the background with
// only the environment that the file names, and what the fakes need: WORK,
// GOCOVERDIR, the fake APIs' addresses, which are unreachable ones when a test
// set none, and what steers the fake gh and security. It starts the program
// again when it ends, appending its standard error to the file's
// StandardErrorPath, which, as launchd does, it makes with mode 0644 when it is
// not there, whatever Umask the file names. Before /usr/bin in PATH it puts a
// folder with the fake security alone, so a wrong PATH cannot reach the
// machine's own, and when FAKE_GIT_ROOT is set it prepends a folder with the
// fake git alone ahead of any installed git. It keeps its own files in
// $WORK/launchd: the program's process ID in child.
//
// bootout gui/<uid>/<label> ends what runs, answering 36, "in progress", until
// it has ended and 3, "No such process", after that.
//
// It exits with code 99 for anything else, and when WORK is not set.
const FakeLaunchctl = `#!/bin/sh
[ -n "$WORK" ] || exit 99
dir=$WORK/launchd
mkdir -p "$dir" || exit 99
own=$(cd "$(dirname "$0")" && pwd) || exit 99
[ "$1" = supervise ] || printf '%s\n' "$*" >> "$WORK/launchctl.log"

unescape() {
	sed -e 's/&#34;/"/g' -e "s/&#39;/'/g" -e 's/&lt;/</g' -e 's/&gt;/>/g' \
		-e 's/&#x9;/	/g' -e 's/&amp;/\&/g'
}

# agent writes a line for each program argument, variable and log of the
# agent's file.
agent() {
	awk '
		function text() {
			sub(/^[ \t]*<string>/, ""); sub(/<\/string>[ \t]*$/, "")
			return $0
		}
		/<key>/ {
			key = $0
			sub(/^[ \t]*<key>/, "", key); sub(/<\/key>[ \t]*$/, "", key)
			if (key == "EnvironmentVariables") env = 1
			next
		}
		/<array>/ { args = 1; next }
		/<\/array>/ { args = 0; next }
		/<\/dict>/ { env = 0; next }
		/<string>/ {
			if (args) print "arg:" text()
			else if (env) print "env:" key "=" text()
			else if (key == "StandardErrorPath") print "log:" text()
			else if (key == "Label") print "label:" text()
		}
	' "$1" | unescape
}

# supervise runs the agent's program, again each time it ends, until it is
# told to stop.
supervise() {
	child=
	trap 'kill "$child" 2>/dev/null; wait "$child"
		rm -f "$dir/supervisor" "$dir/stopping" "$dir/child"; exit 0' TERM
	log=$(sed -n 's/^log://p' "$dir/agent")
	set --
	while IFS= read -r line; do
		case $line in
		env:PATH=*)
			path=${line#env:PATH=}
			case $path in
			*:/usr/bin:*)
				after=${path#*:/usr/bin:}
				path=${path%%:/usr/bin:*}:$dir/guard:/usr/bin:$after
				;;
			*) path=$dir/guard:$path ;;
			esac
			if [ -x "$dir/gitguard/git" ]; then
				path=$dir/gitguard:$path
			fi
			set -- "$@" "PATH=$path"
			;;
		env:*) set -- "$@" "${line#env:}" ;;
		esac
	done < "$dir/agent"
	set -- "$@" "WORK=$WORK" \
		"LINEAR_API_URL=${LINEAR_API_URL:-http://127.0.0.1:9}" \
		"GITHUB_API_URL=${GITHUB_API_URL:-http://127.0.0.1:9}"
	for name in GOCOVERDIR FAKE_GH_TOKEN FAKE_GH_HOSTS FAKE_SECURITY_FAIL; do
		eval "value=\${$name-}"
		[ -z "$value" ] || set -- "$@" "$name=$value"
	done
	while IFS= read -r line; do
		case $line in
		arg:*) set -- "$@" "${line#arg:}" ;;
		esac
	done < "$dir/agent"
	umask 077
	while :; do
		(umask 022 && : >> "$log")
		env -i "$@" </dev/null >/dev/null 2>>"$log" &
		child=$!
		echo "$child" > "$dir/child"
		wait "$child"
		sleep 0.1
	done
}

running() {
	[ -f "$dir/supervisor" ] && kill -0 "$(cat "$dir/supervisor")" 2>/dev/null
}

case "$1 $#" in
"supervise 1")
	supervise
	;;
"bootstrap 3")
	case $2 in gui/*[!0-9]* | gui/) exit 99 ;; gui/*) ;; *) exit 99 ;; esac
	if running; then
		echo "Bootstrap failed: 37: Operation already in progress" >&2
		exit 37
	fi
	rm -f "$dir/stopping"
	mkdir -p "$dir/guard" || exit 99
	printf '#!/bin/sh\nexec "%s/security" "$@"\n' "$own" > "$dir/guard/security"
	chmod +x "$dir/guard/security" || exit 99
	if [ -n "${FAKE_GIT_ROOT-}" ]; then
		real_git=$(command -v git) || exit 99
		mkdir -p "$dir/gitguard" || exit 99
		cat > "$dir/gitguard/git" <<EOF
#!/bin/sh
root="$FAKE_GIT_ROOT"
real="$real_git"
first=1
for arg in "\$@"; do
	if [ "\$first" = 1 ]; then
		set --
		first=0
	fi
	case "\$arg" in
	https://github.com/*)
		arg="\$root/\${arg#https://github.com/}"
		;;
	http://* | https://*)
		echo "fake git refuses outside URL" >&2
		exit 128
		;;
	esac
	set -- "\$@" "\$arg"
done
exec "\$real" "\$@"
EOF
		chmod +x "$dir/gitguard/git" || exit 99
	else
		rm -rf "$dir/gitguard"
	fi
	agent "$3" > "$dir/agent" || exit 5
	sed -n 's/^label://p' "$dir/agent" > "$dir/label"
	sh "$0" supervise </dev/null >/dev/null 2>&1 &
	echo $! > "$dir/supervisor"
	;;
"bootout 2")
	case $2 in gui/*/*) ;; *) exit 99 ;; esac
	if ! running; then
		rm -f "$dir/supervisor" "$dir/stopping"
		echo "Boot-out failed: 3: No such process" >&2
		exit 3
	fi
	[ "${2##*/}" = "$(cat "$dir/label")" ] || exit 99
	if [ ! -f "$dir/stopping" ]; then
		: > "$dir/stopping"
		kill "$(cat "$dir/supervisor")" 2>/dev/null
	fi
	echo "Boot-out failed: 36: Operation now in progress" >&2
	exit 36
	;;
*)
	exit 99
	;;
esac
`
